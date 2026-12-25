<template>
  <AppLayout>
    <div class="prompt-injection-page space-y-6">
      <SmartOpsPageHeader :title="t('promptInjection.title')" :description="t('promptInjection.description')">
        <template #badges><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.promptInjection" :user-id="auth.user?.id" /></template>
      </SmartOpsPageHeader>
      <p class="rounded-lg border border-gray-200 bg-gray-50 p-4 text-sm leading-6 text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300">{{ t('promptInjection.scopeHint') }}</p>

      <section class="card p-5">
        <fieldset :disabled="saving" class="min-w-0 space-y-4">
          <QualityAccountSelector
            v-model="selectedIds" v-model:search="search" v-model:group="group" v-model:type="accountType"
            v-model:statuses="statuses" v-model:scope="accountScope"
            :accounts="accounts" :groups="groups" :accounts-loading="accountsLoading" :selecting-accounts="selectingAll"
            :accounts-error="accountsError" :account-page="accountPage" :account-pages="accountPages" :accounts-total="accountsTotal"
            :bulk="false" hide-scope hide-status-filter :disabled-reason="accountDisabledReason"
            :label="t('promptInjection.accounts')" :selection-hint="t('promptInjection.accountHint')" search-id="prompt-injection-account-search"
            @search="loadAccounts" @select-page="selectPage" @select-all="selectAll" @clear="selectedIds = []"
          >
            <template #account-details="{ account }"><span class="ml-1 text-xs text-gray-500">{{ account.platform }} · {{ account.type }}</span></template>
          </QualityAccountSelector>
          <p v-if="groupsError" role="status" class="text-sm text-amber-600 dark:text-amber-400">{{ t('promptInjection.groupsFailed') }}</p>
          <div v-if="selectedIds.length" class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700">
            <p class="text-sm font-medium">{{ t('promptInjection.selectedAccounts') }} ({{ selectedIds.length }})</p>
            <div class="flex max-h-28 flex-wrap gap-2 overflow-auto">
              <button v-for="id in selectedIds" :key="id" type="button" class="btn btn-secondary text-xs" :aria-label="`${t('common.remove')} ${accountName(id)}`" :data-remove-account="id" @click="selectedIds = selectedIds.filter(value => value !== id)">{{ accountName(id) }} ×</button>
            </div>
            <div class="flex flex-wrap items-end gap-3">
              <label class="min-w-0 flex-1 text-sm"><span class="mb-1 block">{{ t('promptInjection.loadFrom') }}</span>
                <select v-model.number="sourceId" class="input w-full" data-testid="config-source"><option v-for="id in selectedIds" :key="id" :value="id">{{ accountName(id) }}</option></select>
              </label>
              <button type="button" class="btn btn-secondary" :disabled="configLoading" data-testid="reload-config" @click="loadConfig(sourceId)">{{ t(configLoading ? 'promptInjection.loading' : 'promptInjection.load') }}</button>
            </div>
          </div>
        </fieldset>
      </section>

      <p v-if="!selectedIds.length" class="py-5 text-center text-gray-500">{{ t('promptInjection.chooseAccounts') }}</p>
      <template v-else>
        <p v-if="configLoading" role="status" class="text-sm text-gray-500">{{ t('promptInjection.loading') }}</p>
        <p v-if="configError" role="alert" class="text-sm text-red-600 dark:text-red-400" data-testid="config-error">{{ configError }}</p>
        <form class="space-y-6" @submit.prevent="save">
          <fieldset :disabled="saving || configLoading || !!configError" class="min-w-0 space-y-6">
            <section class="card space-y-4 p-5">
              <p class="text-sm text-gray-500" data-testid="draft-source">{{ loadedFrom ? t('promptInjection.sourceAccount', { account: accountName(loadedFrom) }) : t('promptInjection.newDraft') }}</p>
              <div class="flex items-center justify-between gap-4">
                <div><label for="prompt-injection-enabled" class="font-medium">{{ t('promptInjection.enabled') }}</label><p class="mt-1 text-sm text-gray-500">{{ t('promptInjection.enabledHint') }}</p></div>
                <Toggle id="prompt-injection-enabled" v-model="draft.enabled" :aria-label="t('promptInjection.enabled')" data-testid="config-enabled" />
              </div>
            </section>

            <section class="card space-y-4 p-5">
              <div class="flex flex-wrap items-center justify-between gap-3"><h2 class="text-lg font-semibold">{{ t('promptInjection.modelRules') }}</h2><button type="button" class="btn btn-secondary" :disabled="modelsLoading" data-testid="refresh-models" @click="loadModels">{{ t(modelsLoading ? 'promptInjection.loading' : 'promptInjection.refreshModels') }}</button></div>
              <p class="text-sm text-gray-500">{{ t('promptInjection.modelCatalogHint') }}</p>
              <ul v-if="modelWarnings.length" class="space-y-1 text-sm text-amber-700 dark:text-amber-400" role="status" data-testid="model-warnings"><li v-for="warning in modelWarnings" :key="warning">{{ warning }}</li></ul>
              <details v-if="modelSources.length" class="text-xs text-gray-500"><summary class="cursor-pointer">{{ t('promptInjection.discovery') }}</summary><p v-for="source in modelSources" :key="source" class="mt-1">{{ source }}</p></details>
              <div class="flex flex-wrap items-end gap-3">
                <label class="min-w-0 flex-[1_1_20rem] text-sm"><span class="mb-1 block">{{ t('promptInjection.models') }}</span><Select v-model="newModel" :options="modelOptions" searchable creatable :aria-label="t('promptInjection.models')" data-testid="model-picker" /></label>
                <button type="button" class="btn btn-secondary" :disabled="!newModel.trim()" data-testid="add-model" @click="addModel">{{ t('promptInjection.addModel') }}</button>
              </div>
              <label class="block text-sm"><span class="mb-1 block">{{ t('promptInjection.manualModel') }}</span><input v-model="newModel" type="text" class="input w-full font-mono" autocomplete="off" data-testid="manual-model" @keydown.enter.prevent="addModel" /></label>
              <p v-if="selectedAliases.length" class="break-words text-xs text-gray-500">{{ t('promptInjection.aliases', { aliases: selectedAliases.join(', ') }) }}</p>
              <p v-if="modelError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ modelError }}</p>
              <p class="text-sm leading-6 text-gray-500">{{ t('promptInjection.modelHint') }}</p>
              <p v-if="!Object.keys(draft.models).length" class="text-sm text-gray-500">{{ t('promptInjection.noModelRules') }}</p>
            </section>

            <section v-for="row in ruleRows" :key="row.key" class="card space-y-4 p-5" :data-rule="row.key">
              <div class="flex flex-wrap items-start justify-between gap-3">
                <div class="min-w-0"><h2 class="break-all text-lg font-semibold">{{ row.model || t('promptInjection.defaultRule') }}</h2><p class="mt-1 text-sm text-gray-500">{{ t(row.model ? 'promptInjection.modelHint' : 'promptInjection.defaultHint') }}</p><p v-if="row.model && modelCatalog.get(row.model)?.aliases.size" class="mt-1 break-words text-xs text-gray-500">{{ t('promptInjection.aliases', { aliases: [...modelCatalog.get(row.model)!.aliases].join(', ') }) }}</p></div>
                <button v-if="row.model" type="button" class="btn btn-secondary" :aria-label="`${t('promptInjection.remove')} ${row.model}`" data-testid="remove-rule" @click="delete draft.models[row.model]">{{ t('promptInjection.remove') }}</button>
              </div>
              <div class="flex flex-wrap items-center justify-between gap-4">
                <label class="flex items-center gap-3 text-sm"><Toggle v-model="row.rule.enabled" :aria-label="t('promptInjection.ruleEnabled')" data-testid="rule-enabled" />{{ t('promptInjection.ruleEnabled') }}</label>
                <label class="flex items-center gap-2 whitespace-nowrap text-sm">{{ t('promptInjection.position') }}<select v-model="row.rule.position" class="input w-auto" data-testid="rule-position"><option value="prepend">{{ t('promptInjection.prepend') }}</option><option value="append">{{ t('promptInjection.append') }}</option></select></label>
              </div>
              <label class="block text-sm"><span class="mb-2 block font-medium">{{ t('promptInjection.prompt') }}</span><textarea v-model="row.rule.prompt" class="input min-h-32 w-full font-mono" rows="5" :placeholder="t('promptInjection.promptPlaceholder')" data-testid="rule-prompt" /></label>
              <details class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800" open>
                <summary class="cursor-pointer font-medium">{{ t('promptInjection.preview') }}</summary>
                <p v-if="!draft.enabled" class="mt-2 text-xs text-gray-500">{{ t('promptInjection.globallyDisabled') }}</p>
                <ol v-if="row.rule.enabled" class="mt-3 list-inside list-decimal space-y-2" data-testid="rule-preview"><li v-for="(text, index) in preview(row.rule)" :key="index" class="whitespace-pre-wrap break-words">{{ text }}</li></ol>
                <p v-else class="mt-2 text-gray-500" data-testid="rule-disabled">{{ t(row.model ? 'promptInjection.noFallback' : 'promptInjection.noInjection') }}</p>
              </details>
            </section>
          </fieldset>

          <section class="card space-y-3 p-5">
            <p class="text-sm leading-6 text-gray-600 dark:text-gray-300" data-testid="batch-warning">{{ t('promptInjection.batchHint', { count: selectedIds.length }) }}</p>
            <p v-if="saveError" role="alert" class="text-sm text-red-600 dark:text-red-400" data-testid="save-error">{{ saveError }}</p>
            <p v-if="saveNotice" role="status" class="text-sm text-emerald-700 dark:text-emerald-400" data-testid="save-notice">{{ saveNotice }}</p>
            <ul v-if="saveFailures.length" class="space-y-1 text-sm text-red-600 dark:text-red-400" data-testid="save-failures"><li v-for="failure in saveFailures" :key="failure">{{ failure }}</li></ul>
            <button type="submit" class="btn btn-primary" :disabled="saving || selectingAll || configLoading || !!configError || !selectedIds.length" data-testid="save-config">{{ t(saving ? 'promptInjection.saving' : 'promptInjection.save') }}</button>
          </section>
        </form>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsPageHeader from '@/components/admin/operations/SmartOpsPageHeader.vue'
