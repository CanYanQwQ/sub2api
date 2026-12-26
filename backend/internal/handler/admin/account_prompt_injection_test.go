package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type promptInjectionAdminStub struct {
	*stubAdminService
	accounts map[int64]*service.Account
	fail     int64
	writes   int
	disables int
	reads    int
}

func (s *promptInjectionAdminStub) GetAccount(_ context.Context, id int64) (*service.Account, error) {
	s.reads++
	if account := s.accounts[id]; account != nil {
		return account, nil
	}
	return nil, service.ErrAccountNotFound
}

func (s *promptInjectionAdminStub) DisableAccountPromptInjection(_ context.Context, id int64) (service.AccountPromptInjectionState, error) {
	if id == s.fail {
		return service.AccountPromptInjectionState{}, errors.New("private database detail")
	}
	account := s.accounts[id]
	if account == nil {
		return service.AccountPromptInjectionState{}, service.ErrAccountNotFound
	}
	state, err := service.ParseAccountPromptInjectionState(account)
	if err != nil {
		return state, err
	}
	state.Config.Enabled = false
	state.Revision++
	if account.Extra == nil {
		account.Extra = map[string]any{}
	}
	account.Extra[service.AccountPromptInjectionExtraKey] = state.Config
	account.Extra[service.AccountPromptInjectionRevisionExtraKey] = state.Revision
	s.disables++
	return state, nil
}

func (s *promptInjectionAdminStub) SaveAccountPromptInjection(ctx context.Context, id, revision int64, config service.AccountPromptInjectionConfig) (service.AccountPromptInjectionState, error) {
	account := s.accounts[id]
	if account == nil {
		return service.AccountPromptInjectionState{}, service.ErrAccountNotFound
	}
	state, err := service.ParseAccountPromptInjectionState(account)
	if err != nil {
		return state, err
	}
	if state.Revision != revision {
		return state, service.ErrPromptInjectionConflict
	}
	if err := s.UpdateAccountExtra(ctx, id, map[string]any{
		service.AccountPromptInjectionExtraKey: config, service.AccountPromptInjectionRevisionExtraKey: revision + 1,
	}); err != nil {
		return state, err
	}
	return service.ParseAccountPromptInjectionState(account)
}

func (s *promptInjectionAdminStub) GetAccountsByIDs(_ context.Context, ids []int64) ([]*service.Account, error) {
	accounts := []*service.Account{}
	for _, id := range ids {
		if account := s.accounts[id]; account != nil {
			accounts = append(accounts, account)
		}
	}
	return accounts, nil
}

func (s *promptInjectionAdminStub) UpdateAccountExtra(_ context.Context, id int64, updates map[string]any) error {
	if id == s.fail {
		return errors.New("private database detail")
	}
	// Emulate a JSON persistence round trip, including unrelated runtime keys.
	data, err := json.Marshal(updates)
	if err != nil {
		return err
	}
	var restored map[string]any
	if err := json.Unmarshal(data, &restored); err != nil {
		return err
	}
	if s.accounts[id].Extra == nil {
		s.accounts[id].Extra = map[string]any{}
	}
	for key, value := range restored {
		s.accounts[id].Extra[key] = value
	}
	s.writes++
	return nil
}

func promptInjectionHandlerFixture(t *testing.T) (*gin.Engine, *promptInjectionAdminStub) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	stub := &promptInjectionAdminStub{
		stubAdminService: newStubAdminService(),
		accounts: map[int64]*service.Account{
			1: {ID: 1, Extra: map[string]any{"runtime_counter": float64(9)}, Credentials: map[string]any{"api_key": "never-return-this", "model_mapping": map[string]any{"fast": "model-x", "careful": "model-x"}}},
			2: {ID: 2},
		},
	}
	h := &AccountHandler{adminService: stub}
	router := gin.New()
	router.GET("/accounts/:id/prompt-injection", h.GetPromptInjection)
	router.GET("/accounts/:id/prompt-injection/models", h.GetPromptInjectionModels)
	router.POST("/accounts/:id/prompt-injection/disable", h.DisablePromptInjection)
	router.PUT("/accounts/prompt-injection", h.SavePromptInjection)
	return router, stub
}

