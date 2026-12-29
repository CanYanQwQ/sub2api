<template>
  <BaseDialog
    :show="show"
    :title="t('admin.usageConversation.title')"
    width="wide"
    content-class="usage-conversation-dialog"
    body-class="usage-conversation-body"
    @close="close"
  >
    <p class="mb-5 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.usageConversation.scope') }}</p>
    <div v-if="loading" class="flex min-h-48 items-center justify-center gap-3 text-sm text-gray-500" role="status">
      <span class="h-5 w-5 animate-spin rounded-full border-2 border-primary-500/20 border-t-primary-500" aria-hidden="true"></span>
      {{ t('common.loading') }}
    </div>
    <div v-else-if="error" class="py-12 text-center" role="alert">
      <p class="mb-4 text-sm text-rose-600 dark:text-rose-300">{{ error }}</p>
      <button type="button" class="btn btn-secondary" data-testid="conversation-retry" @click="load">{{ t('common.retry') }}</button>
    </div>
    <div v-else-if="!conversation?.available" class="py-12 text-center text-sm" role="status" data-testid="conversation-empty">
      <Icon name="chat" size="xl" class="mx-auto mb-4 text-gray-300 dark:text-gray-600" aria-hidden="true" />
      <p class="font-medium text-gray-700 dark:text-gray-200">{{ deleted || conversation?.reason === 'deleted' ? t('admin.usageConversation.deleted') : t(conversation?.reason === 'expired' ? 'admin.usageConversation.expired' : 'admin.usageConversation.notRecorded') }}</p>
      <p v-if="!deleted && conversation?.reason !== 'deleted'" class="mx-auto mt-2 max-w-md leading-6 text-gray-500 dark:text-gray-400">{{ t(conversation?.reason === 'expired' ? 'admin.usageConversation.expiredHint' : 'admin.usageConversation.notRecordedHint') }}</p>
    </div>
    <div v-else class="space-y-6" data-testid="conversation-messages">
      <p v-if="isLegacy" class="text-xs leading-5 text-gray-500 dark:text-gray-400" role="status" data-testid="conversation-legacy">{{ t('admin.usageConversation.legacyHint') }}</p>
      <div class="flex justify-start">
        <div class="conversation-bubble max-w-[92%] sm:max-w-[85%]">
          <p class="mb-2 text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.usageConversation.question') }}</p>
          <div class="rounded-2xl rounded-tl-sm bg-gray-100 px-4 py-3 text-sm leading-7 text-gray-900 dark:bg-dark-700 dark:text-gray-100">
            <p class="whitespace-pre-wrap [overflow-wrap:anywhere]" data-testid="conversation-question">{{ question || t('admin.usageConversation.noQuestion') }}</p>
            <p v-if="conversation.question_has_attachments" class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.usageConversation.attachment') }}</p>
          </div>
        </div>
      </div>
      <div class="flex justify-end">
        <div class="conversation-bubble max-w-[92%] sm:max-w-[85%]">
          <p class="mb-2 text-right text-xs font-medium text-primary-700 dark:text-primary-300">{{ t('admin.usageConversation.answer') }}</p>
          <div class="rounded-2xl rounded-tr-sm bg-primary-50 px-4 py-3 text-sm leading-7 text-gray-900 dark:bg-primary-900/25 dark:text-gray-100">
            <!-- The only HTML sink accepts the strict allow-list renderer. -->
            <div v-if="answer" class="conversation-markdown" data-testid="conversation-answer" v-html="answerHTML"></div>
            <p v-else class="text-gray-500 dark:text-gray-400">{{ t('admin.usageConversation.noAnswer') }}</p>
            <p v-if="!isLegacy && conversation.answer_has_attachments" class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.usageConversation.attachment') }}</p>
          </div>
        </div>
      </div>
      <div v-if="!conversation.complete || isTruncated" class="flex flex-wrap justify-center gap-2 text-xs text-amber-700 dark:text-amber-300" role="status">
        <span v-if="!conversation.complete" class="rounded-full bg-amber-50 px-3 py-1 dark:bg-amber-900/20">{{ t('admin.usageConversation.partial') }}</span>
        <span v-if="isTruncated" class="rounded-full bg-amber-50 px-3 py-1 dark:bg-amber-900/20">{{ t('admin.usageConversation.truncated') }}</span>
      </div>
      <p v-if="conversation.expires_at" class="text-center text-xs text-gray-400">{{ t('admin.usageConversation.expires', { time: formatDateTime(conversation.expires_at) }) }}</p>
    </div>
    <template #footer>
      <div v-if="confirmDelete" class="w-full space-y-3">
        <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">{{ t('admin.usageConversation.deleteConfirm') }}</p>
        <p v-if="deleteError" class="text-sm text-rose-600 dark:text-rose-300" role="alert">{{ deleteError }}</p>
        <div class="flex justify-end gap-3">
          <button type="button" class="btn btn-secondary" :disabled="deleting" @click="confirmDelete = false">{{ t('common.cancel') }}</button>
          <button type="button" class="btn btn-danger" data-testid="conversation-delete-confirm" :disabled="deleting" @click="remove">{{ deleting ? t('common.loading') : t('admin.usageConversation.delete') }}</button>
        </div>
      </div>
      <div v-else class="flex w-full items-center justify-between gap-3">
        <button v-if="conversation?.available && !loading && !error" type="button" class="btn btn-ghost text-rose-600 dark:text-rose-300" data-testid="conversation-delete" @click="confirmDelete = true">{{ t('admin.usageConversation.delete') }}</button>
        <span v-else></span>
        <button type="button" class="btn btn-secondary" @click="close">{{ t('common.close') }}</button>
      </div>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { isStepUpCancelled, StepUpCancelledError, useStepUp } from '@/composables/useStepUp'
