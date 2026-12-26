import { beforeEach, describe, expect, it, vi } from 'vitest'
const { get, put, post } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../../client', () => ({ apiClient: { get, put, post } }))
import { getPromptInjection, getPromptInjectionModels, savePromptInjection, disablePromptInjection } from '../promptInjection'

beforeEach(() => vi.resetAllMocks())

describe('account prompt injection API', () => {
  it('disables only the named account without submitting a draft body', async () => {
    const result = { account_id: 17, config: { enabled: false }, revision: 8 }
    post.mockResolvedValueOnce({ data: result })
    await expect(disablePromptInjection(17)).resolves.toEqual(result)
    expect(post).toHaveBeenCalledWith('/admin/accounts/17/prompt-injection/disable')
    expect(put).not.toHaveBeenCalled()
  })
  it('loads configuration and upstream model names with cancellable requests', async () => {
    const signal = new AbortController().signal
    const config = { account_id: 17, config: { enabled: false }, revision: 7 }
    const catalog = { models: [{ id: 'upstream-model', aliases: ['client-alias'] }], source: 'upstream', warnings: [] }
    get.mockResolvedValueOnce({ data: config }).mockResolvedValueOnce({ data: catalog })
    await expect(getPromptInjection(17, signal)).resolves.toEqual(config)
    await expect(getPromptInjectionModels(17, signal)).resolves.toEqual(catalog)
    expect(get).toHaveBeenNthCalledWith(1, '/admin/accounts/17/prompt-injection', { signal })
    expect(get).toHaveBeenNthCalledWith(2, '/admin/accounts/17/prompt-injection/models', { signal })
  })

  it('sends only the current account configuration and its required revision', async () => {
    const config = { enabled: true, default: { enabled: true, position: 'append' as const, prompt: 'Keep the original instructions.' } }
    const result = { success: 1, failed: 0, success_ids: [17], failed_ids: [], results: [{ account_id: 17, success: true }] }
    put.mockResolvedValueOnce({ data: result })
    await expect(savePromptInjection([17], config, 7)).resolves.toEqual(result)
    expect(put).toHaveBeenCalledWith('/admin/accounts/prompt-injection', { account_ids: [17], config, expected_revision: 7 })
  })
})
