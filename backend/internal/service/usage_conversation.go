package service

import (
	"database/sql"
	"log/slog"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
)

// NewUsageConversationManager only constructs this optional body store.
// Its bounded workers are started and stopped by the server lifecycle.
func NewUsageConversationManager(db *sql.DB, cfg *config.Config) *usageconversation.Manager {
	key := ""
	if cfg != nil {
		key = cfg.Totp.EncryptionKey
	}
	manager, err := usageconversation.NewManager(db, key)
	if err != nil {
		slog.Warn("usage conversation recording unavailable: encryption key is not configured")
	}
	return manager
}