import { deleteUsageConversation, getUsageConversation, type UsageConversation } from '@/api/admin/usageConversations'
import { MAX_CONVERSATION_RENDER_CHARS, renderConversationMarkdown } from '@/utils/conversationMarkdown'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{ show: boolean; usageId: number | null }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const stepUp = useStepUp()
const conversation = ref<UsageConversation | null>(null)
const loading = ref(false)
const error = ref('')
const deleted = ref(false)
const confirmDelete = ref(false)
const deleting = ref(false)
const deleteError = ref('')
let requestSequence = 0
let controller: AbortController | null = null
const question = computed(() => (conversation.value?.question ?? '').slice(0, MAX_CONVERSATION_RENDER_CHARS))
const isLegacy = computed(() => conversation.value?.extraction_version !== 1)
const answer = computed(() => isLegacy.value ? '' : (conversation.value?.answer ?? '').slice(0, MAX_CONVERSATION_RENDER_CHARS))
const answerHTML = computed(() => renderConversationMarkdown(answer.value))
const isTruncated = computed(() => !!conversation.value?.truncated ||
  (conversation.value?.question?.length ?? 0) > MAX_CONVERSATION_RENDER_CHARS ||
  (conversation.value?.answer?.length ?? 0) > MAX_CONVERSATION_RENDER_CHARS)

function clearRequest() {
  requestSequence++
  controller?.abort()
  controller = null
  stepUp.onCancel()
}

async function load() {
  clearRequest()
  conversation.value = null
  error.value = ''
  deleteError.value = ''
  deleted.value = false
  confirmDelete.value = false
  deleting.value = false
  if (!props.show || !props.usageId) return
  const sequence = requestSequence
  controller = new AbortController()
  loading.value = true
  try {
    const result = await getUsageConversation(props.usageId, controller.signal)
    if (sequence === requestSequence) conversation.value = result
  } catch {
    if (sequence === requestSequence) error.value = t('admin.usageConversation.loadFailed')
  } finally {
    if (sequence === requestSequence) loading.value = false
  }
}