func TestAccountPromptInjectionDisableChangesOnlySavedFlag(t *testing.T) {
	router, stub := promptInjectionHandlerFixture(t)
	config := service.AccountPromptInjectionConfig{Enabled: true,
		Default: &service.AccountPromptInjectionRule{Enabled: true, Position: "append", Prompt: "saved default"},
		Models:  map[string]service.AccountPromptInjectionRule{"model-x": {Enabled: true, Position: "prepend", Prompt: "saved model"}},
	}
	stub.accounts[1].Extra[service.AccountPromptInjectionExtraKey] = config
	stub.accounts[2].Extra = map[string]any{service.AccountPromptInjectionExtraKey: config}
	for i := 0; i < 2; i++ {
		rec := promptInjectionCall(router, http.MethodPost, "/accounts/1/prompt-injection/disable", "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		require.EqualValues(t, 1, gjson.Get(rec.Body.String(), "data.account_id").Int())
		require.False(t, gjson.Get(rec.Body.String(), "data.config.enabled").Bool())
		require.EqualValues(t, i+1, gjson.Get(rec.Body.String(), "data.revision").Int())
		require.Equal(t, "saved default", gjson.Get(rec.Body.String(), "data.config.default.prompt").String())
		require.Equal(t, "saved model", gjson.Get(rec.Body.String(), "data.config.models.model-x.prompt").String())
		require.NotContains(t, rec.Body.String(), "never-return-this")
	}
	other, err := service.ParseAccountPromptInjectionConfig(stub.accounts[2])
	require.NoError(t, err)
	require.True(t, other.Enabled)
	require.EqualValues(t, 9, stub.accounts[1].Extra["runtime_counter"])
	require.Zero(t, stub.writes, "disable must not submit a full policy update")
	require.Zero(t, stub.reads, "disable must not read and later replace a stale policy")
	require.Equal(t, 2, stub.disables)
}

func TestAccountPromptInjectionDisableRejectsBodyAndInvalidID(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"1", `{}`}, {"1", `{"config":{"enabled":true}}`}, {"1", " "}, {"0", ""}, {"no", ""},
	} {
		t.Run(tc.path+tc.body, func(t *testing.T) {
			router, stub := promptInjectionHandlerFixture(t)
			rec := promptInjectionCall(router, http.MethodPost, "/accounts/"+tc.path+"/prompt-injection/disable", tc.body)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Zero(t, stub.disables)
		})
	}
	router, stub := promptInjectionHandlerFixture(t)
	require.Equal(t, http.StatusNotFound, promptInjectionCall(router, http.MethodPost, "/accounts/99/prompt-injection/disable", "").Code)
	stub.fail = 1
	rec := promptInjectionCall(router, http.MethodPost, "/accounts/1/prompt-injection/disable", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.NotContains(t, rec.Body.String(), "private database detail")
}

func promptInjectionCall(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	return rec
}