import QualityAccountSelector from '@/components/admin/operations/QualityAccountSelector.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { list as listAccounts } from '@/api/admin/accounts'
import { getAll as getGroups } from '@/api/admin/groups'
import { getPromptInjection, getPromptInjectionModels, savePromptInjection, type PromptInjectionConfig, type PromptInjectionRule } from '@/api/admin/promptInjection'
import type { AccountListItem } from '@/types'

const { t } = useI18n()
const auth = useAuthStore()
const emptyRule = (): PromptInjectionRule => ({ enabled: false, position: 'prepend', prompt: '' })
type Draft = Required<PromptInjectionConfig>
const emptyDraft = (): Draft => ({ enabled: false, default: emptyRule(), models: {} })
const draft = ref<Draft>(emptyDraft())
const selectedIds = ref<number[]>([]), sourceId = ref(0), loadedFrom = ref<number | null>(null)
const search = ref(''), group = ref(''), accountType = ref(''), statuses = ref<string[]>([]), accountScope = ref<'all' | 'manual'>('manual')
const accounts = ref<AccountListItem[]>([]), groups = ref<Array<{ id: number; name: string }>>([])
const accountNames = ref(new Map<number, string>())
const accountPage = ref(1), accountPages = ref(1), accountsTotal = ref(0)
const accountsLoading = ref(false), selectingAll = ref(false), groupsError = ref(false), accountsError = ref('')
const configLoading = ref(false), configError = ref(''), saving = ref(false), saveError = ref(''), saveNotice = ref(''), saveFailures = ref<string[]>([])
const modelsLoading = ref(false), modelWarnings = ref<string[]>([]), modelSources = ref<string[]>([]), modelError = ref(''), newModel = ref('')
const modelCatalog = ref(new Map<string, { accounts: Set<number>; aliases: Set<string> }>())
let accountRevision = 0, configRevision = 0, modelRevision = 0, disposed = false
let accountsController: AbortController | undefined, configController: AbortController | undefined, modelsController: AbortController | undefined
const accountName = (id: number) => `${accountNames.value.get(id) || ''} #${id}`.trim()
const filters = () => ({ search: search.value.trim(), group: group.value, type: accountType.value, lite: 'true' })
const accountDisabledReason = (account: AccountListItem) => selectedIds.value.length >= 1000 && !selectedIds.value.includes(account.id) ? t('promptInjection.accountLimit') : ''
const ruleRows = computed(() => [
  { key: 'default', model: '', rule: draft.value.default },
  ...Object.entries(draft.value.models).map(([model, rule]) => ({ key: `model:${model}`, model, rule }))
])
const modelOptions = computed(() => [...modelCatalog.value].sort(([a], [b]) => a.localeCompare(b)).map(([id, entry]) => ({ value: id, label: t('promptInjection.modelCoverage', { model: id, count: entry.accounts.size }) })))
const selectedAliases = computed(() => [...(modelCatalog.value.get(newModel.value.trim())?.aliases || [])])

