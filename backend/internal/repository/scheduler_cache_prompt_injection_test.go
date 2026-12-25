package repository

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerMetadataRetainsAccountPromptInjection(t *testing.T) {
	account := service.Account{ID: 42, Extra: map[string]any{
		service.AccountPromptInjectionExtraKey: &service.AccountPromptInjectionConfig{
			Enabled: true,
			Default: &service.AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: "default guidance"},
			Models: map[string]service.AccountPromptInjectionRule{
				"model-x": {Enabled: true, Position: "append", Prompt: "model guidance"},
			},
		},
		"unrelated_secret": "must-not-enter-routing-snapshot",
	}}
	payload, err := json.Marshal(buildSchedulerMetadataAccount(account))
	require.NoError(t, err)
	var restored service.Account
	require.NoError(t, json.Unmarshal(payload, &restored))
	config, err := service.ParseAccountPromptInjectionConfig(&restored)
	require.NoError(t, err)
	require.True(t, config.Enabled)
	require.Equal(t, "model guidance", config.Models["model-x"].Prompt)
	require.NotContains(t, restored.Extra, "unrelated_secret")
	output, err := service.InjectAccountSystemPrompt(&restored, "responses", "model-x", []byte(`{"instructions":"original guidance","input":"hello"}`))
	require.NoError(t, err)
	require.Contains(t, string(output), "model guidance")
	require.NotContains(t, string(output), "default guidance")
}
