import { mount, flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PromptInjectionView from '../PromptInjectionView.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import messages from '@/i18n/locales/en/promptInjection'
import { list as listAccounts } from '@/api/admin/accounts'
import { getAll as getGroups } from '@/api/admin/groups'
import { getPromptInjection, getPromptInjectionModels, savePromptInjection, type PromptInjectionConfig } from '@/api/admin/promptInjection'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41, role: 'admin' } }) }))
vi.mock('@/api/admin/accounts', () => ({ list: vi.fn(), default: {} }))
vi.mock('@/api/admin/groups', () => ({ getAll: vi.fn(), default: {} }))
vi.mock('@/api/admin/promptInjection', () => ({ getPromptInjection: vi.fn(), getPromptInjectionModels: vi.fn(), savePromptInjection: vi.fn() }))

const mounted: ReturnType<typeof mount>[] = []
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(complete => { resolve = complete })
  return { promise, resolve }
}
function config(prompt = ''): PromptInjectionConfig {
  return { enabled: false, default: { enabled: !!prompt, position: 'prepend', prompt }, models: {} }
}
async function render() {
  const i18n = createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: { promptInjection: messages } } })
  const page = mount(PromptInjectionView, { global: { plugins: [createPinia(), i18n], stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    SmartOpsPageHeader: { props: ['title', 'description'], template: '<header>{{ title }}<slot name="badges" /></header>' },
    Select: { props: ['modelValue', 'options'], emits: ['update:modelValue'], template: '<select :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option value=""></option><option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option></select>' }
  } } })
  mounted.push(page)
  await flushPromises()
  return page
}
async function selectAccount(page: ReturnType<typeof mount>, id: number, selected = true) {
  await page.get(`[data-account-id="${id}"] input`).setValue(selected)
  await flushPromises()
}
const defaultRow = (page: ReturnType<typeof mount>) => page.get('[data-rule="default"]')

beforeEach(() => {
  vi.resetAllMocks(); localStorage.clear()
  vi.mocked(listAccounts).mockResolvedValue({ items: [
    { id: 1, name: 'Relay A', platform: 'openai', type: 'apikey' },
    { id: 2, name: 'Relay B', platform: 'deepseek', type: 'apikey' }
  ], page: 1, pages: 1, total: 2 } as any)
  vi.mocked(getGroups).mockResolvedValue([])
  vi.mocked(getPromptInjection).mockImplementation(async id => ({ account_id: id, config: config() }))
  vi.mocked(getPromptInjectionModels).mockImplementation(async id => ({ models: [
    { id: 'upstream-shared', aliases: [`alias-${id}`] },
    { id: `upstream-${id}`, aliases: [] }
  ], source: 'upstream', warnings: [] }))
  vi.mocked(savePromptInjection).mockImplementation(async ids => ({ success: ids.length, failed: 0, success_ids: ids, failed_ids: [], results: ids.map(account_id => ({ account_id, success: true })) }))
})
afterEach(() => { while (mounted.length) mounted.pop()!.unmount() })

