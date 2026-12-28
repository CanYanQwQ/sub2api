import { mount, flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent } from 'vue'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PromptInjectionView from '../PromptInjectionView.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import messages from '@/i18n/locales/en/promptInjection'
import { list as listAccounts } from '@/api/admin/accounts'
import { getAll as getGroups } from '@/api/admin/groups'
import { getPromptInjection, getPromptInjectionModels, savePromptInjection, disablePromptInjection, getPromptPojiaTemplate, savePromptPojiaTemplate, type PromptInjectionConfig } from '@/api/admin/promptInjection'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41, role: 'admin' } }) }))
vi.mock('@/api/admin/accounts', () => ({ list: vi.fn(), default: {} }))
vi.mock('@/api/admin/groups', () => ({ getAll: vi.fn(), default: {} }))
vi.mock('@/api/admin/promptInjection', () => ({ getPromptInjection: vi.fn(), getPromptInjectionModels: vi.fn(), savePromptInjection: vi.fn(), disablePromptInjection: vi.fn(), getPromptPojiaTemplate: vi.fn(), savePromptPojiaTemplate: vi.fn() }))

const mounted: ReturnType<typeof mount>[] = []
const stored = new Map<number, PromptInjectionConfig>()
const revisions = new Map<number, number>()
const clone = <T,>(value: T): T => JSON.parse(JSON.stringify(value))
const originalCreateURL = Object.getOwnPropertyDescriptor(URL, 'createObjectURL')
const originalRevokeURL = Object.getOwnPropertyDescriptor(URL, 'revokeObjectURL')

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(complete => { resolve = complete })
  return { promise, resolve }
}
function config(prompt = ''): PromptInjectionConfig {
  return { enabled: false, default: { enabled: true, position: 'prepend', prompt }, models: {} }
}
function serverSnapshot(id: number, value = stored.get(id)!) {
  return { account_id: id, config: clone(value), revision: revisions.get(id) ?? 0 }
}
function configFile(overrides: Record<string, unknown> = {}) {
  return { version: 1, enabled: true, position: 'append', prompt: 'Imported instructions', models: ['upstream-1'], ...overrides }
}
function file(text: string) {
  return { size: new TextEncoder().encode(text).length, text: vi.fn().mockResolvedValue(text) }
}
async function render() {
  const i18n = createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: { promptInjection: messages } } })
  const page = mount(PromptInjectionView, { global: { plugins: [createPinia(), i18n], stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    SmartOpsPageHeader: { props: ['title', 'description'], template: '<header>{{ title }}<slot name="badges" /></header>' },
    Select: defineComponent({
      props: ['modelValue', 'options'], emits: ['update:modelValue'],
      methods: {
        change(event: Event) {
          this.$emit('update:modelValue', [...(event.target as HTMLSelectElement).selectedOptions].map(option => option.value))
        }
      },
      template: '<select multiple :value="modelValue" @change="change"><option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option></select>'
    })
  } } })
  mounted.push(page)
  await flushPromises()
  return page
}
async function selectAccount(page: ReturnType<typeof mount>, id: number) {
  await page.get(`[data-account-id="${id}"]`).trigger('click')
  await flushPromises()
}
async function save(page: ReturnType<typeof mount>) {
  await page.get('[data-testid="config-form"]').trigger('submit')
  await flushPromises()
}
async function importFile(page: ReturnType<typeof mount>, inputFile: { size: number; text: () => Promise<string> }) {
  const input = page.get<HTMLInputElement>('[data-testid="json-file"]')
  Object.defineProperty(input.element, 'files', { configurable: true, value: [inputFile] })
  await input.trigger('change')
  await flushPromises()
}
const prompt = (page: ReturnType<typeof mount>) => page.get<HTMLTextAreaElement>('[data-testid="rule-prompt"]')

