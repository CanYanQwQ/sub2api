//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

type promptInjectionDisableRepo struct {
	AccountRepository
	calls int
	id    int64
}

func (r *promptInjectionDisableRepo) DisableAccountPromptInjection(_ context.Context, id int64) (AccountPromptInjectionState, error) {
	r.calls++
	r.id = id
	return AccountPromptInjectionState{AccountID: id, Config: AccountPromptInjectionConfig{Enabled: false}, Revision: 1}, nil
}

func TestAccountPromptInjectionDisableUsesAtomicCapability(t *testing.T) {
	repo := &promptInjectionDisableRepo{}
	svc := &adminServiceImpl{accountRepo: repo}
	config, err := svc.DisableAccountPromptInjection(context.Background(), 17)
	require.NoError(t, err)
	require.False(t, config.Config.Enabled)
	require.Equal(t, 1, repo.calls)
	require.EqualValues(t, 17, repo.id)
	_, err = svc.DisableAccountPromptInjection(context.Background(), 0)
	require.Error(t, err)
	require.Equal(t, 1, repo.calls)
	_, err = (&adminServiceImpl{}).DisableAccountPromptInjection(context.Background(), 17)
	require.ErrorContains(t, err, "atomic prompt injection disable is unavailable")
	_, err = svc.DisableAccountPromptInjection(adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{
		Policy: adminaccess.Policy{FullAccess: true},
	}), 17)
	require.NoError(t, err)
	require.Equal(t, 2, repo.calls)
}

func (r *promptInjectionDisableRepo) SaveAccountPromptInjection(_ context.Context, id, revision int64, config AccountPromptInjectionConfig) (AccountPromptInjectionState, error) {
	r.calls++
	r.id = id
	return AccountPromptInjectionState{AccountID: id, Config: config, Revision: revision + 1}, nil
}

func TestAccountPromptInjectionSaveRequiresValidRevision(t *testing.T) {
	repo := &promptInjectionDisableRepo{}
	svc := &adminServiceImpl{accountRepo: repo}
	state, err := svc.SaveAccountPromptInjection(context.Background(), 17, 3, AccountPromptInjectionConfig{})
	require.NoError(t, err)
	require.EqualValues(t, 4, state.Revision)
	for _, revision := range []int64{-1, AccountPromptInjectionMaxRevision} {
		_, err := svc.SaveAccountPromptInjection(context.Background(), 17, revision, AccountPromptInjectionConfig{})
		require.Error(t, err)
	}
	require.Equal(t, 1, repo.calls)
	_, err = svc.SaveAccountPromptInjection(WithObserverScope(context.Background(), []int64{25}), 17, 0, AccountPromptInjectionConfig{})
	require.ErrorIs(t, err, ErrPromptInjectionAccessDenied)
}

func TestAccountPromptInjectionStateRevision(t *testing.T) {
	state, err := ParseAccountPromptInjectionState(&Account{ID: 17})
	require.NoError(t, err)
	require.Zero(t, state.Revision)
	for _, revision := range []any{int64(-1), "1", 0.5, AccountPromptInjectionMaxRevision + 1} {
		_, err := ParseAccountPromptInjectionState(&Account{Extra: map[string]any{AccountPromptInjectionRevisionExtraKey: revision}})
		require.Error(t, err)
	}
}

func TestAccountPromptInjectionDisableRejectsRestrictedCallers(t *testing.T) {
	for _, ctx := range []context.Context{
		WithObserverScope(context.Background(), []int64{25}),
		adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{}}),
	} {
		repo := &promptInjectionDisableRepo{}
		svc := &adminServiceImpl{accountRepo: repo}
		_, err := svc.DisableAccountPromptInjection(ctx, 17)
		require.ErrorIs(t, err, ErrPromptInjectionAccessDenied)
		require.Zero(t, repo.calls)
	}
}
