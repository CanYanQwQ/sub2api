package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func preserveReasoningIDsTestAccount(enabled bool) *Account {
	return &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "https://relay.example.com/v1"},
		Extra:       map[string]any{OpenAIPreserveReasoningIDsExtraKey: enabled},
	}
}

func TestNormalizeOpenAIAPIKeyStoreFalseReasoningReplayForAccountPreservesOnlyIDs(t *testing.T) {
	body := []byte(`{"model":"gpt-6.2-sol","store":false,"input":[{"type":"reasoning","id":"rs_keep","call_id":"remove","encrypted_content":"cipher","summary":null},{"type":"message","role":"user","content":"continue"}]}`)

	normalized, changed, err := normalizeOpenAIAPIKeyStoreFalseReasoningReplayForAccount(body, false, preserveReasoningIDsTestAccount(true))
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "rs_keep", gjson.GetBytes(normalized, "input.0.id").String())
	require.Equal(t, "cipher", gjson.GetBytes(normalized, "input.0.encrypted_content").String())
	require.False(t, gjson.GetBytes(normalized, "input.0.call_id").Exists())
	require.True(t, gjson.GetBytes(normalized, "input.0.summary").IsArray())

	normalized, changed, err = normalizeOpenAIAPIKeyStoreFalseReasoningReplayForAccount(body, false, preserveReasoningIDsTestAccount(false))
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(normalized, "input.0.id").Exists())

	normalized, changed, err = normalizeOpenAIAPIKeyStoreFalseReasoningReplayForAccount(body, true, preserveReasoningIDsTestAccount(true))
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(normalized, "input.0.id").Exists())
}

func TestNormalizeOpenAIAPIKeyStoreFalseReasoningReplayDecodedPreservesIDs(t *testing.T) {
	body := []byte(`{"store":false,"input":[{"type":"reasoning","type":"reasoning","id":"rs_keep","encrypted_content":"cipher","summary":[]}]}`)
	normalized, changed, err := normalizeOpenAIAPIKeyStoreFalseReasoningReplayWithOptions(body, false, openAIReasoningReplayOptions{PreserveIDs: true})
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, "rs_keep", gjson.GetBytes(normalized, "input.0.id").String())
}

func TestNormalizeOpenAIReasoningIDPreservationHTTPProtected(t *testing.T) {
	body := []byte(`{"store":false,"input":[{"type":"reasoning","id":"rs_keep","encrypted_content":"cipher","summary":[]}]}`)
	for _, enabled := range []bool{false, true} {
		for _, protected := range []bool{false, true} {
			normalized, changed, err := normalizeOpenAIAPIKeyStoreFalseReasoningReplayProtectedForAccount(body, false, preserveReasoningIDsTestAccount(enabled), protected)
			require.NoError(t, err)
			require.Equal(t, enabled || protected, gjson.GetBytes(normalized, "input.0.id").Exists())
			require.Equal(t, !enabled && !protected, changed)
		}
	}
}

func TestOpenAIResponsesCompatibilityReasoningIDPreservation(t *testing.T) {
	body := []byte(`{"type":"response.create","model":"gpt-6.2-sol","store":false,"input":[{"type":"reasoning","id":"rs_keep","encrypted_content":"cipher","summary":[]}]}`)
	for _, enabled := range []bool{false, true} {
		for _, websocket := range []bool{false, true} {
			normalized, changed, err := normalizeOpenAIResponsesCompatibilityBodyWithOptions(body, preserveReasoningIDsTestAccount(enabled), openAIResponsesCompatibilityOptions{WebSocket: websocket})
			require.NoError(t, err)
			require.Equal(t, enabled, gjson.GetBytes(normalized, "input.0.id").Exists())
			require.Equal(t, !enabled, changed)
		}
	}
	normalized, changed, err := normalizeOpenAIResponsesWebSocketCompatibilityBody(body, preserveReasoningIDsTestAccount(true), false)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, "rs_keep", gjson.GetBytes(normalized, "input.0.id").String())

	normalized, changed, err = normalizeOpenAIResponsesCompatibilityBodyWithOptions(body, preserveReasoningIDsTestAccount(true), openAIResponsesCompatibilityOptions{Compact: true})
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(normalized, "input.0.id").Exists())

	storeTrue := []byte(`{"model":"gpt-6.2-sol","store":true,"input":[{"type":"reasoning","id":"rs_keep","encrypted_content":"cipher","summary":[]}]}`)
	normalized, changed, err = normalizeOpenAIResponsesCompatibilityBodyWithOptions(storeTrue, preserveReasoningIDsTestAccount(true), openAIResponsesCompatibilityOptions{Compact: true})
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, string(storeTrue), string(normalized))
}