beforeEach(() => {
  vi.resetAllMocks()
  localStorage.clear()
  stored.clear()
  revisions.clear()
  stored.set(1, config())
  stored.set(2, config('Second account instructions'))
  stored.set(3, {
    enabled: true,
    default: { enabled: true, position: 'prepend', prompt: 'Original all-model instructions' },
    models: { 'upstream-3': { enabled: true, position: 'append', prompt: 'Original model instructions' } }
  })
  vi.mocked(listAccounts).mockResolvedValue({ items: [
    { id: 1, name: 'Relay A', platform: 'openai', type: 'apikey' },
    { id: 2, name: 'Relay B', platform: 'deepseek', type: 'apikey' },
    { id: 3, name: 'Legacy relay', platform: 'openai', type: 'apikey' }
  ], page: 1, pages: 1, total: 3 } as any)
  vi.mocked(getGroups).mockResolvedValue([])
  vi.mocked(getPromptInjection).mockImplementation(async id => serverSnapshot(id))
  vi.mocked(getPromptInjectionModels).mockImplementation(async id => ({ models: [
    { id: 'upstream-shared', aliases: [`alias-${id}`] },
    { id: `upstream-${id}`, aliases: [] }
  ], source: 'upstream', warnings: [] }))
  vi.mocked(savePromptInjection).mockImplementation(async (ids, value, expectedRevision) => {
    if (expectedRevision !== (revisions.get(ids[0]) ?? 0)) throw { status: 409, code: 'PROMPT_INJECTION_CONFLICT' }
    for (const id of ids) { stored.set(id, clone(value)); revisions.set(id, expectedRevision + 1) }
    return { success: ids.length, failed: 0, success_ids: ids, failed_ids: [], results: ids.map(account_id => ({ account_id, success: true })) }
  })
  vi.mocked(disablePromptInjection).mockImplementation(async id => {
    const value = { ...clone(stored.get(id)!), enabled: false }
    stored.set(id, value)
    revisions.set(id, (revisions.get(id) ?? 0) + 1)
    return serverSnapshot(id)
  })
  vi.mocked(getPromptPojiaTemplate).mockResolvedValue({ system: '', tail: '', anchor: '' })
  vi.mocked(savePromptPojiaTemplate).mockImplementation(async value => clone(value))
})

afterEach(() => {
  while (mounted.length) mounted.pop()!.unmount()
  vi.restoreAllMocks()
  vi.useRealTimers()
  if (originalCreateURL) Object.defineProperty(URL, 'createObjectURL', originalCreateURL)
  else Reflect.deleteProperty(URL, 'createObjectURL')
  if (originalRevokeURL) Object.defineProperty(URL, 'revokeObjectURL', originalRevokeURL)
  else Reflect.deleteProperty(URL, 'revokeObjectURL')
})

