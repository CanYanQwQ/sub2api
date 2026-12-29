//go:build integration

package usageconversation

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// This test uses an explicit disposable PostgreSQL connection and its own
// random schema. It never reads application or production configuration.
func TestUsageConversationPostgres(t *testing.T) {
	dsn := os.Getenv("SUB2API_CONVERSATION_TEST_DSN")
	if dsn == "" {
		t.Skip("SUB2API_CONVERSATION_TEST_DSN must identify an isolated test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rootDB, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer rootDB.Close()
	schema := "conversation_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = rootDB.ExecContext(ctx, "CREATE SCHEMA "+pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, dropErr := rootDB.ExecContext(cleanup, "DROP SCHEMA "+pq.QuoteIdentifier(schema)+" CASCADE")
		require.NoError(t, dropErr)
	}()
	connection, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, connection.Scheme)
	query := connection.Query()
	query.Set("search_path", schema)
	connection.RawQuery = query.Encode()
	db, err := sql.Open("postgres", connection.String())
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, `
		CREATE TABLE settings (key TEXT PRIMARY KEY,value TEXT NOT NULL,updated_at TIMESTAMPTZ DEFAULT NOW());
		CREATE TABLE users (id BIGINT PRIMARY KEY,role TEXT,status TEXT,subsite_id BIGINT,deleted_at TIMESTAMPTZ);
		CREATE TABLE usage_logs (id BIGINT PRIMARY KEY,request_id TEXT,api_key_id BIGINT,user_id BIGINT,input_tokens BIGINT,output_tokens BIGINT,actual_cost NUMERIC(20,8));
		INSERT INTO users(id,role,status) VALUES(9,'admin','active'),(10,'user','active');
		INSERT INTO usage_logs VALUES(101,'client:fixture',7,9,43,17,0.03),(102,'client:fixture',8,9,43,17,0.03);`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("450_usage_conversations.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err, "the shipped migration must apply to PostgreSQL")
	manager, err := NewManager(db, strings.Repeat("78", 32))
	require.NoError(t, err)
	defer manager.Stop()
	settings, err := manager.Settings(ctx)
	require.NoError(t, err)
	require.False(t, settings.Enabled)
	require.Equal(t, 30, settings.RetentionDays)
	_, err = manager.UpdateSettings(ctx, true)
	require.NoError(t, err)
	record := Record{RequestID: "client:fixture", APIKeyID: 7, UserID: 9, CreatedAt: time.Now().UTC(),
		Entry: Entry{ExtractionVersion: currentExtractionVersion, Question: "private question", Answer: "**private answer**", Complete: true}}
	require.NoError(t, manager.Save(ctx, record))
	detail, err := manager.GetForUsage(ctx, 101)
	require.NoError(t, err)
	require.True(t, detail.Available)
	require.Equal(t, record.Entry, detail.Entry)
	var ciphertext string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT ciphertext FROM usage_conversations WHERE request_id=$1", record.RequestID).Scan(&ciphertext))
	require.NotContains(t, ciphertext, "private question")
	require.NotContains(t, ciphertext, "private answer")
	detail, err = manager.GetForUsage(ctx, 102)
	require.NoError(t, err)
	require.False(t, detail.Available, "another API key must not inherit a matching request identifier")
	allowed, err := manager.IsMainAdmin(ctx, 9)
	require.NoError(t, err)
	require.True(t, allowed)
	allowed, err = manager.IsMainAdmin(ctx, 10)
	require.NoError(t, err)
	require.False(t, allowed)
	_, err = db.ExecContext(ctx, "UPDATE usage_conversations SET expires_at=NOW()-INTERVAL '1 second'")
	require.NoError(t, err)
	detail, err = manager.GetForUsage(ctx, 101)
	require.NoError(t, err)
	require.Equal(t, "expired", detail.Reason)
	deleted, err := manager.CleanupExpired(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	var input, output int
	var cost string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT input_tokens,output_tokens,actual_cost::text FROM usage_logs WHERE id=101").Scan(&input, &output, &cost))
	require.Equal(t, 43, input)
	require.Equal(t, 17, output)
	require.Equal(t, "0.03000000", cost)
	require.NoError(t, manager.Save(ctx, record))
	require.NoError(t, manager.DeleteForUsage(ctx, 101))
	require.NoError(t, manager.Save(ctx, record))
	detail, err = manager.GetForUsage(ctx, 101)
	require.NoError(t, err)
	require.Equal(t, "deleted", detail.Reason, "a late worker must not restore deleted text")
	_, err = manager.UpdateSettings(ctx, false)
	require.NoError(t, err)
	record.RequestID = "client:disabled"
	require.NoError(t, manager.Save(ctx, record))
	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_conversations WHERE request_id=$1", record.RequestID).Scan(&count))
	require.Zero(t, count)
}
