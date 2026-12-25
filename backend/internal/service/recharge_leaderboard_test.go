package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func newRechargeLeaderboardMock(t *testing.T) (*PaymentService, sqlmock.Sqlmock) {
	t.Helper()
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, database)))
	t.Cleanup(func() { _ = client.Close() })
	return &PaymentService{entClient: client}, mock
}

func TestRechargeLeaderboardSafeResponseAndTenantCache(t *testing.T) {
	svc, mock := newRechargeLeaderboardMock(t)
	precision, err := json.Marshal(rechargeLeaderboardPrecision)
	require.NoError(t, err)
	statuses := pq.Array([]string{OrderStatusCompleted, OrderStatusRefundRequested, OrderStatusRefunding, OrderStatusRefundPending, OrderStatusPartiallyRefunded, OrderStatusRefundFailed})
	mock.ExpectQuery(regexp.QuoteMeta(rechargeLeaderboardSQL)).WithArgs(payment.OrderTypeBalance, statuses, nil,
		payment.DefaultPaymentCurrency, string(precision), rechargeLeaderboardLimit, OrderStatusPartiallyRefunded, rechargeLeaderboardCurrencyLimit).
		WillReturnRows(sqlmock.NewRows([]string{"currency", "position", "username", "amount"}).
			AddRow("CNY", 1, "Alice Private", "123456789012345678.90").AddRow("USD", 1, "private@example.com", "99.5"))
	first, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	require.Equal(t, []RechargeLeaderboardBoard{
		{Currency: "CNY", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "A***", Amount: "123456789012345678.90"}}},
		{Currency: "USD", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "用户***", Amount: "99.50"}}},
	}, first.Boards)
	raw, err := json.Marshal(first)
	require.NoError(t, err)
	for _, forbidden := range []string{"Alice Private", "private@example.com", "user_id", "email", "order_id", "avatar"} {
		require.NotContains(t, string(raw), forbidden)
	}
	first.Boards[0].Entries[0].Amount = "0"
	cached, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	require.Equal(t, "123456789012345678.90", cached.Boards[0].Entries[0].Amount)

	mock.ExpectQuery(regexp.QuoteMeta(rechargeLeaderboardSQL)).WithArgs(payment.OrderTypeBalance, statuses, int64(7),
		payment.DefaultPaymentCurrency, string(precision), rechargeLeaderboardLimit, OrderStatusPartiallyRefunded, rechargeLeaderboardCurrencyLimit).
		WillReturnRows(sqlmock.NewRows([]string{"currency", "position", "username", "amount"}).AddRow("CNY", 1, "Site Seven", "7"))
	tenant := WithSubsiteTenant(context.Background(), &Subsite{ID: 7, Status: StatusActive})
	board, err := svc.GetRechargeLeaderboard(tenant)
	require.NoError(t, err)
	require.Equal(t, "7.00", board.Boards[0].Entries[0].Amount)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRechargeLeaderboardSingleflightAndErrors(t *testing.T) {
	svc, mock := newRechargeLeaderboardMock(t)
	mock.ExpectQuery(regexp.QuoteMeta(rechargeLeaderboardSQL)).WillDelayFor(20 * time.Millisecond).
		WillReturnRows(sqlmock.NewRows([]string{"currency", "position", "username", "amount"}))
	var workers sync.WaitGroup
	errorsFound := make(chan error, 12)
	for range 12 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			result, err := svc.GetRechargeLeaderboard(context.Background())
			if err != nil {
				errorsFound <- err
			} else if result.Boards == nil {
				errorsFound <- errors.New("empty boards must be an array")
			}
		}()
	}
	workers.Wait()
	close(errorsFound)
	for err := range errorsFound {
		require.NoError(t, err)
	}
	require.NoError(t, mock.ExpectationsWereMet())

	other, otherMock := newRechargeLeaderboardMock(t)
	for range 2 {
		otherMock.ExpectQuery(regexp.QuoteMeta(rechargeLeaderboardSQL)).WillReturnError(errors.New("query failed"))
		_, err := other.GetRechargeLeaderboard(context.Background())
		require.ErrorContains(t, err, "query recharge leaderboard")
	}
	require.NoError(t, otherMock.ExpectationsWereMet())
}

func TestRechargeLeaderboardRejectsInactiveTenantAndCancelledContext(t *testing.T) {
	svc, mock := newRechargeLeaderboardMock(t)
	for _, tenant := range []*Subsite{{ID: 7, Status: "disabled"}, {ID: 0, Status: StatusActive}} {
		_, err := svc.GetRechargeLeaderboard(WithSubsiteTenant(context.Background(), tenant))
		require.ErrorIs(t, err, ErrSubsiteUnavailable)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := svc.GetRechargeLeaderboard(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRechargeLeaderboardCacheIsBoundedAndExpires(t *testing.T) {
	var cache rechargeLeaderboardCache
	for index := range rechargeLeaderboardCacheLimit + 5 {
		cache.put(int64(index), &RechargeLeaderboard{Boards: []RechargeLeaderboardBoard{}})
	}
	require.Len(t, cache.entries, rechargeLeaderboardCacheLimit)
	cache.mu.Lock()
	cache.entries[999] = rechargeLeaderboardCacheEntry{value: &RechargeLeaderboard{}, expiresAt: time.Now().Add(-time.Second)}
	cache.mu.Unlock()
	require.Nil(t, cache.get(999))
}

func TestRechargeLeaderboardCurrencyPrecisionMatchesPayment(t *testing.T) {
	for first := 'A'; first <= 'Z'; first++ {
		for second := 'A'; second <= 'Z'; second++ {
			for third := 'A'; third <= 'Z'; third++ {
				currency := string([]rune{first, second, third})
				precision, exists := rechargeLeaderboardPrecision[currency]
				if !exists {
					precision = 2
				}
				require.Equal(t, payment.CurrencyMaxFractionDigits(currency), precision, currency)
			}
		}
	}
}

func TestRechargeLeaderboardMasksNames(t *testing.T) {
	for input, expected := range map[string]string{
		" Alice ": "A***", "张三": "张***", "9lives": "9***", "private@example.com": "用户***",
		"": "用户***", "<script>": "用户***", "\u202eAlice": "用户***", "Alice\nPrivate": "用户***", "\xffbad": "用户***",
	} {
		require.Equal(t, expected, maskRechargeLeaderboardName(input), input)
	}
}
