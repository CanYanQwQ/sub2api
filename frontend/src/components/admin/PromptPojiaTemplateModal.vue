<template>
  <div v-if="open" class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" role="dialog" aria-modal="true" :aria-label="t('promptInjection.poemiaModalTitle')" data-testid="poemia-template-modal">
    <div class="card flex max-h-full w-full max-w-3xl flex-col gap-3 overflow-y-auto p-4 sm:p-5">
      <div class="flex items-center justify-between gap-2">
        <h2 class="font-semibold">{{ t('promptInjection.poemiaModalTitle') }}</h2>
        <button type="button" class="btn btn-secondary px-2 py-1 text-sm" :disabled="saving" data-testid="poemia-modal-close" @click="close">{{ t('promptInjection.cancel') }}</button>
      </div>
      <p class="text-xs text-gray-500">{{ t('promptInjection.poemiaModalHint') }}</p>
      <p v-if="template.isDefault" class="text-xs text-amber-700 dark:text-amber-400" data-testid="poemia-default-hint">{{ t('promptInjection.poemiaDefaultHint') }}</p>
      <p v-if="error || localError" role="alert" class="text-sm text-red-600 dark:text-red-400" data-testid="poemia-modal-error">{{ error || localError }}</p>
      <label class="block text-sm font-medium" for="poemia-system">{{ t('promptInjection.poemiaLayerSystemLabel') }}</label>
      <textarea id="poemia-system" v-model="system" class="input min-h-40 w-full font-mono text-sm" rows="8" data-testid="poemia-system" @input="clearError" />
      <p class="text-xs text-gray-500" data-testid="poemia-system-size">{{ t('promptInjection.poemiaBytes', { size: systemBytes }) }}</p>
      <label class="block text-sm font-medium" for="poemia-tail">{{ t('promptInjection.poemiaLayerTailLabel') }}</label>
      <textarea id="poemia-tail" v-model="tail" class="input min-h-24 w-full font-mono text-sm" rows="5" data-testid="poemia-tail" @input="clearError" />
      <p class="text-xs text-gray-500" data-testid="poemia-tail-size">{{ t('promptInjection.poemiaBytes', { size: tailBytes }) }}</p>
      <label class="block text-sm font-medium" for="poemia-anchor">{{ t('promptInjection.poemiaLayerAnchorLabel') }}</label>
      <textarea id="poemia-anchor" v-model="anchor" class="input min-h-24 w-full font-mono text-sm" rows="5" data-testid="poemia-anchor" @input="clearError" />
      <p class="text-xs text-gray-500" data-testid="poemia-anchor-size">{{ t('promptInjection.poemiaBytes', { size: anchorBytes }) }}</p>
      <div class="flex flex-wrap items-center justify-end gap-2 border-t border-gray-200 pt-3 dark:border-dark-700">
        <button type="button" class="btn btn-primary" :disabled="saving" data-testid="poemia-modal-save" @click="submit">{{ t(saving ? 'promptInjection.saving' : 'promptInjection.saveTemplate') }}</button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PromptPojiaTemplate } from '@/api/admin/promptInjection'

const props = defineProps<{ open: boolean; template: PromptPojiaTemplate; saving: boolean; error: string }>()
const emit = defineEmits<{ (event: 'close'): void; (event: 'save', template: PromptPojiaTemplate): void }>()
const { t } = useI18n()
const system = ref(''), tail = ref(''), anchor = ref('')
const localError = ref('')
const encoder = new TextEncoder()
const size = (value: string) => encoder.encode(value).length
const systemBytes = computed(() => size(system.value))
const tailBytes = computed(() => size(tail.value))
const anchorBytes = computed(() => size(anchor.value))
const maxSegmentBytes = 65536

// Re-sync whenever the dialog opens or the master template arrives late from
// the async load, so the textareas never stay stale-empty.
watch([() => props.open, () => props.template], ([open]) => {
  if (!open) return
  system.value = props.template.system
  tail.value = props.template.tail
  anchor.value = props.template.anchor
})

function clearError() {
  localError.value = ''
}
function close() {
  if (!props.saving) emit('close')
}
function submit() {
  const next = { system: system.value, tail: tail.value, anchor: anchor.value }
  const invalid = [next.system, next.tail, next.anchor].some(text =>
    size(text) > maxSegmentBytes || /<\/?sub2api-system-prompt(?:\s|>)/i.test(text))
  if (invalid) {
    localError.value = t('promptInjection.poemiaInvalidSegment')
    return
  }
  localError.value = ''
  emit('save', next)
}
</script>
