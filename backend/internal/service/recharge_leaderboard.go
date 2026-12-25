package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/singleflight"
)

const rechargeLeaderboardLimit = 20
const rechargeLeaderboardCurrencyLimit = 32
const rechargeLeaderboardCacheLimit = 64
const rechargeLeaderboardTTL = time.Minute
const rechargeLeaderboardTimeout = 5 * time.Second

type RechargeLeaderboardEntry struct {
	Rank        int    `json:"rank"`
	DisplayName string `json:"display_name"`
	Amount      string `json:"amount"`
}

type RechargeLeaderboardBoard struct {
	Currency string                     `json:"currency"`
	Entries  []RechargeLeaderboardEntry `json:"entries"`
}

type RechargeLeaderboard struct {
	Boards    []RechargeLeaderboardBoard `json:"boards"`
	UpdatedAt time.Time                  `json:"updated_at"`
}

type rechargeLeaderboardCacheEntry struct {
	value     *RechargeLeaderboard
	expiresAt time.Time
}

type rechargeLeaderboardCache struct {
	mu      sync.Mutex
	entries map[int64]rechargeLeaderboardCacheEntry
	loads   singleflight.Group
}

func (cache *rechargeLeaderboardCache) get(siteID int64) *RechargeLeaderboard {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, ok := cache.entries[siteID]
	if !ok || !time.Now().Before(entry.expiresAt) {
		return nil
	}
	return cloneRechargeLeaderboard(entry.value)
}

func (cache *rechargeLeaderboardCache) put(siteID int64, value *RechargeLeaderboard) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil {
		cache.entries = make(map[int64]rechargeLeaderboardCacheEntry)
	}
	if _, exists := cache.entries[siteID]; !exists && len(cache.entries) >= rechargeLeaderboardCacheLimit {
		var oldest int64
		var expiresAt time.Time
		for key, entry := range cache.entries {
			if expiresAt.IsZero() || entry.expiresAt.Before(expiresAt) {
				oldest, expiresAt = key, entry.expiresAt
			}
		}
		delete(cache.entries, oldest)
	}
	cache.entries[siteID] = rechargeLeaderboardCacheEntry{value: value, expiresAt: time.Now().Add(rechargeLeaderboardTTL)}
}

func cloneRechargeLeaderboard(value *RechargeLeaderboard) *RechargeLeaderboard {
	result := &RechargeLeaderboard{Boards: make([]RechargeLeaderboardBoard, len(value.Boards)), UpdatedAt: value.UpdatedAt}
	for index, board := range value.Boards {
		result.Boards[index] = RechargeLeaderboardBoard{Currency: board.Currency, Entries: append([]RechargeLeaderboardEntry{}, board.Entries...)}
	}
	return result
}

func (s *PaymentService) GetRechargeLeaderboard(ctx context.Context) (*RechargeLeaderboard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil || s.entClient == nil {
		return nil, fmt.Errorf("recharge leaderboard database unavailable")
	}
	var siteID int64
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		if tenant.ID <= 0 || !tenant.IsActive() {
			return nil, ErrSubsiteUnavailable
		}
		siteID = tenant.ID
	}
	if cached := s.rechargeLeaderboardCache.get(siteID); cached != nil {
		return cached, nil
	}
	result := s.rechargeLeaderboardCache.loads.DoChan(strconv.FormatInt(siteID, 10), func() (any, error) {
		if cached := s.rechargeLeaderboardCache.get(siteID); cached != nil {
			return cached, nil
		}
		queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rechargeLeaderboardTimeout)
		defer cancel()
		value, err := s.loadRechargeLeaderboard(queryCtx, siteID)
		if err == nil {
			s.rechargeLeaderboardCache.put(siteID, value)
		}
		return value, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		value, ok := loaded.Val.(*RechargeLeaderboard)
		if !ok || value == nil {
			return nil, fmt.Errorf("invalid recharge leaderboard result")
		}
		return cloneRechargeLeaderboard(value), nil
	}
}

var rechargeLeaderboardPrecision = func() map[string]int {
	result := make(map[string]int)
	for _, currency := range strings.Fields("BIF CLP DJF GNF JPY KMF KRW MGA PYG RWF VND VUV XAF XOF XPF ISK UGX BHD IQD JOD KWD LYD OMR TND") {
		result[currency] = payment.CurrencyMaxFractionDigits(currency)
	}
	return result
}()

