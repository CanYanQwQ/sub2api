import { beforeEach, describe, expect, it, vi } from 'vitest'
const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../../client', () => ({ apiClient: { get, put } }))
import { getPromptInjection, getPromptInjectionModels, savePromptInjection } from '../promptInjection'

beforeEach(() => vi.resetAllMocks())

describe('account prompt injection API', () => {
  it('loads configuration and upstream model names with cancellable requests', async () => {
    const signal = new AbortController().signal
    const config = { account_id: 17, config: { enabled: false } }
    const catalog = { models: [{ id: 'upstream-model', aliases: ['client-alias'] }], source: 'upstream', warnings: [] }
    get.mockResolvedValueOnce({ data: config }).mockResolvedValueOnce({ data: catalog })
    await expect(getPromptInjection(17, signal)).resolves.toEqual(config)
    await expect(getPromptInjectionModels(17, signal)).resolves.toEqual(catalog)
    expect(get).toHaveBeenNthCalledWith(1, '/admin/accounts/17/prompt-injection', { signal })
    expect(get).toHaveBeenNthCalledWith(2, '/admin/accounts/17/prompt-injection/models', { signal })
  })

  it('sends only the feature configuration and preserves per-account failures', async () => {
    const config = { enabled: true, default: { enabled: true, position: 'append' as const, prompt: 'Keep the original instructions.' } }
    const result = { success: 1, failed: 1, success_ids: [17], failed_ids: [19], results: [{ account_id: 17, success: true }, { account_id: 19, success: false, error: 'not found' }] }
    put.mockResolvedValueOnce({ data: result })
    await expect(savePromptInjection([17, 19], config)).resolves.toEqual(result)
    expect(put).toHaveBeenCalledWith('/admin/accounts/prompt-injection', { account_ids: [17, 19], config })
  })
})