describe('prompt injection editor', () => {
  it('loads a single account without enabling or saving the default-off configuration', async () => {
    const page = await render()
    expect(getPromptInjection).not.toHaveBeenCalled()
    await selectAccount(page, 1)
    expect(listAccounts).toHaveBeenCalledWith(1, 50, expect.objectContaining({ lite: 'true' }), expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(getPromptInjection).toHaveBeenCalledWith(1, expect.any(AbortSignal))
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('false')
    expect(defaultRow(page).get('[data-testid="rule-enabled"]').attributes('aria-checked')).toBe('false')
    expect(page.get('[data-testid="batch-warning"]').text()).toContain('without changing their other settings')
    expect(page.getComponent(NewFeatureBadge).props('noticeId')).toBe(NEW_FEATURE_NOTICES.promptInjection)
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('saves different default and exact upstream model rules, with correct order previews', async () => {
    const page = await render(); await selectAccount(page, 1)
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await defaultRow(page).get('[data-testid="rule-enabled"]').trigger('click')
    await defaultRow(page).get('[data-testid="rule-prompt"]').setValue('Default instructions')
    await defaultRow(page).get('[data-testid="rule-position"]').setValue('append')
    expect(defaultRow(page).findAll('[data-testid="rule-preview"] li').map(item => item.text())).toEqual([messages.original, 'Default instructions'])
    await page.get('[data-testid="manual-model"]').setValue('manual-upstream')
    await page.get('[data-testid="add-model"]').trigger('click')
    const model = page.get('[data-rule="model:manual-upstream"]')
    expect(model.get('[data-testid="rule-disabled"]').text()).toBe(messages.noFallback)
    await model.get('[data-testid="rule-enabled"]').trigger('click')
    await model.get('[data-testid="rule-prompt"]').setValue('Model instructions')
    expect(model.findAll('[data-testid="rule-preview"] li').map(item => item.text())).toEqual(['Model instructions', messages.original])
    await page.get('form').trigger('submit'); await flushPromises()
    expect(savePromptInjection).toHaveBeenCalledWith([1], { enabled: true,
      default: { enabled: true, position: 'append', prompt: 'Default instructions' },
      models: { 'manual-upstream': { enabled: true, position: 'prepend', prompt: 'Model instructions' } }
    })
    expect(page.get('[data-testid="save-notice"]').text()).toBe('Saved to 1 accounts.')
  })

  it('merges model coverage and aliases across accounts, and never reports partial saves as success', async () => {
    const page = await render()
    await page.get('[data-testid="quality-select-page"]').trigger('click'); await flushPromises()
    expect(getPromptInjection).not.toHaveBeenCalled()
    expect(page.get('[data-testid="model-picker"]').text()).toContain('upstream-shared · 2 accounts')
    expect(page.get('[data-testid="model-picker"]').text()).toContain('upstream-1 · 1 accounts')
    await page.get('[data-testid="model-picker"]').setValue('upstream-shared')
    expect(page.text()).toContain('Request-side aliases: alias-1, alias-2')
    vi.mocked(savePromptInjection).mockResolvedValueOnce({ success: 1, failed: 1, success_ids: [1], failed_ids: [2], results: [{ account_id: 1, success: true }, { account_id: 2, success: false, error: 'account unavailable' }] })
    await page.get('form').trigger('submit'); await flushPromises()
    expect(savePromptInjection).toHaveBeenCalledWith([1, 2], expect.objectContaining({ enabled: false }))
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    expect(page.get('[data-testid="save-error"]').text()).toContain('1 succeeded, 1 failed')
    expect(page.get('[data-testid="save-failures"]').text()).toContain('Relay B #2: account unavailable')
  })

  it('ignores late configuration and model responses after switching accounts', async () => {
    const oldConfig = deferred<Awaited<ReturnType<typeof getPromptInjection>>>()
    const oldModels = deferred<Awaited<ReturnType<typeof getPromptInjectionModels>>>()
    vi.mocked(getPromptInjection).mockImplementation(async id => id === 1 ? oldConfig.promise : { account_id: id, config: config('Second account') })
    vi.mocked(getPromptInjectionModels).mockImplementation(async id => id === 1 ? oldModels.promise : { models: [{ id: 'current-model', aliases: [] }], source: 'upstream', warnings: [] })
    const page = await render(); await selectAccount(page, 1)
    const oldSignal = vi.mocked(getPromptInjection).mock.calls[0][1]!
    await selectAccount(page, 1, false); await selectAccount(page, 2)
    expect(oldSignal.aborted).toBe(true)
    oldConfig.resolve({ account_id: 1, config: config('Stale account') })
    oldModels.resolve({ models: [{ id: 'stale-model', aliases: [] }], source: 'upstream', warnings: [] })
    await flushPromises()
    expect(defaultRow(page).get<HTMLTextAreaElement>('[data-testid="rule-prompt"]').element.value).toBe('Second account')
    expect(page.get('[data-testid="draft-source"]').text()).toContain('Relay B #2')
    expect(page.get('[data-testid="model-picker"]').text()).toContain('current-model')
    expect(page.get('[data-testid="model-picker"]').text()).not.toContain('stale-model')
  })

  it('blocks saving after a configuration load failure and recovers on explicit reload', async () => {
    vi.mocked(getPromptInjection).mockRejectedValueOnce(new Error('offline'))
    const page = await render(); await selectAccount(page, 1)
    expect(page.get('[data-testid="config-error"]').text()).toBe(messages.loadFailed)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    await page.get('form').trigger('submit'); await flushPromises()
    expect(savePromptInjection).not.toHaveBeenCalled()
    await page.get('[data-testid="reload-config"]').trigger('click'); await flushPromises()
    expect(page.find('[data-testid="config-error"]').exists()).toBe(false)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeUndefined()
  })

  it.each(['clear', 'remove'])('cancels slow select-all when the user changes the selected accounts: %s', async action => {
    const page = await render(); await selectAccount(page, 1)
    const pending = deferred<Awaited<ReturnType<typeof listAccounts>>>()
    vi.mocked(listAccounts).mockReturnValueOnce(pending.promise)
    await page.get('[data-testid="quality-select-all"]').trigger('click')
    const signal = vi.mocked(listAccounts).mock.calls.at(-1)![3]!.signal!
    if (action === 'clear') await page.get('[data-testid="quality-clear-selection"]').trigger('click')
    else await page.get('[data-remove-account="1"]').trigger('click')
    expect(signal.aborted).toBe(true)
    pending.resolve({ items: [{ id: 1, name: 'Relay A' }, { id: 2, name: 'Relay B' }], page: 1, pages: 1, total: 2 } as any)
    await flushPromises()
    expect(page.find('[data-remove-account="1"]').exists()).toBe(false)
    expect(page.find('[data-remove-account="2"]').exists()).toBe(false)
    expect(page.find('form').exists()).toBe(false)
    expect(page.get('[data-testid="quality-select-all"]').attributes('disabled')).toBeUndefined()
  })

  it('blocks saving a selection while select-all is still collecting accounts', async () => {
    const page = await render(); await selectAccount(page, 1)
    const pending = deferred<Awaited<ReturnType<typeof listAccounts>>>()
    vi.mocked(listAccounts).mockReturnValueOnce(pending.promise)
    await page.get('[data-testid="quality-select-all"]').trigger('click')
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    await page.get('form').trigger('submit'); await flushPromises()
    expect(savePromptInjection).not.toHaveBeenCalled()
    pending.resolve({ items: [{ id: 1, name: 'Relay A' }, { id: 2, name: 'Relay B' }], page: 1, pages: 1, total: 2 } as any)
    await flushPromises()
    expect(page.find('[data-remove-account="2"]').exists()).toBe(true)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeUndefined()
    await page.get('form').trigger('submit'); await flushPromises()
    expect(savePromptInjection).toHaveBeenCalledWith([1, 2], expect.objectContaining({ enabled: false }))
  })

  it('keeps manual upstream model rules available when discovery fails', async () => {
    vi.mocked(getPromptInjectionModels).mockRejectedValueOnce(new Error('offline'))
    const page = await render(); await selectAccount(page, 1)
    expect(page.get('[data-testid="model-warnings"]').text()).toContain('Could not fetch models')
    await page.get('[data-testid="manual-model"]').setValue('exact-upstream')
    await page.get('[data-testid="add-model"]').trigger('click')
    expect(page.find('[data-rule="model:exact-upstream"]').exists()).toBe(true)
    await page.get('form').trigger('submit'); await flushPromises()
    expect(savePromptInjection).toHaveBeenCalledWith([1], expect.objectContaining({ models: { 'exact-upstream': { enabled: false, position: 'prepend', prompt: '' } } }))
    await page.get('[data-testid="remove-rule"]').trigger('click')
    expect(page.find('[data-rule="model:exact-upstream"]').exists()).toBe(false)
  })

  it('validates enabled prompts and reserved markers before sending changes', async () => {
    const page = await render(); await selectAccount(page, 1)
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await defaultRow(page).get('[data-testid="rule-enabled"]').trigger('click')
    await page.get('form').trigger('submit'); await flushPromises()
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.emptyPrompt)
    await defaultRow(page).get('[data-testid="rule-prompt"]').setValue('<sub2api-system-prompt>reserved</sub2api-system-prompt>')
    await page.get('form').trigger('submit'); await flushPromises()
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.reservedMarker)
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('persists a default-off empty draft and reloads saved model rules after reopening or switching accounts', async () => {
    const saved = new Map<number, PromptInjectionConfig>()
    vi.mocked(getPromptInjection).mockImplementation(async id => ({ account_id: id, config: saved.get(id) ?? config() }))
    vi.mocked(savePromptInjection).mockImplementation(async (ids, value) => {
      for (const id of ids) saved.set(id, JSON.parse(JSON.stringify(value)))
      return { success: ids.length, failed: 0, results: ids.map(account_id => ({ account_id, success: true })) }
    })
    const first = await render(); await selectAccount(first, 1)
    await first.get('form').trigger('submit'); await flushPromises()
    expect(saved.get(1)).toEqual(config())
    await first.get('[data-testid="manual-model"]').setValue('old-model')
    await first.get('[data-testid="add-model"]').trigger('click')
    await first.get('[data-testid="remove-rule"]').trigger('click')
    await first.get('[data-testid="manual-model"]').setValue('renamed-model')
    await first.get('[data-testid="add-model"]').trigger('click')
    await first.get('[data-rule="model:renamed-model"] [data-testid="rule-prompt"]').setValue('Saved but disabled')
    await first.get('form').trigger('submit'); await flushPromises()
    expect(saved.get(1)?.models).toEqual({ 'renamed-model': { enabled: false, position: 'prepend', prompt: 'Saved but disabled' } })
    first.unmount()
    const reopened = await render(); await selectAccount(reopened, 1)
    expect(reopened.find('[data-rule="model:old-model"]').exists()).toBe(false)
    expect(reopened.get<HTMLTextAreaElement>('[data-rule="model:renamed-model"] [data-testid="rule-prompt"]').element.value).toBe('Saved but disabled')
    await selectAccount(reopened, 1, false); await selectAccount(reopened, 2)
    expect(reopened.find('[data-rule="model:renamed-model"]').exists()).toBe(false)
    await selectAccount(reopened, 2, false); await selectAccount(reopened, 1)
    expect(reopened.get<HTMLTextAreaElement>('[data-rule="model:renamed-model"] [data-testid="rule-prompt"]').element.value).toBe('Saved but disabled')
    mounted.splice(mounted.indexOf(first), 1)
  })

  it('reports an unsuccessful save request without clearing the draft', async () => {
    vi.mocked(savePromptInjection).mockRejectedValueOnce(new Error('offline'))
    const page = await render(); await selectAccount(page, 1)
    await defaultRow(page).get('[data-testid="rule-prompt"]').setValue('Keep this draft')
    await page.get('form').trigger('submit'); await flushPromises()
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.saveFailed)
    expect(defaultRow(page).get<HTMLTextAreaElement>('[data-testid="rule-prompt"]').element.value).toBe('Keep this draft')
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
  })
})
