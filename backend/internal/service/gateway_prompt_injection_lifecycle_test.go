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
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayPromptInjectionCleansBeforeResponsesChatConversion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, route := range []string{"responses", "responses-shaped-chat"} {
		for _, position := range []string{"prepend", "append"} {
			for _, state := range []string{"updated", "disabled", "removed"} {
				t.Run(route+"/"+position+"/"+state, func(t *testing.T) {
					old := accountPromptFragment(&AccountPromptInjectionRule{Prompt: "old managed policy"})
					quote := "a user-owned quotation: " + accountPromptFragment(&AccountPromptInjectionRule{Prompt: "quoted policy"})
					body := promptInjectionJSON(t, map[string]any{
						"model": "gpt-5.4", "stream": false, "instructions": "client instructions",
						"input": []any{
							map[string]any{"role": "user", "content": "first question"},
							map[string]any{"role": "assistant", "content": "previous reply"},
							map[string]any{"role": "system", "content": "original system" + old},
							map[string]any{"role": "developer", "content": []any{map[string]any{"type": "input_text", "text": old + "original developer"}}},
							map[string]any{"role": "user", "content": quote},
							map[string]any{"role": "user", "content": "next question"},
						},
					})
					original := bytes.Clone(body)
					account := rawChatCompletionsTestAccount()
					account.Extra = map[string]any{
						"upstream_pool_id":      1,
						"upstream_model_routes": map[string]any{"gpt-5.4": map[string]any{"protocol": "chat_completions"}},
					}
					if state != "removed" {
						account.Extra[AccountPromptInjectionExtraKey] = AccountPromptInjectionConfig{
							Enabled: state == "updated",
							Default: &AccountPromptInjectionRule{Enabled: true, Position: position, Prompt: "new managed policy"},
						}
					}
					upstream := &httpUpstreamRecorder{resp: &http.Response{
						StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
						Body: io.NopCloser(strings.NewReader(`{"id":"chatcmpl_lifecycle","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)),
					}}
					svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
					ctx := WithGatewayPromptInjection(context.Background())
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+route, bytes.NewReader(body)).WithContext(ctx)
					if route == "responses" {
						_, err := svc.forwardResponsesViaRawChatCompletions(ctx, c, account, body, time.Now())
						require.NoError(t, err)
					} else {
						_, err := svc.ForwardAsChatCompletions(ctx, c, account, body, "", "")
						require.NoError(t, err)
					}
					require.Len(t, upstream.bodies, 1)
					wire := upstream.bodies[0]
					require.NotContains(t, string(wire), "old managed policy")
					require.Contains(t, string(wire), "original system")
					require.Contains(t, string(wire), "original developer")
					require.Contains(t, string(wire), "previous reply")
					require.Contains(t, string(wire), "first question")
					require.Contains(t, string(wire), "next question")
					quotePreserved := false
					for _, message := range gjson.GetBytes(wire, "messages").Array() {
						if message.Get("role").String() == "user" && message.Get("content").String() == quote {
							quotePreserved = true
						}
					}
					require.True(t, quotePreserved, "ordinary user text must not be stripped")
					if state == "updated" {
						require.Equal(t, 1, strings.Count(string(wire), "new managed policy"))
					} else {
						require.NotContains(t, string(wire), "new managed policy")
					}
					require.Equal(t, original, body, "conversion must not mutate the caller's request")
				})
			}
		}
	}
}

func TestGatewayPromptInjectionDisabledFreshAndReplayedRequests(t *testing.T) {
	for _, protocol := range []string{"chat", "responses"} {
		t.Run(protocol, func(t *testing.T) {
			selected := gatewayPromptTestAccount(17, "old account policy")
			disabled := gatewayPromptTestAccount(17, "old account policy")
			policy := disabled.Extra[AccountPromptInjectionExtraKey].(AccountPromptInjectionConfig)
			policy.Enabled = false
			disabled.Extra[AccountPromptInjectionExtraKey] = policy
			repo := &gatewayPromptPolicyRepository{account: disabled}
			svc := &OpenAIGatewayService{accountRepo: repo}
			body := []byte(`{"model":"m","instructions":"client instruction","input":"fresh task"}`)
			if protocol == "chat" {
				body = []byte(`{"model":"m","messages":[{"role":"system","content":"client instruction"},{"role":"user","content":"fresh task"}]}`)
			}
			fresh, err := svc.injectGatewayAccountPrompt(WithGatewayPromptInjection(context.Background()), nil, selected, protocol, "m", body)
			require.NoError(t, err)
			require.Equal(t, body, fresh, "a stale selected account cannot inject into a fresh request after disable")
			replayed, err := InjectAccountSystemPrompt(selected, protocol, "m", body)
			require.NoError(t, err)
			require.Contains(t, string(replayed), "old account policy")
			cleaned, err := svc.injectGatewayAccountPrompt(WithGatewayPromptInjection(context.Background()), nil, selected, protocol, "m", replayed)
			require.NoError(t, err)
			require.NotContains(t, string(cleaned), "old account policy")
			require.JSONEq(t, string(body), string(cleaned))
			require.Equal(t, 2, repo.reads)
		})
	}
}
