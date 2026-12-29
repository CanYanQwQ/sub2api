import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import UsageConversationSettings from '../UsageConversationSettings.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import type { StepUpController } from '@/composables/useStepUp'

const api = vi.hoisted(() => ({ getConversationSettings: vi.fn(), updateConversationSettings: vi.fn() }))
vi.mock('@/api/admin/usageConversations', () => api)
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: { props: ['controller'], template: '<div />' } }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const stubs = {
  BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
  TotpStepUpDialog: true, Icon: true, NewFeatureBadge: true
}

beforeEach(() => {
  vi.resetAllMocks()
  api.getConversationSettings.mockResolvedValue({ enabled: false, retention_days: 30 })
  api.updateConversationSettings.mockResolvedValue({ enabled: true, retention_days: 30 })
})

describe('conversation recording opt-in', () => {
  it('does not fetch or enable collection until explicitly opened and toggled', async () => {
    const wrapper = mount(UsageConversationSettings, { global: { stubs } })
    expect(api.getConversationSettings).not.toHaveBeenCalled()
    expect(api.updateConversationSettings).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="conversation-settings-open"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    api.getConversationSettings.mockResolvedValue({ enabled: true, retention_days: 30 })
    await wrapper.get('[role="switch"]').trigger('click')
    await flushPromises()
    expect(api.updateConversationSettings).toHaveBeenCalledWith(true, expect.any(AbortSignal))
    expect(api.getConversationSettings).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.text()).toContain('admin.usageConversation.saved')
    wrapper.unmount()
  })

  it('does not leave the toggle enabled when a save fails', async () => {
    api.updateConversationSettings.mockRejectedValue(new Error('denied'))
    const wrapper = mount(UsageConversationSettings, { global: { stubs } })
    await wrapper.get('[data-testid="conversation-settings-open"]').trigger('click')
    await flushPromises()
    await wrapper.get('[role="switch"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    expect(wrapper.text()).toContain('admin.usageConversation.saveFailed')
    wrapper.unmount()
  })

  it('keeps recording controls disabled when settings are unavailable', async () => {
    api.getConversationSettings.mockRejectedValue(new Error('denied'))
    const wrapper = mount(UsageConversationSettings, { global: { stubs } })
    await wrapper.get('[data-testid="conversation-settings-open"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined()
    expect(api.updateConversationSettings).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('aborts a closed save and suppresses a delayed step-up response', async () => {
    let rejectSave!: (failure: unknown) => void
    api.updateConversationSettings.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectSave = reject }))
    const wrapper = mount(UsageConversationSettings, { global: { stubs } })
    await wrapper.get('[data-testid="conversation-settings-open"]').trigger('click')
    await flushPromises()
    await wrapper.get('[role="switch"]').trigger('click')
    const signal = api.updateConversationSettings.mock.calls[0][1] as AbortSignal
    await wrapper.findAll('button').find(button => button.text() === 'common.close')!.trigger('click')
    rejectSave({ code: 'STEP_UP_REQUIRED' })
    await flushPromises()
    const stepUp = wrapper.findComponent(TotpStepUpDialog).props('controller') as StepUpController
    expect(signal.aborted).toBe(true)
    expect(stepUp.visible.value).toBe(false)
    stepUp.onVerified()
    await flushPromises()
    expect(api.updateConversationSettings).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('cancels an open step-up challenge when closing and cannot replay the save', async () => {
    api.updateConversationSettings.mockRejectedValueOnce({ code: 'STEP_UP_REQUIRED' })
    const wrapper = mount(UsageConversationSettings, { global: { stubs } })
    await wrapper.get('[data-testid="conversation-settings-open"]').trigger('click')
    await flushPromises()
    await wrapper.get('[role="switch"]').trigger('click')
    await flushPromises()
    const stepUp = wrapper.findComponent(TotpStepUpDialog).props('controller') as StepUpController
    expect(stepUp.visible.value).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === 'common.close')!.trigger('click')
    stepUp.onVerified()
    await flushPromises()
    expect(stepUp.visible.value).toBe(false)
    expect(api.updateConversationSettings).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
})
