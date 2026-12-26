//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type promptDisableQueryGate struct {
	sqlExecutor
	started chan struct{}
	fail    bool
}

func (g *promptDisableQueryGate) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if g.started != nil {
		close(g.started)
	}
	if g.fail {
		args = append([]any(nil), args...)
		args[3] = nil // Reject outbox insert; the policy mutation must roll back too.
	}
	return g.sqlExecutor.QueryContext(ctx, query, args...)
}

func TestAccountPromptInjectionDisablePreservesConcurrentPolicy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repo, account := accountExtraIntentFixture(t)
	_, other := accountExtraIntentFixture(t)
	policy := func(prompt string) service.AccountPromptInjectionConfig {
		return service.AccountPromptInjectionConfig{Enabled: true, Models: map[string]service.AccountPromptInjectionRule{
			"model-a": {Enabled: true, Position: "append", Prompt: prompt},
		}}
	}
	writer := repo.(service.AccountPromptInjectionWriter)
	_, err := writer.SaveAccountPromptInjection(ctx, account.ID, 0, policy("old"))
	require.NoError(t, err)
	_, err = writer.SaveAccountPromptInjection(ctx, other.ID, 0, policy("other account"))
	require.NoError(t, err)
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	raw, err := json.Marshal(policy("concurrently saved"))
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `UPDATE accounts SET extra = extra || jsonb_build_object('system_prompt_injection', $2::jsonb, 'system_prompt_injection_revision', 2, 'concurrent_extra', 'kept') WHERE id=$1`, account.ID, string(raw))
	require.NoError(t, err)
	gate := &promptDisableQueryGate{sqlExecutor: integrationDB, started: make(chan struct{})}
	disabler := newAccountRepositoryWithSQL(integrationEntClient, gate, nil)
	type result struct {
		config service.AccountPromptInjectionState
		err    error
	}
	done := make(chan result, 1)
	go func() {
		config, err := disabler.DisableAccountPromptInjection(ctx, account.ID)
		done <- result{config, err}
	}()
	select {
	case <-gate.started:
	case <-ctx.Done():
		t.Fatal("disable did not start")
	}
	require.NoError(t, tx.Commit())
	var disabled result
	select {
	case disabled = <-done:
	case <-ctx.Done():
		t.Fatal("disable did not finish")
	}
	require.NoError(t, disabled.err)
	require.False(t, disabled.config.Config.Enabled)
	require.EqualValues(t, 3, disabled.config.Revision)
	require.Equal(t, "concurrently saved", disabled.config.Config.Models["model-a"].Prompt)
	require.True(t, disabled.config.Config.Models["model-a"].Enabled)
	current, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "kept", current.Extra["concurrent_extra"])
	require.Equal(t, account.Credentials, current.Credentials)
	stored, err := service.ParseAccountPromptInjectionState(current)
	require.NoError(t, err)
	require.Equal(t, disabled.config, stored)
	otherCurrent, err := repo.GetByID(ctx, other.ID)
	require.NoError(t, err)
	otherConfig, err := service.ParseAccountPromptInjectionConfig(otherCurrent)
	require.NoError(t, err)
	require.True(t, otherConfig.Enabled)
	require.Equal(t, "other account", otherConfig.Models["model-a"].Prompt)
}

func TestAccountPromptInjectionDisableMissingPolicyAndAtomicFailure(t *testing.T) {
	ctx := context.Background()
	repo, account := accountExtraIntentFixture(t)
	disabler := repo.(service.AccountPromptInjectionDisabler)
	for i := 0; i < 2; i++ {
		config, err := disabler.DisableAccountPromptInjection(ctx, account.ID)
		require.NoError(t, err)
		require.Equal(t, service.AccountPromptInjectionConfig{}, config.Config)
		require.EqualValues(t, i+1, config.Revision)
	}
	_, err := repo.(service.AccountPromptInjectionWriter).SaveAccountPromptInjection(ctx, account.ID, 2, service.AccountPromptInjectionConfig{
		Enabled: true, Default: &service.AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: "must survive rollback"},
	})
	require.NoError(t, err)
	failing := newAccountRepositoryWithSQL(integrationEntClient, &promptDisableQueryGate{sqlExecutor: integrationDB, fail: true}, nil)
	_, err = failing.DisableAccountPromptInjection(ctx, account.ID)
	require.Error(t, err)
	current, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	config, err := service.ParseAccountPromptInjectionConfig(current)
	require.NoError(t, err)
	require.True(t, config.Enabled)
	require.Equal(t, "must survive rollback", config.Default.Prompt)
	_, err = disabler.DisableAccountPromptInjection(ctx, 0)
	require.ErrorIs(t, err, service.ErrAccountNotFound)
}

func TestAccountPromptInjectionRevisionRejectsStaleReenable(t *testing.T) {
	ctx := context.Background()
	repo, account := accountExtraIntentFixture(t)
	writer := repo.(service.AccountPromptInjectionWriter)
	config := service.AccountPromptInjectionConfig{Enabled: true, Default: &service.AccountPromptInjectionRule{
		Enabled: true, Position: "prepend", Prompt: "saved policy",
	}}
	first, err := writer.SaveAccountPromptInjection(ctx, account.ID, 0, config)
	require.NoError(t, err)
	require.EqualValues(t, 1, first.Revision)
	stale, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	off, err := repo.(service.AccountPromptInjectionDisabler).DisableAccountPromptInjection(ctx, account.ID)
	require.NoError(t, err)
	require.EqualValues(t, 2, off.Revision)
	_, err = writer.SaveAccountPromptInjection(ctx, account.ID, first.Revision, config)
	require.ErrorIs(t, err, service.ErrPromptInjectionConflict)
	staleExtra := map[string]any{
		service.AccountPromptInjectionExtraKey: config, service.AccountPromptInjectionRevisionExtraKey: int64(1),
		"other_setting": "kept",
	}
	require.NoError(t, repo.UpdateExtra(ctx, account.ID, staleExtra))
	_, err = repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Extra: staleExtra})
	require.NoError(t, err)
	partial, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "kept", partial.Extra["other_setting"])
	stale.Name = "ordinary stale edit"
	require.NoError(t, repo.Update(ctx, stale))
	current, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	state, err := service.ParseAccountPromptInjectionState(current)
	require.NoError(t, err)
	require.False(t, state.Config.Enabled)
	require.EqualValues(t, 2, state.Revision)
	require.Equal(t, config.Default.Prompt, state.Config.Default.Prompt)
	// A fresh dedicated save is still allowed to explicitly re-enable.
	latest, err := writer.SaveAccountPromptInjection(ctx, account.ID, state.Revision, config)
	require.NoError(t, err)
	require.True(t, latest.Config.Enabled)
	require.EqualValues(t, 3, latest.Revision)
}
