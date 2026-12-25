import { apiClient } from './client'

export interface RechargeLeaderboardEntry {
  rank: number
  display_name: string
  email_hint: string
  avatar_url?: string
  amount: string
}

export interface RechargeLeaderboardBoard {
  currency: string
  entries: RechargeLeaderboardEntry[]
}

export interface RechargeLeaderboardResponse {
  boards: RechargeLeaderboardBoard[]
  updated_at: string
}

export async function getRechargeLeaderboard(signal?: AbortSignal): Promise<RechargeLeaderboardResponse> {
  const { data } = await apiClient.get<RechargeLeaderboardResponse>('/payment/recharge-leaderboard', { signal })
  return data
}
