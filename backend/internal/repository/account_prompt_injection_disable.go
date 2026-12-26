package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// DisableAccountPromptInjection reads and updates the same locked row inside one
// SQL statement. Only enabled changes; prompt, model rules and other extra keys
// retain the values current at the write, not an earlier page or service snapshot.
func (r *accountRepository) DisableAccountPromptInjection(ctx context.Context, id int64) (service.AccountPromptInjectionState, error) {
	return r.writeAccountPromptInjection(ctx, id, nil, nil)
}

func (r *accountRepository) SaveAccountPromptInjection(ctx context.Context, id, expectedRevision int64, config service.AccountPromptInjectionConfig) (service.AccountPromptInjectionState, error) {
	return r.writeAccountPromptInjection(ctx, id, &expectedRevision, &config)
}

// The dedicated revision, policy and outbox share one statement. A stale editor
// cannot re-enable a policy after another editor immediately disables it.
func (r *accountRepository) writeAccountPromptInjection(ctx context.Context, id int64, expectedRevision *int64, config *service.AccountPromptInjectionConfig) (service.AccountPromptInjectionState, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.writeAccountPromptInjection(ctx, id, expectedRevision, config)
	}
	var payload any
	if config != nil {
		raw, err := json.Marshal(config)
		if err != nil {
			return service.AccountPromptInjectionState{}, err
		}
		payload = string(raw)
	}
	const revision = "COALESCE((extra->>'system_prompt_injection_revision')::bigint, 0)"
	rows, err := r.sql.QueryContext(ctx, `WITH updated AS (
 UPDATE accounts SET extra = jsonb_set(jsonb_set(COALESCE(extra, '{}'::jsonb), '{system_prompt_injection}',
   CASE WHEN $3::bigint IS NULL THEN
     jsonb_set(CASE WHEN jsonb_typeof(extra->'system_prompt_injection') = 'object'
       THEN extra->'system_prompt_injection' ELSE '{}'::jsonb END, '{enabled}', 'false'::jsonb, true)
   ELSE $2::jsonb END, true), '{system_prompt_injection_revision}', to_jsonb(`+revision+` + 1), true),
   updated_at = NOW()
 WHERE id = $1 AND deleted_at IS NULL AND `+revision+` >= 0 AND `+revision+` < 9007199254740991
   AND ($3::bigint IS NULL OR `+revision+` = $3::bigint)
 RETURNING id, extra->'system_prompt_injection' AS config, (extra->>'system_prompt_injection_revision')::bigint AS revision
), invalidated AS (
 INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
 SELECT $4, id, NULL, NULL FROM updated
) SELECT config, revision, true AS account_exists FROM updated
UNION ALL SELECT NULL::jsonb, 0::bigint, EXISTS(SELECT 1 FROM accounts WHERE id=$1 AND deleted_at IS NULL)
 WHERE NOT EXISTS(SELECT 1 FROM updated)`, id, payload, expectedRevision, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return service.AccountPromptInjectionState{}, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return service.AccountPromptInjectionState{}, err
		}
		return service.AccountPromptInjectionState{}, service.ErrAccountNotFound
	}
	var raw []byte
	var nextRevision int64
	var exists bool
	if err := rows.Scan(&raw, &nextRevision, &exists); err != nil {
		return service.AccountPromptInjectionState{}, err
	}
	if err := rows.Close(); err != nil {
		return service.AccountPromptInjectionState{}, err
	}
	if raw == nil {
		if !exists {
			return service.AccountPromptInjectionState{}, service.ErrAccountNotFound
		}
		return service.AccountPromptInjectionState{}, service.ErrPromptInjectionConflict
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, id)
	return service.ParseAccountPromptInjectionState(&service.Account{ID: id, Extra: map[string]any{
		service.AccountPromptInjectionExtraKey: json.RawMessage(raw), service.AccountPromptInjectionRevisionExtraKey: nextRevision,
	}})
}
