import { apiClient } from '../client'
import type { bulkUpdate } from './accounts'

export interface PromptInjectionRule {
  enabled: boolean
  position: 'prepend' | 'append'
  prompt: string
}

export interface PromptInjectionConfig {
  enabled: boolean
  default?: PromptInjectionRule
  models?: Record<string, PromptInjectionRule>
}

export interface PromptInjectionModels {
  models: Array<{ id: string; aliases: string[] }>
  source: string
  warnings: string[]
}

export type PromptInjectionSaveResult = Awaited<ReturnType<typeof bulkUpdate>>

export async function getPromptInjection(accountId: number, signal?: AbortSignal) {
  const { data } = await apiClient.get<{ account_id: number; config: PromptInjectionConfig }>(
    `/admin/accounts/${accountId}/prompt-injection`, { signal }
  )
  return data
}

export async function getPromptInjectionModels(accountId: number, signal?: AbortSignal) {
  const { data } = await apiClient.get<PromptInjectionModels>(
    `/admin/accounts/${accountId}/prompt-injection/models`, { signal }
  )
  return data
}

export async function savePromptInjection(accountIds: number[], config: PromptInjectionConfig) {
  const { data } = await apiClient.put<PromptInjectionSaveResult>('/admin/accounts/prompt-injection', {
    account_ids: accountIds, config
  })
  return data
}
