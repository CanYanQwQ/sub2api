package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	_ "golang.org/x/image/webp"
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
	EmailHint   string `json:"email_hint"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	Amount      string `json:"amount"`
}

type RechargeLeaderboardBoard struct {
	Currency string                     `json:"currency"`
	Entries  []RechargeLeaderboardEntry `json:"entries"`
}

type RechargeLeaderboard struct {
	Boards      []RechargeLeaderboardBoard `json:"boards"`
	UpdatedAt   time.Time                  `json:"updated_at"`
	avatarUsers map[string]int64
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
	if len(value.avatarUsers) > 0 {
		result.avatarUsers = make(map[string]int64, len(value.avatarUsers))
		for token, userID := range value.avatarUsers {
			result.avatarUsers[token] = userID
		}
	}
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
SELECT r.currency,r.position,u.id,u.username,u.email,
 CASE WHEN OCTET_LENGTH(a.url)<=140000 THEN a.url ELSE '' END,r.amount::text
FROM ranked r JOIN users u ON u.id=r.user_id
LEFT JOIN user_avatars a ON a.user_id=u.id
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
	result := &RechargeLeaderboard{Boards: []RechargeLeaderboardBoard{}, UpdatedAt: time.Now().UTC(), avatarUsers: make(map[string]int64)}
	avatarTokens := make(map[int64]string)
	for rows.Next() {
		var currency, username, email, rawAmount string
		var rawAvatar *string
		var userID int64
		var rank int
		if err := rows.Scan(&currency, &rank, &userID, &username, &email, &rawAvatar, &rawAmount); err != nil {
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
		entry := RechargeLeaderboardEntry{Rank: rank, DisplayName: rechargeLeaderboardName(username), EmailHint: maskRechargeLeaderboardEmail(email), Amount: amount.StringFixed(int32(payment.CurrencyMaxFractionDigits(currency)))}
		if rawAvatar != nil {
			entry.AvatarURL = publicRechargeLeaderboardAvatarURL(*rawAvatar)
			if _, _, ok := decodeRechargeLeaderboardAvatar(*rawAvatar); ok {
				token := avatarTokens[userID]
				if token == "" {
					var random [16]byte
					if _, err := rand.Read(random[:]); err != nil {
						return nil, fmt.Errorf("create leaderboard avatar reference: %w", err)
					}
					token = hex.EncodeToString(random[:])
					avatarTokens[userID] = token
					result.avatarUsers[token] = userID
				}
				entry.AvatarURL = "/api/v1/payment/recharge-leaderboard/avatars/" + token
			}
		}
		board.Entries = append(board.Entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recharge leaderboard: %w", err)
	}
	return result, nil
}

func rechargeLeaderboardName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return "用户"
	}
	if strings.Contains(name, "@") {
		if hint := maskRechargeLeaderboardEmail(name); hint != "" {
			return hint
		}
		return "用户"
	}
	return name
}

func maskRechargeLeaderboardEmail(email string) string {
	email = strings.TrimSpace(email)
	if !utf8.ValidString(email) {
		return ""
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || strings.ContainsFunc(email, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return ""
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" {
		return ""
	}
	letters := []rune(local)
	prefix, suffix := 0, 0
	switch {
	case len(letters) >= 10:
		prefix, suffix = 3, 2
	case len(letters) >= 6:
		prefix, suffix = 2, 1
	case len(letters) >= 4:
		prefix, suffix = 1, 1
	case len(letters) >= 2:
		prefix = 1
	}
	return string(letters[:prefix]) + "***" + string(letters[len(letters)-suffix:]) + "@" + domain
}

func publicRechargeLeaderboardAvatarURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 4096 {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil {
		return ""
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast()) {
		return ""
	}
	for key := range parsed.Query() {
		switch strings.ToLower(key) {
		case "token", "access_token", "auth_token", "jwt", "api_key", "apikey", "key", "auth", "authorization", "sig", "signature", "x-amz-signature", "x-goog-signature":
			return ""
		}
	}
	parsed.Fragment = ""
	return parsed.String()
}

func decodeRechargeLeaderboardAvatar(raw string) ([]byte, string, bool) {
	if len(raw) > 140000 {
		return nil, "", false
	}
	header, encoded, ok := strings.Cut(raw, ",")
	if !ok {
		return nil, "", false
	}
	contentType := ""
	for _, allowed := range []string{"image/png", "image/jpeg", "image/gif", "image/webp"} {
		if strings.EqualFold(header, "data:"+allowed+";base64") {
			contentType = allowed
			break
		}
	}
	if contentType == "" {
		return nil, "", false
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > maxInlineAvatarBytes || http.DetectContentType(data) != contentType {
		return nil, "", false
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 1024 || config.Height > 1024 {
		return nil, "", false
	}
	return data, contentType, true
}

var ErrRechargeLeaderboardAvatarNotFound = errors.New("leaderboard avatar not found")

func (s *PaymentService) GetRechargeLeaderboardAvatar(ctx context.Context, token string) ([]byte, string, error) {
	if s == nil || s.entClient == nil || len(token) != 32 {
		return nil, "", ErrRechargeLeaderboardAvatarNotFound
	}
	var siteID int64
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		if tenant.ID <= 0 || !tenant.IsActive() {
			return nil, "", ErrRechargeLeaderboardAvatarNotFound
		}
		siteID = tenant.ID
	}
	s.rechargeLeaderboardCache.mu.Lock()
	entry, found := s.rechargeLeaderboardCache.entries[siteID]
	userID, permitted := entry.valueAvatarUser(token)
	s.rechargeLeaderboardCache.mu.Unlock()
	if !found || !permitted || !time.Now().Before(entry.expiresAt) {
		return nil, "", ErrRechargeLeaderboardAvatarNotFound
	}
	var tenantID any
	if siteID != 0 {
		tenantID = siteID
	}
	ctx, cancel := context.WithTimeout(ctx, rechargeLeaderboardTimeout)
	defer cancel()
	rows, err := s.entClient.QueryContext(ctx, `SELECT a.url FROM user_avatars a JOIN users u ON u.id=a.user_id
 WHERE a.user_id=$1 AND u.status='active' AND u.deleted_at IS NULL
 AND u.subsite_id IS NOT DISTINCT FROM $2::bigint AND OCTET_LENGTH(a.url)<=140000`, userID, tenantID)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, "", err
		}
		return nil, "", ErrRechargeLeaderboardAvatarNotFound
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		return nil, "", err
	}
	data, contentType, ok := decodeRechargeLeaderboardAvatar(raw)
	if !ok {
		return nil, "", ErrRechargeLeaderboardAvatarNotFound
	}
	return data, contentType, nil
}

func (entry rechargeLeaderboardCacheEntry) valueAvatarUser(token string) (int64, bool) {
	if entry.value == nil {
		return 0, false
	}
	userID, ok := entry.value.avatarUsers[token]
	return userID, ok
}
