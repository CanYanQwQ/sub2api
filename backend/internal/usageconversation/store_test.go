package usageconversation

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func testManager(t *testing.T) (*Manager, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	manager, err := NewManager(db, strings.Repeat("12", 32))
	require.NoError(t, err)
	return manager, mock
}

func testRecord() Record {
	return Record{
		RequestID: "client:internal-request", APIKeyID: 11, UserID: 22,
		CreatedAt: time.Now().UTC(),
		Entry:     Entry{ExtractionVersion: currentExtractionVersion, Question: "private user question", Answer: "**private answer**", Complete: true},
	}
}

func TestCipherBindsIdentityAndDetectsTampering(t *testing.T) {
	manager, _ := testManager(t)
	record := testRecord()
	first, err := manager.encrypt(record)
	require.NoError(t, err)
	second, err := manager.encrypt(record)
	require.NoError(t, err)
	require.NotEqual(t, first, second, "fresh nonce required for every encryption")
	require.NotContains(t, first, record.Entry.Question)
	entry, err := manager.decrypt(record, first)
	require.NoError(t, err)
	require.Equal(t, record.Entry, entry)
	for _, wrong := range []Record{
		{RequestID: "another-request", APIKeyID: record.APIKeyID, UserID: record.UserID},
		{RequestID: record.RequestID, APIKeyID: record.APIKeyID + 1, UserID: record.UserID},
		{RequestID: record.RequestID, APIKeyID: record.APIKeyID, UserID: record.UserID + 1},
	} {
		_, err := manager.decrypt(wrong, first)
		require.ErrorIs(t, err, ErrUnavailable)
	}
	bytes := []byte(first)
	bytes[len(bytes)/2] ^= 1
	_, err = manager.decrypt(record, string(bytes))
	require.ErrorIs(t, err, ErrUnavailable)
}

type encryptedEntryArgument struct {
	t       *testing.T
	manager *Manager
	record  Record
}

func (a encryptedEntryArgument) Match(value driver.Value) bool {
	text, ok := value.(string)
	if !ok || strings.Contains(text, a.record.Entry.Question) {
		return false
	}
	entry, err := a.manager.decrypt(a.record, text)
	return err == nil && entry == a.record.Entry
}

