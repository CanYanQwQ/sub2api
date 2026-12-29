package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/stretchr/testify/require"
)

func TestRequestLogRetention_NeverDeletesUsageOrDedup(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, days := range []int{0, 1, 7, 90, 730, 3650} {
			repo := &dashboardAggregationRepoTestStub{}
			svc := NewDashboardAggregationService(repo, nil, &config.Config{DashboardAgg: config.DashboardAggregationConfig{
				Enabled:   enabled,
				Retention: config.DashboardAggregationRetentionConfig{UsageLogsDays: days, UsageBillingDedupDays: 1, HourlyDays: 180, DailyDays: 730},
			}})
			now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
			svc.maybeCleanupRetention(context.Background(), now)
			svc.maybeCleanupRetention(context.Background(), now.Add(dashboardAggregationRetentionInterval))
			require.Zero(t, repo.cleanupUsageCalls)
			require.Zero(t, repo.cleanupDedupCalls)
			if enabled {
				require.Equal(t, 2, repo.cleanupAggregateCalls)
			} else {
				require.Zero(t, repo.cleanupAggregateCalls)
			}
		}
	}
}

func TestRuntimeLogConfig_RequestRetentionAlwaysPermanent(t *testing.T) {
	settings := newRuntimeSettingRepoStub()
	settings.values[SettingKeyOpsRuntimeLogConfig] = `{"level":"info","retention_days":7,"request_retention_days":180}`
	svc := &OpsService{settingRepo: settings}
	require.NoError(t, logger.Init(logger.InitOptions{Level: "info", Format: "json", Output: logger.OutputOptions{ToStdout: true}}))
	t.Cleanup(logger.Sync)
	read, err := svc.GetRuntimeLogConfig(context.Background())
	require.NoError(t, err)
	require.Equal(t, 0, *read.RequestRetentionDays, "old runtime policies must not imply automatic usage deletion")
	require.Equal(t, 7, read.RetentionDays, "operational log retention remains independent")
	legacy := defaultOpsRuntimeLogConfig(nil)
	legacy.RequestRetentionDays = nil
	updated, err := svc.UpdateRuntimeLogConfig(context.Background(), legacy, 1)
	require.NoError(t, err)
	require.Equal(t, 0, *updated.RequestRetentionDays)
	for _, days := range []int{-1, 0, 1, 180, 3650, 3651} {
		updated.RequestRetentionDays = &days
		saved, err := svc.UpdateRuntimeLogConfig(context.Background(), updated, 1)
		require.NoError(t, err)
		require.Equal(t, 0, *saved.RequestRetentionDays)
		var persisted OpsRuntimeLogConfig
		require.NoError(t, json.Unmarshal([]byte(settings.values[SettingKeyOpsRuntimeLogConfig]), &persisted))
		require.Equal(t, 0, *persisted.RequestRetentionDays)
	}
	reset, err := svc.ResetRuntimeLogConfig(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, 0, *reset.RequestRetentionDays)
}

// 夏令时在零点跳变的日期没有 00:00：日界取该日期实际开始的时刻，而不是前一天的 23:00。
func TestGroupUsageDayBoundariesSkipMidnightDSTGap(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	require.NoError(t, err)

	noon := time.Date(2026, 9, 6, 12, 0, 0, 0, loc)
	start := groupUsageTodayStartInLocation(noon, loc)
	require.Equal(t, "2026-09-06", groupUsageDateInLocation(start, loc))
	require.Equal(t, "2026-09-05", groupUsageDateInLocation(start.Add(-time.Nanosecond), loc))

	parsed, err := parseGroupUsageDateInLocation("2026-09-06", loc)
	require.NoError(t, err)
	require.True(t, parsed.Equal(start), "parsed=%s start=%s", parsed, start)

	nextNoon := time.Date(2026, 9, 7, 12, 0, 0, 0, loc)
	require.True(t, groupUsageYesterdayStartInLocation(nextNoon, loc).Equal(start))

	// 普通日期仍是本地零点。
	regular, err := parseGroupUsageDateInLocation("2026-09-08", loc)
	require.NoError(t, err)
	require.True(t, regular.Equal(time.Date(2026, 9, 8, 0, 0, 0, 0, loc)))
}

// 零点出现两次的日期（Asia/Gaza 2020-10-24 在 01:00 回拨到 00:00）：日界取第一次出现的 00:00。
func TestGroupUsageDayBoundariesUseFirstOfRepeatedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Gaza")
	require.NoError(t, err)

	start, err := parseGroupUsageDateInLocation("2020-10-24", loc)
	require.NoError(t, err)
	require.Equal(t, "2020-10-24", groupUsageDateInLocation(start, loc))
	require.Equal(t, "2020-10-23", groupUsageDateInLocation(start.Add(-time.Nanosecond), loc))
	require.True(t, groupUsageTodayStartInLocation(start.Add(90*time.Minute), loc).Equal(start))
}
