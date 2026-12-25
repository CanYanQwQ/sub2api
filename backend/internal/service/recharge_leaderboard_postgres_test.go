package service

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func rechargeLeaderboardPostgres(t *testing.T) (*PaymentService, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("RECHARGE_LEADERBOARD_TEST_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("RECHARGE_LEADERBOARD_TEST_REQUIRED") == "true" {
			t.Fatal("RECHARGE_LEADERBOARD_TEST_POSTGRES_DSN is required for the leaderboard SQL test in CI")
		}
		t.Skip("RECHARGE_LEADERBOARD_TEST_POSTGRES_DSN required")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("recharge_leaderboard_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); _ = admin.Close() })
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	database, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, database)))
	t.Cleanup(func() { _ = client.Close() })
	_, err = database.Exec(`CREATE TABLE users(id BIGINT PRIMARY KEY,username TEXT NOT NULL,email TEXT NOT NULL DEFAULT '',status TEXT NOT NULL DEFAULT 'active',deleted_at TIMESTAMPTZ,subsite_id BIGINT,balance NUMERIC NOT NULL DEFAULT 0);
CREATE TABLE user_avatars(user_id BIGINT PRIMARY KEY,url TEXT NOT NULL);
CREATE TABLE payment_orders(id BIGSERIAL PRIMARY KEY,user_id BIGINT NOT NULL,order_type TEXT NOT NULL,status TEXT NOT NULL,amount NUMERIC(20,2) NOT NULL,pay_amount NUMERIC(20,2) NOT NULL,bonus_amount NUMERIC(20,2) NOT NULL DEFAULT 0,refund_amount NUMERIC(20,2) NOT NULL DEFAULT 0,paid_at TIMESTAMPTZ,completed_at TIMESTAMPTZ,provider_snapshot JSONB);
CREATE TABLE redeem_codes(code TEXT,user_id BIGINT,type TEXT,value NUMERIC);`)
	require.NoError(t, err)
	return &PaymentService{entClient: client}, database
}