func TestAccountPromptInjectionSaveReadAndModelNames(t *testing.T) {
	router, stub := promptInjectionHandlerFixture(t)
	rec := promptInjectionCall(router, http.MethodGet, "/accounts/1/prompt-injection", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.False(t, gjson.Get(rec.Body.String(), "data.config.enabled").Bool())
	require.NotContains(t, rec.Body.String(), "never-return-this")
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

	config := `{"enabled":true,"default":{"enabled":true,"position":"prepend","prompt":"请用中文回答"},"models":{"model-x":{"enabled":true,"position":"append","prompt":"检查代码边界"}}}`
	rec = promptInjectionCall(router, http.MethodPut, "/accounts/prompt-injection", `{"account_ids":[1],"expected_revision":0,"config":`+config+`}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.EqualValues(t, 1, gjson.Get(rec.Body.String(), "data.success").Int())
	require.EqualValues(t, 0, gjson.Get(rec.Body.String(), "data.failed").Int())
	require.EqualValues(t, 9, stub.accounts[1].Extra["runtime_counter"])
	for _, id := range []string{"1"} {
		rec = promptInjectionCall(router, http.MethodGet, "/accounts/"+id+"/prompt-injection", "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, config, gjson.Get(rec.Body.String(), "data.config").Raw)
		require.EqualValues(t, 1, gjson.Get(rec.Body.String(), "data.revision").Int())
	}
	rec = promptInjectionCall(router, http.MethodGet, "/accounts/1/prompt-injection/models", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "model-x", gjson.Get(rec.Body.String(), "data.models.0.id").String())
	require.JSONEq(t, `["careful","fast"]`, gjson.Get(rec.Body.String(), "data.models.0.aliases").Raw)
	require.True(t, gjson.Get(rec.Body.String(), "data.warnings").IsArray())
	require.NotContains(t, rec.Body.String(), "never-return-this")
}

func TestAccountPromptInjectionRejectsInvalidBatchWithoutWrites(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"account_ids":[1],"config":null}`,
		`{"account_ids":[1,1],"config":{"enabled":false}}`,
		`{"account_ids":[0],"config":{"enabled":false}}`,
		`{"account_ids":[1],"config":{"enabled":true,"default":{"enabled":true,"position":"replace","prompt":"bad"}}}`,
		`{"account_ids":[1],"config":{"enabled":true,"default":{"enabled":true,"position":"append","prompt":" "}}}`,
		`{"account_ids":[1],"config":{"enabled":false},"credentials":{"api_key":"overwrite"}}`,
		`{"account_ids":[1],"config":{"enabled":false,"unknown":true}}`,
		`{"account_ids":[1],"config":{"enabled":false}} {}`,
	} {
		t.Run(body, func(t *testing.T) {
			body = strings.Replace(body, `"config":`, `"expected_revision":0,"config":`, 1)
			router, stub := promptInjectionHandlerFixture(t)
			rec := promptInjectionCall(router, http.MethodPut, "/accounts/prompt-injection", body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Zero(t, stub.writes)
		})
	}
}

func TestAccountPromptInjectionReportsSaveFailure(t *testing.T) {
	router, stub := promptInjectionHandlerFixture(t)
	stub.fail = 2
	rec := promptInjectionCall(router, http.MethodPut, "/accounts/prompt-injection", `{"account_ids":[2],"expected_revision":0,"config":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.EqualValues(t, 0, gjson.Get(rec.Body.String(), "data.success").Int())
	require.EqualValues(t, 1, gjson.Get(rec.Body.String(), "data.failed").Int())
	require.JSONEq(t, `[]`, gjson.Get(rec.Body.String(), "data.success_ids").Raw)
	require.JSONEq(t, `[2]`, gjson.Get(rec.Body.String(), "data.failed_ids").Raw)
	require.NotContains(t, rec.Body.String(), "private database detail")
	require.Zero(t, stub.writes)
	for _, path := range []string{"/accounts/0/prompt-injection", "/accounts/no/prompt-injection", "/accounts/3/prompt-injection"} {
		rec = promptInjectionCall(router, http.MethodGet, path, "")
		require.GreaterOrEqual(t, rec.Code, 400)
	}
}

func TestAccountPromptInjectionSaveRejectsStaleAndMissingRevisions(t *testing.T) {
	router, stub := promptInjectionHandlerFixture(t)
	body := `{"account_ids":[1],"expected_revision":0,"config":{"enabled":true,"default":{"enabled":true,"position":"prepend","prompt":"old page"}}}`
	rec := promptInjectionCall(router, http.MethodPost, "/accounts/1/prompt-injection/disable", "")
	require.Equal(t, http.StatusOK, rec.Code)
	rec = promptInjectionCall(router, http.MethodPut, "/accounts/prompt-injection", body)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), "PROMPT_INJECTION_CONFLICT")
	require.Zero(t, stub.writes)
	for _, body := range []string{
		`{"account_ids":[1],"config":{"enabled":false}}`,
		`{"account_ids":[1],"expected_revision":null,"config":{"enabled":false}}`,
		`{"account_ids":[1],"expected_revision":-1,"config":{"enabled":false}}`,
		`{"account_ids":[1],"expected_revision":0.5,"config":{"enabled":false}}`,
		`{"account_ids":[1,2],"expected_revision":0,"config":{"enabled":false}}`,
	} {
		require.Equal(t, http.StatusBadRequest, promptInjectionCall(router, http.MethodPut, "/accounts/prompt-injection", body).Code)
	}
	state, err := service.ParseAccountPromptInjectionState(stub.accounts[1])
	require.NoError(t, err)
	require.False(t, state.Config.Enabled)
	require.EqualValues(t, 1, state.Revision)
}

func TestAccountPromptInjectionModelPickerUsesFinalUpstreamNames(t *testing.T) {
	for _, tc := range []struct {
		name, platform, accountType string
		mapping                     map[string]any
		extra                       map[string]any
		want                        string
		absent                      string
	}{
		{"oauth effort alias", service.PlatformOpenAI, service.AccountTypeOAuth, map[string]any{"fast": "gpt-5.4-high"}, nil, "gpt-5.4", "gpt-5.4-high"},
		{"deepseek context suffix", service.PlatformDeepseek, service.AccountTypeAPIKey, map[string]any{"fast": "deepseek-flash[1m]"}, nil, "deepseek-flash", "deepseek-flash[1m]"},
		{"mapping once", service.PlatformOpenAI, service.AccountTypeAPIKey, map[string]any{"a": "b", "b": "c"}, nil, "b", "a"},
		{"passthrough bypasses mapping", service.PlatformOpenAI, service.AccountTypeAPIKey, map[string]any{"fast": "different-target"}, map[string]any{"openai_passthrough": true}, "fast", "different-target"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, stub := promptInjectionHandlerFixture(t)
			account := stub.accounts[1]
			account.Platform, account.Type, account.Extra = tc.platform, tc.accountType, tc.extra
			account.Credentials = map[string]any{"model_mapping": tc.mapping}
			rec := promptInjectionCall(router, http.MethodGet, "/accounts/1/prompt-injection/models", "")
			require.Equal(t, http.StatusOK, rec.Code)
			ids := []string{}
			for _, model := range gjson.Get(rec.Body.String(), "data.models").Array() {
				ids = append(ids, model.Get("id").String())
			}
			require.Contains(t, ids, tc.want)
			require.NotContains(t, ids, tc.absent)
		})
	}
}
