// Package usageconversation stores only the extracted text of one user turn.
// It is separate from diagnostic traffic capture and from usage billing.
package usageconversation

import (
	"errors"
	"time"
)

const (
	RetentionDays            = 30
	SettingKey               = "usage_conversation_recording_enabled"
	maxTextBytes             = 256 << 10
	currentExtractionVersion = 1
)

var (
	ErrUnavailable   = errors.New("usage conversation storage unavailable")
	ErrUsageNotFound = errors.New("usage record not found")
	ErrInvalidRecord = errors.New("invalid usage conversation record")
)

// Entry deliberately has no fields for instructions, reasoning or tools.
type Entry struct {
	ExtractionVersion      int    `json:"extraction_version,omitempty"`
	Question               string `json:"question"`
	Answer                 string `json:"answer"`
	QuestionHasAttachments bool   `json:"question_has_attachments"`
	AnswerHasAttachments   bool   `json:"answer_has_attachments"`
	Complete               bool   `json:"complete"`
	Truncated              bool   `json:"truncated"`
}

type Record struct {
	RequestID string
	APIKeyID  int64
	UserID    int64
	CreatedAt time.Time
	Entry     Entry
}

type Settings struct {
	Enabled       bool `json:"enabled"`
	RetentionDays int  `json:"retention_days"`
}

type Detail struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Entry
	CreatedAt *time.Time `json:"created_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}
