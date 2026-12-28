import { mount, flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent } from 'vue'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PromptInjectionView from '../PromptInjectionView.vue'
import messages from '@/i18n/locales/en/promptInjection'
import { list as listAccounts } from '@/api/admin/accounts'
import { getAll as getGroups } from '@/api/admin/groups'
import {
  getPromptInjection, getPromptInjectionModels, savePromptInjection, disablePromptInjection,
  getPromptPojiaTemplate, savePromptPojiaTemplate, type PromptInjectionConfig
} from '@/api/admin/promptInjection'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41, role: 'admin' } }) }))
vi.mock('@/api/admin/accounts', () => ({ list: vi.fn(), default: {} }))
vi.mock('@/api/admin/groups', () => ({ getAll: vi.fn(), default: {} }))
vi.mock('@/api/admin/promptInjection', () => ({
  getPromptInjection: vi.fn(), getPromptInjectionModels: vi.fn(), savePromptInjection: vi.fn(),
  disablePromptInjection: vi.fn(), getPromptPojiaTemplate: vi.fn(), savePromptPojiaTemplate: vi.fn()
}))

const mounted: ReturnType<typeof mount>[] = []
const stored = new Map<number, PromptInjectionConfig>()
const revisions = new Map<number, number>()
const clone = <T,>(value: T): T => JSON.parse(JSON.stringify(value))

function config(prompt = ''): PromptInjectionConfig {
  return { enabled: false, default: { enabled: true, position: 'prepend', prompt }, models: {} }
}
function serverSnapshot(id: number) {
  return { account_id: id, config: clone(stored.get(id)!), revision: revisions.get(id) ?? 0 }
}
const stampedTemplate = {
  system: '<!-- POJIA-VER relay-1.0 -->\npersona system layer',
  tail: 'tail contract layer',
  anchor: 'anchor re-anchor layer'
}

