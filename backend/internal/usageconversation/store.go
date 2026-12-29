package usageconversation

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxEncryptedBytes = 3 << 20

func conversationCipher(keyHex string) (cipher.AEAD, error) {
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 {
		return nil, ErrUnavailable
	}
	// Give this data a distinct key domain while using the existing stable
	// deployment secret and the standard authenticated-encryption primitive.
	derive := hmac.New(sha256.New, key)
	_, _ = derive.Write([]byte("sub2api:usage-conversation:v1"))
	block, err := aes.NewCipher(derive.Sum(nil))
	if err != nil {
		return nil, ErrUnavailable
	}
	return cipher.NewGCM(block)
}

func recordAAD(record Record) []byte {
	return []byte("usage-conversation:v1\x00" + record.RequestID + "\x00" +
		strconv.FormatInt(record.APIKeyID, 10) + "\x00" + strconv.FormatInt(record.UserID, 10))
}

func (m *Manager) encrypt(record Record) (string, error) {
	body, err := json.Marshal(record.Entry)
	if err != nil || len(body) > 2<<20 {
		return "", ErrInvalidRecord
	}
	nonce := make([]byte, m.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", ErrUnavailable
	}
	sealed := m.aead.Seal(nonce, nonce, body, recordAAD(record))
	return "v1." + base64.StdEncoding.EncodeToString(sealed), nil
}

func (m *Manager) decrypt(record Record, encrypted string) (Entry, error) {
	if !strings.HasPrefix(encrypted, "v1.") || len(encrypted) > maxEncryptedBytes {
		return Entry{}, ErrUnavailable
	}
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encrypted, "v1."))
	if err != nil || len(sealed) < m.aead.NonceSize()+m.aead.Overhead() {
		return Entry{}, ErrUnavailable
	}
	body, err := m.aead.Open(nil, sealed[:m.aead.NonceSize()], sealed[m.aead.NonceSize():], recordAAD(record))
	if err != nil {
		return Entry{}, ErrUnavailable
	}
	var entry Entry
	if err := json.Unmarshal(body, &entry); err != nil {
		return Entry{}, ErrUnavailable
	}
	if len(entry.Question) > maxTextBytes || len(entry.Answer) > maxTextBytes {
		return Entry{}, ErrUnavailable
	}
	return entry, nil
}

func boundEntry(entry Entry) (Entry, error) {
	for _, text := range []*string{&entry.Question, &entry.Answer} {
		if len(*text) > maxTextBytes {
			*text = (*text)[:maxTextBytes]
			for !utf8.ValidString(*text) && len(*text) > 0 {
				*text = (*text)[:len(*text)-1]
			}
			*text = strings.Clone(*text)
			entry.Truncated = true
		}
		if !utf8.ValidString(*text) {
			return Entry{}, ErrInvalidRecord
		}
	}
	return entry, nil
}

// Save persists only extracted text, atomically checking the live switch.
// The identity is internal to the gateway, never a client-supplied session ID.
// A first-write-wins row (including deletion tombstones) prevents late workers
// or retries from restoring a conversation the administrator already deleted.
func (m *Manager) Save(ctx context.Context, record Record) error {
	if m == nil || m.db == nil || m.aead == nil {
		return ErrUnavailable
	}
	if record.RequestID == "" || len(record.RequestID) > 512 || strings.ContainsRune(record.RequestID, '\x00') ||
		record.APIKeyID <= 0 || record.UserID <= 0 {
		return ErrInvalidRecord
	}
	now := time.Now().UTC()
	if record.CreatedAt.IsZero() || record.CreatedAt.After(now) {
		record.CreatedAt = now
	}
	expires := record.CreatedAt.Add(RetentionDays * 24 * time.Hour)
	if !expires.After(now) {
		return nil
	}
	var err error
	record.Entry, err = boundEntry(record.Entry)
	if err != nil {
		return err
	}
	encrypted, err := m.encrypt(record)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `WITH recording_enabled AS (
		SELECT 1 FROM settings WHERE key=$7 AND value='true' FOR SHARE
	) INSERT INTO usage_conversations
		(request_id,api_key_id,user_id,ciphertext,created_at,expires_at)
		SELECT $1,$2,$3,$4,$5,$6 FROM recording_enabled WHERE TRUE
		ON CONFLICT (request_id,api_key_id,user_id) DO NOTHING`,
		record.RequestID, record.APIKeyID, record.UserID, encrypted, record.CreatedAt, expires, SettingKey)
	return err
}

