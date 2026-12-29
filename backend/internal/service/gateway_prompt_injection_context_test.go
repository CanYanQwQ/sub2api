package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type gatewayPromptPolicyRepository struct {
	AccountRepository
	mu      sync.Mutex
	account *Account
	err     error
	reads   int
}

func (r *gatewayPromptPolicyRepository) GetByID(context.Context, int64) (*Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	return r.account, r.err
}

func (r *gatewayPromptPolicyRepository) setAccount(account *Account) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.account = account
}

func gatewayPromptTestAccount(id int64, prompt string) *Account {
	return &Account{ID: id, Extra: map[string]any{AccountPromptInjectionExtraKey: AccountPromptInjectionConfig{
		Enabled: true,
		Default: &AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: prompt},
	}}}
}

func TestGatewayPromptInjectionRequestScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		method, path string
		enabled      bool
	}{
		{http.MethodPost, "/v1/chat/completions", true},
		{http.MethodPost, "/chat/completions", true},
		{http.MethodPost, "/v1/responses", true},
		{http.MethodGet, "/responses", true},
		{http.MethodGet, "/backend-api/codex/responses", true},
		{http.MethodPost, "/v1/responses/compact", false},
		{http.MethodPost, "/v1/responses/input_tokens", false},
		{http.MethodPost, "/v1/images/generations", false},
		{http.MethodPost, "/v1/messages", false},
		{http.MethodGet, "/v1/models", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			router := gin.New()
			router.Use(GatewayPromptInjectionRequest())
			router.Handle(tc.method, tc.path, func(c *gin.Context) {
				scope, _ := c.Request.Context().Value(gatewayPromptInjectionContextKey{}).(*gatewayPromptInjectionScope)
				require.Equal(t, tc.enabled, scope != nil)
				c.Status(http.StatusNoContent)
			})
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			require.Equal(t, http.StatusNoContent, recorder.Code)
		})
	}
}

func TestGatewayPromptInjectionRefreshesOnlyPolicyPerTurn(t *testing.T) {
	selected := gatewayPromptTestAccount(7, "old policy")
	selected.Extra["unrelated"] = "selected snapshot"
	repo := &gatewayPromptPolicyRepository{account: gatewayPromptTestAccount(7, "first policy")}
	svc := &OpenAIGatewayService{accountRepo: repo}
	source := []byte(`{"model":"final-model","instructions":"client instruction","input":"hello"}`)
	background, err := svc.injectGatewayAccountPrompt(context.Background(), nil, selected, "responses", "final-model", source)
	require.NoError(t, err)
	require.Equal(t, source, background)
	require.Zero(t, repo.reads)
	ctx := WithGatewayPromptInjection(context.Background())
	first, err := svc.injectGatewayAccountPrompt(ctx, nil, selected, "responses", "final-model", source)
	require.NoError(t, err)
	require.Contains(t, gjson.GetBytes(first, "instructions").String(), "first policy")
	repo.setAccount(gatewayPromptTestAccount(7, "second policy"))
	second, err := svc.injectGatewayAccountPrompt(ctx, nil, selected, "responses", "final-model", first)
	require.NoError(t, err)
	require.Contains(t, gjson.GetBytes(second, "instructions").String(), "second policy")
	require.NotContains(t, gjson.GetBytes(second, "instructions").String(), "first policy")
	require.Equal(t, 1, strings.Count(gjson.GetBytes(second, "instructions").String(), accountPromptInjectionBegin))
	repo.setAccount(&Account{ID: 7})
	disabled, err := svc.injectGatewayAccountPrompt(ctx, nil, selected, "responses", "final-model", second)
	require.NoError(t, err)
	require.Equal(t, "client instruction", gjson.GetBytes(disabled, "instructions").String())
	selectedPolicy, ok := selected.Extra[AccountPromptInjectionExtraKey].(AccountPromptInjectionConfig)
	require.True(t, ok)
	require.Contains(t, selectedPolicy.Default.Prompt, "old policy")
	require.Equal(t, "selected snapshot", selected.Extra["unrelated"])
	repo.err = errors.New("unavailable")
	_, err = svc.injectGatewayAccountPrompt(ctx, nil, selected, "responses", "final-model", source)
	require.ErrorContains(t, err, "read current account prompt policy")
}

