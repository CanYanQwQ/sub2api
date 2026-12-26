package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// AccountPromptInjectionDisabler changes only the persisted enable flag. It
// deliberately accepts no policy snapshot that could overwrite a concurrent edit.
type AccountPromptInjectionDisabler interface {
	DisableAccountPromptInjection(ctx context.Context, id int64) (AccountPromptInjectionState, error)
}

var ErrPromptInjectionAccessDenied = infraerrors.Forbidden("PROMPT_INJECTION_ACCESS_DENIED", "Administrator access required")
var ErrPromptInjectionConflict = infraerrors.Conflict("PROMPT_INJECTION_CONFLICT", "Prompt injection configuration changed; refresh before saving")

const AccountPromptInjectionRevisionExtraKey = "system_prompt_injection_revision"
const AccountPromptInjectionMaxRevision int64 = 9007199254740991

type AccountPromptInjectionState struct {
	AccountID int64                        `json:"account_id"`
	Config    AccountPromptInjectionConfig `json:"config"`
	Revision  int64                        `json:"revision"`
}

type AccountPromptInjectionWriter interface {
	SaveAccountPromptInjection(ctx context.Context, id, expectedRevision int64, config AccountPromptInjectionConfig) (AccountPromptInjectionState, error)
}

func ParseAccountPromptInjectionState(account *Account) (AccountPromptInjectionState, error) {
	config, err := ParseAccountPromptInjectionConfig(account)
	if err != nil {
		return AccountPromptInjectionState{}, err
	}
	state := AccountPromptInjectionState{Config: config}
	if account == nil {
		return state, nil
	}
	state.AccountID = account.ID
	if value := account.Extra[AccountPromptInjectionRevisionExtraKey]; value != nil {
		raw, err := json.Marshal(value)
		if err != nil {
			return state, err
		}
		if err := json.Unmarshal(raw, &state.Revision); err != nil || state.Revision < 0 || state.Revision > AccountPromptInjectionMaxRevision {
			return state, fmt.Errorf("invalid prompt injection revision")
		}
	}
	return state, nil
}

func (s *adminServiceImpl) DisableAccountPromptInjection(ctx context.Context, id int64) (AccountPromptInjectionState, error) {
	if _, observer := ObserverGroupIDs(ctx); observer || adminaccess.RestrictedFromContext(ctx) != nil {
		return AccountPromptInjectionState{}, ErrPromptInjectionAccessDenied
	}
	if id <= 0 {
		return AccountPromptInjectionState{}, infraerrors.BadRequest("INVALID_ACCOUNT_ID", "Invalid account ID")
	}
	repo, ok := s.accountRepo.(AccountPromptInjectionDisabler)
	if !ok {
		return AccountPromptInjectionState{}, fmt.Errorf("atomic prompt injection disable is unavailable")
	}
	return repo.DisableAccountPromptInjection(ctx, id)
}

func (s *adminServiceImpl) SaveAccountPromptInjection(ctx context.Context, id, expectedRevision int64, config AccountPromptInjectionConfig) (AccountPromptInjectionState, error) {
	if _, observer := ObserverGroupIDs(ctx); observer || adminaccess.RestrictedFromContext(ctx) != nil {
		return AccountPromptInjectionState{}, ErrPromptInjectionAccessDenied
	}
	if id <= 0 || expectedRevision < 0 || expectedRevision >= AccountPromptInjectionMaxRevision {
		return AccountPromptInjectionState{}, infraerrors.BadRequest("INVALID_PROMPT_INJECTION_REQUEST", "Invalid account ID or expected revision")
	}
	if err := ValidateAccountPromptInjectionExtra(map[string]any{AccountPromptInjectionExtraKey: config}); err != nil {
		return AccountPromptInjectionState{}, err
	}
	repo, ok := s.accountRepo.(AccountPromptInjectionWriter)
	if !ok {
		return AccountPromptInjectionState{}, fmt.Errorf("atomic prompt injection save is unavailable")
	}
	return repo.SaveAccountPromptInjection(ctx, id, expectedRevision, config)
}
