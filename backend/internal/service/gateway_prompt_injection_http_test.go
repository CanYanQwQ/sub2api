//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayPromptInjectionHTTPFailoverUsesEachFinalAccountModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := WithGatewayPromptInjection(context.Background())
	source := []byte(`{"model":"alias-model","stream":false,"instructions":"client policy","input":"original task"}`)
	unchangedSource := append([]byte(nil), source...)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(source)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"type":"rate_limit_error","message":"rate limited"}}`))},
		{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"resp_123","status":"completed","model":"base-model-b","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`))},
	}}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	first := openAIFailoverCachedBodyTestAccount(1, "account-a", map[string]any{"alias-model": "base-model-a"})
	second := openAIFailoverCachedBodyTestAccount(2, "account-b", map[string]any{"alias-model": "base-model-b"})
	for _, tc := range []struct {
		account       *Account
		model, prompt string
	}{
		{first, "base-model-a", "account A policy"},
		{second, "base-model-b", "account B policy"},
	} {
		tc.account.Extra = map[string]any{AccountPromptInjectionExtraKey: AccountPromptInjectionConfig{
			Enabled: true,
			Default: &AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: "wrong default"},
			Models:  map[string]AccountPromptInjectionRule{tc.model: {Enabled: true, Position: "append", Prompt: tc.prompt}},
		}}
	}
	_, err := svc.Forward(ctx, c, first, source)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	_, err = svc.Forward(ctx, c, second, source)
	require.NoError(t, err)
	require.Len(t, upstream.bodies, 2)
	require.Contains(t, gjson.GetBytes(upstream.bodies[0], "instructions").String(), "account A policy")
	secondInstructions := gjson.GetBytes(upstream.bodies[1], "instructions").String()
	require.Contains(t, secondInstructions, "account B policy")
	require.NotContains(t, secondInstructions, "account A policy")
	require.NotContains(t, secondInstructions, "wrong default")
	require.Equal(t, "original task", gjson.GetBytes(upstream.bodies[1], "input.0.content").String())
	require.Equal(t, "user", gjson.GetBytes(upstream.bodies[1], "input.0.role").String())
	require.Equal(t, unchangedSource, source)
}

func TestGatewayPromptInjectionSharedChatSendPreservesToolMessages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := WithGatewayPromptInjection(context.Background())
	source := []byte(`{"model":"provider-model","stream":false,"messages":[{"role":"system","content":"client policy"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"tool","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":"tool result"}]}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(source)).WithContext(ctx)
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := rawChatCompletionsTestAccount()
	account.Extra = gatewayPromptTestAccount(account.ID, "managed chat policy").Extra
	response, err := svc.sendCCUpstreamRequest(ctx, c, account, "https://relay.example/v1/chat/completions", source, false, "fixture", "", "")
	require.NoError(t, err)
	defer response.Body.Close()
	require.Len(t, upstream.bodies, 1)
	out := upstream.bodies[0]
	require.Contains(t, gjson.GetBytes(out, "messages.0.content").String(), "managed chat policy")
	require.Contains(t, gjson.GetBytes(out, "messages.0.content").String(), "client policy")
	require.JSONEq(t, gjson.GetBytes(source, "messages.1").Raw, gjson.GetBytes(out, "messages.1").Raw)
	require.JSONEq(t, gjson.GetBytes(source, "messages.2").Raw, gjson.GetBytes(out, "messages.2").Raw)
}

func TestGatewayPromptInjectionChecksContextLimitAfterInjection(t *testing.T) {
	svc := &OpenAIGatewayService{billingService: longContextTestBilling(100, false)}
	source := []byte(`{"model":"context-policy-test","input":"short task"}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := WithGatewayPromptInjection(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(source)).WithContext(ctx)
	c.Set("api_key", &APIKey{})
	require.NoError(t, svc.checkAPIKeyLongContextBeforeSend(ctx, c, source, "context-policy-test"))
	account := gatewayPromptTestAccount(11, strings.Repeat("context ", 150))
	_, err := svc.injectGatewayAccountPrompt(ctx, c, account, "responses", "context-policy-test", source)
	var policyErr *APIKeyLongContextError
	require.ErrorAs(t, err, &policyErr)
	require.Equal(t, "context_length_exceeded", policyErr.Code)
}

func TestGatewayPromptInjectionHTTPBuildersBindReceiptAfterLiteMetadataAdaptation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := []byte(`{"model":"gpt-5.5","instructions":"client instruction","input":[{"role":"user","content":"task"}],"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true","keep":"yes"}}`)
	for _, passthrough := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "passthrough"}[passthrough], func(t *testing.T) {
			ctx := WithGatewayPromptInjection(context.Background())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
			account := openAIFailoverCachedBodyTestAccount(12, "lite-account", nil)
			account.Extra = gatewayPromptTestAccount(account.ID, "managed policy").Extra
			svc := &OpenAIGatewayService{}
			var request *http.Request
			var err error
			if passthrough {
				request, err = svc.buildUpstreamRequestOpenAIPassthrough(ctx, c, account, source, "fixture")
			} else {
				request, err = svc.buildUpstreamRequest(ctx, c, account, source, "fixture", false, "", false)
			}
			require.NoError(t, err)
			wire, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			_ = request.Body.Close()
			require.False(t, isOpenAIResponsesLiteWebSocketPayload(wire))
			require.Contains(t, gjson.GetBytes(wire, "instructions").String(), "managed policy")
			require.Equal(t, int64(len(wire)), request.ContentLength)
			replayed, err := request.GetBody()
			require.NoError(t, err)
			again, err := io.ReadAll(replayed)
			require.NoError(t, err)
			_ = replayed.Close()
			require.Equal(t, wire, again)
			validation, err := gatewayPromptInjectionValidationBody(request.Context(), account, wire)
			require.NoError(t, err)
			require.Equal(t, "client instruction", gjson.GetBytes(validation, "instructions").String())
			require.JSONEq(t, gjson.GetBytes(source, "input").Raw, gjson.GetBytes(validation, "input").Raw)
			require.Equal(t, "yes", gjson.GetBytes(validation, "client_metadata.keep").String())
			require.False(t, isOpenAIResponsesLiteWebSocketPayload(validation))
		})
	}
}