// Match the gateway's float64 full-refund tolerance; monetary arithmetic stays NUMERIC.
const rechargeLeaderboardSQL = `WITH paid AS (
 SELECT p.user_id,p.pay_amount,p.amount,p.refund_amount,p.status,
  CASE WHEN jsonb_typeof(p.provider_snapshot->'currency')='string'
    AND UPPER(REGEXP_REPLACE(p.provider_snapshot->>'currency','^[[:space:]]+|[[:space:]]+$','','g')) ~ '^([A-Z]{3}|USDT)$'
   THEN UPPER(REGEXP_REPLACE(p.provider_snapshot->>'currency','^[[:space:]]+|[[:space:]]+$','','g')) ELSE $4 END AS currency
 FROM payment_orders p JOIN users u ON u.id=p.user_id
 WHERE p.order_type=$1 AND p.status=ANY($2::text[])
  AND p.paid_at IS NOT NULL AND p.completed_at IS NOT NULL
  AND p.pay_amount>0 AND p.amount>0
  AND u.status='active' AND u.deleted_at IS NULL
  AND u.subsite_id IS NOT DISTINCT FROM $3::bigint
), valued AS (
 SELECT *,COALESCE(($5::jsonb->>currency)::integer,2) AS precision FROM paid
), net AS (
 SELECT user_id,currency,CASE WHEN status=$7 THEN
  GREATEST(pay_amount-CASE
   WHEN ABS(refund_amount::double precision-amount::double precision)<=CASE WHEN precision>2 THEN 0.0005::double precision ELSE 0.01::double precision END THEN pay_amount
   ELSE ROUND(pay_amount*GREATEST(refund_amount,0)/amount,precision) END,0)
  ELSE pay_amount END AS net_amount
 FROM valued
), totals AS (
 SELECT user_id,currency,SUM(net_amount) AS amount FROM net GROUP BY user_id,currency HAVING SUM(net_amount)>0
), currencies AS (
 SELECT currency FROM totals GROUP BY currency ORDER BY currency LIMIT $8
), ranked AS (
 SELECT t.*,ROW_NUMBER() OVER(PARTITION BY t.currency ORDER BY amount DESC,user_id ASC) AS position
 FROM totals t JOIN currencies c ON c.currency=t.currency
)
SELECT r.currency,r.position,u.username,r.amount::text
FROM ranked r JOIN users u ON u.id=r.user_id
WHERE r.position<=$6 ORDER BY r.currency,r.position`

func (s *PaymentService) loadRechargeLeaderboard(ctx context.Context, siteID int64) (*RechargeLeaderboard, error) {
	var tenantID any
	if siteID != 0 {
		tenantID = siteID
	}
	precision, _ := json.Marshal(rechargeLeaderboardPrecision)
	statuses := []string{OrderStatusCompleted, OrderStatusRefundRequested, OrderStatusRefunding, OrderStatusRefundPending, OrderStatusPartiallyRefunded, OrderStatusRefundFailed}
	rows, err := s.entClient.QueryContext(ctx, rechargeLeaderboardSQL, payment.OrderTypeBalance, pq.Array(statuses), tenantID,
		payment.DefaultPaymentCurrency, string(precision), rechargeLeaderboardLimit, OrderStatusPartiallyRefunded, rechargeLeaderboardCurrencyLimit)
	if err != nil {
		return nil, fmt.Errorf("query recharge leaderboard: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := &RechargeLeaderboard{Boards: []RechargeLeaderboardBoard{}, UpdatedAt: time.Now().UTC()}
	for rows.Next() {
		var currency, username, rawAmount string
		var rank int
		if err := rows.Scan(&currency, &rank, &username, &rawAmount); err != nil {
			return nil, fmt.Errorf("read recharge leaderboard: %w", err)
		}
		amount, err := decimal.NewFromString(rawAmount)
		if err != nil {
			return nil, fmt.Errorf("read recharge leaderboard amount: %w", err)
		}
		if len(result.Boards) == 0 || result.Boards[len(result.Boards)-1].Currency != currency {
			result.Boards = append(result.Boards, RechargeLeaderboardBoard{Currency: currency, Entries: []RechargeLeaderboardEntry{}})
		}
		board := &result.Boards[len(result.Boards)-1]
		board.Entries = append(board.Entries, RechargeLeaderboardEntry{Rank: rank, DisplayName: maskRechargeLeaderboardName(username), Amount: amount.StringFixed(int32(payment.CurrencyMaxFractionDigits(currency)))})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recharge leaderboard: %w", err)
	}
	return result, nil
}

func maskRechargeLeaderboardName(name string) string {
	name = strings.TrimSpace(name)
	first, _ := utf8.DecodeRuneInString(name)
	if name == "" || strings.ContainsAny(name, "@\r\n\t") || !utf8.ValidString(name) || (!unicode.IsLetter(first) && !unicode.IsDigit(first)) {
		return "用户***"
	}
	return string(first) + "***"
}
