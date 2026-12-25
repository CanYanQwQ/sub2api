package service

import "context"

func (s *PaymentConfigService) RechargeLeaderboardEnabled(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyRechargeLeaderboardEnabled})
	return err == nil && values[SettingKeyRechargeLeaderboardEnabled] == "true"
}
