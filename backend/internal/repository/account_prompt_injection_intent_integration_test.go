//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountPromptInjectionIntentPreservesLatestPolicyAtRowLock(t *testing.T) {
	for _, route := range []string{"admin", "account-service"} {
		for _, observer := range []bool{false, true} {
			for _, change := range []string{"replace", "delete"} {
				t.Run(route+map[bool]string{false: "/admin", true: "/observer"}[observer]+"/"+change, func(t *testing.T) {
					ctx := context.Background()
					var groupID int64
					if observer {
						group, err := integrationEntClient.Group.Create().
							SetName(fmt.Sprintf("prompt-injection-observer-%d", time.Now().UnixNano())).
							SetPlatform(service.PlatformAnthropic).Save(ctx)
						require.NoError(t, err)
						groupID = group.ID
						t.Cleanup(func() {
							require.NoError(t, integrationEntClient.Group.DeleteOneID(groupID).Exec(context.Background()))
						})
					}
					repo, account := accountExtraIntentFixture(t)
					if observer {
						require.NoError(t, repo.BindGroups(ctx, account.ID, []int64{groupID}))
					}
					policy := func(prompt string) map[string]any {
						return map[string]any{"enabled": true, "default": map[string]any{"enabled": true, "position": "prepend", "prompt": prompt}}
					}
					old, latest := policy("old policy"), policy("latest administrator policy")
					require.NoError(t, repo.UpdateExtra(ctx, account.ID, map[string]any{service.AccountPromptInjectionExtraKey: old}))
					gate := &accountExtraIntentReadRepo{AdminAccountRepository: repo}
					read := false
					gate.afterRead = func(ctx context.Context, stale *service.Account) error {
						read = true
						require.Equal(t, old, stale.Extra[service.AccountPromptInjectionExtraKey])
						if change == "delete" {
							_, err := integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=extra-'system_prompt_injection' WHERE id=$1`, account.ID)
							return err
						}
						return repo.UpdateExtra(ctx, account.ID, map[string]any{service.AccountPromptInjectionExtraKey: latest})
					}
					extra := map[string]any{"other_setting": "saved"}
					if observer {
						ctx = service.WithObserverScope(ctx, []int64{groupID})
						extra[service.AccountPromptInjectionExtraKey] = policy("observer cannot set this")
					}
					name := "prompt-intent-renamed"
					var saved *service.Account
					var err error
					if route == "admin" {
						saved, err = accountExtraIntentAdmin(gate).UpdateAccount(ctx, account.ID, &service.UpdateAccountInput{Name: name, Extra: extra})
					} else {
						saved, err = service.NewAccountService(gate, nil, nil).Update(ctx, account.ID, service.UpdateAccountRequest{Name: &name, Extra: &extra})
					}
					require.NoError(t, err)
					require.True(t, read)
					got, err := repo.GetByID(ctx, account.ID)
					require.NoError(t, err)
					require.Equal(t, name, got.Name)
					require.Equal(t, "saved", got.Extra["other_setting"])
					for _, result := range []*service.Account{got, saved} {
						if change == "delete" {
							require.NotContains(t, result.Extra, service.AccountPromptInjectionExtraKey)
						} else {
							require.Equal(t, latest, result.Extra[service.AccountPromptInjectionExtraKey])
						}
					}
				})
			}
		}
	}
}
