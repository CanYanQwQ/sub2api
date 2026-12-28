import { describe, expect, it } from 'vitest'
import type { PromptInjectionConfig, PromptInjectionRule } from '@/api/admin/promptInjection'
import {
  decodeAccountPromptConfig, encodeAccountPromptConfig, parsePromptInjectionFile,
  serializePromptInjectionFile, validateAccountPromptDraft, type AccountPromptDraft
} from '../promptInjectionConfig'

const rule = (overrides: Partial<PromptInjectionRule> = {}): PromptInjectionRule => ({
  enabled: true, position: 'append', prompt: 'Keep the original instructions.', ...overrides
})

describe('account prompt configuration files', () => {
  // Files stay account-local: the poemia mode field is draft-only state.
  const file = (overrides: Record<string, unknown> = {}) => {
    const base = draft()
    return JSON.stringify({ version: 1, enabled: base.enabled, position: base.position, prompt: base.prompt, models: base.models, ...overrides })
  }

  it('exports only the versioned prompt policy and imports an independent draft', () => {
    const input = draft({ models: ['model-a', '__proto__'] })
    const text = serializePromptInjectionFile(input)
    expect(JSON.parse(text)).toEqual({
      version: 1, enabled: input.enabled, position: input.position, prompt: input.prompt, models: input.models
    })
    expect(Object.keys(JSON.parse(text))).toEqual(['version', 'enabled', 'position', 'prompt', 'models'])
    const first = parsePromptInjectionFile(text)
    const second = parsePromptInjectionFile(text)
    first.models.push('model-b')
    first.prompt = 'edited'
    expect(second).toEqual(input)
    expect(input.models).toEqual(['model-a', '__proto__'])
  })

  it('keeps disabled empty drafts valid', () => {
    const input = draft({ enabled: false, prompt: '' })
    expect(parsePromptInjectionFile(serializePromptInjectionFile(input))).toEqual(input)
  })

  it.each([
    { version: 2 }, { enabled: 'true' }, { position: 'replace' }, { prompt: null },
    { models: 'model-a' }, { models: [null] }, { models: [{}] },
    { models: [''] }, { models: [' model-a'] }, { models: ['model-a '] },
    { models: ['model-a', 'model-a'] }, { enabled: true, prompt: ' \n ' },
    { account_ids: [3] }, { credentials: { api_key: 'secret' } },
    { path: '/arbitrary/path' }, { endpoint: 'https://arbitrary.example' },
    { constructor: { prototype: { polluted: true } } }
  ])('rejects invalid fields instead of applying them: %o', overrides => {
    expect(() => parsePromptInjectionFile(file(overrides))).toThrow()
    expect(({} as Record<string, unknown>).polluted).toBeUndefined()
  })

  it.each(['null', '[]', 'true', '"config"', '{}', '{', '{} {}'])('rejects invalid top-level content: %s', text => {
    expect(() => parsePromptInjectionFile(text)).toThrow()
  })

  it.each(['version', 'enabled', 'position', 'prompt', 'models'])('requires the %s field', field => {
    const input = JSON.parse(file())
    delete input[field]
    expect(() => parsePromptInjectionFile(JSON.stringify(input))).toThrow()
  })

  it('rejects a file carrying the draft-only mode field', () => {
    expect(() => parsePromptInjectionFile(file({ mode: 'normal' }))).toThrow()
  })

  it('rejects prototype keys and nested objects without changing their source or global objects', () => {
    const text = file().replace('"version":1', '"version":1,"__proto__":{"polluted":true}')
    expect(() => parsePromptInjectionFile(text)).toThrow()
    expect(() => parsePromptInjectionFile(file({ prompt: { toString: 'do not execute' } }))).toThrow()
    expect(() => parsePromptInjectionFile(file({ models: [{ __proto__: null, id: 'model-a' }] }))).toThrow()
    expect(({} as Record<string, unknown>).polluted).toBeUndefined()
  })

  it('treats executable-looking strings as literal prompt content', () => {
    const prompt = '<script>window.alert("hello")</script> ${process.exit()} javascript:alert(1)'
    const input = draft({ prompt })
    expect(parsePromptInjectionFile(serializePromptInjectionFile(input))).toEqual(input)
  })

  it.each([
    '<sub2api-system-prompt>hidden</sub2api-system-prompt>',
    '</sub2api-system-prompt>', '<SUB2API-SYSTEM-PROMPT>', '<sub2api-system-prompt data-x="1">'
  ])('rejects reserved injection markers: %s', prompt => {
    expect(() => parsePromptInjectionFile(file({ enabled: false, prompt }))).toThrow()
    expect(() => serializePromptInjectionFile(draft({ prompt }))).toThrow()
  })

  it('checks prompt and model UTF-8 byte sizes at their boundaries', () => {
    const prompt = '中'.repeat(21845) + 'a'
    expect(() => validateAccountPromptDraft(draft({ prompt }))).not.toThrow()
    expect(() => parsePromptInjectionFile(file({ prompt: prompt + 'b' }))).toThrow()
    const model = '中'.repeat(85) + 'a'
    expect(() => validateAccountPromptDraft(draft({ models: [model] }))).not.toThrow()
    expect(() => parsePromptInjectionFile(file({ models: [model + 'b'] }))).toThrow()
  })

  it('rejects a file larger than 1 MiB before parsing its JSON', () => {
    expect(() => parsePromptInjectionFile(' '.repeat(1 << 20) + file())).toThrow()
    expect(() => parsePromptInjectionFile(file({ prompt: '中'.repeat(400000) }))).toThrow()
  })

  it('allows 256 models and rejects more', () => {
    const models = Array.from({ length: 256 }, (_, i) => `model-${i}`)
    expect(parsePromptInjectionFile(file({ models })).models).toEqual(models)
    expect(() => parsePromptInjectionFile(file({ models: [...models, 'one-too-many'] }))).toThrow()
  })

  it('rejects a small input file whose repeated stored policy would exceed 1 MiB', () => {
    const input = draft({ prompt: 'x'.repeat(65536), models: Array.from({ length: 17 }, (_, i) => `model-${i}`) })
    expect(() => validateAccountPromptDraft(input)).toThrow()
    expect(() => parsePromptInjectionFile(file({ ...input }))).toThrow()
    expect(() => serializePromptInjectionFile(input)).toThrow()
  })

  it('rejects unknown or invalid draft fields before serialization', () => {
    const extra = { ...draft(), account_id: 17 } as AccountPromptDraft
    expect(() => validateAccountPromptDraft(extra)).toThrow()
    expect(() => serializePromptInjectionFile(extra)).toThrow()
    expect(() => serializePromptInjectionFile(draft({ models: ['model-a', 'model-a'] }))).toThrow()
  })
})
const draft = (overrides: Partial<AccountPromptDraft> = {}): AccountPromptDraft => ({
  enabled: true, position: 'append', prompt: 'Keep the original instructions.', models: [], mode: 'normal', ...overrides
})