async function remove() {
  if (!props.usageId || !props.show || deleting.value) return
  const id = props.usageId
  const sequence = requestSequence
  const signal = controller?.signal
  const ensureCurrent = () => {
    if (sequence !== requestSequence || !props.show || props.usageId !== id || !signal || signal.aborted) throw new StepUpCancelledError()
  }
  deleting.value = true
  deleteError.value = ''
  try {
    await stepUp.run(async () => {
      ensureCurrent()
      try {
        await deleteUsageConversation(id, signal)
        ensureCurrent()
      } catch (failure) {
        ensureCurrent()
        throw failure
      }
    })
    if (sequence !== requestSequence) return
    const result = await getUsageConversation(id, signal)
    if (sequence !== requestSequence) return
    if (result.available) throw new Error('conversation deletion not confirmed')
    conversation.value = result
    confirmDelete.value = false
    deleted.value = true
  } catch (failure) {
    if (sequence === requestSequence && !isStepUpCancelled(failure)) {
      const status = (failure as { status?: number } | null)?.status
      if (status === 401 || status === 403) {
        conversation.value = null
        confirmDelete.value = false
        error.value = t('admin.usageConversation.loadFailed')
      } else {
        deleteError.value = t('admin.usageConversation.deleteFailed')
      }
    }
  } finally {
    if (sequence === requestSequence) deleting.value = false
  }
}

function close() {
  clearRequest()
  conversation.value = null
  emit('close')
}

watch(() => [props.show, props.usageId], () => { void load() }, { immediate: true })
onUnmounted(() => {
  clearRequest()
  conversation.value = null
})
</script>

<style>
.usage-conversation-dialog { height: min(80dvh, 850px); }
.usage-conversation-body { min-height: 0; }
@media (max-width: 639px) {
  .usage-conversation-dialog { width: 100%; height: calc(100dvh - 1rem); max-height: calc(100dvh - 1rem); }
}
</style>

<style scoped>
.conversation-bubble { min-width: 0; }
.conversation-markdown { overflow-wrap: anywhere; }
.conversation-markdown :deep(> :first-child) { margin-top: 0; }
.conversation-markdown :deep(> :last-child) { margin-bottom: 0; }
.conversation-markdown :deep(p),
.conversation-markdown :deep(ul),
.conversation-markdown :deep(ol),
.conversation-markdown :deep(blockquote),
.conversation-markdown :deep(pre),
.conversation-markdown :deep(table) { margin: .75rem 0; }
.conversation-markdown :deep(h1),
.conversation-markdown :deep(h2),
.conversation-markdown :deep(h3),
.conversation-markdown :deep(h4),
.conversation-markdown :deep(h5),
.conversation-markdown :deep(h6) { margin: 1rem 0 .5rem; font-size: 1.05em; font-weight: 600; line-height: 1.6; }
.conversation-markdown :deep(ul) { list-style: disc; padding-left: 1.5rem; }
.conversation-markdown :deep(ol) { list-style: decimal; padding-left: 1.5rem; }
.conversation-markdown :deep(pre) { max-width: 100%; overflow-x: auto; border-radius: .6rem; padding: .75rem 1rem; background: rgb(15 23 42); color: rgb(226 232 240); line-height: 1.6; }
.conversation-markdown :deep(code) { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: .875em; }
.conversation-markdown :deep(:not(pre) > code) { border-radius: .25rem; background: rgb(127 127 127 / .13); padding: .1rem .3rem; }
.conversation-markdown :deep(blockquote) { border-left: 3px solid rgb(127 127 127 / .3); padding-left: .8rem; opacity: .85; }
.conversation-markdown :deep(table) { display: block; max-width: 100%; overflow-x: auto; border-collapse: collapse; }
.conversation-markdown :deep(th),
.conversation-markdown :deep(td) { border: 1px solid rgb(127 127 127 / .25); padding: .4rem .65rem; text-align: left; }
.conversation-markdown :deep(a[href]) { color: inherit; font-weight: 500; text-decoration: underline; text-underline-offset: 3px; }
.conversation-markdown :deep(hr) { margin: 1rem 0; border-color: rgb(127 127 127 / .25); }
</style>