// GetForUsage joins through the actual usage primary key and binds ciphertext
// to all three identifiers. A claimed request ID alone never grants access.
func (m *Manager) GetForUsage(ctx context.Context, id int64) (Detail, error) {
	if m == nil || m.db == nil || m.aead == nil {
		return Detail{}, ErrUnavailable
	}
	var record Record
	var encrypted sql.NullString
	var created, expires, deleted sql.NullTime
	err := m.db.QueryRowContext(ctx, `SELECT u.request_id,u.api_key_id,u.user_id,
		c.ciphertext,c.created_at,c.expires_at,c.deleted_at
		FROM usage_logs u LEFT JOIN usage_conversations c
		ON c.request_id=u.request_id AND c.api_key_id=u.api_key_id AND c.user_id=u.user_id
		WHERE u.id=$1`, id).Scan(&record.RequestID, &record.APIKeyID, &record.UserID,
		&encrypted, &created, &expires, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return Detail{}, ErrUsageNotFound
	}
	if err != nil {
		return Detail{}, err
	}
	detail := Detail{Reason: "not_recorded"}
	if deleted.Valid {
		detail.Reason = "deleted"
		return detail, nil
	}
	if !encrypted.Valid || !created.Valid || !expires.Valid {
		return detail, nil
	}
	if !expires.Time.After(time.Now()) {
		detail.Reason = "expired"
		return detail, nil
	}
	entry, err := m.decrypt(record, encrypted.String)
	if err != nil {
		return Detail{}, err
	}
	detail.Available, detail.Reason, detail.Entry = true, "", sanitizeForDisplay(entry)
	detail.CreatedAt, detail.ExpiresAt = &created.Time, &expires.Time
	return detail, nil
}

func sanitizeForDisplay(entry Entry) Entry {
	if entry.ExtractionVersion != 0 && entry.ExtractionVersion != currentExtractionVersion {
		entry.Question, entry.Answer = "", ""
		entry.QuestionHasAttachments, entry.AnswerHasAttachments = false, false
		return entry
	}
	question := filterDisplayQuestion(conversationText{
		text: entry.Question, attachments: entry.QuestionHasAttachments, truncated: entry.Truncated,
	})
	entry.Question, entry.QuestionHasAttachments = question.text, question.attachments
	// Older captures discarded message boundaries, so their final answer cannot be verified.
	if question.blocked || strings.TrimSpace(question.text) == "" && !question.attachments || entry.ExtractionVersion != currentExtractionVersion {
		entry.Answer, entry.AnswerHasAttachments = "", false
	}
	if question.blocked {
		entry.Question, entry.QuestionHasAttachments = "", false
	}
	return entry
}

// DeleteForUsage deletes only the conversation body. A tombstone blocks a delayed Save.
// There is deliberately no DELETE/UPDATE of usage_logs or billing data here.
func (m *Manager) DeleteForUsage(ctx context.Context, id int64) error {
	if m == nil || m.db == nil {
		return ErrUnavailable
	}
	result, err := m.db.ExecContext(ctx, `INSERT INTO usage_conversations
		(request_id,api_key_id,user_id,ciphertext,created_at,expires_at,deleted_at)
		SELECT request_id,api_key_id,user_id,NULL,NOW(),NOW()+INTERVAL '30 days',NOW()
		FROM usage_logs WHERE id=$1
		ON CONFLICT (request_id,api_key_id,user_id)
		DO UPDATE SET ciphertext=NULL,deleted_at=NOW()`, id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrUsageNotFound
	}
	return nil
}

// CleanupExpired operates exclusively on this feature's body table.
func (m *Manager) CleanupExpired(ctx context.Context) (int64, error) {
	if m == nil || m.db == nil {
		return 0, ErrUnavailable
	}
	result, err := m.db.ExecContext(ctx, `WITH expired AS (
		SELECT request_id,api_key_id,user_id FROM usage_conversations
		WHERE expires_at<=NOW() ORDER BY expires_at LIMIT 1000 FOR UPDATE SKIP LOCKED
	) DELETE FROM usage_conversations c USING expired e
	WHERE c.request_id=e.request_id AND c.api_key_id=e.api_key_id AND c.user_id=e.user_id`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (m *Manager) IsMainAdmin(ctx context.Context, id int64) (bool, error) {
	if m == nil || m.db == nil {
		return false, ErrUnavailable
	}
	var allowed bool
	err := m.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM users WHERE id=$1 AND role='admin' AND status='active'
		AND subsite_id IS NULL AND deleted_at IS NULL)`, id).Scan(&allowed)
	return allowed, err
}

func settingsError(err error) error {
	if err != nil {
		return fmt.Errorf("usage conversation settings unavailable: %w", err)
	}
	return nil
}
