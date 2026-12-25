import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { compileStyle, parse } from 'vue/compiler-sfc'
import postcss from 'postcss'
import RechargeLeaderboardView from '../RechargeLeaderboardView.vue'
import viewSource from '../RechargeLeaderboardView.vue?raw'
import rechargeLeaderboard from '@/i18n/locales/zh/rechargeLeaderboard'
import type { RechargeLeaderboardResponse } from '@/api/rechargeLeaderboard'

enableAutoUnmount(afterEach)
const { getRechargeLeaderboard, fetchPublicSettings } = vi.hoisted(() => ({ getRechargeLeaderboard: vi.fn(), fetchPublicSettings: vi.fn() }))
const app = reactive({ cachedPublicSettings: { recharge_leaderboard_enabled: true, site_name: 'Synthetic test site', site_logo: '' }, publicSettingsLoaded: true, siteName: 'Synthetic test site', fetchPublicSettings })
const auth = reactive({ isAuthenticated: false })
vi.mock('@/api/rechargeLeaderboard', () => ({ getRechargeLeaderboard }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/composables/useSiteTheme', () => ({ useSiteColorMode: () => ({ isDark: false, toggle: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div data-testid="app-layout"><slot /></div>' } }))

const board = (count: number, currency = 'CNY') => ({ currency, entries: Array.from({ length: count }, (_, index) => ({ rank: index + 1, display_name: `测****${index + 1}`, amount: `${100 - index}.25` })) })
const payload = (count = 4): RechargeLeaderboardResponse => ({ boards: [board(count)], updated_at: '2026-12-25T00:00:00Z' })
function renderPage() {
  return mount(RechargeLeaderboardView, { global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { rechargeLeaderboard } } })], stubs: { RouterLink: RouterLinkStub } } })
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((accept, fail) => { resolve = accept; reject = fail })
  return { promise, resolve, reject }
}