func TestRechargeLeaderboardPostgresAccountingAndIsolation(t *testing.T) {
	svc, database := rechargeLeaderboardPostgres(t)
	_, err := database.Exec(`INSERT INTO users(id,username,status,subsite_id,deleted_at,balance) VALUES
 (1,'Alice Private','active',NULL,NULL,999999),(2,'Bob Private','active',NULL,NULL,0),
 (3,'Carol Private','active',NULL,NULL,0),(4,'Tenant Seven','active',7,NULL,0),
 (5,'Deleted','active',NULL,NOW(),0),(6,'Disabled','disabled',NULL,NULL,0),
 (7,'secret@example.com','active',NULL,NULL,0),(8,'Near Full Refund','active',NULL,NULL,0);
INSERT INTO redeem_codes(code,user_id,type,value) VALUES('MANUAL-ONLY',1,'admin_balance',999999),('GIFT-ONLY',2,'balance',999999),('PAY-ALREADY-COUNTED',2,'balance',999999);`)
	require.NoError(t, err)
	addOrder := func(userID int64, orderType, status, amount, paid, refund, currency string, hasPaid, hasCompleted bool) {
		t.Helper()
		var paidAt, completedAt any
		if hasPaid {
			paidAt = time.Now()
		}
		if hasCompleted {
			completedAt = time.Now()
		}
		_, err := database.Exec(`INSERT INTO payment_orders(user_id,order_type,status,amount,pay_amount,refund_amount,paid_at,completed_at,provider_snapshot)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,jsonb_build_object('currency',$9::text))`, userID, orderType, status, amount, paid, refund, paidAt, completedAt, currency)
		require.NoError(t, err)
	}
	addOrder(1, "balance", OrderStatusCompleted, "240", "110", "0", "CNY", true, true)
	_, err = database.Exec("UPDATE payment_orders SET bonus_amount=40 WHERE user_id=1")
	require.NoError(t, err)
	addOrder(2, "balance", OrderStatusCompleted, "120", "66", "0", "CNY", true, true)
	addOrder(2, "balance", OrderStatusPartiallyRefunded, "120", "66", "30", "CNY", true, true)
	addOrder(2, "balance", OrderStatusRefunded, "10000", "10000", "10000", "CNY", true, true)
	for _, status := range []string{OrderStatusRefundRequested, OrderStatusRefunding, OrderStatusRefundPending, OrderStatusRefundFailed} {
		addOrder(3, "balance", status, "100", "11", "100", "CNY", true, true)
	}
	for _, status := range []string{OrderStatusPending, OrderStatusPaid, OrderStatusRecharging, OrderStatusFailed, OrderStatusCancelled, OrderStatusExpired} {
		addOrder(1, "balance", status, "9000", "9000", "0", "CNY", true, true)
	}
	addOrder(1, "subscription", OrderStatusCompleted, "5000", "5000", "0", "CNY", true, true)
	addOrder(1, "balance", OrderStatusCompleted, "6000", "6000", "0", "CNY", false, true)
	addOrder(1, "balance", OrderStatusCompleted, "6000", "6000", "0", "CNY", true, false)
	for _, userID := range []int64{4, 5, 6} {
		addOrder(userID, "balance", OrderStatusCompleted, "99999", "99999", "0", "CNY", true, true)
	}
	addOrder(7, "balance", OrderStatusCompleted, "30", "30", "0", "CNY", true, true)
	addOrder(8, "balance", OrderStatusPartiallyRefunded, "100", "100", "99.995", "CNY", true, true)
	addOrder(1, "balance", OrderStatusCompleted, "50", "100", "0", " usd ", true, true)
	addOrder(2, "balance", OrderStatusCompleted, "500", "90", "0", "USD", true, true)
	addOrder(1, "balance", OrderStatusPartiallyRefunded, "100", "101", "50", "JPY", true, true)
	addOrder(1, "balance", OrderStatusPartiallyRefunded, "3", "1", "1", "KWD", true, true)
	for index := 0; index < 25; index++ {
		userID := int64(100 + index)
		_, err := database.Exec("INSERT INTO users(id,username) VALUES($1,$2)", userID, fmt.Sprintf("Small %d", index))
		require.NoError(t, err)
		addOrder(userID, "balance", OrderStatusCompleted, "1", "1", "0", "CNY", true, true)
	}
	root, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	require.Len(t, root.Boards, 4)
	require.Equal(t, "CNY", root.Boards[0].Currency)
	require.Len(t, root.Boards[0].Entries, rechargeLeaderboardLimit)
	require.Equal(t, []RechargeLeaderboardEntry{
		{Rank: 1, DisplayName: "Bob Private", Amount: "115.50"},
		{Rank: 2, DisplayName: "Alice Private", Amount: "110.00"},
		{Rank: 3, DisplayName: "Carol Private", Amount: "44.00"},
		{Rank: 4, DisplayName: "se***t@example.com", Amount: "30.00"},
	}, root.Boards[0].Entries[:4])
	require.Equal(t, RechargeLeaderboardBoard{Currency: "JPY", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Alice Private", Amount: "50"}}}, root.Boards[1])
	require.Equal(t, RechargeLeaderboardBoard{Currency: "KWD", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Alice Private", Amount: "0.667"}}}, root.Boards[2])
	require.Equal(t, []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Alice Private", Amount: "100.00"}, {Rank: 2, DisplayName: "Bob Private", Amount: "90.00"}}, root.Boards[3].Entries)

	tenant := WithSubsiteTenant(context.Background(), &Subsite{ID: 7, Status: StatusActive})
	separate, err := svc.GetRechargeLeaderboard(tenant)
	require.NoError(t, err)
	require.Equal(t, []RechargeLeaderboardBoard{{Currency: "CNY", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Tenant Seven", Amount: "99999.00"}}}}, separate.Boards)
	empty, err := svc.GetRechargeLeaderboard(WithSubsiteTenant(context.Background(), &Subsite{ID: 8, Status: StatusActive}))
	require.NoError(t, err)
	require.Empty(t, empty.Boards)
}

func TestRechargeLeaderboardPostgresBoundsCurrencies(t *testing.T) {
	svc, database := rechargeLeaderboardPostgres(t)
	_, err := database.Exec("INSERT INTO users(id,username) VALUES(1,'Bounded')")
	require.NoError(t, err)
	for index := 0; index < rechargeLeaderboardCurrencyLimit+5; index++ {
		currency := "A" + string(rune('A'+index/26)) + string(rune('A'+index%26))
		_, err := database.Exec(`INSERT INTO payment_orders(user_id,order_type,status,amount,pay_amount,paid_at,completed_at,provider_snapshot)
 VALUES(1,'balance','COMPLETED',1,1,NOW(),NOW(),jsonb_build_object('currency',$1::text))`, currency)
		require.NoError(t, err)
	}
	result, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	require.Len(t, result.Boards, rechargeLeaderboardCurrencyLimit)
	require.Equal(t, "AAA", result.Boards[0].Currency)
	require.Equal(t, "ABF", result.Boards[len(result.Boards)-1].Currency)
}

func TestRechargeLeaderboardPostgresRefundMatchesGateway(t *testing.T) {
	for _, test := range []struct {
		amount, paid, refund, currency string
	}{
		{"100", "100", "99.99", "CNY"},
		{"2", "100", "1.99", "CNY"},
		{"0.10", "10", "0.09", "USD"},
		{"0.04", "4", "0.03", "CNY"},
		{"100", "101", "50", "JPY"},
		{"3", "1", "1", "KWD"},
		{"100", "10.01", "99.99", "USDT"},
	} {
		t.Run(test.currency+"/"+test.amount+"/"+test.refund, func(t *testing.T) {
			svc, database := rechargeLeaderboardPostgres(t)
			_, err := database.Exec("INSERT INTO users(id,username) VALUES(1,'Example')")
			require.NoError(t, err)
			_, err = database.Exec(`INSERT INTO payment_orders(user_id,order_type,status,amount,pay_amount,refund_amount,paid_at,completed_at,provider_snapshot)
 VALUES(1,'balance','PARTIALLY_REFUNDED',$1,$2,$3,NOW(),NOW(),jsonb_build_object('currency',$4::text))`, test.amount, test.paid, test.refund, test.currency)
			require.NoError(t, err)
			amount, err := strconv.ParseFloat(test.amount, 64)
			require.NoError(t, err)
			paid, err := strconv.ParseFloat(test.paid, 64)
			require.NoError(t, err)
			refund, err := strconv.ParseFloat(test.refund, 64)
			require.NoError(t, err)
			expected := decimal.RequireFromString(test.paid).Sub(decimal.NewFromFloat(calculateGatewayRefundAmount(amount, paid, refund, test.currency)))
			result, err := svc.GetRechargeLeaderboard(context.Background())
			require.NoError(t, err)
			if !expected.IsPositive() {
				require.Empty(t, result.Boards)
			} else {
				require.Len(t, result.Boards, 1)
				require.Equal(t, expected.StringFixed(int32(payment.CurrencyMaxFractionDigits(test.currency))), result.Boards[0].Entries[0].Amount)
			}
		})
	}
}

func TestRechargeLeaderboardPostgresCurrencySnapshotFallback(t *testing.T) {
	svc, database := rechargeLeaderboardPostgres(t)
	_, err := database.Exec("INSERT INTO users(id,username) VALUES(1,'Example')")
	require.NoError(t, err)
	for _, snapshot := range []any{nil, `{}`, `{"currency":null}`, `{"currency":12}`, `{"currency":"INVALID"}`, `{"currency":""}`} {
		_, err = database.Exec(`INSERT INTO payment_orders(user_id,order_type,status,amount,pay_amount,paid_at,completed_at,provider_snapshot)
 VALUES(1,'balance','COMPLETED',1,1,NOW(),NOW(),$1::jsonb)`, snapshot)
		require.NoError(t, err)
	}
	for _, snapshot := range []string{`{"currency":" \tusd\n"}`, `{"currency":"USDT"}`} {
		_, err = database.Exec(`INSERT INTO payment_orders(user_id,order_type,status,amount,pay_amount,paid_at,completed_at,provider_snapshot)
 VALUES(1,'balance','COMPLETED',1,1,NOW(),NOW(),$1::jsonb)`, snapshot)
		require.NoError(t, err)
	}
	result, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	require.Equal(t, []RechargeLeaderboardBoard{
		{Currency: "CNY", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Example", Amount: "6.00"}}},
		{Currency: "USD", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Example", Amount: "1.00"}}},
		{Currency: "USDT", Entries: []RechargeLeaderboardEntry{{Rank: 1, DisplayName: "Example", Amount: "1.00"}}},
	}, result.Boards)
}

func TestRechargeLeaderboardPostgresPublicProfile(t *testing.T) {
	svc, database := rechargeLeaderboardPostgres(t)
	_, err := database.Exec(`INSERT INTO users(id,username,email) VALUES(1,'Example User','example12345@example.com');
INSERT INTO payment_orders(user_id,order_type,status,amount,pay_amount,paid_at,completed_at,provider_snapshot)
VALUES(1,'balance','COMPLETED',20,20,NOW(),NOW(),'{"currency":"CNY"}');`)
	require.NoError(t, err)
	_, err = database.Exec("INSERT INTO user_avatars(user_id,url) VALUES(1,$1)", leaderboardTestPNG)
	require.NoError(t, err)
	result, err := svc.GetRechargeLeaderboard(context.Background())
	require.NoError(t, err)
	require.Len(t, result.Boards, 1)
	entry := result.Boards[0].Entries[0]
	require.Equal(t, "Example User", entry.DisplayName)
	require.Equal(t, "exa***45@example.com", entry.EmailHint)
	token := strings.TrimPrefix(entry.AvatarURL, "/api/v1/payment/recharge-leaderboard/avatars/")
	require.Len(t, token, 32)
	data, contentType, err := svc.GetRechargeLeaderboardAvatar(context.Background(), token)
	require.NoError(t, err)
	require.Equal(t, "image/png", contentType)
	require.NotEmpty(t, data)
	_, err = database.Exec("UPDATE users SET status='disabled' WHERE id=1")
	require.NoError(t, err)
	_, _, err = svc.GetRechargeLeaderboardAvatar(context.Background(), token)
	require.ErrorIs(t, err, ErrRechargeLeaderboardAvatarNotFound)
}
