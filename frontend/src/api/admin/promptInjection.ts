import { apiClient } from '../client'
import type { bulkUpdate } from './accounts'

export interface PromptInjectionRule {
  enabled: boolean
  position: 'prepend' | 'append'
  prompt: string
}

export interface PromptInjectionConfig {
  enabled: boolean
  mode?: 'normal' | 'pojia'
  default?: PromptInjectionRule
  models?: Record<string, PromptInjectionRule>
}

export interface PromptPojiaTemplate {
  system: string
  tail: string
  anchor: string
  /** True while the site has never saved the master template and the
   *  bundled default corpus is being shown. */
  isDefault?: boolean
}

export interface PromptInjectionModels {
  models: Array<{ id: string; aliases: string[] }>
  source: string
  warnings: string[]
}

export type PromptInjectionSaveResult = Awaited<ReturnType<typeof bulkUpdate>>

export interface PromptInjectionSnapshot {
  account_id: number
  config: PromptInjectionConfig
  revision: number
}

export async function getPromptInjection(accountId: number, signal?: AbortSignal) {
  const { data } = await apiClient.get<PromptInjectionSnapshot>(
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

export async function savePromptInjection(accountIds: number[], config: PromptInjectionConfig, expectedRevision: number) {
  const { data } = await apiClient.put<PromptInjectionSaveResult>('/admin/accounts/prompt-injection', {
    account_ids: accountIds, config, expected_revision: expectedRevision
  })
  return data
}

export async function disablePromptInjection(accountId: number) {
  const { data } = await apiClient.post<PromptInjectionSnapshot>(
    `/admin/accounts/${accountId}/prompt-injection/disable`
  )
  return data
}

export async function getPromptPojiaTemplate(signal?: AbortSignal) {
  const { data } = await apiClient.get<PromptPojiaTemplate>('/admin/settings/prompt-pojia-template', { signal })
  return data
}

export async function savePromptPojiaTemplate(template: PromptPojiaTemplate) {
  const { data } = await apiClient.put<PromptPojiaTemplate>('/admin/settings/prompt-pojia-template', template)
  return data
}
