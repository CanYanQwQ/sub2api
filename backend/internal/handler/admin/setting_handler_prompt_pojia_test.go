package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type promptPojiaSettingRepoStub struct {
	values   map[string]string
	saved    string
	savedKey string
}

func (s *promptPojiaSettingRepoStub) Get(context.Context, string) (*service.Setting, error) {
	panic("unexpected Get call")
}

func (s *promptPojiaSettingRepoStub) GetValue(_ context.Context, key string) (string, error) {
	if value, ok := s.values[key]; ok {
		return value, nil
	}
	// The production repository reports a missing key as not-found.
	return "", service.ErrSettingNotFound
}

func (s *promptPojiaSettingRepoStub) Set(_ context.Context, key, value string) error {
	s.savedKey = key
	s.saved = value
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[key] = value
	return nil
}

func (s *promptPojiaSettingRepoStub) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *promptPojiaSettingRepoStub) SetMultiple(context.Context, map[string]string) error {
	panic("unexpected SetMultiple call")
}

func (s *promptPojiaSettingRepoStub) GetAll(context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *promptPojiaSettingRepoStub) Delete(context.Context, string) error {
	panic("unexpected Delete call")
}

func newPromptPojiaTestHandler(t *testing.T, stored map[string]string) (*SettingHandler, *promptPojiaSettingRepoStub) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	repo := &promptPojiaSettingRepoStub{values: stored}
	svc := service.NewSettingService(repo, &config.Config{})
	return NewSettingHandler(svc, nil, nil, nil, nil, nil, nil), repo
}

func doPromptPojiaRequest(t *testing.T, h *SettingHandler, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/prompt-pojia-template", bytes.NewReader([]byte(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	c.Set(string(middleware.ContextKeyUserRole), "admin")
	if method == http.MethodGet {
		h.GetPromptPojiaTemplate(c)
	} else {
		h.UpdatePromptPojiaTemplate(c)
	}
	return rec
}

func decodePromptPojiaResponse(t *testing.T, rec *httptest.ResponseRecorder) (int, service.AccountPojiaTemplate, bool) {
	t.Helper()
	var resp struct {
		Code int `json:"code"`
		Data struct {
			System    string `json:"system"`
			Tail      string `json:"tail"`
			Anchor    string `json:"anchor"`
			IsDefault bool   `json:"isDefault"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp.Code, service.AccountPojiaTemplate{System: resp.Data.System, Tail: resp.Data.Tail, Anchor: resp.Data.Anchor}, resp.Data.IsDefault
}

func TestPromptPojiaTemplateGetReturnsStoredTemplate(t *testing.T) {
	h, _ := newPromptPojiaTestHandler(t, map[string]string{
		service.SettingKeyPromptPojiaTemplate: `{"system":"sys","tail":"tail","anchor":"anchor"}`,
	})
	rec := doPromptPojiaRequest(t, h, http.MethodGet, "")
	code, data, isDefault := decodePromptPojiaResponse(t, rec)
	require.Equal(t, 0, code)
	require.Equal(t, service.AccountPojiaTemplate{System: "sys", Tail: "tail", Anchor: "anchor"}, data)
	require.False(t, isDefault)
}

func TestPromptPojiaTemplateGetMissingReturnsBundledDefault(t *testing.T) {
	h, _ := newPromptPojiaTestHandler(t, nil)
	rec := doPromptPojiaRequest(t, h, http.MethodGet, "")
	code, data, isDefault := decodePromptPojiaResponse(t, rec)
	require.Equal(t, 0, code)
	require.True(t, isDefault)
	require.True(t, strings.HasPrefix(data.System, "<!-- POJIA-VER relay-1.0 -->"))
	require.NotEmpty(t, data.Tail)
	require.NotEmpty(t, data.Anchor)
}

func TestPromptPojiaTemplateUpdateSaves(t *testing.T) {
	h, repo := newPromptPojiaTestHandler(t, nil)
	rec := doPromptPojiaRequest(t, h, http.MethodPut, `{"system":"sys","tail":"tail","anchor":"anchor"}`)
	code, data, _ := decodePromptPojiaResponse(t, rec)
	require.Equal(t, 0, code)
	require.Equal(t, service.AccountPojiaTemplate{System: "sys", Tail: "tail", Anchor: "anchor"}, data)
	require.Equal(t, service.SettingKeyPromptPojiaTemplate, repo.savedKey)
	require.JSONEq(t, `{"system":"sys","tail":"tail","anchor":"anchor"}`, repo.saved)
}

func TestPromptPojiaTemplateUpdateRejectsInvalidPayloads(t *testing.T) {
	cases := map[string]string{
		"unknown field":   `{"system":"sys","bogus":1}`,
		"reserved marker": `{"system":"<sub2api-system-prompt>"}`,
		"invalid json":    `{"system":`,
		"oversized":       `{"system":"` + strings.Repeat("x", service.AccountPojiaMaxSegmentBytes+1) + `"}`,
	}
	for name, body := range cases {
		h, repo := newPromptPojiaTestHandler(t, nil)
		rec := doPromptPojiaRequest(t, h, http.MethodPut, body)
		code, _, _ := decodePromptPojiaResponse(t, rec)
		require.NotEqual(t, 0, code, name)
		require.Equal(t, "", repo.saved, name)
	}
}