describe('public recharge leaderboard', () => {
  beforeEach(() => {
    app.cachedPublicSettings = { recharge_leaderboard_enabled: true, site_name: 'Synthetic test site', site_logo: '' }
    app.publicSettingsLoaded = true
    auth.isAuthenticated = false
    fetchPublicSettings.mockReset().mockResolvedValue(undefined)
    getRechargeLeaderboard.mockReset().mockResolvedValue(payload())
  })

  it('loads anonymously with site navigation, a 2-1-3 podium and remaining ranks', async () => {
    const wrapper = renderPage()
    await flushPromises()
    expect(getRechargeLeaderboard).toHaveBeenCalledWith(expect.any(AbortSignal))
    expect(wrapper.find('[data-testid="app-layout"]').exists()).toBe(false)
    expect(wrapper.get('.leaderboard-brand').text()).toBe('Synthetic test site')
    expect(wrapper.get('[data-testid="recharge-leaderboard"]').classes()).toContain('card')
    expect(wrapper.findAll('[data-testid="leaderboard-podium"] > li').map(row => row.attributes('data-rank'))).toEqual(['1', '2', '3'])
    expect(wrapper.get('[data-testid="leaderboard-name-1"]').text()).toBe('测****1')
    expect(wrapper.findAll('.leaderboard-list-row')).toHaveLength(1)
    expect(wrapper.get('.leaderboard-list-row').attributes('data-rank')).toBe('4')
    expect(wrapper.find('[data-testid="leaderboard-currency"]').exists()).toBe(false)
    expect(wrapper.text()).toContain(rechargeLeaderboard.accountingNote)
    expect(wrapper.html()).not.toContain('mailto:')
    expect(wrapper.findAllComponents(RouterLinkStub).find(link => typeof link.props('to') === 'object')?.props('to')).toEqual({ path: '/login', query: { redirect: '/recharge-leaderboard' } })
  })

  it('uses the application layout for authenticated visitors', async () => {
    auth.isAuthenticated = true
    const wrapper = renderPage()
    await flushPromises()
    expect(wrapper.find('[data-testid="app-layout"]').exists()).toBe(true)
    expect(wrapper.find('.leaderboard-nav').exists()).toBe(false)
  })

  it('renders award and action icons as vectors without emoji decorations', async () => {
    const wrapper = renderPage()
    await flushPromises()
    expect(wrapper.get('.leaderboard-place-1 .leaderboard-step svg path').attributes('d')).toBeTruthy()
    expect(wrapper.get('[data-testid="leaderboard-refresh"] svg path').attributes('d')).toBeTruthy()
    expect(wrapper.text()).not.toMatch(/\p{Extended_Pictographic}/u)
  })

  it('scopes dark appearance overrides to leaderboard elements rather than the theme root', () => {
    const style = parse(viewSource).descriptor.styles.find(style => style.scoped)!
    const compiled = compileStyle({ source: style.content, filename: 'RechargeLeaderboardView.vue', id: 'data-v-leaderboard-test', scoped: true })
    expect(compiled.errors).toEqual([])
    const selectors: string[] = []
    postcss.parse(compiled.code).walkRules(rule => {
      if (rule.selector.includes('.dark')) selectors.push(rule.selector)
    })
    expect(selectors).not.toHaveLength(0)
    for (const selector of selectors) {
      expect(selector).toContain('.leaderboard-')
      expect(selector).toContain('[data-v-leaderboard-test]')
    }
  })

  it('does not request ranking data while disabled', async () => {
    app.cachedPublicSettings.recharge_leaderboard_enabled = false
    const wrapper = renderPage()
    await flushPromises()
    expect(getRechargeLeaderboard).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="leaderboard-disabled"]').text()).toContain(rechargeLeaderboard.unavailable)
  })

  it('reserves skeleton space while loading and replaces it with results', async () => {
    const request = deferred<RechargeLeaderboardResponse>()
    getRechargeLeaderboard.mockReturnValue(request.promise)
    const wrapper = renderPage()
    expect(wrapper.get('[data-testid="leaderboard-loading"]').attributes('role')).toBe('status')
    expect(wrapper.findAll('.leaderboard-podium-slot')).toHaveLength(3)
    request.resolve(payload())
    await flushPromises()
    expect(wrapper.find('[data-testid="leaderboard-loading"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leaderboard-podium"]').exists()).toBe(true)
  })

  it.each([0, 1, 2])('renders %s real users without fabricating podium entries', async count => {
    getRechargeLeaderboard.mockResolvedValue(payload(count))
    const wrapper = renderPage()
    await flushPromises()
    if (count === 0) {
      expect(wrapper.find('[data-testid="leaderboard-empty"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="leaderboard-podium"]').exists()).toBe(false)
    } else {
      expect(wrapper.findAll('[data-testid^="leaderboard-name-"]')).toHaveLength(count)
      expect(wrapper.findAll('.leaderboard-vacant')).toHaveLength(3 - count)
    }
  })

  it('keeps currencies separate and preserves decimal string precision', async () => {
    getRechargeLeaderboard.mockResolvedValue({ boards: [board(1, 'CNY'), { currency: 'USD', entries: [{ rank: 1, display_name: '测****美', amount: '9007199254740993.1234' }] }], updated_at: payload().updated_at })
    const wrapper = renderPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="leaderboard-name-1"]').text()).toBe('测****1')
    await wrapper.get('[data-testid="leaderboard-currency"]').setValue('USD')
    expect(wrapper.get('[data-testid="leaderboard-name-1"]').text()).toBe('测****美')
    expect(wrapper.text()).toContain('9,007,199,254,740,993.1234')
    expect(getRechargeLeaderboard).toHaveBeenCalledTimes(1)
  })

  it('offers a retry after an initial failure', async () => {
    getRechargeLeaderboard.mockRejectedValueOnce(new Error('Synthetic unavailable')).mockResolvedValueOnce(payload())
    const wrapper = renderPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="leaderboard-error"]').attributes('role')).toBe('alert')
    await wrapper.get('[data-testid="leaderboard-error"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="leaderboard-error"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leaderboard-podium"]').exists()).toBe(true)
  })

  it('preserves integer currency precision without adding fractional units', async () => {
    getRechargeLeaderboard.mockResolvedValue({ boards: [{ currency: 'JPY', entries: [{ rank: 1, display_name: '测****日', amount: '12500' }] }], updated_at: payload().updated_at })
    const wrapper = renderPage()
    await flushPromises()
    expect(wrapper.get('.leaderboard-place-1 .leaderboard-podium-amount').text()).toBe('12,500')
  })

  it('does not leak a rejected settings request when settings are unavailable', async () => {
    app.publicSettingsLoaded = false
    app.cachedPublicSettings.recharge_leaderboard_enabled = false
    fetchPublicSettings.mockRejectedValue(new Error('Synthetic settings failure'))
    const wrapper = renderPage()
    await flushPromises()
    expect(getRechargeLeaderboard).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="leaderboard-disabled"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="leaderboard-loading"]').exists()).toBe(false)
  })

  it('keeps previously loaded rows visible if refresh fails', async () => {
    const wrapper = renderPage()
    await flushPromises()
    getRechargeLeaderboard.mockRejectedValueOnce(new Error('Synthetic refresh failure'))
    await wrapper.get('[data-testid="leaderboard-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="leaderboard-error"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="leaderboard-name-1"]').text()).toBe('测****1')
  })

  it('clears previously loaded rows and refreshes settings when the server disables the board', async () => {
    const wrapper = renderPage()
    await flushPromises()
    expect(wrapper.find('[data-testid="leaderboard-name-1"]').exists()).toBe(true)
    getRechargeLeaderboard.mockRejectedValueOnce({ status: 404 })
    await wrapper.get('[data-testid="leaderboard-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="leaderboard-name-1"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leaderboard-disabled"]').exists()).toBe(true)
    expect(fetchPublicSettings).toHaveBeenCalledWith(true)
  })

  it('discards stale responses after the feature is disabled and enabled again', async () => {
    const old = deferred<RechargeLeaderboardResponse>()
    const current = deferred<RechargeLeaderboardResponse>()
    getRechargeLeaderboard.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const wrapper = renderPage()
    const firstSignal = getRechargeLeaderboard.mock.calls[0][0] as AbortSignal
    app.cachedPublicSettings.recharge_leaderboard_enabled = false
    await flushPromises()
    expect(firstSignal.aborted).toBe(true)
    app.cachedPublicSettings.recharge_leaderboard_enabled = true
    await flushPromises()
    current.resolve({ boards: [board(1, 'USD')], updated_at: payload().updated_at })
    await flushPromises()
    old.resolve(payload())
    await flushPromises()
    expect(wrapper.text()).toContain('USD')
    expect(wrapper.findAll('[data-testid^="leaderboard-name-"]')).toHaveLength(1)
  })
})
