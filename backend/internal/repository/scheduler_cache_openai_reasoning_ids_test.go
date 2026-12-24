package repository

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBuildSchedulerMetadataAccountKeepsOpenAIReasoningIDOptIn(t *testing.T) {
	account := service.Account{
		ID:       42,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":  "drop-me",
			"base_url": "https://relay.example.com/v1",
		},
		Extra: map[string]any{
			service.OpenAIPreserveReasoningIDsExtraKey: true,
			"unrelated_secret":                         "drop-me",
		},
	}
	payload, err := json.Marshal(buildSchedulerMetadataAccount(account))
	require.NoError(t, err)
	var restored service.Account
	require.NoError(t, json.Unmarshal(payload, &restored))
	require.Equal(t, true, restored.Extra[service.OpenAIPreserveReasoningIDsExtraKey])
	require.Equal(t, "https://relay.example.com/v1", restored.GetOpenAIBaseURL())
	require.True(t, restored.PreserveOpenAIReasoningIDs())
	require.NotContains(t, restored.Extra, "unrelated_secret")
}
