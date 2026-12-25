package service

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func promptInjectionRecoveryBody(t *testing.T) []byte {
	t.Helper()
	old := accountPromptFragment(&AccountPromptInjectionRule{Prompt: "previous policy"})
	return promptInjectionJSON(t, map[string]any{
		"model": "gpt-6-astra", "instructions": "client-owned top instructions",
		"input": []any{
			map[string]any{"role": "system", "content": []any{map[string]any{"type": "input_text", "text": "client-owned rules" + old, "cache_control": map[string]any{"type": "ephemeral"}}}},
			map[string]any{"role": "user", "content": "client-owned task"},
		},
		"tools":       []any{map[string]any{"type": "function", "name": "inspect", "parameters": map[string]any{"type": "object"}}},
		"tool_choice": "auto",
	})
}

func TestAccountPromptInjectionReceiptRetainsActualHTTPReplayGuards(t *testing.T) {
	for _, mutation := range []string{"intact", "task", "system", "instructions", "tools", "tool_choice", "ambiguous"} {
		t.Run(mutation, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			account := promptInjectionAccount("prepend", "current policy")
			account.ID, account.Platform, account.Type = 2, PlatformOpenAI, AccountTypeAPIKey
			before := promptInjectionRecoveryBody(t)
			c, _ := newTurnStateTestContext(t, 715, "fixture-prompt-injection")
			// Model an already frozen 409 replay, using the same actual-send
			// control/input guards as the existing native replay regressions.
			r := &openAIAgentRecoveryRequest{
				omittedHistory: true, keyID: 715, model: "gpt-6-astra", session: "fixture-prompt-injection",
				inputDigest: openAIAgentRecoveryInputDigest(before), replayControlsDigest: openAI409ControlsDigest(before),
				controlFingerprints: openAI409FingerprintControls(before),
			}
			ctx := WithGatewayPromptInjection(context.WithValue(context.Background(), openAIAgentRecoveryContextKey{}, r))
			wire, err := svc.injectGatewayAccountPrompt(ctx, c, account, "responses", "gpt-6-astra", before)
			require.NoError(t, err)
			require.NotEqual(t, gjson.GetBytes(before, "input").Raw, gjson.GetBytes(wire, "input").Raw)
			require.Contains(t, gjson.GetBytes(wire, "instructions").String(), "current policy")
			switch mutation {
			case "task":
				wire, err = sjson.SetBytes(wire, "input.1.content", "changed task")
			case "system":
				wire, err = sjson.SetBytes(wire, "input.0.content.0.text", "changed client rules")
			case "instructions":
				wire, err = sjson.SetBytes(wire, "instructions", "changed client instructions")
			case "tools":
				wire, err = sjson.SetBytes(wire, "tools.0.name", "different_tool")
			case "tool_choice":
				wire, err = sjson.SetBytes(wire, "tool_choice", "none")
			case "ambiguous":
				wire = append([]byte(`{"input":[],`), wire[1:]...)
			}
			require.NoError(t, err)
			validation, err := gatewayPromptInjectionValidationBody(ctx, account, wire)
			require.NoError(t, err)
			if mutation == "intact" {
				require.JSONEq(t, string(before), string(validation))
			} else {
				require.Equal(t, wire, validation, "a changed final request must not borrow a trusted instruction receipt")
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://native.example/v1/responses", bytes.NewReader(wire))
			require.NoError(t, err)
			finish, err := svc.prepareOpenAIAgentRecoveryAttempt(ctx, account, request)
			defer finish(false)
			if mutation == "intact" {
				require.NoError(t, err)
				require.Contains(t, string(wire), "current policy", "proof validation must not rewrite the real wire")
			} else {
				require.Error(t, err, "the original actual-send replay guard must still reject unrelated changes")
			}
		})
	}
}

func TestAccountPromptInjectionReceiptIsScopedAndChained(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	account := promptInjectionAccount("prepend", "policy one")
	account.ID = 21
	ctx := WithGatewayPromptInjection(context.Background())
	before := promptInjectionRecoveryBody(t)
	first, err := svc.injectGatewayAccountPrompt(ctx, nil, account, "responses", "gpt-6-astra", before)
	require.NoError(t, err)
	account.Extra = promptInjectionAccount("append", "policy two").Extra
	second, err := svc.injectGatewayAccountPrompt(ctx, nil, account, "responses", "gpt-6-astra", first)
	require.NoError(t, err)
	restored, err := gatewayPromptInjectionValidationBody(ctx, account, second)
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(restored))
	for _, other := range []context.Context{context.Background(), WithGatewayPromptInjection(context.Background())} {
		unchanged, err := gatewayPromptInjectionValidationBody(other, account, second)
		require.NoError(t, err)
		require.Equal(t, second, unchanged)
	}
	wrongAccount := *account
	wrongAccount.ID++
	unchanged, err := gatewayPromptInjectionValidationBody(ctx, &wrongAccount, second)
	require.NoError(t, err)
	require.Equal(t, second, unchanged)
	wrongModel, err := sjson.SetBytes(second, "model", "other-model")
	require.NoError(t, err)
	unchanged, err = gatewayPromptInjectionValidationBody(ctx, account, wrongModel)
	require.NoError(t, err)
	require.Equal(t, wrongModel, unchanged)
}