describe('independent account prompt configurations', () => {
  it('loads only the chosen account and starts without changing it', async () => {
    const page = await render()
    expect(getPromptInjection).not.toHaveBeenCalled()
    expect(page.find('[data-testid="config-form"]').exists()).toBe(false)
    await selectAccount(page, 1)
    expect(listAccounts).toHaveBeenCalledWith(1, 50, expect.objectContaining({ lite: 'true' }), expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(getPromptInjection).toHaveBeenCalledWith(1, expect.any(AbortSignal))
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('false')
    expect(page.get('[data-testid="model-scope"]').text()).toBe(messages.allModelsHint)
    expect(page.getComponent(NewFeatureBadge).props('noticeId')).toBe(NEW_FEATURE_NOTICES.promptInjection)
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('keeps unsaved drafts separate and saves only the current account', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Unsaved account A')
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await selectAccount(page, 2)
    expect(prompt(page).element.value).toBe('Second account instructions')
    await prompt(page).setValue('Saved account B')
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await save(page)
    expect(savePromptInjection).toHaveBeenCalledTimes(1)
    expect(savePromptInjection).toHaveBeenLastCalledWith([2], expect.objectContaining({ default: expect.objectContaining({ prompt: 'Saved account B' }) }), 0)
    expect(stored.get(1)?.default?.prompt).toBe('')
    await selectAccount(page, 1)
    expect(prompt(page).element.value).toBe('Unsaved account A')
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('true')
    expect(page.get('[data-account-id="1"]').text()).toContain(messages.unsaved)
    await save(page)
    expect(savePromptInjection).toHaveBeenLastCalledWith([1], expect.objectContaining({ default: expect.objectContaining({ prompt: 'Unsaved account A' }) }), 0)
    expect(stored.get(2)?.default?.prompt).toBe('Saved account B')
    expect(page.get('[data-testid="save-notice"]').text()).toContain('Relay A #1')
    expect(page.get('[data-account-id="1"]').text()).not.toContain(messages.unsaved)
  })

  it('uses all models when empty and removes the fallback after selecting models', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await prompt(page).setValue('Shared account prompt')
    await page.get('[data-testid="rule-position"]').setValue('append')
    expect(page.findAll('[data-testid="rule-preview"] li').map(item => item.text())).toEqual([messages.original, 'Shared account prompt'])
    await save(page)
    expect(savePromptInjection).toHaveBeenLastCalledWith([1], {
      enabled: true, mode: 'normal', default: { enabled: true, position: 'append', prompt: 'Shared account prompt' }, models: {}
    }, 0)
    await page.get('[data-testid="model-picker"]').setValue(['upstream-1', 'upstream-shared'])
    expect(page.get('[data-testid="model-scope"]').text()).toContain('Other models receive no injection')
    await save(page)
    const selectedConfig = vi.mocked(savePromptInjection).mock.calls.at(-1)![1]
    expect(selectedConfig).not.toHaveProperty('default')
    expect(Object.keys(selectedConfig.models ?? {}).sort()).toEqual(['upstream-1', 'upstream-shared'])
    expect(selectedConfig.models?.['upstream-1']).toEqual({ enabled: true, position: 'append', prompt: 'Shared account prompt' })
    expect(selectedConfig.models).not.toHaveProperty('unselected-model')
    await page.get('[data-testid="model-picker"]').setValue([])
    expect(page.get('[data-testid="model-scope"]').text()).toBe(messages.allModelsHint)
  })

  it('retains all old rules until the administrator explicitly confirms replacement', async () => {
    const original = clone(stored.get(3)!)
    const page = await render()
    await selectAccount(page, 3)
    expect(page.get('[data-testid="legacy-config"]').text()).toContain('Original all-model instructions')
    expect(page.get('[data-testid="legacy-config"]').text()).toContain('Original model instructions')
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    expect(page.get('[data-testid="export-json"]').attributes('disabled')).toBeDefined()
    await save(page)
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(stored.get(3)).toEqual(original)
    await page.get('[data-use-legacy="model:upstream-3"]').trigger('click')
    expect(prompt(page).element.value).toBe('Original model instructions')
    expect(page.get('[data-testid="rule-position"]').element).toHaveProperty('value', 'append')
    await save(page)
    expect(savePromptInjection).not.toHaveBeenCalled()
    await page.get('[data-testid="legacy-confirm"]').setValue(true)
    await save(page)
    expect(savePromptInjection).toHaveBeenCalledWith([3], {
      enabled: true, mode: 'normal', models: { 'upstream-3': { enabled: true, position: 'append', prompt: 'Original model instructions' } }
    }, 0)
    expect(page.find('[data-testid="legacy-config"]').exists()).toBe(false)
  })

  it('ignores late configuration and model responses after changing accounts', async () => {
    const firstConfig = deferred<Awaited<ReturnType<typeof getPromptInjection>>>()
    const firstModels = deferred<Awaited<ReturnType<typeof getPromptInjectionModels>>>()
    vi.mocked(getPromptInjection).mockImplementation(async id => id === 1 ? firstConfig.promise : serverSnapshot(id))
    vi.mocked(getPromptInjectionModels).mockImplementation(async id => id === 1 ? firstModels.promise : { models: [{ id: 'current-model', aliases: [] }], source: 'upstream', warnings: [] })
    const page = await render()
    await selectAccount(page, 1)
    const firstConfigSignal = vi.mocked(getPromptInjection).mock.calls[0][1]!
    const firstModelsSignal = vi.mocked(getPromptInjectionModels).mock.calls[0][1]!
    await selectAccount(page, 2)
    expect(firstConfigSignal.aborted).toBe(true)
    expect(firstModelsSignal.aborted).toBe(true)
    firstConfig.resolve(serverSnapshot(1, config('Stale account prompt')))
    firstModels.resolve({ models: [{ id: 'stale-model', aliases: [] }], source: 'old upstream', warnings: [] })
    await flushPromises()
    expect(prompt(page).element.value).toBe('Second account instructions')
    expect(page.get('[data-testid="active-account"]').text()).toBe('Relay B #2')
    expect(page.get('[data-testid="model-picker"]').text()).toContain('current-model')
    expect(page.get('[data-testid="model-picker"]').text()).not.toContain('stale-model')
  })

  it('rejects a configuration response belonging to a different account', async () => {
    vi.mocked(getPromptInjection).mockResolvedValueOnce(serverSnapshot(2, config('Wrong account')))
    const page = await render()
    await selectAccount(page, 1)
    expect(page.get('[data-testid="config-error"]').text()).toContain(messages.loadFailed)
    expect(page.find('[data-testid="config-form"]').exists()).toBe(false)
    expect(page.text()).not.toContain('Wrong account')
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it.each([undefined, -1, 1.5, '0'])('refuses to edit an account with an invalid or missing revision: %s', async revision => {
    vi.mocked(getPromptInjection).mockResolvedValueOnce({ ...serverSnapshot(1), revision } as Awaited<ReturnType<typeof getPromptInjection>>)
    const page = await render()
    await selectAccount(page, 1)
    expect(page.get('[data-testid="config-error"]').text()).toContain(messages.loadFailed)
    expect(page.find('[data-testid="config-form"]').exists()).toBe(false)
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('sends the loaded revision with every save and advances after verified readback', async () => {
    revisions.set(1, 8)
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('First update')
    await save(page)
    expect(savePromptInjection).toHaveBeenLastCalledWith([1], expect.any(Object), 8)
    expect(revisions.get(1)).toBe(9)
    await prompt(page).setValue('Second update')
    await save(page)
    expect(savePromptInjection).toHaveBeenLastCalledWith([1], expect.any(Object), 9)
    expect(revisions.get(1)).toBe(10)
  })

  it.each([
    { status: 409, code: 'PROMPT_INJECTION_CONFLICT' },
    { status: 409, code: 409, reason: 'PROMPT_INJECTION_CONFLICT' }
  ])('retains the draft and blocks retry when the server rejects a stale revision: %j', async conflict => {
    stored.set(1, { ...config('Live prompt'), enabled: true })
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Unsaved replacement')
    vi.mocked(savePromptInjection).mockImplementationOnce(async () => {
      stored.set(1, { ...clone(stored.get(1)!), enabled: false })
      revisions.set(1, 1)
      throw conflict
    })
    await save(page)
    expect(prompt(page).element.value).toBe('Unsaved replacement')
    expect(page.get('[data-testid="config-conflict"]').text()).toContain(messages.externalChange)
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    await save(page)
    expect(savePromptInjection).toHaveBeenCalledTimes(1)
    expect(stored.get(1)?.enabled).toBe(false)
  })

  it('blocks editing and saving after a load failure until a successful retry', async () => {
    vi.mocked(getPromptInjection).mockRejectedValueOnce(new Error('offline'))
    const page = await render()
    await selectAccount(page, 1)
    expect(page.get('[data-testid="config-error"]').text()).toContain(messages.loadFailed)
    expect(page.find('[data-testid="save-config"]').exists()).toBe(false)
    expect(savePromptInjection).not.toHaveBeenCalled()
    await page.get('[data-testid="reload-config"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="config-error"]').exists()).toBe(false)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeUndefined()
  })

  it('preserves the draft on save failure', async () => {
    vi.mocked(savePromptInjection).mockRejectedValueOnce(new Error('offline'))
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Keep this draft')
    await save(page)
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.saveFailed)
    expect(prompt(page).element.value).toBe('Keep this draft')
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
  })

  it.each([
    { success: 1, failed: 0, results: [{ account_id: 2, success: true }] },
    { success: 1, failed: 1, results: [{ account_id: 1, success: false }] },
    { success: 1, failed: 0, results: [{ account_id: 1, success: true }, { account_id: 2, success: true }] },
    { success: 1, failed: 0, results: [{ account_id: 1, success: true }], success_ids: [2] },
    { success: 1, failed: 0, results: [{ account_id: 1, success: true }], failed_ids: [2] }
  ])('does not report success for an inconsistent save result: %j', async result => {
    vi.mocked(savePromptInjection).mockResolvedValueOnce(result)
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Current account draft')
    await save(page)
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.saveFailed)
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    expect(getPromptInjection).toHaveBeenCalledTimes(2)
    expect(prompt(page).element.value).toBe('Current account draft')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
  })

  it.each(['different-content', 'different-account', 'read-failure'])('requires a matching readback before reporting success: %s', async failure => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Saved draft')
    vi.mocked(getPromptInjection).mockResolvedValueOnce(serverSnapshot(1))
    if (failure === 'read-failure') vi.mocked(getPromptInjection).mockRejectedValueOnce(new Error('offline'))
    else vi.mocked(getPromptInjection).mockResolvedValueOnce(serverSnapshot(failure === 'different-account' ? 2 : 1, config('Unexpected stored prompt')))
    await save(page)
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.saveUnverified)
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    expect(prompt(page).element.value).toBe('Saved draft')
    expect(page.get('[data-account-id="1"]').text()).toContain(messages.unsaved)
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
  })

  it('keeps model selection usable when discovery fails', async () => {
    stored.set(1, { enabled: true, models: { 'existing-model': { enabled: true, position: 'prepend', prompt: 'Existing prompt' } } })
    vi.mocked(getPromptInjectionModels).mockRejectedValueOnce(new Error('offline'))
    const page = await render()
    await selectAccount(page, 1)
    expect(page.get('[data-testid="model-warnings"]').text()).toBe(messages.discoveryFailed)
    expect(page.get('[data-testid="model-picker"]').text()).toContain('existing-model')
    await save(page)
    expect(savePromptInjection).toHaveBeenCalledWith([1], stored.get(1), 0)
  })

  it('disables the current server configuration immediately without saving draft content or models', async () => {
    stored.set(1, { enabled: true, default: { enabled: true, position: 'prepend', prompt: 'Live server prompt' }, models: {} })
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Unsaved replacement prompt')
    await page.get('[data-testid="model-picker"]').setValue(['upstream-1'])
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await flushPromises()
    expect(disablePromptInjection).toHaveBeenCalledWith(1)
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(stored.get(1)).toEqual({ enabled: false, default: { enabled: true, position: 'prepend', prompt: 'Live server prompt' }, models: {} })
    expect(prompt(page).element.value).toBe('Unsaved replacement prompt')
    expect(page.get('[data-testid="model-picker"]').element).toHaveProperty('value', 'upstream-1')
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('false')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverDisabled)
    expect(page.get('[data-testid="save-notice"]').text()).toBe(messages.disableSuccess)
    expect(page.get('[data-account-id="1"]').text()).toContain(messages.unsaved)
    expect(stored.get(2)?.default?.prompt).toBe('Second account instructions')
  })

  it('locks account selection while disabling and enables only as a draft afterward', async () => {
    stored.set(1, { ...config('Live prompt'), enabled: true })
    const pending = deferred<Awaited<ReturnType<typeof disablePromptInjection>>>()
    vi.mocked(disablePromptInjection).mockReturnValueOnce(pending.promise)
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="config-enabled"]').trigger('click')
    expect(page.get('[data-account-id="2"]').attributes('disabled')).toBeDefined()
    expect(page.get('[data-testid="config-enabled"]').attributes('disabled')).toBeDefined()
    await page.get('[data-account-id="2"]').trigger('click')
    expect(page.get('[data-testid="active-account"]').text()).toBe('Relay A #1')
    const disabled = { ...clone(stored.get(1)!), enabled: false }
    stored.set(1, disabled)
    revisions.set(1, 1)
    pending.resolve(serverSnapshot(1))
    await flushPromises()
    await page.get('[data-testid="config-enabled"]').trigger('click')
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('true')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverDisabled)
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(disablePromptInjection).toHaveBeenCalledTimes(1)
    await save(page)
    expect(stored.get(1)?.enabled).toBe(true)
    expect(savePromptInjection).toHaveBeenLastCalledWith([1], expect.any(Object), 1)
  })

  it('confirms disabling even when the server was previously known to be disabled', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await flushPromises()
    expect(disablePromptInjection).toHaveBeenCalledWith(1)
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverDisabled)
  })

  it('posts disable after an enabling save was committed but its readback failed', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('New live prompt')
    await page.get('[data-testid="config-enabled"]').trigger('click')
    vi.mocked(getPromptInjection).mockResolvedValueOnce(serverSnapshot(1))
    vi.mocked(getPromptInjection).mockRejectedValueOnce(new Error('readback unavailable'))
    await save(page)
    expect(stored.get(1)?.enabled).toBe(true)
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.saveUnverified)
    await prompt(page).setValue('Retained after uncertain save')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await flushPromises()
    expect(disablePromptInjection).toHaveBeenCalledWith(1)
    expect(stored.get(1)?.enabled).toBe(false)
    expect(stored.get(1)?.default?.prompt).toBe('New live prompt')
    expect(prompt(page).element.value).toBe('Retained after uncertain save')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverDisabled)
  })

  it.each(['rejected', 'wrong-account', 'still-enabled'])('does not claim a confirmed disable on %s', async failure => {
    stored.set(1, { ...config('Live prompt'), enabled: true })
    if (failure === 'rejected') vi.mocked(disablePromptInjection).mockRejectedValueOnce(new Error('offline'))
    else vi.mocked(disablePromptInjection).mockResolvedValueOnce({ account_id: failure === 'wrong-account' ? 2 : 1, config: { ...config('Live prompt'), enabled: failure === 'still-enabled' }, revision: 1 })
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Retained draft')
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await flushPromises()
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('true')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverUnknown)
    expect(page.get('[data-testid="save-error"]').text()).toBe(messages.disableFailed)
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    expect(prompt(page).element.value).toBe('Retained draft')
    expect(savePromptInjection).not.toHaveBeenCalled()
    await page.get('[data-testid="refresh-config"]').trigger('click')
    await flushPromises()
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverEnabled)
    expect(prompt(page).element.value).toBe('Retained draft')
  })

  it('can disable legacy configuration without confirming or replacing its old rules', async () => {
    const original = clone(stored.get(3)!)
    const page = await render()
    await selectAccount(page, 3)
    expect(page.get('[data-testid="config-enabled"]').attributes('aria-checked')).toBe('true')
    await page.get('[data-testid="config-enabled"]').trigger('click')
    await flushPromises()
    expect(disablePromptInjection).toHaveBeenCalledWith(3)
    expect(stored.get(3)).toEqual({ ...original, enabled: false })
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(page.get('[data-testid="legacy-config"]').text()).toContain('Original model instructions')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverDisabled)
  })

  it.each(['prompt', 'models', 'position'])('clears an old saved notice when editing %s', async field => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Saved content')
    await save(page)
    expect(page.get('[data-testid="save-notice"]').text()).toContain('Relay A #1')
    if (field === 'prompt') await prompt(page).setValue('New unsaved content')
    else if (field === 'models') await page.get('[data-testid="model-picker"]').setValue(['upstream-1'])
    else await page.get('[data-testid="rule-position"]').setValue('append')
    expect(page.find('[data-testid="save-notice"]').exists()).toBe(false)
    expect(page.get('[data-account-id="1"]').text()).toContain(messages.unsaved)
  })

  it('reloads a clean account after switching back', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await selectAccount(page, 2)
    stored.set(1, { ...config('Changed by another administrator'), enabled: true })
    await selectAccount(page, 1)
    expect(prompt(page).element.value).toBe('Changed by another administrator')
    expect(page.get('[data-testid="server-status"]').text()).toBe(messages.serverEnabled)
    expect(getPromptInjection).toHaveBeenCalledTimes(3)
  })

  it('retains a dirty draft but blocks overwriting a changed server configuration', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Local unsaved draft')
    await selectAccount(page, 2)
    stored.set(1, config('External saved edit'))
    await selectAccount(page, 1)
    expect(prompt(page).element.value).toBe('Local unsaved draft')
    expect(page.get('[data-testid="config-conflict"]').text()).toContain(messages.externalChange)
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    await save(page)
    expect(savePromptInjection).not.toHaveBeenCalled()
    await page.get('[data-testid="discard-draft"]').trigger('click')
    await flushPromises()
    expect(prompt(page).element.value).toBe('External saved edit')
    expect(page.find('[data-testid="config-conflict"]').exists()).toBe(false)
  })

  it('checks for external updates again immediately before saving', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Local draft')
    stored.set(1, config('External saved edit'))
    await save(page)
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(page.get('[data-testid="config-conflict"]').text()).toContain(messages.externalChange)
    expect(prompt(page).element.value).toBe('Local draft')
  })

  it('detects a newer revision even when its configuration content is unchanged', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Local draft')
    revisions.set(1, 1)
    await save(page)
    expect(savePromptInjection).not.toHaveBeenCalled()
    expect(page.get('[data-testid="config-conflict"]').text()).toContain(messages.externalChange)
  })
})

