package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreserveOpenAIReasoningIDs(t *testing.T) {
	tests := []struct {
		name     string
		platform string
		typeName string
		baseURL  string
		flag     any
		expected bool
	}{
		{name: "compatible API key opt in", platform: PlatformOpenAI, typeName: AccountTypeAPIKey, baseURL: "https://relay.example.com/v1", flag: true, expected: true},
		{name: "official OpenAI unchanged", platform: PlatformOpenAI, typeName: AccountTypeAPIKey, baseURL: "https://api.openai.com/v1", flag: true},
		{name: "empty base URL unchanged", platform: PlatformOpenAI, typeName: AccountTypeAPIKey, flag: true},
		{name: "OAuth ineligible", platform: PlatformOpenAI, typeName: AccountTypeOAuth, baseURL: "https://relay.example.com/v1", flag: true},
		{name: "other platform ineligible", platform: PlatformDeepseek, typeName: AccountTypeAPIKey, baseURL: "https://relay.example.com/v1", flag: true},
		{name: "missing flag defaults off", platform: PlatformOpenAI, typeName: AccountTypeAPIKey, baseURL: "https://relay.example.com/v1"},
		{name: "false flag off", platform: PlatformOpenAI, typeName: AccountTypeAPIKey, baseURL: "https://relay.example.com/v1", flag: false},
		{name: "string flag rejected", platform: PlatformOpenAI, typeName: AccountTypeAPIKey, baseURL: "https://relay.example.com/v1", flag: "true"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			account := &Account{
				Platform:    test.platform,
				Type:        test.typeName,
				Credentials: map[string]any{"base_url": test.baseURL},
			}
			if test.flag != nil {
				account.Extra = map[string]any{OpenAIPreserveReasoningIDsExtraKey: test.flag}
			}
			require.Equal(t, test.expected, account.PreserveOpenAIReasoningIDs())
		})
	}
	var absent *Account
	require.False(t, absent.PreserveOpenAIReasoningIDs())
}
