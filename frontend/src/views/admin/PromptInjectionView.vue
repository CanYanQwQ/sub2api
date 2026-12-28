<template>
  <AppLayout>
    <div class="prompt-injection-page space-y-4">
      <SmartOpsPageHeader :title="t('promptInjection.title')" :description="t('promptInjection.description')">
        <template #badges><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.promptInjection" :user-id="auth.user?.id" /></template>
      </SmartOpsPageHeader>
      <div class="card grid min-w-0 overflow-hidden lg:grid-cols-[15rem_minmax(0,1fr)]">
        <aside class="min-w-0 border-b border-gray-200 p-4 dark:border-dark-700 lg:border-b-0 lg:border-r" :aria-label="t('promptInjection.accounts')">
          <div class="mb-3 flex items-center justify-between gap-2"><h2 class="font-semibold">{{ t('promptInjection.accounts') }}</h2><span class="text-xs text-gray-500">{{ accountsTotal }}</span></div>
          <form class="flex gap-2" @submit.prevent="loadAccounts()">
            <input v-model="search" class="input min-w-0 w-full" :placeholder="t('promptInjection.searchAccounts')" :aria-label="t('promptInjection.searchAccounts')" data-testid="account-search" />
            <button class="btn btn-secondary shrink-0 px-3" type="submit">{{ t('promptInjection.search') }}</button>
          </form>
          <details class="mt-2 text-xs text-gray-500">
            <summary class="cursor-pointer py-1">{{ t('promptInjection.filters') }}</summary>
            <div class="mt-2 space-y-2">
              <label class="block">{{ t('promptInjection.group') }}<select v-model="group" class="input mt-1 w-full" @change="loadAccounts()">
                <option value="">{{ t('promptInjection.allGroups') }}</option><option value="ungrouped">{{ t('promptInjection.ungrouped') }}</option>
                <option v-for="item in groups" :key="item.id" :value="String(item.id)">{{ item.name }}</option>
              </select></label>
              <label class="block">{{ t('promptInjection.accountType') }}<select v-model="accountType" class="input mt-1 w-full" @change="loadAccounts()">
                <option value="">{{ t('promptInjection.allTypes') }}</option><option value="apikey">API Key</option><option value="oauth">OAuth</option><option value="setup-token">Setup Token</option>
              </select></label>
              <p v-if="groupsError" role="status">{{ t('promptInjection.groupsFailed') }}</p>
            </div>
          </details>
          <p v-if="accountsError" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ accountsError }}</p>
          <p v-if="accountsLoading" role="status" class="py-4 text-sm text-gray-500">{{ t('promptInjection.loading') }}</p>
          <div class="mt-2 max-h-56 space-y-1 overflow-y-auto lg:max-h-[34rem]" :aria-busy="accountsLoading">
            <button v-for="account in accounts" :key="account.id" type="button" class="account-row w-full rounded-lg px-3 py-2 text-left" :class="{ 'account-row-active': activeId === account.id }" :aria-pressed="activeId === account.id" :disabled="saving" :data-account-id="account.id" @click="selectAccount(account.id)">
              <span class="block break-words text-sm font-medium">{{ account.name }}</span>
              <span class="mt-0.5 block break-words text-xs text-gray-500">#{{ account.id }} · {{ account.platform }} <span v-if="isDirty(account.id)">· {{ t('promptInjection.unsaved') }}</span></span>
            </button>
            <p v-if="!accountsLoading && !accounts.length" class="py-4 text-sm text-gray-500">{{ t('promptInjection.noAccounts') }}</p>
          </div>
          <div class="mt-3 flex items-center justify-between text-xs text-gray-500">
            <button type="button" class="btn btn-secondary px-3 py-1.5" :aria-label="t('promptInjection.previousPage')" :disabled="accountsLoading || accountPage <= 1" @click="loadAccounts(accountPage - 1)">←</button>
            <span>{{ accountPage }} / {{ accountPages }}</span>
            <button type="button" class="btn btn-secondary px-3 py-1.5" :aria-label="t('promptInjection.nextPage')" :disabled="accountsLoading || accountPage >= accountPages" @click="loadAccounts(accountPage + 1)">→</button>
          </div>
        </aside>
        <div class="min-w-0 p-4 sm:p-5">
          <p v-if="!activeId" class="py-12 text-center text-sm text-gray-500">{{ t('promptInjection.chooseAccount') }}</p>
          <template v-else>
            <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
              <div class="min-w-0"><h2 class="break-words font-semibold" data-testid="active-account">{{ accountName(activeId) }}</h2><p class="mt-1 text-xs text-gray-500">{{ t('promptInjection.accountIsolation') }}</p></div>
              <div v-if="editor && !configLoading" class="flex flex-wrap gap-2">
                <button type="button" class="btn btn-secondary px-3 py-2 text-sm" :disabled="saving || importing" data-testid="one-click-pojia" @click="applyPojia">{{ t('promptInjection.oneClickPojia') }}</button>
                <button type="button" class="btn btn-secondary px-3 py-2 text-sm" :disabled="saving || importing" data-testid="edit-pojia-template" @click="openPojiaTemplate">{{ t('promptInjection.editPojiaTemplate') }}</button>
                <template v-if="!poemiaActive">
                <button type="button" class="btn btn-secondary px-3 py-2 text-sm" :disabled="saving || importing" data-testid="import-json" @click="fileInput?.click()">{{ t('promptInjection.importJson') }}</button>
                <button type="button" class="btn btn-secondary px-3 py-2 text-sm" :disabled="saving || !!editor.legacy" data-testid="export-json" @click="exportJson">{{ t('promptInjection.exportJson') }}</button>
                <input ref="fileInput" type="file" accept=".json,application/json" class="hidden" :aria-label="t('promptInjection.importJson')" data-testid="json-file" @change="importJson" />
                </template>
              </div>
            </div>
            <p v-if="configLoading" role="status" class="py-8 text-sm text-gray-500">{{ t('promptInjection.loading') }}</p>
            <div v-if="configError" role="alert" class="space-y-3 py-4 text-sm text-red-600 dark:text-red-400" data-testid="config-error"><p>{{ configError }}</p><button type="button" class="btn btn-secondary" data-testid="reload-config" @click="loadConfig(activeId)">{{ t('promptInjection.retry') }}</button></div>
            <template v-if="editor && !configLoading && !configError">
              <p class="mb-3 text-xs text-gray-500" data-testid="server-status">{{ t(editor.serverUnknown ? 'promptInjection.serverUnknown' : editor.serverConfig.enabled ? 'promptInjection.serverEnabled' : 'promptInjection.serverDisabled') }}</p>
              <div v-if="editor.conflict || editor.serverUnknown" class="mb-4 space-y-2 text-sm text-amber-700 dark:text-amber-400" role="alert" data-testid="config-conflict">
                <p>{{ t(editor.conflict ? 'promptInjection.externalChange' : 'promptInjection.refreshRequired') }}</p>
                <button v-if="editor.serverUnknown && !editor.conflict" type="button" class="btn btn-secondary" data-testid="refresh-config" :disabled="saving" @click="loadConfig(activeId)">{{ t('promptInjection.retry') }}</button>
                <button v-if="editor.conflict" type="button" class="btn btn-secondary" data-testid="discard-draft" :disabled="saving" @click="loadConfig(activeId, true)">{{ t('promptInjection.discardAndReload') }}</button>
              </div>
              <section v-if="editor.legacy" class="mb-4 rounded-lg border border-amber-300 bg-amber-50 p-3 text-sm dark:border-amber-800 dark:bg-amber-950/30" data-testid="legacy-config">
                <h3 class="font-semibold">{{ t('promptInjection.legacyTitle') }}</h3><p class="mt-1 leading-6">{{ t('promptInjection.legacyHint') }}</p>
                <p class="mt-1">{{ t('promptInjection.legacyStatus') }}: {{ t(editor.legacy.enabled ? 'promptInjection.enabledShort' : 'promptInjection.disabledShort') }}</p>
                <details class="mt-2"><summary class="cursor-pointer">{{ t('promptInjection.legacyReview', { count: legacyRules.length }) }}</summary>
                  <div v-for="row in legacyRules" :key="row.key" class="mt-3 border-t border-amber-200 pt-3 dark:border-amber-800">
                    <div class="flex flex-wrap items-center justify-between gap-2"><span class="break-all font-medium">{{ row.model || t('promptInjection.allModels') }} · {{ t(row.rule.enabled ? 'promptInjection.enabledShort' : 'promptInjection.disabledShort') }} · {{ t(`promptInjection.${row.rule.position === 'append' ? 'append' : 'prepend'}`) }}</span><button type="button" class="btn btn-secondary px-2 py-1 text-xs" :disabled="saving" :data-use-legacy="row.key" @click="useLegacyRule(row.model, row.rule)">{{ t('promptInjection.useLegacyRule') }}</button></div>
                    <pre class="mt-2 max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-xs">{{ row.rule.prompt }}</pre>
                  </div>
                </details>
              </section>
              <p v-if="fileError" role="alert" class="mb-3 text-sm text-red-600 dark:text-red-400" data-testid="file-error">{{ fileError }}</p>
              <section v-if="pendingImport" class="mb-4 rounded-lg border border-primary-200 bg-primary-50 p-3 text-sm dark:border-primary-800 dark:bg-primary-950/20" data-testid="import-preview">
                <h3 class="font-semibold">{{ t('promptInjection.importPreview') }}</h3><p class="mt-1">{{ t('promptInjection.importTarget', { account: accountName(activeId) }) }}</p>
                <p class="mt-1 break-words">{{ scopeLabel(pendingImport) }} · {{ t(`promptInjection.${pendingImport.position}`) }} · {{ t(pendingImport.enabled ? 'promptInjection.enabledShort' : 'promptInjection.disabledShort') }}</p>
                <pre class="mt-2 max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-xs">{{ pendingImport.prompt }}</pre>
                <div class="mt-3 flex flex-wrap gap-2"><button type="button" class="btn btn-secondary" data-testid="apply-import" @click="applyImport">{{ t('promptInjection.applyImport') }}</button><button type="button" class="btn btn-secondary" data-testid="cancel-import" @click="pendingImport = null">{{ t('promptInjection.cancel') }}</button></div>
              </section>
              <div class="mb-3 flex flex-wrap items-center gap-2" role="group" :aria-label="t('promptInjection.modeLabel')" data-testid="mode-switch">
                <button type="button" class="btn px-3 py-1.5 text-sm" :class="!poemiaActive ? 'btn-primary' : 'btn-secondary'" :disabled="saving || importing" data-testid="mode-normal" @click="setMode('normal')">{{ t('promptInjection.modeNormal') }}</button>
                <button type="button" class="btn px-3 py-1.5 text-sm" :class="poemiaActive ? 'btn-primary' : 'btn-secondary'" :disabled="saving || importing" data-testid="mode-pojia" @click="setMode('pojia')">{{ t('promptInjection.modePojia') }}</button>
              </div>
              <form class="space-y-4" data-testid="config-form" @submit.prevent="save">
                <h3 v-if="editor.legacy" class="text-sm font-semibold">{{ t('promptInjection.newDraft') }}</h3>
                <fieldset :disabled="saving || importing" class="min-w-0 space-y-4">
                  <div class="flex flex-wrap items-center justify-between gap-4">
                    <label class="flex items-center gap-3 text-sm font-medium"><Toggle :model-value="editor.serverConfig.enabled || editor.draft.enabled" :disabled="saving || importing" :aria-label="t('promptInjection.enabled')" data-testid="config-enabled" @update:model-value="changeEnabled" />{{ t('promptInjection.enabled') }}</label>
                    <label v-if="!poemiaActive" class="flex items-center gap-2 text-sm">{{ t('promptInjection.position') }}<select v-model="editor.draft.position" class="input w-auto" data-testid="rule-position" @change="clearDraftNotice"><option value="prepend">{{ t('promptInjection.prepend') }}</option><option value="append">{{ t('promptInjection.append') }}</option></select></label>
                  </div>
                  <p class="text-xs text-gray-500">{{ t('promptInjection.switchHint') }}</p>
                  <div>
                    <div class="mb-1 flex items-center justify-between gap-2 text-sm"><label for="prompt-models" class="font-medium">{{ t('promptInjection.models') }}</label><button type="button" class="text-primary-600 disabled:opacity-50" :disabled="modelsLoading" data-testid="refresh-models" @click="loadModels(activeId)">{{ t('promptInjection.refreshModels') }}</button></div>
                    <Select id="prompt-models" v-model="editor.draft.models" :options="modelOptions" multiple searchable creatable match-trigger-width :loading="modelsLoading" :disabled="saving || importing" :placeholder="t('promptInjection.allModels')" :aria-label="t('promptInjection.models')" data-testid="model-picker" @update:model-value="clearDraftNotice" />
                    <p class="mt-2 break-words text-xs text-gray-500" data-testid="model-scope">{{ scopeLabel(editor.draft) }}</p>
                    <details class="mt-1 text-xs text-gray-500"><summary class="cursor-pointer py-1">{{ t('promptInjection.modelHelp') }}</summary><p class="mt-1 leading-5">{{ t('promptInjection.modelHint') }}</p><p v-if="modelSource" class="mt-1">{{ t('promptInjection.discovery') }}: {{ modelSource }}</p><p v-for="model in selectedModelAliases" :key="model.id" class="mt-1 break-words">{{ model.id }} — {{ t('promptInjection.aliases', { aliases: model.aliases.join(', ') }) }}</p></details>
                    <ul v-if="modelWarnings.length" role="status" class="mt-2 space-y-1 text-xs text-amber-700 dark:text-amber-400" data-testid="model-warnings"><li v-for="warning in modelWarnings" :key="warning">{{ warning }}</li></ul>
                  </div>
                  <template v-if="!poemiaActive">
                    <label class="block text-sm font-medium" for="injection-prompt">{{ t('promptInjection.prompt') }}</label>
                    <textarea id="injection-prompt" v-model="editor.draft.prompt" class="input min-h-48 w-full font-mono text-sm" rows="9" :placeholder="t('promptInjection.promptPlaceholder')" data-testid="rule-prompt" @input="clearDraftNotice" />
                    <details class="text-xs text-gray-500"><summary class="cursor-pointer py-1">{{ t('promptInjection.previewAndScope') }}</summary><p class="mt-2 leading-5">{{ t('promptInjection.scopeHint') }}</p><ol class="mt-2 list-inside list-decimal space-y-1" data-testid="rule-preview"><li v-for="(text, index) in preview" :key="index" class="whitespace-pre-wrap break-words">{{ text }}</li></ol></details>
                  </template>
                  <section v-else class="rounded-lg border border-gray-200 p-3 text-sm dark:border-dark-700" data-testid="poemia-status">
                    <h3 class="font-semibold">{{ t('promptInjection.poemiaStatusTitle') }}</h3>
                    <p class="mt-1 leading-6 text-xs text-gray-500">{{ t('promptInjection.poemiaFollows') }}</p>
                    <p v-if="poemiaStamp" class="mt-1 break-all font-mono text-xs" data-testid="poemia-stamp">{{ t('promptInjection.poemiaVersion') }}: {{ poemiaStamp }}</p>
                    <p v-else class="mt-1 text-xs text-amber-700 dark:text-amber-400" data-testid="poemia-stamp-empty">{{ t('promptInjection.poemiaTemplateMissing') }}</p>
                    <ul class="mt-2 space-y-1 text-xs text-gray-500" data-testid="poemia-layers">
                      <li>{{ t('promptInjection.poemiaLayerSystem') }} · {{ poemiaBytes(poemiaTemplate?.system) }}</li>
                      <li>{{ t('promptInjection.poemiaLayerTail') }} · {{ poemiaBytes(poemiaTemplate?.tail) }}</li>
                      <li>{{ t('promptInjection.poemiaLayerAnchor') }} · {{ poemiaBytes(poemiaTemplate?.anchor) }}</li>
                    </ul>
                    <p v-if="poemiaWarning" role="alert" class="mt-2 text-amber-700 dark:text-amber-400" data-testid="poemia-warning">{{ poemiaWarning }}</p>
                  </section>
                  <label v-if="editor.legacy" class="flex items-start gap-2 text-sm" data-testid="legacy-confirm-label"><input v-model="editor.legacyConfirmed" type="checkbox" class="mt-1" data-testid="legacy-confirm" /><span>{{ t('promptInjection.legacyConfirm') }}</span></label>
                </fieldset>
                <div class="border-t border-gray-200 pt-3 dark:border-dark-700">
                  <p v-if="editor.error" role="alert" class="mb-3 text-sm text-red-600 dark:text-red-400" data-testid="save-error">{{ editor.error }}</p><p v-if="editor.notice" role="status" class="mb-3 text-sm text-emerald-700 dark:text-emerald-400" data-testid="save-notice">{{ editor.notice }}</p>
                  <div class="flex flex-wrap items-center justify-between gap-3"><p class="text-xs text-gray-500" data-testid="save-scope">{{ t('promptInjection.saveScope', { account: accountName(activeId) }) }}</p><button type="submit" class="btn btn-primary" :disabled="saving || importing || !!pendingImport || editor.conflict || editor.serverUnknown || (!!editor.legacy && !editor.legacyConfirmed)" data-testid="save-config">{{ t(saving ? 'promptInjection.saving' : 'promptInjection.save') }}</button></div>
                </div>
              </form>
            </template>
          </template>
        </div>
      </div>
      <PromptPojiaTemplateModal :open="poemiaTemplateOpen" :template="poemiaTemplate ?? { system: '', tail: '', anchor: '' }" :saving="poemiaTemplateSaving" :error="poemiaTemplateError" @close="poemiaTemplateOpen = false" @save="savePojiaTemplate" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsPageHeader from '@/components/admin/operations/SmartOpsPageHeader.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import PromptPojiaTemplateModal from '@/components/admin/PromptPojiaTemplateModal.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { list as listAccounts } from '@/api/admin/accounts'