function rememberAccounts(items: AccountListItem[]) {
  for (const account of items) accountNames.value.set(account.id, account.name)
}
async function loadAccounts(page = 1) {
  const revision = ++accountRevision
  accountsController?.abort()
  accountsController = new AbortController()
  accountsLoading.value = true; selectingAll.value = false; accountsError.value = ''
  try {
    const data = await listAccounts(page, 50, filters(), { signal: accountsController.signal })
    if (revision !== accountRevision) return
    accounts.value = data.items; accountPage.value = data.page; accountPages.value = Math.max(1, data.pages); accountsTotal.value = data.total
    rememberAccounts(data.items)
  } catch { if (revision === accountRevision) accountsError.value = t('promptInjection.accountsFailed') }
  finally { if (revision === accountRevision) accountsLoading.value = false }
}
function selectPage() {
  selectedIds.value = [...new Set([...selectedIds.value, ...accounts.value.map(account => account.id)])].slice(0, 1000)
}
async function selectAll() {
  const revision = ++accountRevision, ids = new Set(selectedIds.value), params = filters()
  accountsController?.abort(); accountsController = new AbortController()
  selectingAll.value = true; accountsLoading.value = false; accountsError.value = ''
  try {
    for (let page = 1; ; page++) {
      const data = await listAccounts(page, 100, params, { signal: accountsController.signal })
      if (revision !== accountRevision) return
      rememberAccounts(data.items)
      for (const account of data.items) ids.add(account.id)
      if (ids.size > 1000) { accountsError.value = t('promptInjection.accountLimit'); return }
      if (page >= data.pages) break
    }
    selectingAll.value = false
    selectedIds.value = [...ids]
  } catch { if (revision === accountRevision) accountsError.value = t('promptInjection.accountsFailed') }
  finally { if (revision === accountRevision) selectingAll.value = false }
}
async function loadConfig(id: number) {
  const revision = ++configRevision
  configController?.abort(); configController = new AbortController()
  configLoading.value = true; configError.value = ''; saveNotice.value = ''; saveError.value = ''; saveFailures.value = []
  try {
    const data = await getPromptInjection(id, configController.signal)
    if (revision !== configRevision || !selectedIds.value.includes(id)) return
    const normalizeRule = (rule: PromptInjectionRule): PromptInjectionRule => ({ enabled: rule.enabled, position: rule.position === 'append' ? 'append' : 'prepend', prompt: rule.prompt })
    draft.value = {
      enabled: data.config.enabled,
      default: data.config.default ? normalizeRule(data.config.default) : emptyRule(),
      models: Object.fromEntries(Object.entries(data.config.models ?? {}).map(([model, rule]) => [model, normalizeRule(rule)]))
    }
    loadedFrom.value = id
  } catch { if (revision === configRevision) configError.value = t('promptInjection.loadFailed') }
  finally { if (revision === configRevision) configLoading.value = false }
}
async function loadModels() {
  const revision = ++modelRevision, ids = [...selectedIds.value]
  modelsController?.abort(); modelsController = new AbortController()
  const signal = modelsController.signal
  modelsLoading.value = true; modelWarnings.value = []; modelSources.value = []; modelCatalog.value = new Map()
  const catalog = new Map<string, { accounts: Set<number>; aliases: Set<string> }>(), warnings: string[] = [], sources: string[] = []
  let next = 0
  await Promise.all(Array.from({ length: Math.min(4, ids.length) }, async () => {
    while (next < ids.length && revision === modelRevision) {
      const id = ids[next++]
      try {
        const data = await getPromptInjectionModels(id, signal)
        if (revision !== modelRevision) return
        for (const model of data.models) {
          const entry = catalog.get(model.id) ?? { accounts: new Set<number>(), aliases: new Set<string>() }
          entry.accounts.add(id)
          for (const alias of model.aliases ?? []) entry.aliases.add(alias)
          catalog.set(model.id, entry)
        }
        sources.push(`${accountName(id)}: ${data.source}`)
        for (const warning of data.warnings ?? []) warnings.push(`${accountName(id)}: ${warning}`)
      } catch { if (revision === modelRevision) warnings.push(t('promptInjection.discoveryFailed', { account: accountName(id) })) }
    }
  }))
  if (revision !== modelRevision) return
  modelCatalog.value = catalog; modelWarnings.value = warnings; modelSources.value = sources; modelsLoading.value = false
}
function addModel() {
  const model = newModel.value.trim()
  modelError.value = ''
  if (!model || new TextEncoder().encode(model).length > 256) { modelError.value = t('promptInjection.invalidModel'); return }
  if (Object.prototype.hasOwnProperty.call(draft.value.models, model)) { modelError.value = t('promptInjection.duplicateModel'); return }
  if (Object.keys(draft.value.models).length >= 256) { modelError.value = t('promptInjection.configTooLarge'); return }
  draft.value.models = { ...draft.value.models, [model]: emptyRule() }
  newModel.value = ''
}
function preview(rule: PromptInjectionRule) {
  const original = t('promptInjection.original')
  return rule.position === 'prepend' ? [rule.prompt || t('promptInjection.prompt'), original] : [original, rule.prompt || t('promptInjection.prompt')]
}
async function save() {
  if (saving.value || selectingAll.value || configLoading.value || configError.value || !selectedIds.value.length) return
  saveError.value = ''; saveNotice.value = ''; saveFailures.value = []
  const rules = ruleRows.value.map(row => row.rule)
  if (draft.value.enabled && rules.some(rule => rule.enabled && !rule.prompt.trim())) { saveError.value = t('promptInjection.emptyPrompt'); return }
  if (rules.some(rule => /<\/?sub2api-system-prompt(?:\s|>)/i.test(rule.prompt))) { saveError.value = t('promptInjection.reservedMarker'); return }
  const encoder = new TextEncoder()
  if (rules.some(rule => encoder.encode(rule.prompt).length > 65536) || encoder.encode(JSON.stringify(draft.value)).length > 1048576) { saveError.value = t('promptInjection.configTooLarge'); return }
  const ids = [...selectedIds.value], config = JSON.parse(JSON.stringify(draft.value)) as PromptInjectionConfig
  saving.value = true
  try {
    const result = await savePromptInjection(ids, config)
    if (disposed) return
    if (result.failed > 0 || result.success !== ids.length || result.results.some(item => !item.success)) {
      saveError.value = t('promptInjection.savePartial', { success: result.success, failed: Math.max(result.failed, ids.length - result.success) })
      const failed = result.results.filter(item => !item.success)
      saveFailures.value = failed.map(item => `${accountName(item.account_id)}${item.error ? `: ${item.error}` : ''}`)
      if (!failed.length && result.failed_ids?.length) saveFailures.value = [t('promptInjection.failedAccounts', { ids: result.failed_ids.map(accountName).join(', ') })]
    } else { saveNotice.value = t('promptInjection.saveSuccess', { count: result.success }) }
  } catch { if (!disposed) saveError.value = t('promptInjection.saveFailed') }
  finally { if (!disposed) saving.value = false }
}

