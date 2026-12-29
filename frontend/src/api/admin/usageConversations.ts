import { apiClient } from '../client'

export interface UsageConversationSettings {
  enabled: boolean
  retention_days: number
}

export interface UsageConversation {
  extraction_version?: number
  available: boolean
  reason?: 'not_recorded' | 'expired' | 'deleted'
  question: string
  answer: string
  question_has_attachments: boolean
  answer_has_attachments: boolean
  complete: boolean
  truncated: boolean
  created_at?: string
  expires_at?: string
}

function conversationPath(id: number): string {
  if (!Number.isSafeInteger(id) || id <= 0) throw new TypeError('Invalid usage record ID')
  return `/admin/usage/${id}/conversation`
}

export async function getConversationSettings(signal?: AbortSignal): Promise<UsageConversationSettings> {
  const { data } = await apiClient.get<UsageConversationSettings>('/admin/usage/conversation-settings', { signal })
  return data
}

export async function updateConversationSettings(enabled: boolean, signal?: AbortSignal): Promise<UsageConversationSettings> {
  const { data } = await apiClient.put<UsageConversationSettings>('/admin/usage/conversation-settings', { enabled }, { signal })
  return data
}

export async function getUsageConversation(id: number, signal?: AbortSignal): Promise<UsageConversation> {
  const { data } = await apiClient.get<UsageConversation>(conversationPath(id), { signal })
  return data
}

export async function deleteUsageConversation(id: number, signal?: AbortSignal): Promise<void> {
  await apiClient.delete(conversationPath(id), { signal })
}