func TestSaveUsesLiveSwitchAndOnlyEncryptedPayload(t *testing.T) {
	manager, mock := testManager(t)
	record := testRecord()
	mock.ExpectExec(`WITH recording_enabled AS \([\s\S]*SELECT 1 FROM settings WHERE key=\$7 AND value='true' FOR SHARE[\s\S]*INSERT INTO usage_conversations[\s\S]*DO NOTHING`).
		WithArgs(record.RequestID, record.APIKeyID, record.UserID,
			encryptedEntryArgument{t, manager, record}, record.CreatedAt,
			record.CreatedAt.Add(30*24*time.Hour), SettingKey).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, manager.Save(context.Background(), record))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveRejectsExpiredAndInvalidRecordsWithoutWriting(t *testing.T) {
	manager, mock := testManager(t)
	expired := testRecord()
	expired.CreatedAt = time.Now().Add(-31 * 24 * time.Hour)
	require.NoError(t, manager.Save(context.Background(), expired))
	invalid := testRecord()
	invalid.RequestID = ""
	require.ErrorIs(t, manager.Save(context.Background(), invalid), ErrInvalidRecord)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestEntryIsBoundedWithoutBreakingUTF8(t *testing.T) {
	entry, err := boundEntry(Entry{Question: strings.Repeat("问", maxTextBytes)})
	require.NoError(t, err)
	require.True(t, entry.Truncated)
	require.LessOrEqual(t, len(entry.Question), maxTextBytes)
	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	require.True(t, json.Valid(raw))
}

func TestGetUsesActualUsageIdentityAndNeverReturnsExpiredText(t *testing.T) {
	manager, mock := testManager(t)
	record := testRecord()
	sealed, err := manager.encrypt(record)
	require.NoError(t, err)
	columns := []string{"request_id", "api_key_id", "user_id", "ciphertext", "created_at", "expires_at", "deleted_at"}
	query := `SELECT u.request_id,u.api_key_id,u.user_id,[\s\S]*c.request_id=u.request_id AND c.api_key_id=u.api_key_id AND c.user_id=u.user_id[\s\S]*WHERE u.id=\$1`
	mock.ExpectQuery(query).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows(columns).AddRow(record.RequestID, record.APIKeyID, record.UserID, sealed, record.CreatedAt, record.CreatedAt.Add(30*24*time.Hour), nil))
	detail, err := manager.GetForUsage(context.Background(), 7)
	require.NoError(t, err)
	require.True(t, detail.Available)
	require.Equal(t, record.Entry, detail.Entry)

	mock.ExpectQuery(query).WithArgs(int64(8)).
		WillReturnRows(sqlmock.NewRows(columns).AddRow(record.RequestID, record.APIKeyID, record.UserID, "invalid ciphertext", record.CreatedAt.Add(-31*24*time.Hour), time.Now().Add(-time.Minute), nil))
	detail, err = manager.GetForUsage(context.Background(), 8)
	require.NoError(t, err, "expired data must not even be decrypted")
	require.False(t, detail.Available)
	require.Equal(t, "expired", detail.Reason)
	require.Empty(t, detail.Question)

	mock.ExpectQuery(query).WithArgs(int64(9)).WillReturnError(sql.ErrNoRows)
	_, err = manager.GetForUsage(context.Background(), 9)
	require.ErrorIs(t, err, ErrUsageNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteCreatesTombstoneAndCleanupTouchesOnlyBodyTable(t *testing.T) {
	manager, mock := testManager(t)
	mock.ExpectExec(`INSERT INTO usage_conversations[\s\S]*FROM usage_logs WHERE id=\$1[\s\S]*DO UPDATE SET ciphertext=NULL,deleted_at=NOW\(\)`).
		WithArgs(int64(91)).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, manager.DeleteForUsage(context.Background(), 91))
	mock.ExpectExec(`WITH expired AS \([\s\S]*FROM usage_conversations[\s\S]*DELETE FROM usage_conversations c USING expired e`).
		WillReturnResult(sqlmock.NewResult(0, 3))
	count, err := manager.CleanupExpired(context.Background())
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetLegacyConversationHidesUnverifiableAnswerWithoutWriting(t *testing.T) {
	manager, mock := testManager(t)
	record := testRecord()
	record.Entry.ExtractionVersion = 0
	record.Entry.Answer = "intermediate status\nfinal answer without retained boundaries"
	record.Entry.AnswerHasAttachments = true
	sealed, err := manager.encrypt(record)
	require.NoError(t, err)
	columns := []string{"request_id", "api_key_id", "user_id", "ciphertext", "created_at", "expires_at", "deleted_at"}
	mock.ExpectQuery(`SELECT u.request_id,u.api_key_id,u.user_id,`).WithArgs(int64(77)).
		WillReturnRows(sqlmock.NewRows(columns).AddRow(record.RequestID, record.APIKeyID, record.UserID, sealed, record.CreatedAt, record.CreatedAt.Add(30*24*time.Hour), nil))
	detail, err := manager.GetForUsage(context.Background(), 77)
	require.NoError(t, err)
	require.True(t, detail.Available)
	require.Equal(t, record.Entry.Question, detail.Question)
	require.Empty(t, detail.Answer)
	require.False(t, detail.AnswerHasAttachments)
	stored, err := manager.decrypt(record, sealed)
	require.NoError(t, err)
	require.Equal(t, record.Entry, stored, "display filtering must not rewrite the stored ciphertext")
	require.NoError(t, mock.ExpectationsWereMet(), "reading must not issue any update or delete")
}

func TestDisplayFilteringRejectsUnknownVersionsAndBackgroundTasks(t *testing.T) {
	for _, version := range []int{-1, currentExtractionVersion + 1} {
		entry := sanitizeForDisplay(Entry{ExtractionVersion: version, Question: "unrecognized input", Answer: "unrecognized output", QuestionHasAttachments: true, AnswerHasAttachments: true})
		require.Empty(t, entry.Question)
		require.Empty(t, entry.Answer)
		require.False(t, entry.QuestionHasAttachments)
		require.False(t, entry.AnswerHasAttachments)
	}
	entry := sanitizeForDisplay(Entry{ExtractionVersion: currentExtractionVersion, Question: "<send_user_message_question_reply>invalid</send_user_message_question_reply>", Answer: "not a confirmed response"})
	require.Empty(t, entry.Question)
	require.Empty(t, entry.Answer)
	ordinary := Entry{ExtractionVersion: currentExtractionVersion, Question: "请解释系统提示词和用户提示词的区别", Answer: "**An ordinary answer**", Complete: true}
	require.Equal(t, ordinary, sanitizeForDisplay(ordinary), "ordinary questions must not be filtered by keywords")
}

func TestRecordingSwitchFailsClosedAndLocalDisableInvalidatesCache(t *testing.T) {
	manager, mock := testManager(t)
	query := regexp.QuoteMeta(`SELECT value FROM settings WHERE key=$1`)
	mock.ExpectQuery(query).WithArgs(SettingKey).WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow("true"))
	require.True(t, manager.Enabled(context.Background()))
	require.True(t, manager.Enabled(context.Background()), "same admission cache must not query again")
	mock.ExpectExec(`INSERT INTO settings`).WithArgs(SettingKey, "false").WillReturnResult(sqlmock.NewResult(0, 1))
	settings, err := manager.UpdateSettings(context.Background(), false)
	require.NoError(t, err)
	require.False(t, settings.Enabled)
	require.False(t, manager.Enabled(context.Background()))
	manager.cacheUntil = time.Time{}
	mock.ExpectQuery(query).WithArgs(SettingKey).WillReturnError(errors.New("database unavailable"))
	require.False(t, manager.Enabled(context.Background()))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDisabledOrStoppedManagerCannotQueue(t *testing.T) {
	manager, err := NewManager(nil, "invalid")
	require.ErrorIs(t, err, ErrUnavailable)
	require.False(t, manager.Enabled(context.Background()))
	require.False(t, manager.Enqueue(testRecord()))
	manager.Stop()
	manager.Stop()
	manager.Start()
	require.False(t, manager.Enqueue(testRecord()))
}

func TestQueueIsBoundedAndNonBlocking(t *testing.T) {
	manager, _ := testManager(t)
	// Hold workers out of this unit test so queue saturation is deterministic.
	manager.started = true
	for range 64 {
		require.True(t, manager.Enqueue(testRecord()))
	}
	require.False(t, manager.Enqueue(testRecord()))
	manager.Stop()
	require.False(t, manager.Enqueue(testRecord()))
}
