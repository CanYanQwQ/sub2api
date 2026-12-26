//go:build unit

package service

import (
	"context"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
)

type promptInjectionAccessRepo struct {
	longContextBillingRepoStub
	provided bool
	scoped   bool
	updates  map[string]any
}

func (r *promptInjectionAccessRepo) BindGroups(_ context.Context, _ int64, _ []int64) error {
	return nil
}

func (r *promptInjectionAccessRepo) Update(ctx context.Context, account *Account) error {
	r.provided, r.scoped = AccountExtraUpdateFieldProvided(ctx, AccountPromptInjectionExtraKey)
	r.account = account
	return nil
}

func (r *promptInjectionAccessRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.updates = maps.Clone(updates)
	return nil
}

func (r *promptInjectionAccessRepo) BulkUpdate(_ context.Context, _ []int64, updates AccountBulkUpdate) (int64, error) {
	r.updates = maps.Clone(updates.Extra)
	return 1, nil
}

func TestAccountPromptInjectionObserverWritesStripOnlyPolicy(t *testing.T) {
	for _, route := range []string{"admin-create", "account-create", "admin-update", "account-update", "admin-extra", "admin-bulk"} {
		for _, observer := range []bool{false, true} {
			t.Run(route+map[bool]string{false: "/admin", true: "/observer"}[observer], func(t *testing.T) {
				policy := promptInjectionAccount("prepend", "administrator policy").Extra[AccountPromptInjectionExtraKey]
				extra := map[string]any{AccountPromptInjectionExtraKey: policy, AccountPromptInjectionRevisionExtraKey: int64(99), "other_setting": "saved"}
				repo := &promptInjectionAccessRepo{longContextBillingRepoStub: longContextBillingRepoStub{account: &Account{
					ID: 1, Name: "original", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{25},
					Credentials: map[string]any{"api_key": "synthetic"}, Extra: map[string]any{},
				}}}
				ctx := context.Background()
				if observer {
					ctx = WithObserverScope(ctx, []int64{25})
				}
				admin := &adminServiceImpl{accountRepo: repo}
				var err error
				switch route {
				case "admin-create":
					_, err = admin.CreateAccount(ctx, &CreateAccountInput{Name: "created", Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: extra, GroupIDs: []int64{25}, SkipDefaultGroupBind: true, SkipMixedChannelCheck: true})
				case "account-create":
					_, err = NewAccountService(repo, nil, nil).Create(ctx, CreateAccountRequest{Name: "created", Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: extra})
				case "admin-update":
					_, err = admin.UpdateAccount(ctx, 1, &UpdateAccountInput{Name: "saved", Extra: extra})
				case "account-update":
					_, err = NewAccountService(repo, nil, nil).Update(ctx, 1, UpdateAccountRequest{Extra: &extra})
				case "admin-extra":
					err = admin.UpdateAccountExtra(ctx, 1, extra)
				case "admin-bulk":
					var result *BulkUpdateAccountsResult
					result, err = admin.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: extra})
					if err == nil {
						require.Equal(t, 1, result.Success)
					}
				}
				require.NoError(t, err)
				received := repo.account.Extra
				if route == "admin-extra" || route == "admin-bulk" {
					received = repo.updates
				}
				require.Equal(t, "saved", received["other_setting"])
				if observer || (route != "admin-create" && route != "account-create") {
					require.NotContains(t, received, AccountPromptInjectionExtraKey)
				} else {
					require.Equal(t, policy, received[AccountPromptInjectionExtraKey])
				}
				require.NotContains(t, received, AccountPromptInjectionRevisionExtraKey)
				if route == "admin-update" || route == "account-update" {
					require.True(t, repo.scoped)
					require.False(t, repo.provided, "ordinary editors cannot own the revision-checked policy")
				}
				require.Equal(t, policy, extra[AccountPromptInjectionExtraKey], "stripping must clone the caller map")
			})
		}
	}
}

func TestAccountPromptInjectionOmittedUpdateDoesNotOwnStoredPolicy(t *testing.T) {
	for _, extra := range []map[string]any{nil, {"other_setting": "saved"}} {
		ctx := withAccountExtraUpdateFields(context.Background(), extra)
		provided, scoped := AccountExtraUpdateFieldProvided(ctx, AccountPromptInjectionExtraKey)
		require.True(t, scoped)
		require.False(t, provided)
	}
	ctx := withAccountExtraUpdateFields(context.Background(), accountPromptInjectionWritableExtra(context.Background(), map[string]any{
		AccountPromptInjectionExtraKey: nil, AccountPromptInjectionRevisionExtraKey: int64(3),
	}))
	provided, scoped := AccountExtraUpdateFieldProvided(ctx, AccountPromptInjectionExtraKey)
	require.True(t, scoped)
	require.False(t, provided, "ordinary administrator edits cannot clear a revision-checked policy")
	provided, scoped = AccountExtraUpdateFieldProvided(ctx, AccountPromptInjectionRevisionExtraKey)
	require.True(t, scoped)
	require.False(t, provided)
}
