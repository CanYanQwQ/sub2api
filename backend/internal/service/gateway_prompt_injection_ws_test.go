//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayPromptInjectionWebSocketModesRefreshNextTurn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModePassthrough, OpenAIWSIngressModeHTTPBridge} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.OAuthEnabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
			cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
			cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
			cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
			cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			completed := func(turn int) []byte {
				return []byte(fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_injection_%d","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`, turn))
			}
			capture := &openAIWSCaptureConn{events: [][]byte{completed(1), completed(2), completed(3), completed(4)}}
			dialer := &openAIWSCaptureDialer{conn: capture}
			passthroughUpstream := newStagedPassthroughConn()
			defer passthroughUpstream.Close()
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(dialer)
			defer pool.Close()
			httpUpstream := &httpUpstreamRecorder{responses: []*http.Response{
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(completed(1)) + "\n\n"))},
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(completed(2)) + "\n\n"))},
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(completed(3)) + "\n\n"))},
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(completed(4)) + "\n\n"))},
			}}
			account := &Account{
				ID: 30, Name: "prompt-injection-ws", Platform: PlatformOpenAI,
				Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
				Credentials: map[string]any{"api_key": "fixture"},
				Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": mode},
			}
			repo := &gatewayPromptPolicyRepository{account: gatewayPromptTestAccount(account.ID, "first turn policy")}
			svc := &OpenAIGatewayService{
				cfg: cfg, accountRepo: repo, httpUpstream: httpUpstream, cache: &stubGatewayCache{},
				openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(),
				openaiWSPool: pool, openaiWSPassthroughDialer: &stagedPassthroughDialer{conn: passthroughUpstream},
			}
			done := make(chan error, 1)
			settled := make(chan struct{}, 4)
			hooks := &OpenAIWSIngressHooks{AfterTurn: func(turn int, result *OpenAIForwardResult, turnErr error) {
				if turnErr == nil && result != nil {
					if turn == 2 {
						repo.setAccount(gatewayPromptTestAccount(account.ID, "second turn policy"))
					} else if turn == 3 {
						disabled := gatewayPromptTestAccount(account.ID, "second turn policy")
						policy := disabled.Extra[AccountPromptInjectionExtraKey].(AccountPromptInjectionConfig)
						policy.Enabled = false
						disabled.Extra[AccountPromptInjectionExtraKey] = policy
						repo.setAccount(disabled)
					}
					settled <- struct{}{}
				}
			}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					done <- err
					return
				}
				defer conn.CloseNow()
				ctx := WithGatewayPromptInjection(r.Context())
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = r.WithContext(ctx)
				_, first, err := conn.Read(ctx)
				if err != nil {
					done <- err
					return
				}
				done <- svc.ProxyResponsesWebSocketFromClient(ctx, c, conn, account, "fixture", first, hooks)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			require.NoError(t, err)
			defer client.CloseNow()
			var passthroughBodies, bodies [][]byte
			previousInstructions := "client instruction"
			for turn := 1; turn <= 4; turn++ {
				developer := "original developer instruction"
				if turn > 1 {
					start := strings.Index(previousInstructions, accountPromptInjectionBegin)
					end := strings.Index(previousInstructions, accountPromptInjectionEnd)
					require.GreaterOrEqual(t, start, 0)
					require.Greater(t, end, start)
					developer += "\n\n" + previousInstructions[start:end+len(accountPromptInjectionEnd)] + "\n\n"
				}
				payload := map[string]any{
					"type": "response.create", "instructions": previousInstructions, "stream": false,
					"input": []any{
						map[string]any{"role": "user", "content": fmt.Sprintf("task %d", turn)},
						map[string]any{"role": "developer", "content": developer},
					},
				}
				if turn == 1 {
					payload["model"] = "gpt-5.1"
				}
				require.NoError(t, client.Write(ctx, coderws.MessageText, promptInjectionJSON(t, payload)))
				if mode == OpenAIWSIngressModePassthrough {
					select {
					case wire := <-passthroughUpstream.writes:
						passthroughBodies = append(passthroughBodies, wire)
					case <-ctx.Done():
						t.Fatal("passthrough did not write the current turn")
					}
					passthroughUpstream.Send(string(completed(turn)))
				}
				for {
					_, event, err := client.Read(ctx)
					require.NoError(t, err)
					if gjson.GetBytes(event, "type").String() == "response.completed" {
						break
					}
				}
				select {
				case <-settled:
				case <-ctx.Done():
					t.Fatal("turn did not settle")
				}
				var wire []byte
				if mode == OpenAIWSIngressModeHTTPBridge {
					require.Len(t, httpUpstream.bodies, turn)
					wire = httpUpstream.bodies[turn-1]
				} else if mode == OpenAIWSIngressModePassthrough {
					wire = passthroughBodies[turn-1]
				} else {
					capture.mu.Lock()
					captured := append([]map[string]any(nil), capture.writes...)
					capture.mu.Unlock()
					require.Len(t, captured, turn)
					wire = payloadAsJSONBytes(captured[turn-1])
				}
				bodies = append(bodies, wire)
				instructions := gatewayPromptWSInstructionText(wire)
				require.Contains(t, instructions, "client instruction")
				require.Contains(t, instructions, "original developer instruction")
				require.Equal(t, fmt.Sprintf("task %d", turn), gjson.GetBytes(wire, "input.0.content").String())
				if turn <= 2 {
					require.Equal(t, 1, strings.Count(instructions, "first turn policy"))
					require.NotContains(t, instructions, "second turn policy")
					require.Equal(t, 1, strings.Count(instructions, accountPromptInjectionBegin))
				} else if turn == 3 {
					require.NotContains(t, instructions, "first turn policy")
					require.Equal(t, 1, strings.Count(instructions, "second turn policy"))
					require.Equal(t, 1, strings.Count(instructions, accountPromptInjectionBegin))
				} else {
					require.NotContains(t, instructions, "first turn policy")
					require.NotContains(t, instructions, "second turn policy")
					require.NotContains(t, instructions, accountPromptInjectionBegin)
					require.NotContains(t, instructions, accountPromptInjectionEnd)
				}
				previousInstructions = gjson.GetBytes(wire, "instructions").String()
			}
			require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("session did not finish")
			}
			require.Len(t, bodies, 4)
		})
	}
}

func gatewayPromptWSInstructionText(body []byte) string {
	text := gjson.GetBytes(body, "instructions").String()
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if role := item.Get("role").String(); role != "system" && role != "developer" {
			continue
		}
		content := item.Get("content")
		if content.Type == gjson.String {
			text += content.String()
		} else {
			for _, block := range content.Array() {
				text += block.Get("text").String()
			}
		}
	}
	return text
}

func TestGatewayPromptInjectionNestedWebSocketPolicyLifecycle(t *testing.T) {
	account := gatewayPromptTestAccount(31, "first turn policy")
	repo := &gatewayPromptPolicyRepository{account: account}
	svc := &OpenAIGatewayService{accountRepo: repo}
	ctx := WithGatewayPromptInjection(context.Background())
	frame := []byte(`{"type":"response.create","response":{"model":"gpt-5.1","instructions":"client instruction","input":[{"role":"developer","content":"original developer instruction"},{"role":"user","content":"task"}]}}`)
	for turn := 1; turn <= 4; turn++ {
		if turn == 3 {
			repo.setAccount(gatewayPromptTestAccount(account.ID, "second turn policy"))
		} else if turn == 4 {
			disabled := gatewayPromptTestAccount(account.ID, "second turn policy")
			policy := disabled.Extra[AccountPromptInjectionExtraKey].(AccountPromptInjectionConfig)
			policy.Enabled = false
			disabled.Extra[AccountPromptInjectionExtraKey] = policy
			repo.setAccount(disabled)
		}
		out, err := svc.injectGatewayAccountWSPrompt(ctx, nil, account, "gpt-5.1", frame)
		require.NoError(t, err)
		require.Equal(t, "response.create", gjson.GetBytes(out, "type").String())
		instructions := gatewayPromptWSInstructionText([]byte(gjson.GetBytes(out, "response").Raw))
		require.Contains(t, instructions, "client instruction")
		require.Contains(t, instructions, "original developer instruction")
		if turn <= 2 {
			require.Equal(t, 1, strings.Count(instructions, "first turn policy"))
			require.NotContains(t, instructions, "second turn policy")
		} else if turn == 3 {
			require.NotContains(t, instructions, "first turn policy")
			require.Equal(t, 1, strings.Count(instructions, "second turn policy"))
		} else {
			require.NotContains(t, instructions, "first turn policy")
			require.NotContains(t, instructions, "second turn policy")
			require.NotContains(t, instructions, accountPromptInjectionBegin)
		}
		frame = out
	}
}
