<template>
  <div class="inline-flex items-center gap-1.5">
    <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.usageConversations" :user-id="userId" />
    <button type="button" class="btn btn-secondary" data-testid="conversation-settings-open" @click="open">
      <Icon name="chat" size="sm" class="mr-1.5" />
      {{ t('admin.usageConversation.settings') }}
    </button>
  </div>
  <BaseDialog :show="show" :title="t('admin.usageConversation.settings')" @close="close">
    <p class="mb-6 text-sm leading-7 text-gray-600 dark:text-gray-300">{{ t('admin.usageConversation.settingsHint') }}</p>
    <p v-if="error" class="mb-4 text-sm text-rose-600 dark:text-rose-300" role="alert">{{ error }}</p>
    <div class="flex items-center justify-between gap-4">
      <span class="text-sm font-medium text-gray-800 dark:text-gray-100">{{ loading ? t('common.loading') : t(settings?.enabled ? 'admin.usageConversation.settingsOn' : 'admin.usageConversation.settingsOff') }}</span>
      <Toggle :model-value="settings?.enabled ?? false" :disabled="loading || saving || !settings" :aria-label="t('admin.usageConversation.settings')" @update:model-value="save" />
    </div>
    <p v-if="saved" class="mt-4 text-sm text-primary-600 dark:text-primary-300" role="status">{{ t('admin.usageConversation.saved') }}</p>
    <button v-if="!settings && !loading" type="button" class="btn btn-secondary mt-4" @click="load">{{ t('common.retry') }}</button>
    <template #footer><button type="button" class="btn btn-secondary" @click="close">{{ t('common.close') }}</button></template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getConversationSettings, updateConversationSettings, type UsageConversationSettings } from '@/api/admin/usageConversations'
import { isStepUpCancelled, StepUpCancelledError, useStepUp } from '@/composables/useStepUp'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId?: number }>()
const { t } = useI18n()
const stepUp = useStepUp()
const show = ref(false)
const settings = ref<UsageConversationSettings | null>(null)
const loading = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')
let sequence = 0
let controller: AbortController | null = null

async function load() {
  controller?.abort()
  controller = new AbortController()
  const current = ++sequence
  settings.value = null
  error.value = ''
  loading.value = true
  try {
    const result = await getConversationSettings(controller.signal)
    if (current === sequence) settings.value = result
  } catch {
    if (current === sequence) error.value = t('admin.usageConversation.settingsFailed')
  } finally {
    if (current === sequence) loading.value = false
  }
}

function open() {
  show.value = true
  saved.value = false
  void load()
}

async function save(enabled: boolean) {
  if (!settings.value || saving.value) return
  const current = sequence
  const signal = controller?.signal
  const ensureCurrent = () => {
    if (current !== sequence || !show.value || !signal || signal.aborted) throw new StepUpCancelledError()
  }
  saving.value = true
  saved.value = false
  error.value = ''
  try {
    await stepUp.run(async () => {
      ensureCurrent()
      try {
        const result = await updateConversationSettings(enabled, signal)
        ensureCurrent()
        return result
      } catch (failure) {
        // A delayed step-up response cannot resurrect a closed operation.
        ensureCurrent()
        throw failure
      }
    })
    if (current !== sequence) return
    const result = await getConversationSettings(controller?.signal)
    if (current !== sequence) return
    settings.value = result
    if (result.enabled !== enabled) throw new Error('recording setting not confirmed')
    saved.value = true
  } catch (failure) {
    if (current === sequence && !isStepUpCancelled(failure)) error.value = t('admin.usageConversation.saveFailed')
  } finally {
    if (current === sequence) saving.value = false
  }
}

function close() {
  ++sequence
  controller?.abort()
  controller = null
  stepUp.onCancel()
  saving.value = false
  show.value = false
}

onUnmounted(close)
</script>
