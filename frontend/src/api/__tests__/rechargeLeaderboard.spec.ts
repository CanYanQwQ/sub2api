import { describe, expect, it, vi } from 'vitest'
const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../client', () => ({ apiClient: { get } }))
import { getRechargeLeaderboard } from '../rechargeLeaderboard'

describe('public recharge leaderboard API', () => {
  it('uses the public payment endpoint and returns the unwrapped data', async () => {
    const response = { boards: [], updated_at: '2026-12-25T00:00:00Z' }
    get.mockResolvedValueOnce({ data: response })
    const controller = new AbortController()
    await expect(getRechargeLeaderboard(controller.signal)).resolves.toEqual(response)
    expect(get).toHaveBeenCalledWith('/payment/recharge-leaderboard', { signal: controller.signal })
  })
})