async function render() {
  const i18n = createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: { promptInjection: messages } } })
  const page = mount(PromptInjectionView, { global: { plugins: [createPinia(), i18n], stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    SmartOpsPageHeader: { props: ['title', 'description'], template: '<header>{{ title }}<slot name="badges" /></header>' },
    NewFeatureBadge: { props: ['noticeId', 'userId'], template: '<span />' },
    Select: defineComponent({
      props: ['modelValue', 'options'], emits: ['update:modelValue'],
      template: '<select multiple><option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option></select>'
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

beforeEach(() => {
  vi.resetAllMocks()
  stored.clear(); revisions.clear()
  stored.set(1, config('Existing account instructions'))
  vi.mocked(listAccounts).mockResolvedValue({
    items: [{ id: 1, name: 'Relay A', platform: 'openai', type: 'apikey' }], page: 1, pages: 1, total: 1
  } as any)
  vi.mocked(getGroups).mockResolvedValue([])
  vi.mocked(getPromptInjection).mockImplementation(async id => serverSnapshot(id))
  vi.mocked(getPromptInjectionModels).mockImplementation(async () => ({ models: [{ id: 'upstream-1', aliases: [] }], source: 'upstream', warnings: [] }))
  vi.mocked(savePromptInjection).mockImplementation(async (ids, value, expectedRevision) => {
    if (expectedRevision !== (revisions.get(ids[0]) ?? 0)) throw { status: 409, code: 'PROMPT_INJECTION_CONFLICT' }
    for (const id of ids) { stored.set(id, clone(value)); revisions.set(id, expectedRevision + 1) }
    return { success: ids.length, failed: 0, success_ids: ids, failed_ids: [], results: ids.map(account_id => ({ account_id, success: true })) }
  })
  vi.mocked(disablePromptInjection).mockImplementation(async id => {
    const value = { ...clone(stored.get(id)!), enabled: false }
    stored.set(id, value); revisions.set(id, (revisions.get(id) ?? 0) + 1)
    return serverSnapshot(id)
  })
  vi.mocked(getPromptPojiaTemplate).mockResolvedValue({ system: '', tail: '', anchor: '' })
  vi.mocked(savePromptPojiaTemplate).mockImplementation(async value => clone(value))
})

afterEach(() => {
  while (mounted.length) mounted.pop()!.unmount()
  vi.restoreAllMocks()
})

describe('poemia injection mode', () => {
  it('switches modes without losing the stored configuration', async () => {
    const page = await render()
    await selectAccount(page, 1)
    expect(page.find('[data-testid="rule-prompt"]').exists()).toBe(true)
    expect(page.find('[data-testid="import-json"]').exists()).toBe(true)
    await page.get('[data-testid="mode-pojia"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="rule-prompt"]').exists()).toBe(false)
    expect(page.find('[data-testid="rule-position"]').exists()).toBe(false)
    expect(page.find('[data-testid="import-json"]').exists()).toBe(false)
    expect(page.find('[data-testid="export-json"]').exists()).toBe(false)
    expect(page.find('[data-testid="poemia-status"]').exists()).toBe(true)
    await page.get('[data-testid="mode-normal"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="rule-prompt"]').exists()).toBe(true)
    expect(page.get<HTMLTextAreaElement>('[data-testid="rule-prompt"]').element.value).toBe('Existing account instructions')
    expect(page.find('[data-testid="import-json"]').exists()).toBe(true)
  })

  it('warns when one-click configuration meets an empty master template', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="one-click-pojia"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="poemia-warning"]').exists()).toBe(true)
    expect(page.find('[data-testid="poemia-status"]').exists()).toBe(true)
  })

  it('sets the poemia draft and shows the stamp when the template exists', async () => {
    vi.mocked(getPromptPojiaTemplate).mockResolvedValue(clone(stampedTemplate))
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="one-click-pojia"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="poemia-warning"]').exists()).toBe(false)
    expect(page.get('[data-testid="save-notice"]').text()).toContain('Poemia track selected')
    expect(page.get('[data-testid="poemia-stamp"]').text()).toContain('relay-1.0')
  })

  it('saves the poemia mode with the account configuration', async () => {
    vi.mocked(getPromptPojiaTemplate).mockResolvedValue(clone(stampedTemplate))
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="one-click-pojia"]').trigger('click')
    await flushPromises()
    await page.get('[data-testid="config-form"]').trigger('submit')
    await flushPromises()
    const saved = vi.mocked(savePromptInjection).mock.calls.at(-1)?.[1] as PromptInjectionConfig
    expect(saved.mode).toBe('pojia')
    expect(stored.get(1)?.mode).toBe('pojia')
  })

  it('edits and saves the master template from the modal', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="edit-pojia-template"]').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="poemia-template-modal"]').exists()).toBe(true)
    const system = page.get<HTMLTextAreaElement>('[data-testid="poemia-system"]')
    await system.setValue('<!-- POJIA-VER relay-2.0 -->\nupdated layer')
    await page.get('[data-testid="poemia-tail"]').setValue('updated tail')
    await page.get('[data-testid="poemia-modal-save"]').trigger('click')
    await flushPromises()
    expect(savePromptPojiaTemplate).toHaveBeenCalledWith({
      system: '<!-- POJIA-VER relay-2.0 -->\nupdated layer', tail: 'updated tail', anchor: ''
    })
    expect(page.find('[data-testid="poemia-template-modal"]').exists()).toBe(false)
  })

  it('rejects reserved markers in the template editor', async () => {
    const page = await render()
    await selectAccount(page, 1)
    await page.get('[data-testid="edit-pojia-template"]').trigger('click')
    await flushPromises()
    await page.get<HTMLTextAreaElement>('[data-testid="poemia-system"]').setValue('<sub2api-system-prompt>hidden</sub2api-system-prompt>')
    await page.get('[data-testid="poemia-modal-save"]').trigger('click')
    await flushPromises()
    expect(savePromptPojiaTemplate).not.toHaveBeenCalled()
    expect(page.find('[data-testid="poemia-modal-error"]').exists()).toBe(true)
  })
})
