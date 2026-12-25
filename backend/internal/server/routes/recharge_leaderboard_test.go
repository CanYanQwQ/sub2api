package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func getRechargeLeaderboard(router *gin.Engine, remoteAddr string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/payment/recharge-leaderboard", nil)
	request.RemoteAddr = remoteAddr
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestRechargeLeaderboardPublicRateLimitAndNoStore(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	router := newPaymentRoutesTestRouter(client)
	require.NoError(t, router.SetTrustedProxies(nil))
	for range 30 {
		response := getRechargeLeaderboard(router, "198.51.100.20:1234")
		require.Equal(t, http.StatusNotFound, response.Code)
		require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	}
	response := getRechargeLeaderboard(router, "198.51.100.20:4321")
	require.Equal(t, http.StatusTooManyRequests, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Equal(t, http.StatusNotFound, getRechargeLeaderboard(router, "198.51.100.21:1234").Code)
	for range 30 {
		require.Equal(t, http.StatusNotFound, getRechargeLeaderboard(router, "[2001:db8:1:2::1]:1234").Code)
	}
	require.Equal(t, http.StatusTooManyRequests, getRechargeLeaderboard(router, "[2001:db8:1:2::2]:1234").Code)
	require.Equal(t, http.StatusNotFound, getRechargeLeaderboard(router, "[2001:db8:1:3::1]:1234").Code)
}

func TestRechargeLeaderboardRateLimitFailsClosed(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 20 * time.Millisecond,
		ReadTimeout: 20 * time.Millisecond, WriteTimeout: 20 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	response := getRechargeLeaderboard(newPaymentRoutesTestRouter(client), "198.51.100.20:1234")
	require.Equal(t, http.StatusTooManyRequests, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
}

func TestRechargeLeaderboardAvatarRateLimit(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	router := newPaymentRoutesTestRouter(client)
	require.NoError(t, router.SetTrustedProxies(nil))
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payment/recharge-leaderboard/avatars/0123456789abcdef0123456789abcdef", nil)
		req.RemoteAddr = "198.51.100.20:1234"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for range 120 {
		rec := request()
		require.Equal(t, http.StatusNotFound, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	}
	require.Equal(t, http.StatusTooManyRequests, request().Code)
}
