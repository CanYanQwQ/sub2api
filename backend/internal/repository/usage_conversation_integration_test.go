//go:build integration

package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUsageConversationEncryptedRetentionPreservesUsage(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newUsageLogRepositoryWithSQL(client, integrationDB)
	suffix := uuid.NewString()
	user := mustCreateUser(t, client, &service.User{Email: "conversation-" + suffix + "@example.com"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-conversation-" + suffix, Name: "k"})
	otherKey := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-conversation-other-" + suffix, Name: "other"})
	account := mustCreateAccount(t, client, &service.Account{Name: "conversation-" + suffix})
	manager, err := usageconversation.NewManager(integrationDB, strings.Repeat("78", 32))
	require.NoError(t, err)
	defer manager.Stop()
	_, err = manager.UpdateSettings(ctx, true)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM usage_conversations WHERE user_id=$1`, user.ID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key=$1`, usageconversation.SettingKey)
	})
	log := &service.UsageLog{
		RequestID: "conversation-" + suffix, UserID: user.ID, APIKeyID: key.ID,
		AccountID: account.ID, Model: "test-model", InputTokens: 43, OutputTokens: 17,
		TotalCost: 0.03, ActualCost: 0.03, CreatedAt: time.Now().UTC(),
	}
	record := usageconversation.Record{
		RequestID: log.RequestID, UserID: user.ID, APIKeyID: key.ID, CreatedAt: log.CreatedAt,
		Entry: usageconversation.Entry{Question: "private user question", Answer: "**private answer**", Complete: true},
	}
	// Body may be queued before billing: it must become accessible once the
	// matching usage row exists, without a caller-supplied request ID lookup.
	require.NoError(t, manager.Save(ctx, record))
	_, err = repo.Create(ctx, log)
	require.NoError(t, err)
	detail, err := manager.GetForUsage(ctx, log.ID)
	require.NoError(t, err)
	require.True(t, detail.Available)
	require.Equal(t, record.Entry, detail.Entry)
	var encrypted string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT ciphertext FROM usage_conversations WHERE request_id=$1 AND api_key_id=$2 AND user_id=$3`, record.RequestID, key.ID, user.ID).Scan(&encrypted))
	require.NotContains(t, encrypted, record.Entry.Question)
	require.NotContains(t, encrypted, record.Entry.Answer)

	// The same request identifier under another key cannot reveal this body.
	other := *log
	other.ID, other.APIKeyID = 0, otherKey.ID
	_, err = repo.Create(ctx, &other)
	require.NoError(t, err)
	detail, err = manager.GetForUsage(ctx, other.ID)
	require.NoError(t, err)
	require.False(t, detail.Available)

	// Expiration blocks reads before the periodic physical cleanup runs.
	_, err = integrationDB.ExecContext(ctx, `UPDATE usage_conversations SET expires_at=NOW()-INTERVAL '1 second' WHERE request_id=$1 AND api_key_id=$2 AND user_id=$3`, record.RequestID, key.ID, user.ID)
	require.NoError(t, err)
	detail, err = manager.GetForUsage(ctx, log.ID)
	require.NoError(t, err)
	require.False(t, detail.Available)
	require.Equal(t, "expired", detail.Reason)
	deleted, err := manager.CleanupExpired(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, deleted, int64(1))
	preserved, err := repo.GetByID(ctx, log.ID)
	require.NoError(t, err)
	require.Equal(t, log.InputTokens, preserved.InputTokens)
	require.Equal(t, log.OutputTokens, preserved.OutputTokens)
	require.Equal(t, log.ActualCost, preserved.ActualCost)

	// A manual body deletion cannot be undone by a delayed worker.
	require.NoError(t, manager.Save(ctx, record))
	require.NoError(t, manager.DeleteForUsage(ctx, log.ID))
	require.NoError(t, manager.Save(ctx, record))
	detail, err = manager.GetForUsage(ctx, log.ID)
	require.NoError(t, err)
	require.False(t, detail.Available)
	require.Equal(t, "deleted", detail.Reason)
	_, err = manager.UpdateSettings(ctx, false)
	require.NoError(t, err)
	record.RequestID = "disabled-" + suffix
	require.NoError(t, manager.Save(ctx, record))
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_conversations WHERE request_id=$1`, record.RequestID).Scan(&count))
	require.Zero(t, count)
}