func TestGatewayPromptInjectionReceiptBindsWholeBodyAccountAndModel(t *testing.T) {
	account := gatewayPromptTestAccount(8, "managed policy")
	svc := &OpenAIGatewayService{}
	ctx := WithGatewayPromptInjection(context.Background())
	source := []byte(`{"model":"final-model","instructions":"client policy","input":[{"role":"user","content":"keep task"}],"tools":[{"type":"function","name":"keep_tool"}]}`)
	out, err := svc.injectGatewayAccountPrompt(ctx, nil, account, "responses", "final-model", source)
	require.NoError(t, err)
	validation, err := gatewayPromptInjectionValidationBody(ctx, account, out)
	require.NoError(t, err)
	require.JSONEq(t, string(source), string(validation))
	require.Contains(t, gjson.GetBytes(out, "instructions").String(), "managed policy", "validation must not mutate the wire body")
	for _, tc := range []struct {
		path  string
		value any
	}{
		{"input.0.content", "tampered task"},
		{"tools.0.name", "tampered_tool"},
		{"instructions", "tampered policy"},
		{"model", "other-model"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			tampered, err := sjson.SetBytes(out, tc.path, tc.value)
			require.NoError(t, err)
			validation, err := gatewayPromptInjectionValidationBody(ctx, account, tampered)
			require.NoError(t, err)
			require.Equal(t, tampered, validation)
		})
	}
	validation, err = gatewayPromptInjectionValidationBody(ctx, &Account{ID: 99}, out)
	require.NoError(t, err)
	require.Equal(t, out, validation)
	validation, err = gatewayPromptInjectionValidationBody(WithGatewayPromptInjection(context.Background()), account, out)
	require.NoError(t, err)
	require.Equal(t, out, validation)
}

func TestGatewayPromptInjectionReceiptRestoresOnlyTrustedInputCleanup(t *testing.T) {
	account := gatewayPromptTestAccount(9, "current policy")
	svc := &OpenAIGatewayService{}
	ctx := WithGatewayPromptInjection(context.Background())
	source := []byte(`{"model":"final-model","input":[{"role":"system","content":"<sub2api-system-prompt>old policy</sub2api-system-prompt>keep original"},{"role":"user","content":"keep task"}]}`)
	out, err := svc.injectGatewayAccountPrompt(ctx, nil, account, "responses", "final-model", source)
	require.NoError(t, err)
	require.NotContains(t, gjson.GetBytes(out, "input").String(), "old policy")
	validation, err := gatewayPromptInjectionValidationBody(ctx, account, out)
	require.NoError(t, err)
	require.JSONEq(t, string(source), string(validation))
	require.Equal(t, openAIAgentRecoveryInputDigest(source), openAIAgentRecoveryInputDigest(validation))
	tampered, err := sjson.SetBytes(out, "input.1.content", "changed task")
	require.NoError(t, err)
	validation, err = gatewayPromptInjectionValidationBody(ctx, account, tampered)
	require.NoError(t, err)
	require.Equal(t, tampered, validation)
	require.NotEqual(t, openAIAgentRecoveryInputDigest(source), openAIAgentRecoveryInputDigest(validation))
}

func TestGatewayPromptInjectionWSLeavesControlFramesAndScopesInstructions(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := gatewayPromptTestAccount(10, "current policy")
	ctx := WithGatewayPromptInjection(context.Background())
	cancel := []byte(`{"type":"response.cancel"}`)
	out, err := svc.injectGatewayAccountWSPrompt(ctx, nil, account, "final-model", cancel)
	require.NoError(t, err)
	require.Equal(t, cancel, out)
	source := []byte(`{"type":"response.create","response":{"model":"final-model","instructions":"client instruction","input":"next turn"}}`)
	out, err = svc.injectGatewayAccountWSPrompt(ctx, nil, account, "final-model", source)
	require.NoError(t, err)
	require.Contains(t, gjson.GetBytes(out, "response.instructions").String(), "current policy")
	require.Equal(t, "next turn", gjson.GetBytes(out, "response.input").String())
}
