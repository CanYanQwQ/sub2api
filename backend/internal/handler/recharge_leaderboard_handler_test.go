package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type rechargeLeaderboardHandlerSettings struct {
	service.SettingRepository
	value string
	err   error
}

func (settings *rechargeLeaderboardHandlerSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{service.SettingKeyRechargeLeaderboardEnabled: settings.value}, settings.err
}

func TestRechargeLeaderboardHandlerDisabledFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, settings := range []*rechargeLeaderboardHandlerSettings{
		{value: ""}, {value: "false"}, {value: "TRUE"}, {value: "true", err: errors.New("settings unavailable")},
	} {
		handler := NewPaymentHandler(nil, service.NewPaymentConfigService(nil, settings, nil))
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/payment/recharge-leaderboard", nil)
		handler.RechargeLeaderboard(ctx)
		require.Equal(t, http.StatusNotFound, recorder.Code)
		require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		require.NotContains(t, recorder.Body.String(), "settings unavailable")
	}
	for _, handler := range []*PaymentHandler{nil, {}} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/payment/recharge-leaderboard", nil)
		handler.RechargeLeaderboard(ctx)
		require.Equal(t, http.StatusNotFound, recorder.Code)
	}
}

func TestRechargeLeaderboardHandlerPublicAndSettingPrecedesCachedResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, database)))
	t.Cleanup(func() { _ = client.Close() })
	settings := &rechargeLeaderboardHandlerSettings{value: "true"}
	svc := service.NewPaymentService(client, nil, nil, nil, nil, nil, nil, nil, nil)
	handler := NewPaymentHandler(svc, service.NewPaymentConfigService(nil, settings, nil))
	router := gin.New()
	router.GET("/api/v1/payment/recharge-leaderboard", handler.RechargeLeaderboard)
	mock.ExpectQuery("WITH paid AS").WillReturnRows(sqlmock.NewRows([]string{"currency", "position", "username", "amount"}).AddRow("CNY", 1, "Private User", "100.00"))
	request := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/payment/recharge-leaderboard?user_id=999&site_id=8", nil))
		return recorder
	}
	recorder := request()
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	var body struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Len(t, body.Data, 2)
	require.Contains(t, body.Data, "boards")
	require.Contains(t, body.Data, "updated_at")
	for _, forbidden := range []string{"Private User", "user_id", "email", "avatar", "site_id", "orders"} {
		require.NotContains(t, recorder.Body.String(), forbidden)
	}
	require.Contains(t, recorder.Body.String(), "P***")
	settings.value = "false"
	require.Equal(t, http.StatusNotFound, request().Code)
	settings.value, settings.err = "true", errors.New("settings unavailable")
	require.Equal(t, http.StatusNotFound, request().Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