describe('account prompt configuration', () => {
  it('starts without active injection when no rules exist', () => {
    expect(decodeAccountPromptConfig({ enabled: true, models: {} })).toEqual({
      draft: { enabled: false, position: 'prepend', prompt: '', models: [], mode: 'normal' }, legacy: null
    })
  })

  it('encodes no selected models as the account default and round trips', () => {
    const input = draft()
    const config = encodeAccountPromptConfig(input)
    expect(config).toEqual({ enabled: true, mode: 'normal', default: rule(), models: {} })
    expect(decodeAccountPromptConfig(config)).toEqual({ draft: input, legacy: null })
  })

  it('encodes selected models without a fallback default', () => {
    const input = draft({ models: ['model-a', 'model-b'] })
    const config = encodeAccountPromptConfig(input)
    expect(config).toEqual({ enabled: true, mode: 'normal', models: { 'model-a': rule(), 'model-b': rule() } })
    expect(config).not.toHaveProperty('default')
    expect(config.models?.['model-a']).not.toBe(config.models?.['model-b'])
    expect(decodeAccountPromptConfig(config)).toEqual({ draft: input, legacy: null })
  })

  it.each([false, true])('keeps the account switch independent of the new rule flags: %s', enabled => {
    const input = draft({ enabled, models: ['model-a'] })
    const config = encodeAccountPromptConfig(input)
    expect(config.enabled).toBe(enabled)
    expect(config.models?.['model-a'].enabled).toBe(true)
    expect(decodeAccountPromptConfig(config).draft).toEqual(input)
  })

  it.each([
    { enabled: false, default: rule() },
    { enabled: true, default: rule({ enabled: false }) },
    { enabled: false, models: { 'model-a': rule() } },
    { enabled: true, models: { 'model-a': rule({ enabled: false }) } }
  ])('preserves an effectively disabled old rule when simplifying', config => {
    const decoded = decodeAccountPromptConfig(config)
    expect(decoded.legacy).toBeNull()
    expect(decoded.draft.enabled).toBe(false)
    expect(decoded.draft.prompt).toBe(rule().prompt)
  })

  it('retains default plus model rules as a separate deep copy', () => {
    const config: PromptInjectionConfig = { enabled: true, default: rule(), models: { 'model-a': rule() } }
    const decoded = decodeAccountPromptConfig(config)
    expect(decoded.legacy).toEqual(config)
    expect(decoded.draft).toEqual({ enabled: false, position: 'prepend', prompt: '', models: [], mode: 'normal' })
    decoded.legacy!.default!.prompt = 'changed default'
    decoded.legacy!.models!['model-a'].prompt = 'changed model'
    expect(config.default!.prompt).toBe(rule().prompt)
    expect(config.models!['model-a'].prompt).toBe(rule().prompt)
  })

  it.each([
    { prompt: 'Different instruction' },
    { position: 'prepend' as const },
    { enabled: false }
  ])('does not flatten distinct model rules: %o', overrides => {
    const config: PromptInjectionConfig = {
      enabled: false, models: { 'model-a': rule(), 'model-b': rule(overrides) }
    }
    const decoded = decodeAccountPromptConfig(config)
    expect(decoded.legacy).toEqual(config)
    expect(decoded.draft.enabled).toBe(false)
    expect(decoded.draft.prompt).toBe('')
    expect(decoded.draft.models).toEqual([])
  })

  it('does not share editable model arrays or rules across accounts', () => {
    const config = encodeAccountPromptConfig(draft({ models: ['model-a'] }))
    const first = decodeAccountPromptConfig(config)
    const second = decodeAccountPromptConfig(config)
    first.draft.models.push('model-b')
    first.draft.prompt = 'Edited account one'
    expect(second.draft.models).toEqual(['model-a'])
    expect(second.draft.prompt).toBe(rule().prompt)
    expect(Object.keys(config.models!)).toEqual(['model-a'])
  })

  it('treats prototype-looking model names as own data properties', () => {
    const input = draft({ models: ['__proto__', 'constructor', 'prototype'] })
    const config = encodeAccountPromptConfig(input)
    expect(Object.getPrototypeOf(config.models)).toBe(Object.prototype)
    expect(Object.prototype.hasOwnProperty.call(config.models, '__proto__')).toBe(true)
    expect(config.models!['__proto__']).toEqual(rule())
    expect(decodeAccountPromptConfig(config)).toEqual({ draft: input, legacy: null })
    expect(({} as Record<string, unknown>).prompt).toBeUndefined()

    const legacy: PromptInjectionConfig = { ...config, default: rule() }
    const copied = decodeAccountPromptConfig(legacy).legacy!
    expect(Object.prototype.hasOwnProperty.call(copied.models, '__proto__')).toBe(true)
    copied.models!['__proto__'].prompt = 'independent'
    expect(legacy.models!['__proto__'].prompt).toBe(rule().prompt)
    expect(({} as Record<string, unknown>).prompt).toBeUndefined()
  })
})
