<template>
  <component :is="authStore.isAuthenticated ? AppLayout : 'div'" class="recharge-leaderboard-shell">
    <header v-if="!authStore.isAuthenticated" class="leaderboard-nav">
      <nav class="leaderboard-nav-content" :aria-label="t('rechargeLeaderboard.home')">
        <RouterLink to="/home" class="leaderboard-brand">
          <img :src="siteLogo || '/logo.svg'" :alt="siteName" class="h-9 w-9 shrink-0 object-contain" />
          <span class="truncate text-base font-semibold">{{ siteName }}</span>
        </RouterLink>
        <div class="flex shrink-0 items-center gap-2">
          <button type="button" class="leaderboard-icon-button" :title="t(isDark ? 'rechargeLeaderboard.lightMode' : 'rechargeLeaderboard.darkMode')" :aria-label="t(isDark ? 'rechargeLeaderboard.lightMode' : 'rechargeLeaderboard.darkMode')" @click="toggleTheme">
            <Icon :name="isDark ? 'sun' : 'moon'" size="md" />
          </button>
          <RouterLink :to="{ path: '/login', query: { redirect: '/recharge-leaderboard' } }" class="leaderboard-login">{{ t('rechargeLeaderboard.login') }}</RouterLink>
        </div>
      </nav>
    </header>

    <component :is="authStore.isAuthenticated ? 'section' : 'main'" class="leaderboard-content card" data-testid="recharge-leaderboard" :aria-busy="loading || settingsLoading">
      <div class="leaderboard-heading">
        <div class="min-w-0">
          <h1 class="text-xl font-semibold">{{ t('rechargeLeaderboard.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('rechargeLeaderboard.top') }}</p>
        </div>
        <button v-if="enabled && !serverUnavailable" type="button" class="leaderboard-icon-button shrink-0" :disabled="loading" :title="t('rechargeLeaderboard.refresh')" :aria-label="t('rechargeLeaderboard.refresh')" data-testid="leaderboard-refresh" @click="refresh">
          <Icon name="refresh" size="md" :class="{ 'animate-spin': loading }" />
        </button>
      </div>

      <div v-if="settingsLoading || (loading && !response)" class="leaderboard-loading" role="status" :aria-label="t('rechargeLeaderboard.loading')" data-testid="leaderboard-loading">
        <div class="leaderboard-podium" aria-hidden="true">
          <div v-for="rank in podiumOrder" :key="rank" class="leaderboard-podium-slot" :class="`leaderboard-place-${rank}`">
            <Skeleton variant="circle" :width="rank === 1 ? 72 : 60" :height="rank === 1 ? 72 : 60" />
            <Skeleton width="70%" :height="18" class="mt-4" />
            <Skeleton width="90%" :height="40" class="mt-1" />
            <Skeleton width="85%" :height="22" class="mt-3" />
            <div class="leaderboard-step"><Skeleton :height="'100%'" /></div>
          </div>
        </div>
        <div class="space-y-6 border-t border-gray-200 py-6 dark:border-dark-700" aria-hidden="true">
          <Skeleton v-for="row in 4" :key="row" :height="22" />
        </div>
      </div>

      <div v-else-if="!enabled || serverUnavailable" class="leaderboard-empty" role="status" data-testid="leaderboard-disabled">
        <Icon name="trophy" size="xl" class="text-gray-400 dark:text-dark-500" />
        <h2 class="mt-4 text-base font-semibold">{{ t('rechargeLeaderboard.unavailable') }}</h2>
      </div>

      <template v-else>
        <div v-if="error" class="leaderboard-error" role="alert" data-testid="leaderboard-error">
          <span>{{ t('rechargeLeaderboard.loadError') }}</span>
          <button type="button" class="font-medium underline underline-offset-4" :disabled="loading" @click="refresh">{{ t('rechargeLeaderboard.retry') }}</button>
        </div>

        <template v-if="response">
          <div class="leaderboard-toolbar">
            <div v-if="response.boards.length > 1" class="flex min-w-0 items-center gap-2">
              <label for="leaderboard-currency" class="text-sm text-gray-500 dark:text-dark-400">{{ t('rechargeLeaderboard.currency') }}</label>
              <select id="leaderboard-currency" v-model="selectedCurrency" class="leaderboard-currency" data-testid="leaderboard-currency">
                <option v-for="board in response.boards" :key="board.currency" :value="board.currency">{{ board.currency }}</option>
              </select>
            </div>
            <span v-else-if="activeBoard" class="text-sm font-medium text-gray-600 dark:text-dark-300">{{ activeBoard.currency }}</span>
            <time v-if="updatedTime" :datetime="response.updated_at" class="text-xs text-gray-500 dark:text-dark-400">{{ t('rechargeLeaderboard.updatedAt', { time: updatedTime }) }}</time>
          </div>

          <div v-if="!entries.length" class="leaderboard-empty" role="status" data-testid="leaderboard-empty">
            <Icon name="trophy" size="xl" class="text-gray-400 dark:text-dark-500" />
            <h2 class="mt-4 text-base font-semibold">{{ t('rechargeLeaderboard.empty') }}</h2>
            <p class="mt-2 text-sm text-gray-500 dark:text-dark-400">{{ t('rechargeLeaderboard.emptyDescription') }}</p>
          </div>

          <template v-else>
            <ol class="leaderboard-podium" :aria-label="t('rechargeLeaderboard.title')" data-testid="leaderboard-podium">
              <li v-for="rank in podiumOrder" :key="rank" class="leaderboard-podium-slot" :class="[`leaderboard-place-${rank}`, { 'leaderboard-vacant': !entryAt(rank) }]" :data-rank="rank" :aria-label="t('rechargeLeaderboard.place', { rank })">
                <template v-if="entryAt(rank)">
                  <div class="leaderboard-avatar" aria-hidden="true">
                    <img v-if="avatarSource(entryAt(rank)!)" :key="avatarSource(entryAt(rank)!)" :src="avatarSource(entryAt(rank)!)" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" :data-testid="`leaderboard-avatar-${rank}`" @error="markAvatarFailed(entryAt(rank)!)" />
                    <span v-else class="leaderboard-avatar-initial">{{ avatarInitial(entryAt(rank)!.display_name) }}</span>
                    <span class="leaderboard-rank-medal">{{ rank }}</span>
                  </div>
                  <p class="leaderboard-name" :title="entryAt(rank)!.display_name" :data-testid="`leaderboard-name-${rank}`">{{ entryAt(rank)!.display_name }}</p>
                  <p class="leaderboard-email" :title="entryAt(rank)!.email_hint" :data-testid="`leaderboard-email-${rank}`">{{ entryAt(rank)!.email_hint }}</p>
                  <p class="leaderboard-podium-amount">{{ formatAmount(entryAt(rank)!.amount) }}</p>
                  <span class="text-xs text-gray-500 dark:text-dark-400">{{ activeBoard?.currency }}</span>
                </template>
                <template v-else>
                  <div class="leaderboard-avatar" aria-hidden="true"><Icon name="user" size="lg" /></div>
                  <p class="leaderboard-name text-gray-500 dark:text-dark-400">{{ t('rechargeLeaderboard.vacant') }}</p>
                  <p class="leaderboard-email" aria-hidden="true"></p>
                  <p class="leaderboard-podium-amount text-gray-500 dark:text-dark-400">—</p>
                  <span class="text-xs text-gray-500 dark:text-dark-400">{{ t('rechargeLeaderboard.place', { rank }) }}</span>
                </template>
                <div class="leaderboard-step" aria-hidden="true"><Icon :name="podiumIcons[rank]" size="lg" /></div>
              </li>
            </ol>

            <section v-if="remainingEntries.length" class="leaderboard-rankings" :aria-label="t('rechargeLeaderboard.title')">
              <div class="leaderboard-list-heading" aria-hidden="true"><span>{{ t('rechargeLeaderboard.rank') }}</span><span>{{ t('rechargeLeaderboard.user') }}</span><span class="text-right">{{ t('rechargeLeaderboard.amount') }}</span></div>
              <ol class="divide-y divide-gray-100 dark:divide-dark-800" :start="4">
                <li v-for="entry in remainingEntries" :key="entry.rank" class="leaderboard-list-row" :data-rank="entry.rank">
                  <span class="tabular-nums text-gray-500 dark:text-dark-400">{{ entry.rank }}</span>
                  <span class="leaderboard-list-identity">
                    <span class="leaderboard-list-avatar" aria-hidden="true">
                      <img v-if="avatarSource(entry)" :key="avatarSource(entry)" :src="avatarSource(entry)" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" :data-testid="`leaderboard-avatar-${entry.rank}`" @error="markAvatarFailed(entry)" />
                      <span v-else class="leaderboard-avatar-initial">{{ avatarInitial(entry.display_name) }}</span>
                    </span>
                    <span class="min-w-0">
                      <span class="block truncate" :title="entry.display_name">{{ entry.display_name }}</span>
                      <span class="leaderboard-list-email" :title="entry.email_hint" :data-testid="`leaderboard-email-${entry.rank}`">{{ entry.email_hint }}</span>
                    </span>
                  </span>
                  <span class="leaderboard-list-amount">{{ formatAmount(entry.amount) }}<span class="ml-1 text-xs font-normal text-gray-500 dark:text-dark-400">{{ activeBoard?.currency }}</span></span>
                </li>
              </ol>
            </section>
          </template>
          <p class="mt-6 border-t border-gray-200 pt-4 text-xs leading-5 text-gray-500 dark:border-dark-700 dark:text-dark-400">{{ t('rechargeLeaderboard.accountingNote') }}</p>
        </template>
      </template>
    </component>
  </component>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getRechargeLeaderboard, type RechargeLeaderboardEntry, type RechargeLeaderboardResponse } from '@/api/rechargeLeaderboard'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import Skeleton from '@/components/common/Skeleton.vue'
import { useSiteColorMode } from '@/composables/useSiteTheme'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { sanitizeUrl } from '@/utils/url'

const { t, locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const { isDark, toggle: toggleTheme } = useSiteColorMode()
const enabled = computed(() => appStore.cachedPublicSettings?.recharge_leaderboard_enabled === true)
const siteName = computed(() => appStore.cachedPublicSettings?.site_name || appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.site_logo || '', { allowRelative: true, allowDataUrl: true }))
const response = ref<RechargeLeaderboardResponse | null>(null)
const selectedCurrency = ref('')
const activeBoard = computed(() => response.value?.boards.find(board => board.currency === selectedCurrency.value) ?? response.value?.boards[0])
const entries = computed(() => activeBoard.value?.entries ?? [])
const remainingEntries = computed(() => entries.value.filter(entry => entry.rank > 3))
const podiumOrder = [1, 2, 3] as const
const podiumIcons = { 1: 'trophy', 2: 'badge', 3: 'sparkles' } as const
const failedAvatarUrls = ref(new Set<string>())
const loading = ref(false)
const settingsLoading = ref(!appStore.publicSettingsLoaded)
const error = ref(false)
const serverUnavailable = ref(false)
let requestVersion = 0
let controller: AbortController | undefined
let avatarRecoveryUsed = false
let avatarRecoveryTimer: ReturnType<typeof setTimeout> | undefined

const updatedTime = computed(() => {
  const value = response.value?.updated_at
  if (!value) return ''
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(date)
})

function entryAt(rank: number) {
  return entries.value.find(entry => entry.rank === rank)
}

function avatarInitial(name: string) {
  return Array.from(name.trim())[0]?.toUpperCase() || '•'
}

function avatarSource(entry: RechargeLeaderboardEntry) {
  const url = sanitizeUrl(entry.avatar_url || '', { allowRelative: true })
  if (url && !url.startsWith('/')) {
    const parsed = new URL(url)
    if (parsed.username || parsed.password) return ''
  }
  return failedAvatarUrls.value.has(url) ? '' : url
}

function markAvatarFailed(entry: RechargeLeaderboardEntry) {
  const url = avatarSource(entry)
  if (!url) return
  failedAvatarUrls.value = new Set([...failedAvatarUrls.value, url])
  if (!url.startsWith('/api/v1/payment/recharge-leaderboard/avatars/') || avatarRecoveryUsed || loading.value || !enabled.value || serverUnavailable.value) return
  avatarRecoveryUsed = true
  avatarRecoveryTimer = setTimeout(() => {
    avatarRecoveryTimer = undefined
    if (enabled.value && !serverUnavailable.value && !loading.value) void loadLeaderboard()
  }, 150)
}

function cancelAvatarRecovery() {
  if (avatarRecoveryTimer !== undefined) clearTimeout(avatarRecoveryTimer)
  avatarRecoveryTimer = undefined
}

function formatAmount(amount: string) {
  const match = /^(\d+)(?:\.(\d+))?$/.exec(amount)
  if (!match) return '—'
  const whole = new Intl.NumberFormat(locale.value, { maximumFractionDigits: 0 }).format(BigInt(match[1]))
  const decimal = new Intl.NumberFormat(locale.value).formatToParts(1.1).find(part => part.type === 'decimal')?.value || '.'
  return match[2] === undefined ? whole : `${whole}${decimal}${match[2]}`
}

function refresh() {
  cancelAvatarRecovery()
  avatarRecoveryUsed = false
  return loadLeaderboard()
}

async function loadLeaderboard() {
  if (!enabled.value || serverUnavailable.value) return
  const version = ++requestVersion
  controller?.abort()
  controller = new AbortController()
  loading.value = true
  error.value = false
  try {
    const data = await getRechargeLeaderboard(controller.signal)
    if (version !== requestVersion) return
    failedAvatarUrls.value = new Set()
    response.value = data
    if (!data.boards.some(board => board.currency === selectedCurrency.value)) selectedCurrency.value = data.boards[0]?.currency || ''
  } catch (reason) {
    if (version !== requestVersion) return
    if (reason && typeof reason === 'object' && 'status' in reason && reason.status === 404) {
      response.value = null
      serverUnavailable.value = true
      void appStore.fetchPublicSettings(true).catch(() => undefined)
    } else error.value = true
  } finally {
    if (version === requestVersion) loading.value = false
  }
}

watch(enabled, value => {
  cancelAvatarRecovery()
  requestVersion++
  controller?.abort()
  response.value = null
  error.value = false
  serverUnavailable.value = false
  loading.value = false
  if (value) void loadLeaderboard()
}, { immediate: true })

onMounted(async () => {
  if (!appStore.publicSettingsLoaded) {
    try { await appStore.fetchPublicSettings() } catch { error.value = true } finally { settingsLoading.value = false }
  } else settingsLoading.value = false
})

onBeforeUnmount(() => { cancelAvatarRecovery(); requestVersion++; controller?.abort() })
</script>

<style scoped>
.recharge-leaderboard-shell { min-width: 0; min-height: 100svh; color: var(--signal-text, #111827); background: var(--signal-bg, #f9fafb); letter-spacing: 0; }
.leaderboard-content { width: 100%; margin: 0 auto; padding: 1.5rem; }
.recharge-leaderboard-shell > main.leaderboard-content { width: calc(100% - 3rem); max-width: 72rem; margin: 2rem auto; }
.leaderboard-nav { border-bottom: 1px solid var(--signal-line, #e5e7eb); background: var(--signal-surface, #fff); }
.leaderboard-nav-content { display: flex; max-width: 68rem; margin: 0 auto; align-items: center; justify-content: space-between; gap: 1rem; padding: .75rem 1.5rem; }
.leaderboard-brand { display: flex; min-width: 0; align-items: center; gap: .75rem; }
.leaderboard-heading { display: flex; align-items: center; justify-content: space-between; gap: 1rem; margin-bottom: 1.5rem; }
.leaderboard-heading h1 { letter-spacing: 0; }
.leaderboard-icon-button { display: inline-flex; width: 2.75rem; height: 2.75rem; align-items: center; justify-content: center; color: var(--signal-muted, #6b7280); border: 1px solid var(--signal-line, #e5e7eb); border-radius: calc(var(--ui-radius, .375rem) * 2); background: var(--signal-surface, #fff); }
.leaderboard-icon-button:hover { color: var(--signal-accent, #0f766e); background: rgb(var(--c-primary-50, 240 253 250)); }
.dark .leaderboard-icon-button:hover { background: rgb(var(--c-primary-900, 19 78 74) / .3); }
.leaderboard-icon-button:disabled { cursor: wait; opacity: .6; }
.leaderboard-login { display: inline-flex; min-height: 2.75rem; align-items: center; padding: .5rem 1rem; border-radius: calc(var(--ui-radius, .375rem) * 2); background: var(--signal-command, #0f766e); color: var(--signal-command-text, #fff); font-size: .875rem; font-weight: 600; }
.leaderboard-login:hover { background: var(--signal-command-hover, #115e59); }
.leaderboard-toolbar { display: flex; min-height: 2.75rem; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: .75rem; margin-bottom: .5rem; }
.leaderboard-currency { min-height: 2.75rem; padding: .5rem 2rem .5rem .75rem; border: 1px solid var(--signal-line, #e5e7eb); border-radius: calc(var(--ui-radius, .375rem) * 2); background: var(--signal-surface, #fff); font: inherit; font-size: .875rem; }
.leaderboard-podium { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); align-items: end; gap: 1rem; min-height: 21.5rem; padding: 2rem 1rem 0; }
.leaderboard-podium-slot { display: flex; min-width: 0; flex-direction: column; align-items: center; text-align: center; }
.leaderboard-place-1 { grid-column: 2; grid-row: 1; }
.leaderboard-place-2 { grid-column: 1; grid-row: 1; }
.leaderboard-place-3 { grid-column: 3; grid-row: 1; }
.leaderboard-avatar { position: relative; display: flex; width: 3.75rem; height: 3.75rem; align-items: center; justify-content: center; border: 1px solid var(--signal-line, #e5e7eb); border-radius: 50%; background: var(--signal-surface, #fff); color: var(--signal-muted, #6b7280); font-size: 1.25rem; font-weight: 600; }
.leaderboard-avatar img, .leaderboard-list-avatar img { width: 100%; height: 100%; border-radius: inherit; object-fit: cover; }
.leaderboard-place-1 .leaderboard-avatar { width: 4.5rem; height: 4.5rem; font-size: 1.5rem; border-color: var(--signal-accent, #0f766e); color: var(--signal-accent, #0f766e); }
.leaderboard-rank-medal { position: absolute; bottom: -.5rem; left: calc(50% - .75rem); display: flex; width: 1.5rem; height: 1.5rem; align-items: center; justify-content: center; border: 1px solid var(--signal-line, #e5e7eb); border-radius: 50%; background: var(--signal-surface, #fff); color: var(--signal-muted, #6b7280); font-size: .75rem; }
.leaderboard-place-1 .leaderboard-rank-medal { border-color: var(--signal-command, #0f766e); background: var(--signal-command, #0f766e); color: var(--signal-command-text, #fff); }
.leaderboard-name { width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; margin-top: 1.125rem; font-size: .875rem; font-weight: 500; }
.leaderboard-email { width: 100%; min-height: 2.5rem; margin-top: .25rem; color: var(--signal-muted, #6b7280); overflow-wrap: anywhere; font-size: .75rem; line-height: 1.25rem; }
.leaderboard-podium-amount { max-width: 100%; margin-top: .5rem; overflow-wrap: anywhere; font-size: 1.25rem; line-height: 1.75rem; font-weight: 600; font-variant-numeric: tabular-nums; }
.leaderboard-place-1 .leaderboard-podium-amount { color: var(--signal-accent, #0f766e); }
.leaderboard-step { display: flex; width: 100%; height: 3.5rem; align-items: center; justify-content: center; margin-top: 1rem; border: 1px solid var(--signal-line, #e5e7eb); border-bottom: 0; border-radius: calc(var(--ui-radius, .375rem) * 2) calc(var(--ui-radius, .375rem) * 2) 0 0; background: rgb(var(--c-neutral-50, 249 250 251)); color: var(--signal-muted, #6b7280); font-weight: 600; }
.leaderboard-place-1 .leaderboard-step { height: 5.25rem; background: rgb(var(--c-primary-50, 240 253 250)); color: var(--signal-accent, #0f766e); }
.leaderboard-place-3 .leaderboard-step { height: 2.5rem; }
.leaderboard-vacant .leaderboard-avatar { color: var(--signal-muted, #6b7280); border-style: dashed; opacity: .55; }
.dark .leaderboard-step { background: rgb(var(--c-neutral-800, 31 41 55) / .65); }
.dark .leaderboard-place-1 .leaderboard-step { background: rgb(var(--c-primary-900, 19 78 74) / .35); }
.leaderboard-rankings { border-top: 1px solid var(--signal-line, #e5e7eb); }
.leaderboard-list-heading, .leaderboard-list-row { display: grid; grid-template-columns: 3rem minmax(0, 1fr) minmax(7rem, auto); align-items: center; gap: 1rem; padding: 1rem; }
.leaderboard-list-heading { background: rgb(var(--c-neutral-50, 249 250 251)); color: var(--signal-muted, #6b7280); font-size: .75rem; }
.leaderboard-list-row { min-height: 4.5rem; font-size: .875rem; }
.leaderboard-list-identity { display: flex; min-width: 0; align-items: center; gap: .75rem; }
.leaderboard-list-avatar { display: flex; width: 2rem; height: 2rem; flex-shrink: 0; align-items: center; justify-content: center; border-radius: 50%; background: rgb(var(--c-neutral-50, 249 250 251)); color: var(--signal-muted, #6b7280); font-size: .75rem; }
.leaderboard-list-email { display: block; margin-top: .125rem; color: var(--signal-muted, #6b7280); overflow-wrap: anywhere; font-size: .75rem; line-height: 1.25rem; }
.dark .leaderboard-list-heading, .dark .leaderboard-list-avatar { background: rgb(var(--c-neutral-800, 31 41 55) / .65); }
.leaderboard-list-amount { min-width: 0; text-align: right; overflow-wrap: anywhere; font-weight: 500; font-variant-numeric: tabular-nums; }
.leaderboard-empty { display: flex; min-height: 20rem; align-items: center; justify-content: center; flex-direction: column; text-align: center; padding: 2rem 1rem; }
.leaderboard-error { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 1rem; margin: 1rem 0; padding: 1rem; border: 1px solid rgb(239 68 68 / .3); border-radius: calc(var(--ui-radius, .375rem) * 2); color: #b91c1c; font-size: .875rem; }
.dark .leaderboard-error { color: #fca5a5; }
.leaderboard-loading .leaderboard-step { border: 0; background: none; }
@media (max-width: 639px) {
  .leaderboard-content { padding: 1.25rem 1rem; }
  .recharge-leaderboard-shell > main.leaderboard-content { width: calc(100% - 2rem); margin: 1rem auto; }
  .leaderboard-nav-content { padding: .75rem 1rem; }
  .leaderboard-heading { margin-bottom: 1rem; }
  .leaderboard-currency { font-size: 1rem; }
  .leaderboard-podium { gap: .5rem; min-height: 19.5rem; padding: 1.5rem 0 0; }
  .leaderboard-podium-amount { font-size: 1rem; line-height: 1.5rem; }
  .leaderboard-avatar { width: 3rem; height: 3rem; }
  .leaderboard-place-1 .leaderboard-avatar { width: 3.5rem; height: 3.5rem; }
  .leaderboard-list-heading, .leaderboard-list-row { grid-template-columns: 1.75rem minmax(0, 1fr) minmax(6rem, auto); gap: .5rem; padding: .875rem 0; }
  .leaderboard-list-row { min-height: 4rem; }
  .leaderboard-list-identity { gap: .5rem; }
  .leaderboard-list-avatar { width: 1.5rem; height: 1.5rem; }
  .leaderboard-error button { min-height: 2.75rem; }
}
</style>
