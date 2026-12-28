import type { PromptInjectionConfig, PromptInjectionRule } from '@/api/admin/promptInjection'

export interface AccountPromptDraft {
  enabled: boolean
  position: 'prepend' | 'append'
  prompt: string
  models: string[]
  mode: 'normal' | 'pojia'
}

function emptyDraft(): AccountPromptDraft {
  return { enabled: false, position: 'prepend', prompt: '', models: [], mode: 'normal' }
}

function draftFromRule(config: PromptInjectionConfig, rule: PromptInjectionRule, models: string[]): AccountPromptDraft {
  return {
    enabled: config.enabled && rule.enabled,
    position: rule.position === 'append' ? 'append' : 'prepend',
    prompt: rule.prompt,
    models,
    mode: config.mode === 'pojia' ? 'pojia' : 'normal'
  }
}

export function decodeAccountPromptConfig(config: PromptInjectionConfig): {
  draft: AccountPromptDraft
  legacy: PromptInjectionConfig | null
} {
  const entries = Object.entries(config.models ?? {})
  const firstRule = entries[0]?.[1]
  const hasDifferentRules = firstRule && entries.some(([, rule]) => (
    rule.enabled !== firstRule.enabled || rule.position !== firstRule.position || rule.prompt !== firstRule.prompt
  ))

  if ((config.default && entries.length > 0) || hasDifferentRules) {
    // Keep the full old policy separate until the administrator chooses to replace it.
    return { draft: emptyDraft(), legacy: JSON.parse(JSON.stringify(config)) as PromptInjectionConfig }
  }
  if (config.default) {
    return { draft: draftFromRule(config, config.default, []), legacy: null }
  }
  if (firstRule) {
    return { draft: draftFromRule(config, firstRule, entries.map(([model]) => model)), legacy: null }
  }
  return { draft: emptyDraft(), legacy: null }
}

export function encodeAccountPromptConfig(draft: AccountPromptDraft): PromptInjectionConfig {
  const rule = (): PromptInjectionRule => ({ enabled: true, position: draft.position, prompt: draft.prompt })
  if (draft.models.length === 0) {
    return { enabled: draft.enabled, mode: draft.mode, default: rule(), models: {} }
  }
  // fromEntries creates own properties even for model IDs such as "__proto__".
  return {
    enabled: draft.enabled,
    mode: draft.mode,
    models: Object.fromEntries(draft.models.map(model => [model, rule()]))
  }
}

const maxConfigBytes = 1 << 20
const encoder = new TextEncoder()
const draftFields = ['enabled', 'position', 'prompt', 'models', 'mode']
// Imported and exported files stay account-local and carry no poemia state.
const fileFields = ['enabled', 'position', 'prompt', 'models']

function invalidConfig(): never {
  throw new Error('Invalid prompt injection configuration')
}

function hasExactFields(value: unknown, fields: string[]): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    && Object.keys(value).length === fields.length
    && fields.every(field => Object.prototype.hasOwnProperty.call(value, field))
}

export function validateAccountPromptDraft(draft: AccountPromptDraft): void {
  if (!hasExactFields(draft, draftFields)
    || typeof draft.enabled !== 'boolean'
    || (draft.position !== 'prepend' && draft.position !== 'append')
    || typeof draft.prompt !== 'string'
    || !Array.isArray(draft.models)
    || (draft.mode !== 'normal' && draft.mode !== 'pojia')) invalidConfig()
  // The poemia track injects the master template, so its prompt field is unused.
  if ((draft.mode !== 'pojia' && draft.enabled && draft.prompt.trim() === '')
    || encoder.encode(draft.prompt).length > 65536
    || /<\/?sub2api-system-prompt(?:\s|>)/i.test(draft.prompt)
    || draft.models.length > 256) invalidConfig()

  const seen = new Set<string>()
  for (const model of draft.models) {
    if (typeof model !== 'string' || model === '' || model !== model.trim()
      || encoder.encode(model).length > 256 || seen.has(model)) invalidConfig()
    seen.add(model)
  }
  // The stored policy repeats the shared prompt for every selected model.
  if (encoder.encode(JSON.stringify(encodeAccountPromptConfig(draft))).length > maxConfigBytes) invalidConfig()
}

export function parsePromptInjectionFile(text: string): AccountPromptDraft {
  if (encoder.encode(text).length > maxConfigBytes) invalidConfig()
  const parsed: unknown = JSON.parse(text)
  if (!hasExactFields(parsed, ['version', ...fileFields]) || parsed.version !== 1) invalidConfig()
  const draft = {
    enabled: parsed.enabled,
    position: parsed.position,
    prompt: parsed.prompt,
    models: parsed.models,
    mode: 'normal'
  } as AccountPromptDraft
  validateAccountPromptDraft(draft)
  return { enabled: draft.enabled, position: draft.position, prompt: draft.prompt, models: [...draft.models], mode: 'normal' }
}

export function serializePromptInjectionFile(draft: AccountPromptDraft): string {
  validateAccountPromptDraft(draft)
  const serialized = JSON.stringify({
    version: 1,
    enabled: draft.enabled,
    position: draft.position,
    prompt: draft.prompt,
    models: [...draft.models]
  }, null, 2)
  if (encoder.encode(serialized).length > maxConfigBytes) invalidConfig()
  return serialized
}
