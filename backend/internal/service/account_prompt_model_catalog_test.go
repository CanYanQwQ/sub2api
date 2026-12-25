package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPromptInjectionCatalogNormalizesWithoutMappingTwice(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"a": "b", "b": "c"}},
	}
	require.Equal(t, "b", NormalizePromptInjectionUpstreamModelID(account, "b"))
	account.Type = AccountTypeOAuth
	require.Equal(t, "gpt-5.4", NormalizePromptInjectionUpstreamModelID(account, "gpt-5.4-high"))
	account.Extra = map[string]any{"openai_passthrough": true}
	require.Equal(t, "gpt-5.4-high", NormalizePromptInjectionUpstreamModelID(account, "gpt-5.4-high"))
	account.Platform, account.Type, account.Extra = PlatformDeepseek, AccountTypeAPIKey, nil
	require.Equal(t, "deepseek-flash", NormalizePromptInjectionUpstreamModelID(account, "deepseek-flash[1m]"))
}
