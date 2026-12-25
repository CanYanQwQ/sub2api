package service

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

const leaderboardTestPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jZ7sAAAAASUVORK5CYII="

func TestRechargeLeaderboardAvatarAccess(t *testing.T) {
	svc, mock := newRechargeLeaderboardMock(t)
	mock.ExpectQuery("WITH paid AS").WillReturnRows(sqlmock.NewRows([]string{"currency", "position", "user_id", "username", "email", "avatar_url", "amount"}).
		AddRow("CNY", 1, 17, "Example User", "example12345@example.com", leaderboardTestPNG, "18.00"))
	board, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	entry := board.Boards[0].Entries[0]
	require.Equal(t, "Example User", entry.DisplayName)
	require.Equal(t, "exa***45@example.com", entry.EmailHint)
	token := strings.TrimPrefix(entry.AvatarURL, "/api/v1/payment/recharge-leaderboard/avatars/")
	require.Len(t, token, 32)
	encoded, err := json.Marshal(board)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "example12345@example.com")
	require.NotContains(t, string(encoded), "user_id")
	require.NotContains(t, string(encoded), "data:image")

	_, _, err = svc.GetRechargeLeaderboardAvatar(WithSubsiteTenant(context.Background(), &Subsite{ID: 7, Status: StatusActive}), token)
	require.ErrorIs(t, err, ErrRechargeLeaderboardAvatarNotFound)
	_, _, err = svc.GetRechargeLeaderboardAvatar(context.Background(), strings.Repeat("0", 32))
	require.ErrorIs(t, err, ErrRechargeLeaderboardAvatarNotFound)

	mock.ExpectQuery("SELECT a.url FROM user_avatars").WithArgs(int64(17), nil).
		WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow(leaderboardTestPNG))
	data, mime, err := svc.GetRechargeLeaderboardAvatar(context.Background(), token)
	require.NoError(t, err)
	require.Equal(t, "image/png", mime)
	require.NotEmpty(t, data)

	svc.rechargeLeaderboardCache.mu.Lock()
	cached := svc.rechargeLeaderboardCache.entries[0]
	cached.expiresAt = time.Now().Add(-time.Second)
	svc.rechargeLeaderboardCache.entries[0] = cached
	svc.rechargeLeaderboardCache.mu.Unlock()
	_, _, err = svc.GetRechargeLeaderboardAvatar(context.Background(), token)
	require.ErrorIs(t, err, ErrRechargeLeaderboardAvatarNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRechargeLeaderboardAvatarValidation(t *testing.T) {
	data, mime, ok := decodeRechargeLeaderboardAvatar(leaderboardTestPNG)
	require.True(t, ok)
	require.NotEmpty(t, data)
	require.Equal(t, "image/png", mime)
	large := append([]byte(nil), data...)
	binary.BigEndian.PutUint32(large[16:20], 2048)
	binary.BigEndian.PutUint32(large[29:33], crc32.ChecksumIEEE(large[12:29]))
	_, _, ok = decodeRechargeLeaderboardAvatar("data:" + "image/png;base64," + base64.StdEncoding.EncodeToString(large))
	require.False(t, ok, "oversized dimensions must not reach a public image response")
	for _, raw := range []string{"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=", "data:image/png;base64,bm90IGFuIGltYWdl", "data:text/html;base64,PHNjcmlwdD4=", strings.Repeat("x", 140001)} {
		_, _, ok := decodeRechargeLeaderboardAvatar(raw)
		require.False(t, ok)
	}
	for _, raw := range []string{"javascript:alert(1)", "//example.com/a.png", "http://127.0.0.1/a.png", "http://192.168.1.1/a.png", "http://localhost/a.png", "https://user:password@example.com/a.png", "https://example.com/a.png?access_token=secret"} {
		require.Empty(t, publicRechargeLeaderboardAvatarURL(raw), raw)
	}
	require.Equal(t, "https://example.com/a.png?size=64", publicRechargeLeaderboardAvatarURL("https://example.com/a.png?size=64#unused"))
}