import { getAll as getGroups } from '@/api/admin/groups'
import { getPromptInjection, getPromptInjectionModels, savePromptInjection, disablePromptInjection, getPromptPojiaTemplate, savePromptPojiaTemplate, type PromptInjectionConfig, type PromptInjectionRule, type PromptPojiaTemplate } from '@/api/admin/promptInjection'
import { decodeAccountPromptConfig, encodeAccountPromptConfig, parsePromptInjectionFile, serializePromptInjectionFile, validateAccountPromptDraft, type AccountPromptDraft } from '@/utils/promptInjectionConfig'
import type { AccountListItem } from '@/types'

interface Editor {
  draft: AccountPromptDraft
  baseline: string
  serverConfig: PromptInjectionConfig
  serverRevision: number
  serverUnknown: boolean
  conflict: boolean
  legacy: PromptInjectionConfig | null
  legacyConfirmed: boolean
  error: string
  notice: string
}
const { t } = useI18n()
const auth = useAuthStore()
const activeId = ref<number | null>(null), editors = ref(new Map<number, Editor>())
const editor = computed(() => activeId.value === null ? undefined : editors.value.get(activeId.value))
const search = ref(''), group = ref(''), accountType = ref('')
const accounts = ref<AccountListItem[]>([]), knownAccounts = ref(new Map<number, AccountListItem>())
const groups = ref<Array<{ id: number; name: string }>>([]), groupsError = ref(false)
const accountsLoading = ref(false), accountsError = ref(''), accountPage = ref(1), accountPages = ref(1), accountsTotal = ref(0)
const configLoading = ref(false), configError = ref(''), saving = ref(false), importing = ref(false)
const poemiaTemplate = ref<PromptPojiaTemplate | null>(null), poemiaTemplateOpen = ref(false), poemiaTemplateSaving = ref(false), poemiaTemplateError = ref(''), poemiaWarning = ref('')
const fileInput = ref<HTMLInputElement>(), fileError = ref(''), pendingImport = ref<AccountPromptDraft | null>(null)
const modelCatalog = ref<Array<{ id: string; aliases: string[] }>>([]), modelWarnings = ref<string[]>([]), modelSource = ref(''), modelsLoading = ref(false)
let accountsRevision = 0, selectionRevision = 0, modelsRevision = 0, disposed = false
let accountsController: AbortController | undefined, configController: AbortController | undefined, modelsController: AbortController | undefined
const accountName = (id: number) => `${knownAccounts.value.get(id)?.name || ''} #${id}`.trim()
const fingerprint = (draft: AccountPromptDraft) => JSON.stringify({ ...draft, models: [...draft.models].sort() })
const configFingerprint = (config: PromptInjectionConfig) => {
  const rule = (value: PromptInjectionRule) => [value.enabled, value.position, value.prompt]
  return JSON.stringify([config.enabled, config.mode ?? 'normal', config.default ? rule(config.default) : null,
    Object.entries(config.models ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([model, value]) => [model, rule(value)])])
}
const poemiaActive = computed(() => editor.value?.draft.mode === 'pojia')
const poemiaStamp = computed(() => {
  const line = (poemiaTemplate.value?.system ?? '').split('\n')[0].trim()
  const match = /^<!-- POJIA-VER [A-Za-z0-9.\-]+ -->$/.exec(line)
  return match ? line : null
})
function poemiaBytes(text: string | undefined) {
  return t('promptInjection.poemiaBytes', { size: new TextEncoder().encode(text ?? '').length })
}
async function loadPojiaTemplate() {
  if (poemiaTemplate.value) return
  try {
    const data = await getPromptPojiaTemplate()
    if (!disposed) poemiaTemplate.value = data
  } catch {
    if (!disposed) poemiaTemplateError.value = t('promptInjection.loadFailed')
  }
}
function setMode(mode: 'normal' | 'pojia') {
  const state = editor.value
  if (!state || saving.value || importing.value || state.draft.mode === mode) return
  state.draft.mode = mode
  poemiaWarning.value = ''
  clearDraftNotice()
  if (mode === 'pojia') void loadPojiaTemplate()
}
async function applyPojia() {
  const state = editor.value, id = activeId.value
  if (!state || !id || saving.value || importing.value) return
  await loadPojiaTemplate()
  if (disposed) return
  if (state.draft.mode === 'pojia') {
    state.notice = t('promptInjection.alreadyPojiaMode')
    return
  }
  const template = poemiaTemplate.value
  if (!template || (!template.system.trim() && !template.tail.trim() && !template.anchor.trim())) {
    poemiaWarning.value = t('promptInjection.poemiaEmptyTemplate')
    state.draft.mode = 'pojia'
    return
  }
  state.draft.mode = 'pojia'
  poemiaWarning.value = ''
  state.notice = t('promptInjection.oneClickPojiaDraft', { account: accountName(id) })
}
function openPojiaTemplate() {
  poemiaTemplateError.value = ''
  poemiaTemplateOpen.value = true
  void loadPojiaTemplate()
}
async function savePojiaTemplate(template: PromptPojiaTemplate) {
  poemiaTemplateSaving.value = true
  poemiaTemplateError.value = ''
  try {
    const saved = await savePromptPojiaTemplate(template)
    if (disposed) return
    poemiaTemplate.value = saved
    poemiaTemplateOpen.value = false
    const state = editor.value
    if (state) state.notice = t('promptInjection.poemiaSaved')
  } catch {
    if (!disposed) poemiaTemplateError.value = t('promptInjection.poemiaSaveFailed')
  } finally {
    if (!disposed) poemiaTemplateSaving.value = false
  }
}
const copyConfig = (config: PromptInjectionConfig): PromptInjectionConfig => JSON.parse(JSON.stringify(config))
const validRevision = (revision: unknown): revision is number => typeof revision === 'number' && Number.isSafeInteger(revision) && revision >= 0 && revision < Number.MAX_SAFE_INTEGER
const isDirty = (id: number) => {
  const state = editors.value.get(id)
  return !!state && fingerprint(state.draft) !== state.baseline
}
const modelOptions = computed(() => [...new Set([...modelCatalog.value.map(model => model.id), ...(editor.value?.draft.models ?? [])])].sort().map(id => ({ value: id, label: id })))
const selectedModelAliases = computed(() => modelCatalog.value.filter(model => editor.value?.draft.models.includes(model.id) && model.aliases.length))
const legacyRules = computed(() => {
  const legacy = editor.value?.legacy
  return legacy ? [
    ...(legacy.default ? [{ key: 'default', model: '', rule: legacy.default }] : []),
    ...Object.entries(legacy.models ?? {}).map(([model, rule]) => ({ key: `model:${model}`, model, rule }))
  ] : []
})
const preview = computed(() => {
  const draft = editor.value?.draft
  if (!draft?.enabled) return [t('promptInjection.noInjection')]
  const prompt = draft.prompt || t('promptInjection.prompt'), original = t('promptInjection.original')
  return draft.position === 'prepend' ? [prompt, original] : [original, prompt]
})
function scopeLabel(draft: AccountPromptDraft) {
  return draft.models.length ? t('promptInjection.selectedModelsOnly', { models: draft.models.join(', ') }) : t('promptInjection.allModelsHint')
}
async function loadAccounts(page = 1) {
  const revision = ++accountsRevision
  accountsController?.abort(); accountsController = new AbortController()
  accountsLoading.value = true; accountsError.value = ''
  try {
    const data = await listAccounts(page, 50, { search: search.value.trim(), group: group.value, type: accountType.value, lite: 'true' }, { signal: accountsController.signal })
    if (disposed || revision !== accountsRevision) return
    accounts.value = data.items; accountPage.value = data.page; accountPages.value = Math.max(1, data.pages); accountsTotal.value = data.total
    for (const account of data.items) knownAccounts.value.set(account.id, account)
  } catch { if (!disposed && revision === accountsRevision) accountsError.value = t('promptInjection.accountsFailed') }
  finally { if (!disposed && revision === accountsRevision) accountsLoading.value = false }
}
function selectAccount(id: number) {
  if (saving.value || activeId.value === id) return
  selectionRevision++; configController?.abort(); modelsController?.abort()
  activeId.value = id; configError.value = ''; fileError.value = ''; pendingImport.value = null; importing.value = false
  configLoading.value = false
  void loadConfig(id)
  void loadModels(id)
}
async function loadConfig(id: number, discardDraft = false) {
  const revision = ++selectionRevision
  configController?.abort(); configController = new AbortController()
  configLoading.value = true; configError.value = ''
  try {
    const data = await getPromptInjection(id, configController.signal)
    if (disposed || revision !== selectionRevision || activeId.value !== id) return
    if (data.account_id !== id || !validRevision(data.revision)) throw new Error('Invalid account snapshot')
    const existing = editors.value.get(id)
    if (existing && !discardDraft && (isDirty(id) || existing.conflict)) {
      existing.conflict = existing.conflict || data.revision !== existing.serverRevision || configFingerprint(data.config) !== configFingerprint(existing.serverConfig)
      existing.serverConfig = copyConfig(data.config)
      existing.serverRevision = data.revision
      existing.serverUnknown = false
      existing.error = ''
      existing.notice = ''
      return
    }
    const decoded = decodeAccountPromptConfig(data.config)
    editors.value.set(id, { ...decoded, baseline: fingerprint(decoded.draft), serverConfig: copyConfig(data.config), serverRevision: data.revision, serverUnknown: false, conflict: false, legacyConfirmed: false, error: '', notice: '' })
  } catch { if (!disposed && revision === selectionRevision) configError.value = t('promptInjection.loadFailed') }
  finally { if (!disposed && revision === selectionRevision) configLoading.value = false }
}
function clearDraftNotice() {
  if (!editor.value) return
  editor.value.notice = ''
  editor.value.error = ''
}
async function changeEnabled(enabled: boolean) {
  const id = activeId.value, state = editor.value
  if (!id || !state || saving.value || importing.value) return
  clearDraftNotice()
  if (enabled) {
    state.draft.enabled = true
    return
  }
  const previous = state.draft.enabled
  saving.value = true
  try {
    const result = await disablePromptInjection(id)
    if (disposed) return
    if (result.account_id !== id || result.config.enabled !== false || !validRevision(result.revision) || result.revision <= state.serverRevision) throw new Error('Disable was not confirmed')
    const expected = { ...state.serverConfig, enabled: false }
    state.conflict = state.conflict || configFingerprint(result.config) !== configFingerprint(expected)
    state.serverConfig = copyConfig(result.config)
    state.serverRevision = result.revision
    state.serverUnknown = false
    state.draft.enabled = false
    state.baseline = fingerprint(decodeAccountPromptConfig(result.config).draft)
    if (state.legacy) state.legacy = copyConfig(result.config)
    state.notice = t('promptInjection.disableSuccess')
  } catch {
    if (!disposed) {
      state.draft.enabled = previous
      state.serverUnknown = true
      state.error = t('promptInjection.disableFailed')
    }
  } finally { if (!disposed) saving.value = false }
}
async function loadModels(id: number) {
  const revision = ++modelsRevision
  modelsController?.abort(); modelsController = new AbortController()
  modelsLoading.value = true; modelWarnings.value = []; modelCatalog.value = []; modelSource.value = ''
  try {
    const data = await getPromptInjectionModels(id, modelsController.signal)
    if (disposed || revision !== modelsRevision || activeId.value !== id) return
    modelCatalog.value = data.models; modelWarnings.value = data.warnings ?? []; modelSource.value = data.source
  } catch { if (!disposed && revision === modelsRevision) modelWarnings.value = [t('promptInjection.discoveryFailed')] }
  finally { if (!disposed && revision === modelsRevision) modelsLoading.value = false }
}
function useLegacyRule(model: string, rule: PromptInjectionRule) {
  const state = editor.value
  if (!state?.legacy || saving.value) return
  state.draft = { enabled: state.legacy.enabled && rule.enabled, position: rule.position === 'append' ? 'append' : 'prepend', prompt: rule.prompt, models: model ? [model] : [], mode: state.draft.mode }
  state.legacyConfirmed = false; state.error = ''; state.notice = ''
}
async function importJson(event: Event) {
  const input = event.target as HTMLInputElement, file = input.files?.[0]
  input.value = ''
  const id = activeId.value, revision = selectionRevision
  if (!file || !editor.value || saving.value || importing.value) return
  fileError.value = ''; pendingImport.value = null
  if (file.size > 1048576) { fileError.value = t('promptInjection.fileTooLarge'); return }
  importing.value = true
  try {
    const draft = parsePromptInjectionFile(await file.text())
    if (!disposed && revision === selectionRevision && activeId.value === id) pendingImport.value = draft
  } catch { if (!disposed && revision === selectionRevision) fileError.value = t('promptInjection.invalidJson') }
  finally { if (!disposed && revision === selectionRevision) importing.value = false }
}
function applyImport() {
  if (!pendingImport.value || !editor.value || saving.value) return
  editor.value.draft = { ...pendingImport.value, models: [...pendingImport.value.models] }
  editor.value.legacyConfirmed = false; editor.value.error = ''; editor.value.notice = t('promptInjection.importedDraft')
  pendingImport.value = null
}
function exportJson() {
  if (!editor.value || editor.value.legacy || !activeId.value || saving.value) return
  fileError.value = ''
  try {
    const blob = new Blob([serializePromptInjectionFile(editor.value.draft)], { type: 'application/json' })
    const url = URL.createObjectURL(blob), link = document.createElement('a')
    link.href = url; link.download = `prompt-injection-account-${activeId.value}.json`
    link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch { fileError.value = t('promptInjection.invalidDraft') }
}
async function save() {
  const id = activeId.value, state = editor.value
  if (!id || !state || saving.value || importing.value || pendingImport.value || configLoading.value || configError.value || state.conflict || state.serverUnknown || (state.legacy && !state.legacyConfirmed)) return
  state.error = ''; state.notice = ''
  try { validateAccountPromptDraft(state.draft) } catch { state.error = t('promptInjection.invalidDraft'); return }
  const snapshot = { ...state.draft, models: [...state.draft.models] }, config = encodeAccountPromptConfig(snapshot)
  let submitted = false
  saving.value = true
  try {
    const current = await getPromptInjection(id)
    if (disposed) return
    if (current.account_id !== id || !validRevision(current.revision)) throw new Error('Invalid account snapshot')
    if (current.revision !== state.serverRevision || configFingerprint(current.config) !== configFingerprint(state.serverConfig)) {
      state.serverConfig = copyConfig(current.config)
      state.serverRevision = current.revision
      state.conflict = true
      return
    }
    const expectedRevision = state.serverRevision
    submitted = true
    const result = await savePromptInjection([id], config, expectedRevision)
    if (disposed) return
    if (result.success !== 1 || result.failed !== 0 || result.results.length !== 1
      || result.results[0].account_id !== id || !result.results[0].success
      || (result.success_ids && (result.success_ids.length !== 1 || result.success_ids[0] !== id))
      || (result.failed_ids && result.failed_ids.length > 0)) {
      state.serverUnknown = true
      state.error = t('promptInjection.saveFailed'); return
    }
    try {
      const saved = await getPromptInjection(id)
      if (disposed) return
      const decoded = decodeAccountPromptConfig(saved.config)
      if (saved.account_id !== id || !validRevision(saved.revision) || saved.revision !== expectedRevision + 1 || decoded.legacy || fingerprint(decoded.draft) !== fingerprint(snapshot)) throw new Error('Saved configuration mismatch')
      state.baseline = fingerprint(snapshot); state.legacy = null; state.legacyConfirmed = false
      state.serverConfig = copyConfig(saved.config); state.serverRevision = saved.revision; state.serverUnknown = false; state.conflict = false
      state.notice = t('promptInjection.saveSuccess', { account: accountName(id) })
    } catch { if (!disposed) { state.serverUnknown = true; state.error = t('promptInjection.saveUnverified') } }
  } catch (error) {
    if (!disposed) {
      const apiError = error as { code?: string | number; reason?: string }
      if (apiError?.reason === 'PROMPT_INJECTION_CONFLICT' || apiError?.code === 'PROMPT_INJECTION_CONFLICT') {
        state.conflict = true
        state.serverUnknown = true
        state.error = t('promptInjection.externalChange')
      } else {
        state.serverUnknown = submitted
        state.error = t('promptInjection.saveFailed')
      }
    }
  }
  finally { if (!disposed) saving.value = false }
}
onMounted(() => {
  void loadAccounts()
  void getGroups().then(data => { if (!disposed) groups.value = data }).catch(() => { if (!disposed) groupsError.value = true })
})
onBeforeUnmount(() => {
  disposed = true; accountsRevision++; selectionRevision++; modelsRevision++
  accountsController?.abort(); configController?.abort(); modelsController?.abort()
  editors.value.clear(); pendingImport.value = null
})
</script>

<style scoped>
.account-row { transition: background-color 120ms ease; }
.account-row:hover { background: color-mix(in srgb, var(--ui-primary) 6%, transparent); }
.account-row-active { background: color-mix(in srgb, var(--ui-primary) 10%, transparent); box-shadow: inset 3px 0 var(--ui-primary); }
.account-row:focus-visible { outline: 2px solid var(--ui-primary); outline-offset: -2px; }
.prompt-injection-page :deep(input[type='checkbox']) { accent-color: var(--ui-primary); }
.prompt-injection-page :deep(.text-primary-600) { color: var(--ui-primary); }
.prompt-injection-page :deep(.text-gray-500) { color: var(--signal-muted); }
.prompt-injection-page :deep(.input),
.prompt-injection-page :deep(.btn),
.prompt-injection-page :deep(.select-trigger) { border-radius: var(--ui-radius, .375rem); }
@media (max-width: 639px) {
  .prompt-injection-page :deep(input:not([type='checkbox'])),
  .prompt-injection-page :deep(select),
  .prompt-injection-page :deep(textarea),
  .prompt-injection-page :deep(.select-trigger) { font-size: 16px; }
}
@media (prefers-reduced-motion: reduce) { .account-row { transition: none; } }
</style>