func TestAccountPromptInjectionReceiptRetainsFrozenWSInputGuard(t *testing.T) {
	for _, mutation := range []string{"intact", "task", "opaque", "system"} {
		t.Run(mutation, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
			parent := WithGatewayPromptInjection(context.Background())
			manager, c, account := issue715WSManager(t, svc, parent)
			defer manager.abort()
			// Opaque history cannot be locally token-counted. This is a valid
			// long-context-enabled customer, not an absent customer policy.
			getAPIKeyFromContext(c).AllowLongContext = true
			account.Extra = promptInjectionAccount("prepend", "current WS policy").Extra
			source := promptInjectionRecoveryBody(t)
			source, err := sjson.SetRawBytes(source, "input.-1", []byte(gjson.Get(issue715OpaqueBody, "input.0").Raw))
			require.NoError(t, err)
			prepared, err := manager.prepareReadable(account, source)
			require.NoError(t, err)
			wire, err := svc.injectGatewayAccountPrompt(parent, c, account, "responses", "gpt-6-astra", prepared)
			require.NoError(t, err)
			switch mutation {
			case "task":
				wire, err = sjson.SetBytes(wire, "input.1.content", "changed WS task")
			case "opaque":
				wire, err = sjson.SetBytes(wire, "input.2.content.1.encrypted_content", "changed opaque item")
			case "system":
				wire, err = sjson.SetBytes(wire, "input.0.content.0.text", "changed client WS rules")
			}
			require.NoError(t, err)
			err = manager.beginSocket(account, source, wire, "wss://native.example/v1/responses", http.Header{"Authorization": {"Bearer fixture"}}, "ctx_pool")
			if mutation == "intact" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestAccountPromptInjectionStillRejectsOpaqueContextForRestrictedKey(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"gpt-6-astra": {InputCostPerToken: 1e-6, OutputCostPerToken: 2e-6, LongContextInputTokenThreshold: 1_000_000, LongContextInputCostMultiplier: 2},
	}})
	c, _ := newTurnStateTestContext(t, 715, "fixture-prompt-opaque-context")
	SetOpenAIClientTransport(c, OpenAIClientTransportWS)
	account := promptInjectionAccount("prepend", "current policy")
	account.ID = 2
	body, err := sjson.SetRawBytes(promptInjectionRecoveryBody(t), "input.-1", []byte(gjson.Get(issue715OpaqueBody, "input.0").Raw))
	require.NoError(t, err)
	ctx := WithGatewayPromptInjection(context.Background())
	_, err = svc.injectGatewayAccountPrompt(ctx, c, account, "responses", "gpt-6-astra", body)
	var policyErr *APIKeyLongContextError
	require.ErrorAs(t, err, &policyErr)
	require.Equal(t, "context_unverifiable", policyErr.Code, "a large pricing window cannot make encrypted history measurable")
	getAPIKeyFromContext(c).AllowLongContext = true
	out, err := svc.injectGatewayAccountPrompt(ctx, c, account, "responses", "gpt-6-astra", body)
	require.NoError(t, err)
	require.Contains(t, gjson.GetBytes(out, "instructions").String(), "current policy")
}

func TestAccountPromptInjectionMeasuresFinalPayloadAgainstCustomerWindow(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"context-policy-test": {InputCostPerToken: 1e-6, OutputCostPerToken: 2e-6, LongContextInputTokenThreshold: 10_000, LongContextInputCostMultiplier: 2},
	}})
	c, _ := newTurnStateTestContext(t, 715, "fixture-prompt-context-window")
	SetOpenAIClientTransport(c, OpenAIClientTransportWS)
	key := getAPIKeyFromContext(c)
	key.ContextTokenLimit = 64
	account := promptInjectionAccount("prepend", strings.Repeat("policy ", 200))
	account.ID = 2
	body := []byte(`{"model":"context-policy-test","instructions":"original","input":[{"role":"user","content":"hello"}]}`)
	ctx := WithGatewayPromptInjection(context.Background())
	require.NoError(t, svc.CheckAPIKeyLongContext(ctx, key, body, "context-policy-test"))
	_, err := svc.injectGatewayAccountPrompt(ctx, c, account, "responses", "context-policy-test", body)
	var policyErr *APIKeyLongContextError
	require.ErrorAs(t, err, &policyErr)
	require.Equal(t, "context_length_exceeded", policyErr.Code, "the added prompt must count toward the actual customer limit")
	key.ContextTokenLimit = 10_000
	out, err := svc.injectGatewayAccountPrompt(ctx, c, account, "responses", "context-policy-test", body)
	require.NoError(t, err)
	require.Contains(t, gjson.GetBytes(out, "instructions").String(), "policy ")
}