watch(selectedIds, ids => {
  if (selectingAll.value) {
    accountRevision++; accountsController?.abort(); selectingAll.value = false
  }
  configRevision++; configController?.abort(); configLoading.value = false; configError.value = ''
  saveError.value = ''; saveNotice.value = ''; saveFailures.value = []; modelError.value = ''
  if (!ids.includes(sourceId.value)) sourceId.value = ids[0] ?? 0
  if (ids.length <= 1) { draft.value = emptyDraft(); loadedFrom.value = null }
  if (ids.length === 1) void loadConfig(ids[0])
  void loadModels()
}, { flush: 'sync' })
onMounted(() => {
  void loadAccounts()
  void getGroups().then(data => { if (!disposed) groups.value = data }).catch(() => { if (!disposed) groupsError.value = true })
})
onBeforeUnmount(() => {
  disposed = true; accountRevision++; configRevision++; modelRevision++
  accountsController?.abort(); configController?.abort(); modelsController?.abort()
})
</script>

<style scoped>
.prompt-injection-page :deep(input[type='checkbox']) {
  accent-color: var(--ui-primary);
}

.prompt-injection-page :deep(.text-primary-600) {
  color: var(--ui-primary);
}

.prompt-injection-page :deep(.text-gray-500) {
  color: var(--signal-muted);
}

.prompt-injection-page :deep(.input),
.prompt-injection-page :deep(.btn),
.prompt-injection-page :deep(.select-trigger) {
  border-radius: var(--ui-radius, .375rem);
}

@media (max-width: 639px) {
  .prompt-injection-page :deep(input:not([type='checkbox'])),
  .prompt-injection-page :deep(select),
  .prompt-injection-page :deep(textarea),
  .prompt-injection-page :deep(.select-trigger) {
    font-size: 16px;
  }
}
</style>
