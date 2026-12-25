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
			capture := &openAIWSCaptureConn{events: [][]byte{completed(1), completed(2)}}
			dialer := &openAIWSCaptureDialer{conn: capture}
			passthroughUpstream := newStagedPassthroughConn()
			defer passthroughUpstream.Close()
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(dialer)
			defer pool.Close()
			httpUpstream := &httpUpstreamRecorder{responses: []*http.Response{
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(completed(1)) + "\n\n"))},
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(completed(2)) + "\n\n"))},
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
			settled := make(chan struct{}, 2)
			hooks := &OpenAIWSIngressHooks{AfterTurn: func(turn int, result *OpenAIForwardResult, turnErr error) {
				if turnErr == nil && result != nil {
					if turn == 1 {
						repo.setAccount(gatewayPromptTestAccount(account.ID, "second turn policy"))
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
			var passthroughBodies [][]byte
			for turn := 1; turn <= 2; turn++ {
				payload := fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","instructions":"client instruction","input":"task %d","stream":false}`, turn)
				if turn == 2 {
					payload = `{"type":"response.create","instructions":"client instruction","input":"task 2","stream":false}`
				}
				require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(payload)))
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
			}
			require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("session did not finish")
			}
			var bodies [][]byte
			if mode == OpenAIWSIngressModeHTTPBridge {
				bodies = httpUpstream.bodies
			} else if mode == OpenAIWSIngressModePassthrough {
				bodies = passthroughBodies
			} else {
				for _, frame := range capture.writes {
					bodies = append(bodies, payloadAsJSONBytes(frame))
				}
			}
			require.Len(t, bodies, 2)
			firstPolicy := gjson.GetBytes(bodies[0], "instructions").String()
			secondPolicy := gjson.GetBytes(bodies[1], "instructions").String()
			require.Contains(t, firstPolicy, "first turn policy")
			require.Contains(t, secondPolicy, "second turn policy")
			require.NotContains(t, secondPolicy, "first turn policy")
			require.Contains(t, secondPolicy, "client instruction")
			require.Equal(t, 1, strings.Count(secondPolicy, accountPromptInjectionBegin))
		})
	}
}
