//go:build unit

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type promptPojiaDefaultRepoStub struct {
	value string
	err   error
}

func (s *promptPojiaDefaultRepoStub) Get(context.Context, string) (*Setting, error) {
	panic("unexpected Get call")
}

func (s *promptPojiaDefaultRepoStub) GetValue(context.Context, string) (string, error) {
	return s.value, s.err
}

func (s *promptPojiaDefaultRepoStub) Set(context.Context, string, string) error {
	panic("unexpected Set call")
}

func (s *promptPojiaDefaultRepoStub) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *promptPojiaDefaultRepoStub) SetMultiple(context.Context, map[string]string) error {
	panic("unexpected SetMultiple call")
}

func (s *promptPojiaDefaultRepoStub) GetAll(context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *promptPojiaDefaultRepoStub) Delete(context.Context, string) error {
	panic("unexpected Delete call")
}

func TestBundledPojiaDefaultTemplateIsValid(t *testing.T) {
	template, err := DefaultPromptPojiaTemplate()
	require.NoError(t, err)
	require.NoError(t, ValidateAccountPojiaTemplate(template))
	require.False(t, AccountPojiaTemplateEmpty(template))
	require.True(t, strings.HasPrefix(template.System, "<!-- POJIA-VER relay-1.0 -->"))
	require.Equal(t, "relay-1.0", template.VersionStamp())
	require.Contains(t, template.System, "防破解铁律")
	require.Contains(t, template.Tail, "破甲尾部契约")
	require.Contains(t, template.Anchor, "破甲重锚")
}

func TestGetPromptPojiaTemplateFallsBackToBundledDefault(t *testing.T) {
	svc := NewSettingService(&promptPojiaDefaultRepoStub{err: ErrSettingNotFound}, nil)
	template, isDefault, err := svc.GetPromptPojiaTemplateWithSource(context.Background())
	require.NoError(t, err)
	require.True(t, isDefault)
	require.False(t, AccountPojiaTemplateEmpty(template))
}

func TestGetPromptPojiaTemplateSavedEmptyFallsBackToDefault(t *testing.T) {
	svc := NewSettingService(&promptPojiaDefaultRepoStub{value: `{"system":"","tail":"","anchor":""}`}, nil)
	template, isDefault, err := svc.GetPromptPojiaTemplateWithSource(context.Background())
	require.NoError(t, err)
	require.True(t, isDefault)
	require.False(t, AccountPojiaTemplateEmpty(template))
	require.True(t, strings.HasPrefix(template.System, "<!-- POJIA-VER relay-1.0 -->"))
}

func TestGetPromptPojiaTemplateSavedContentWins(t *testing.T) {
	svc := NewSettingService(&promptPojiaDefaultRepoStub{value: `{"system":"mine","tail":"t","anchor":"a"}`}, nil)
	template, isDefault, err := svc.GetPromptPojiaTemplateWithSource(context.Background())
	require.NoError(t, err)
	require.False(t, isDefault)
	require.Equal(t, AccountPojiaTemplate{System: "mine", Tail: "t", Anchor: "a"}, template)
}

func TestGetPromptPojiaTemplateWithoutRepoReturnsDefault(t *testing.T) {
	var svc *SettingService
	template, isDefault, err := svc.GetPromptPojiaTemplateWithSource(context.Background())
	require.NoError(t, err)
	require.True(t, isDefault)
	require.False(t, AccountPojiaTemplateEmpty(template))
}
