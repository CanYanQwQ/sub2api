package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRechargeLeaderboardSettingFailsClosedAndReadsCurrentValue(t *testing.T) {
	ctx := context.Background()
	repo := &showcaseRuntimeSettingRepo{values: map[string]string{}}
	svc := &PaymentConfigService{settingRepo: repo}
	var missing *PaymentConfigService
	require.False(t, missing.RechargeLeaderboardEnabled(ctx))
	require.False(t, (&PaymentConfigService{}).RechargeLeaderboardEnabled(ctx))
	require.False(t, svc.RechargeLeaderboardEnabled(ctx))
	for _, value := range []string{"", "false", "TRUE", "1", "broken"} {
		repo.values[SettingKeyRechargeLeaderboardEnabled] = value
		require.False(t, svc.RechargeLeaderboardEnabled(ctx), value)
	}
	repo.values[SettingKeyRechargeLeaderboardEnabled] = "true"
	require.True(t, svc.RechargeLeaderboardEnabled(ctx))
	repo.values[SettingKeyRechargeLeaderboardEnabled] = "false"
	require.False(t, svc.RechargeLeaderboardEnabled(ctx))
	repo.values[SettingKeyRechargeLeaderboardEnabled] = "true"
	repo.readErr = errors.New("unavailable")
	require.False(t, svc.RechargeLeaderboardEnabled(ctx))
}
