import { beforeEach, describe, expect, it, vi } from 'vitest'
const client = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))
import { deleteUsageConversation, getConversationSettings, getUsageConversation, updateConversationSettings } from '../admin/usageConversations'

beforeEach(() => {
  vi.resetAllMocks()
  client.get.mockResolvedValue({ data: { available: false } })
  client.put.mockResolvedValue({ data: { enabled: true, retention_days: 30 } })
  client.delete.mockResolvedValue({ data: {} })
})

describe('usage conversation API', () => {
  it('loads only the requested record and forwards cancellation', async () => {
    const signal = new AbortController().signal
    await getUsageConversation(42, signal)
    expect(client.get).toHaveBeenCalledWith('/admin/usage/42/conversation', { signal })
    await getConversationSettings(signal)
    expect(client.get).toHaveBeenLastCalledWith('/admin/usage/conversation-settings', { signal })
  })

  it('updates only the opt-in field and deletes only the conversation endpoint', async () => {
    const signal = new AbortController().signal
    await updateConversationSettings(true, signal)
    expect(client.put).toHaveBeenCalledWith('/admin/usage/conversation-settings', { enabled: true }, { signal })
    await deleteUsageConversation(42)
    expect(client.delete).toHaveBeenCalledWith('/admin/usage/42/conversation', { signal: undefined })
  })

  it.each([0, -1, NaN, Infinity, 1.5, Number.MAX_SAFE_INTEGER + 1, '../settings'])('rejects invalid record identifiers: %s', async id => {
    await expect(getUsageConversation(id as number)).rejects.toThrow('Invalid usage record ID')
    await expect(deleteUsageConversation(id as number)).rejects.toThrow('Invalid usage record ID')
    expect(client.get).not.toHaveBeenCalled()
    expect(client.delete).not.toHaveBeenCalled()
  })
})