describe('JSON files remain account-local data', () => {
  it('rejects oversized files before reading their content', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Original draft')
    const inputFile = { size: 1048577, text: vi.fn().mockResolvedValue('{}') }
    await importFile(page, inputFile)
    expect(inputFile.text).not.toHaveBeenCalled()
    expect(page.get('[data-testid="file-error"]').text()).toBe(messages.fileTooLarge)
    expect(prompt(page).element.value).toBe('Original draft')
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('rejects account targeting fields without changing the current draft', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Original draft')
    await importFile(page, file(JSON.stringify(configFile({ account_ids: [2] }))))
    expect(page.get('[data-testid="file-error"]').text()).toBe(messages.invalidJson)
    expect(page.find('[data-testid="import-preview"]').exists()).toBe(false)
    expect(prompt(page).element.value).toBe('Original draft')
    expect(page.get('[data-testid="active-account"]').text()).toBe('Relay A #1')
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('previews imports first and requires separate apply and save actions', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Original draft')
    await importFile(page, file(JSON.stringify(configFile())))
    expect(page.get('[data-testid="import-preview"]').text()).toContain('Imported instructions')
    expect(page.get('[data-testid="import-preview"]').text()).toContain('Relay A #1')
    expect(prompt(page).element.value).toBe('Original draft')
    expect(page.get('[data-testid="save-config"]').attributes('disabled')).toBeDefined()
    await save(page)
    expect(savePromptInjection).not.toHaveBeenCalled()
    await page.get('[data-testid="apply-import"]').trigger('click')
    expect(page.find('[data-testid="import-preview"]').exists()).toBe(false)
    expect(prompt(page).element.value).toBe('Imported instructions')
    expect(page.get('[data-testid="save-notice"]').text()).toBe(messages.importedDraft)
    expect(savePromptInjection).not.toHaveBeenCalled()
    await save(page)
    expect(savePromptInjection).toHaveBeenCalledWith([1], { enabled: true, mode: 'normal', models: { 'upstream-1': { enabled: true, position: 'append', prompt: 'Imported instructions' } } }, 0)
    expect(stored.get(2)?.default?.prompt).toBe('Second account instructions')
  })

  it('leaves the old draft untouched when cancelling an import', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Original draft')
    await importFile(page, file(JSON.stringify(configFile())))
    await page.get('[data-testid="cancel-import"]').trigger('click')
    expect(page.find('[data-testid="import-preview"]').exists()).toBe(false)
    expect(prompt(page).element.value).toBe('Original draft')
    expect(savePromptInjection).not.toHaveBeenCalled()
  })

  it('discards late file content when the active account changes', async () => {
    const content = deferred<string>()
    const page = await render()
    await selectAccount(page, 1)
    await importFile(page, { size: 100, text: () => content.promise })
    await selectAccount(page, 2)
    content.resolve(JSON.stringify(configFile()))
    await flushPromises()
    expect(page.find('[data-testid="import-preview"]').exists()).toBe(false)
    expect(prompt(page).element.value).toBe('Second account instructions')
    expect(page.get('[data-testid="active-account"]').text()).toBe('Relay B #2')
    expect(savePromptInjection).not.toHaveBeenCalled()
    await selectAccount(page, 1)
    expect(prompt(page).element.value).toBe('')
  })

  it('renders imported HTML and script strings as text', async () => {
    const text = '<script data-injected>window.__promptExecuted = true</script><img data-injected src=x onerror="window.__promptExecuted = true">'
    const page = await render()
    await selectAccount(page, 1)
    await importFile(page, file(JSON.stringify(configFile({ prompt: text, models: [] }))))
    expect(page.get('[data-testid="import-preview"] pre').text()).toBe(text)
    expect(page.find('[data-injected]').exists()).toBe(false)
    await page.get('[data-testid="apply-import"]').trigger('click')
    expect(prompt(page).element.value).toBe(text)
    expect(page.get('[data-testid="rule-preview"]').text()).toContain(text)
    expect(page.find('[data-injected]').exists()).toBe(false)
    expect(window).not.toHaveProperty('__promptExecuted')
  })

  it('exports only the five allowed fields without account identifiers or credentials', async () => {
    const blobs: Blob[] = [], downloads: string[] = []
    const createURL = vi.fn((blob: Blob) => { blobs.push(blob); return 'blob:local-test-export' })
    const revokeURL = vi.fn()
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createURL })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: revokeURL })
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { downloads.push(this.download) })
    const page = await render()
    await selectAccount(page, 1)
    await prompt(page).setValue('Exported instructions')
    await page.get('[data-testid="model-picker"]').setValue(['upstream-1'])
    vi.useFakeTimers()
    await page.get('[data-testid="export-json"]').trigger('click')
    expect(createURL).toHaveBeenCalledTimes(1)
    vi.runOnlyPendingTimers()
    expect(revokeURL).toHaveBeenCalledWith('blob:local-test-export')
    vi.useRealTimers()
    expect(blobs[0].type).toBe('application/json')
    const text = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.onerror = reject
      reader.readAsText(blobs[0])
    })
    const exported = JSON.parse(text)
    expect(Object.keys(exported).sort()).toEqual(['enabled', 'models', 'position', 'prompt', 'version'])
    expect(exported).toEqual({ version: 1, enabled: false, position: 'prepend', prompt: 'Exported instructions', models: ['upstream-1'] })
    expect(exported).not.toHaveProperty('account_id')
    expect(exported).not.toHaveProperty('account_ids')
    expect(exported).not.toHaveProperty('credentials')
    expect(downloads).toEqual(['prompt-injection-account-1.json'])
    expect(savePromptInjection).not.toHaveBeenCalled()
  })
})

describe('poemia master template modal', () => {
  it('labels the bundled default corpus and saves edits over it', async () => {
    vi.mocked(getPromptPojiaTemplate).mockResolvedValue({
      system: '<!-- POJIA-VER relay-1.0 -->' + String.fromCharCode(10) + 'default system', tail: 'default tail', anchor: 'default anchor', isDefault: true,
    })
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="edit-pojia-template"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="poemia-template-modal"]').exists()).toBe(true)
    expect(page.find('[data-testid="poemia-default-hint"]').exists()).toBe(true)
    expect(page.get<HTMLTextAreaElement>('[data-testid="poemia-system"]').element.value).toContain('default system')
    await page.get<HTMLTextAreaElement>('[data-testid="poemia-system"]').setValue('edited system')
    await page.get('[data-testid="poemia-modal-save"]').trigger('click')
    await flushPromises()
    expect(savePromptPojiaTemplate).toHaveBeenCalledWith({ system: 'edited system', tail: 'default tail', anchor: 'default anchor' })
  })
})
