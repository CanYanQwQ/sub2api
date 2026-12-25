package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSettingsRechargeLeaderboardOptInRoundTrip(t *testing.T) {
	const key = service.SettingKeyRechargeLeaderboardEnabled
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	check := func(enabled bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, enabled, gjson.Get(rec.Body.String(), "data."+key).Bool())
		public, err := h.settingService.GetPublicSettings(context.Background())
		require.NoError(t, err)
		require.Equal(t, enabled, public.RechargeLeaderboardEnabled)
		injected, err := h.settingService.GetPublicSettingsForInjection(context.Background())
		require.NoError(t, err)
		payload, ok := injected.(*service.PublicSettingsInjectionPayload)
		require.True(t, ok)
		require.Equal(t, enabled, payload.RechargeLeaderboardEnabled)
	}
	check(false)
	for _, enabled := range []bool{true, false} {
		rec := doUpdateSettings(t, h, map[string]any{key: enabled}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, enabled, gjson.Get(rec.Body.String(), "data."+key).Bool())
		check(enabled)
		rec = doUpdateSettings(t, h, map[string]any{"site_name": "Fixture"}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.NotContains(t, repo.lastUpdates, key)
		check(enabled)
	}
	require.Contains(t, diffSettings(&service.SystemSettings{}, &service.SystemSettings{RechargeLeaderboardEnabled: true}, nil, nil, UpdateSettingsRequest{}), key)
}

func TestSettingsRechargeLeaderboardRejectsInvalidValues(t *testing.T) {
	const key = service.SettingKeyRechargeLeaderboardEnabled
	for _, value := range []any{nil, "true", 1, []bool{true}} {
		h, repo := newStepUpSwitchTestHandler(t, map[string]string{key: "true"})
		rec := doUpdateSettings(t, h, map[string]any{key: value}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "true", repo.values[key])
		require.Nil(t, repo.lastUpdates)
	}
}
