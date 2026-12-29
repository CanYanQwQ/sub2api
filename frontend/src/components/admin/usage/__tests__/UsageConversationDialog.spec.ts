import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import UsageConversationDialog from '../UsageConversationDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import type { StepUpController } from '@/composables/useStepUp'
import type { UsageConversation } from '@/api/admin/usageConversations'

const api = vi.hoisted(() => ({ getUsageConversation: vi.fn(), deleteUsageConversation: vi.fn() }))
vi.mock('@/api/admin/usageConversations', () => api)
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: { props: ['controller'], template: '<div />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value }))

const record: UsageConversation = {
  extraction_version: 1,
  available: true, question: 'User question', answer: '**AI answer**',
  question_has_attachments: false, answer_has_attachments: false,
  complete: true, truncated: false
}
const stubs = {
  BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
  TotpStepUpDialog: true, Icon: true
}
const render = (id = 42, show = true) => mount(UsageConversationDialog, { props: { usageId: id, show }, global: { stubs } })

beforeEach(() => {
  vi.resetAllMocks()
  api.getUsageConversation.mockResolvedValue({ ...record })
  api.deleteUsageConversation.mockResolvedValue(undefined)
})

describe('administrator conversation dialog', () => {
  it('loads on demand, shows the question as text and only sanitizes the AI answer as Markdown', async () => {
    const wrapper = render(42, false)
    expect(api.getUsageConversation).not.toHaveBeenCalled()
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(wrapper.get('[data-testid="conversation-question"]').text()).toBe('User question')
    expect(wrapper.get('[data-testid="conversation-answer"] strong').text()).toBe('AI answer')
    expect(api.getUsageConversation).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('does not display a slow response after switching to another usage row', async () => {
    let resolveFirst!: (value: UsageConversation) => void
    api.getUsageConversation.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    const wrapper = render()
    const signal = api.getUsageConversation.mock.calls[0][1] as AbortSignal
    await wrapper.setProps({ usageId: 43 })
    await flushPromises()
    resolveFirst({ ...record, answer: 'WRONG RECORD' })
    await flushPromises()
    expect(signal.aborted).toBe(true)
    expect(wrapper.text()).not.toContain('WRONG RECORD')
    expect(wrapper.text()).toContain('AI answer')
    wrapper.unmount()
  })

  it('clears sensitive content when the dialog closes', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.setProps({ show: false })
    await flushPromises()
    expect(wrapper.text()).not.toContain('User question')
    expect(wrapper.text()).not.toContain('AI answer')
    wrapper.unmount()
  })

  it('shows an empty state for old or expired records without a JSON fallback', async () => {
    api.getUsageConversation.mockResolvedValue({ available: false, reason: 'expired' })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-testid="conversation-empty"]').text()).toContain('admin.usageConversation.expired')
    expect(wrapper.find('[data-testid="conversation-messages"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('labels partial/truncated replies and attachments', async () => {
    api.getUsageConversation.mockResolvedValue({ ...record, complete: false, truncated: true, question_has_attachments: true })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.usageConversation.partial')
    expect(wrapper.text()).toContain('admin.usageConversation.truncated')
    expect(wrapper.text()).toContain('admin.usageConversation.attachment')
    wrapper.unmount()
  })

  it('shows empty text hints for completed automatic steps without inventing an answer', async () => {
    api.getUsageConversation.mockResolvedValue({ ...record, question: '', answer: '' })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-testid="conversation-question"]').text()).toBe('admin.usageConversation.noQuestion')
    expect(wrapper.text()).toContain('admin.usageConversation.noAnswer')
    expect(wrapper.text()).not.toContain('admin.usageConversation.partial')
    expect(wrapper.find('[data-testid="conversation-answer"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('hides legacy mixed answers and their attachment flags with an explicit explanation', async () => {
    api.getUsageConversation.mockResolvedValue({ ...record, extraction_version: undefined, answer: 'intermediate status mixed with a final answer', answer_has_attachments: true })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-testid="conversation-legacy"]').text()).toBe('admin.usageConversation.legacyHint')
    expect(wrapper.text()).not.toContain('intermediate status')
    expect(wrapper.text()).not.toContain('admin.usageConversation.attachment')
    expect(wrapper.text()).toContain('admin.usageConversation.noAnswer')
    expect(wrapper.find('[data-testid="conversation-answer"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('retries a failed request without showing a previous conversation', async () => {
    api.getUsageConversation.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.usageConversation.loadFailed')
    await wrapper.get('[data-testid="conversation-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('AI answer')
    wrapper.unmount()
  })

  it('requires confirmation and verifies deletion through a fresh read', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="conversation-delete"]').trigger('click')
    expect(api.deleteUsageConversation).not.toHaveBeenCalled()
    api.getUsageConversation.mockResolvedValue({ available: false })
    await wrapper.get('[data-testid="conversation-delete-confirm"]').trigger('click')
    await flushPromises()
    expect(api.deleteUsageConversation).toHaveBeenCalledWith(42, expect.any(AbortSignal))
    expect(api.getUsageConversation).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).not.toContain('User question')
    expect(wrapper.text()).toContain('admin.usageConversation.deleted')
    wrapper.unmount()
  })

  it('keeps the original text available when deletion fails', async () => {
    api.deleteUsageConversation.mockRejectedValue(new Error('unavailable'))
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="conversation-delete"]').trigger('click')
    await wrapper.get('[data-testid="conversation-delete-confirm"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('admin.usageConversation.deleteFailed')
    expect(wrapper.text()).toContain('User question')
    wrapper.unmount()
  })

  it.each([401, 403])('immediately clears loaded conversation text when access is denied (%s)', async status => {
    api.deleteUsageConversation.mockRejectedValue({ status })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="conversation-delete"]').trigger('click')
    await wrapper.get('[data-testid="conversation-delete-confirm"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('User question')
    expect(wrapper.text()).not.toContain('AI answer')
    expect(wrapper.text()).toContain('admin.usageConversation.loadFailed')
    expect(wrapper.find('[data-testid="conversation-messages"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('cannot open step-up or replay a delayed delete after switching records', async () => {
    let rejectDelete!: (failure: unknown) => void
    api.deleteUsageConversation.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectDelete = reject }))
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="conversation-delete"]').trigger('click')
    await wrapper.get('[data-testid="conversation-delete-confirm"]').trigger('click')
    const signal = api.deleteUsageConversation.mock.calls[0][1] as AbortSignal
    await wrapper.setProps({ usageId: 43 })
    rejectDelete({ code: 'STEP_UP_REQUIRED' })
    await flushPromises()
    const stepUp = wrapper.findComponent(TotpStepUpDialog).props('controller') as StepUpController
    expect(signal.aborted).toBe(true)
    expect(stepUp.visible.value).toBe(false)
    stepUp.onVerified()
    await flushPromises()
    expect(api.deleteUsageConversation).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="conversation-delete-confirm"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('cancels a pending delete challenge when hidden and cannot replay it', async () => {
    api.deleteUsageConversation.mockRejectedValueOnce({ code: 'STEP_UP_REQUIRED' })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="conversation-delete"]').trigger('click')
    await wrapper.get('[data-testid="conversation-delete-confirm"]').trigger('click')
    await flushPromises()
    const stepUp = wrapper.findComponent(TotpStepUpDialog).props('controller') as StepUpController
    expect(stepUp.visible.value).toBe(true)
    await wrapper.setProps({ show: false })
    stepUp.onVerified()
    await flushPromises()
    expect(stepUp.visible.value).toBe(false)
    expect(api.deleteUsageConversation).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain('User question')
    wrapper.unmount()
  })
})
