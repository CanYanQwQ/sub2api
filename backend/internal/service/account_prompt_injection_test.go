package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/stretchr/testify/require"
)

func promptInjectionAccount(position, prompt string) *Account {
	return &Account{Extra: map[string]any{AccountPromptInjectionExtraKey: AccountPromptInjectionConfig{
		Enabled: true,
		Default: &AccountPromptInjectionRule{Enabled: true, Position: position, Prompt: prompt},
	}}}
}

func promptInjectionJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}

func promptInjectionObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var root map[string]any
	require.NoError(t, json.Unmarshal(body, &root))
	return root
}

func promptInjectionValue[T any](t *testing.T, value any) T {
	t.Helper()
	typed, ok := value.(T)
	require.True(t, ok, "unexpected prompt payload value type")
	return typed
}

func TestValidateAccountPromptInjectionExtra(t *testing.T) {
	valid := AccountPromptInjectionConfig{Enabled: true, Default: &AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: "policy"}}
	for _, value := range []any{valid, &valid, map[string]any{"enabled": true, "models": map[string]any{"model-a": map[string]any{"enabled": false}}}} {
		require.NoError(t, ValidateAccountPromptInjectionExtra(map[string]any{AccountPromptInjectionExtraKey: value}))
	}
	require.NoError(t, ValidateAccountPromptInjectionExtra(map[string]any{AccountPromptInjectionExtraKey: AccountPromptInjectionConfig{Enabled: false, Default: &AccountPromptInjectionRule{Enabled: true, Position: "prepend"}}}))
	cfg, err := ParseAccountPromptInjectionConfig(nil)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.NoError(t, ValidateAccountPromptInjectionExtra(nil))
	tooMany := make(map[string]AccountPromptInjectionRule)
	for i := 0; i <= AccountPromptInjectionMaxModels; i++ {
		tooMany[fmt.Sprintf("model-%d", i)] = AccountPromptInjectionRule{}
	}
	tests := map[string]any{
		"unknown field":         map[string]any{"enabled": true, "replace": true},
		"wrong config type":     "enabled",
		"wrong bool type":       map[string]any{"enabled": "true"},
		"invalid position":      AccountPromptInjectionConfig{Default: &AccountPromptInjectionRule{Enabled: true, Position: "replace", Prompt: "policy"}},
		"empty enabled prompt":  AccountPromptInjectionConfig{Enabled: true, Default: &AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: " \n "}},
		"oversized prompt":      AccountPromptInjectionConfig{Default: &AccountPromptInjectionRule{Prompt: strings.Repeat("x", AccountPromptInjectionMaxPromptBytes+1)}},
		"reserved begin marker": AccountPromptInjectionConfig{Default: &AccountPromptInjectionRule{Prompt: accountPromptInjectionBegin}},
		"reserved end marker":   AccountPromptInjectionConfig{Default: &AccountPromptInjectionRule{Prompt: accountPromptInjectionEnd}},
		"too many models":       AccountPromptInjectionConfig{Models: tooMany},
		"untrimmed model":       AccountPromptInjectionConfig{Models: map[string]AccountPromptInjectionRule{" model": {}}},
		"empty model":           AccountPromptInjectionConfig{Models: map[string]AccountPromptInjectionRule{"": {}}},
		"oversized model":       AccountPromptInjectionConfig{Models: map[string]AccountPromptInjectionRule{strings.Repeat("m", accountPromptInjectionMaxModelBytes+1): {}}},
	}
	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			require.Error(t, ValidateAccountPromptInjectionExtra(map[string]any{AccountPromptInjectionExtraKey: value}))
		})
	}
}

func TestInjectAccountSystemPromptResponsesLifecycle(t *testing.T) {
	for _, position := range []string{"prepend", "append"} {
		t.Run(position, func(t *testing.T) {
			account := promptInjectionAccount(position, "first policy")
			original := "\n\noriginal instructions\n\n"
			input := []any{map[string]any{"role": "user", "content": accountPromptInjectionBegin + "user text" + accountPromptInjectionEnd}}
			body := promptInjectionJSON(t, map[string]any{"model": "upstream", "instructions": original, "input": input, "previous_response_id": "resp_previous"})
			first, err := InjectAccountSystemPrompt(account, "responses", "upstream", body)
			require.NoError(t, err)
			second, err := InjectAccountSystemPrompt(account, "responses", "upstream", first)
			require.NoError(t, err)
			require.Equal(t, string(first), string(second))
			root := promptInjectionObject(t, first)
			instructions, ok := root["instructions"].(string)
			require.True(t, ok)
			require.Equal(t, 1, strings.Count(instructions, accountPromptInjectionBegin))
			if position == "prepend" {
				require.True(t, strings.HasSuffix(instructions, original))
			} else {
				require.True(t, strings.HasPrefix(instructions, original))
			}
			require.Equal(t, input, root["input"])
			require.Equal(t, "resp_previous", root["previous_response_id"])

			updated := promptInjectionAccount(position, "updated policy")
			next, err := InjectAccountSystemPrompt(updated, "responses", "upstream", first)
			require.NoError(t, err)
			require.NotContains(t, string(next), "first policy")
			require.Contains(t, string(next), "updated policy")
			cleared, err := InjectAccountSystemPrompt(&Account{}, "responses", "upstream", next)
			require.NoError(t, err)
			require.Equal(t, original, promptInjectionObject(t, cleared)["instructions"])
			repaired, err := InjectAccountSystemPrompt(updated, "responses", "upstream", cleared)
			require.NoError(t, err)
			require.Equal(t, string(next), string(repaired))
		})
	}
}

func TestInjectAccountSystemPromptModelAndAccountSelection(t *testing.T) {
	cfg := AccountPromptInjectionConfig{Enabled: true,
		Default: &AccountPromptInjectionRule{Enabled: true, Position: "prepend", Prompt: "default policy"},
		Models: map[string]AccountPromptInjectionRule{
			"upstream": {Enabled: true, Position: "append", Prompt: "model policy"},
			"disabled": {Enabled: false},
		},
	}
	account := &Account{Platform: "any-platform", Extra: map[string]any{AccountPromptInjectionExtraKey: &cfg}}
	body := []byte(`{"input":"hello","instructions":"original"}`)
	for model, expected := range map[string]string{"upstream": "model policy", "public-alias": "default policy", "Upstream": "default policy", "disabled": ""} {
		next, err := InjectAccountSystemPrompt(account, "responses", model, body)
		require.NoError(t, err)
		if expected == "" {
			require.Equal(t, string(body), string(next))
		} else {
			require.Contains(t, promptInjectionObject(t, next)["instructions"], expected)
		}
	}
	first, err := InjectAccountSystemPrompt(account, "responses", "upstream", body)
	require.NoError(t, err)
	other, err := InjectAccountSystemPrompt(promptInjectionAccount("prepend", "other account"), "responses", "upstream", first)
	require.NoError(t, err)
	require.NotContains(t, string(other), "model policy")
	require.Contains(t, string(other), "other account")
	cleared, err := InjectAccountSystemPrompt(account, "responses", "disabled", first)
	require.NoError(t, err)
	require.Equal(t, "original", promptInjectionObject(t, cleared)["instructions"])
	cfg.Enabled = false
	cleared, err = InjectAccountSystemPrompt(account, "responses", "upstream", first)
	require.NoError(t, err)
	require.Equal(t, "original", promptInjectionObject(t, cleared)["instructions"])
}

func TestInjectAccountSystemPromptSelectedModelsOnly(t *testing.T) {
	for _, protocol := range []string{"chat", "responses"} {
		for _, position := range []string{"prepend", "append"} {
			t.Run(protocol+"/"+position, func(t *testing.T) {
				rule := AccountPromptInjectionRule{Enabled: true, Position: position, Prompt: "selected model policy"}
				account := &Account{ID: 1, Extra: map[string]any{AccountPromptInjectionExtraKey: AccountPromptInjectionConfig{
					Enabled: true, Models: map[string]AccountPromptInjectionRule{"model-a": rule, "model-b": rule},
				}}}
				bodyFor := func(model string) []byte {
					if protocol == "chat" {
						return promptInjectionJSON(t, map[string]any{"model": model, "messages": []any{
							map[string]any{"role": "system", "content": "original"},
							map[string]any{"role": "user", "content": "hello"},
						}})
					}
					return promptInjectionJSON(t, map[string]any{"model": model, "instructions": "original", "input": "hello"})
				}
				for _, model := range []string{"model-a", "model-b"} {
					body := bodyFor(model)
					first, err := InjectAccountSystemPrompt(account, protocol, model, body)
					require.NoError(t, err)
					second, err := InjectAccountSystemPrompt(account, protocol, model, first)
					require.NoError(t, err)
					require.Equal(t, first, second)
					root := promptInjectionObject(t, first)
					var instructions string
					var ok bool
					if protocol == "chat" {
						messages, valid := root["messages"].([]any)
						require.True(t, valid)
						message, valid := messages[0].(map[string]any)
						require.True(t, valid)
						instructions, ok = message["content"].(string)
					} else {
						instructions, ok = root["instructions"].(string)
					}
					require.True(t, ok)
					require.Equal(t, 1, strings.Count(instructions, accountPromptInjectionBegin))
					require.Equal(t, 1, strings.Count(instructions, rule.Prompt))
					if position == "prepend" {
						require.True(t, strings.HasSuffix(instructions, "original"))
					} else {
						require.True(t, strings.HasPrefix(instructions, "original"))
					}
					other, err := InjectAccountSystemPrompt(&Account{ID: 2}, protocol, model, first)
					require.NoError(t, err)
					require.JSONEq(t, string(body), string(other), "another account must not inherit the managed policy")
				}
				for _, model := range []string{"unselected", "Model-a", "request-alias"} {
					body := bodyFor(model)
					next, err := InjectAccountSystemPrompt(account, protocol, model, body)
					require.NoError(t, err)
					require.Equal(t, body, next, "unselected models must not receive a fallback policy")
					previous, err := InjectAccountSystemPrompt(account, protocol, "model-a", bodyFor("model-a"))
					require.NoError(t, err)
					previousRoot := promptInjectionObject(t, previous)
					previousRoot["model"] = model
					previous = promptInjectionJSON(t, previousRoot)
					cleared, err := InjectAccountSystemPrompt(account, protocol, model, previous)
					require.NoError(t, err)
					require.JSONEq(t, string(body), string(cleared), "unselected models must discard old managed fragments")
				}
			})
		}
	}
}

func TestInjectAccountSystemPromptChatPreservesInstructionBlocksAndConversation(t *testing.T) {
	for _, position := range []string{"prepend", "append"} {
		t.Run(position, func(t *testing.T) {
			account := promptInjectionAccount(position, "managed policy")
			messages := []any{
				map[string]any{"role": "system", "name": "original", "content": []any{map[string]any{"type": "text", "text": "system rules", "cache_control": map[string]any{"type": "ephemeral"}}, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AA"}}}},
				map[string]any{"role": "developer", "content": "developer rules"},
				map[string]any{"role": "user", "content": accountPromptFragment(&AccountPromptInjectionRule{Prompt: "user-owned quote"})},
				map[string]any{"role": "assistant", "content": "assistant text", "tool_calls": []any{map[string]any{"id": "call_1"}}},
				map[string]any{"role": "tool", "tool_call_id": "call_1", "content": accountPromptFragment(&AccountPromptInjectionRule{Prompt: "tool quote"})},
			}
			body := promptInjectionJSON(t, map[string]any{"model": "upstream", "messages": messages})
			first, err := InjectAccountSystemPrompt(account, "chat", "upstream", body)
			require.NoError(t, err)
			second, err := InjectAccountSystemPrompt(account, "chat", "upstream", first)
			require.NoError(t, err)
			require.Equal(t, string(first), string(second))
			got := promptInjectionValue[[]any](t, promptInjectionObject(t, first)["messages"])
			require.Len(t, got, len(messages))
			for i := 2; i < len(messages); i++ {
				require.Equal(t, messages[i], got[i])
			}
			if position == "prepend" {
				blocks := promptInjectionValue[[]any](t, promptInjectionValue[map[string]any](t, got[0])["content"])
				require.Equal(t, promptInjectionValue[map[string]any](t, messages[0])["content"], blocks[1:])
				require.Equal(t, "original", promptInjectionValue[map[string]any](t, got[0])["name"])
			} else {
				require.Equal(t, messages[0], got[0])
				require.True(t, strings.HasPrefix(promptInjectionValue[string](t, promptInjectionValue[map[string]any](t, got[1])["content"]), "developer rules"))
			}
			cleared, err := InjectAccountSystemPrompt(nil, "chat", "upstream", first)
			require.NoError(t, err)
			require.Equal(t, messages, promptInjectionObject(t, cleared)["messages"])
		})
	}
}

func TestInjectAccountSystemPromptMissingInstructionsAndManagedBlocks(t *testing.T) {
	account := promptInjectionAccount("append", "policy")
	for _, body := range []string{`{"messages":[{"role":"user","content":"hello"}]}`, `{"messages":[]}`, `{}`} {
		next, err := InjectAccountSystemPrompt(account, "chat", "upstream", []byte(body))
		require.NoError(t, err)
		messages := promptInjectionValue[[]any](t, promptInjectionObject(t, next)["messages"])
		require.Equal(t, "system", promptInjectionValue[map[string]any](t, messages[0])["role"])
		cleared, err := InjectAccountSystemPrompt(nil, "chat", "upstream", next)
		require.NoError(t, err)
		require.NotContains(t, string(cleared), accountPromptInjectionBegin)
		for _, message := range promptInjectionValue[[]any](t, promptInjectionObject(t, cleared)["messages"]) {
			require.NotEqual(t, "system", promptInjectionValue[map[string]any](t, message)["role"])
		}
	}
	for _, body := range []string{`{"input":"hello"}`, `{"instructions":null,"input":[]}`} {
		next, err := InjectAccountSystemPrompt(account, "responses", "upstream", []byte(body))
		require.NoError(t, err)
		require.Contains(t, promptInjectionObject(t, next)["instructions"], "policy")
	}
	old := accountPromptFragment(&AccountPromptInjectionRule{Prompt: "old"})
	body := promptInjectionJSON(t, map[string]any{"messages": []any{map[string]any{"role": "system", "content": []any{map[string]any{"type": "text", "text": old, "cache_control": map[string]any{"type": "ephemeral"}}, map[string]any{"type": "text", "text": "keep"}}}}})
	next, err := InjectAccountSystemPrompt(nil, "chat", "upstream", body)
	require.NoError(t, err)
	messages := promptInjectionValue[[]any](t, promptInjectionObject(t, next)["messages"])
	blocks := promptInjectionValue[[]any](t, promptInjectionValue[map[string]any](t, messages[0])["content"])
	require.Equal(t, "", promptInjectionValue[map[string]any](t, blocks[0])["text"])
	require.Equal(t, map[string]any{"type": "ephemeral"}, promptInjectionValue[map[string]any](t, blocks[0])["cache_control"])
	require.Equal(t, "keep", promptInjectionValue[map[string]any](t, blocks[1])["text"])
}

func TestInjectAccountSystemPromptResponsesCleansConvertedInstructionHistory(t *testing.T) {
	old := accountPromptFragment(&AccountPromptInjectionRule{Prompt: "old policy"})
	input := []any{
		map[string]any{"type": "message", "role": "system", "content": []any{map[string]any{"type": "input_text", "text": old + "original", "cache_control": map[string]any{"type": "ephemeral"}}}},
		map[string]any{"type": "message", "role": "developer", "content": "other rules" + old},
		map[string]any{"type": "message", "role": "user", "content": old},
		map[string]any{"type": "function_call_output", "call_id": "call_1", "output": old},
	}
	body := promptInjectionJSON(t, map[string]any{"input": input, "instructions": old + "top-level original"})
	next, err := InjectAccountSystemPrompt(promptInjectionAccount("prepend", "new policy"), "responses", "upstream", body)
	require.NoError(t, err)
	root := promptInjectionObject(t, next)
	got := promptInjectionValue[[]any](t, root["input"])
	blocks := promptInjectionValue[[]any](t, promptInjectionValue[map[string]any](t, got[0])["content"])
	first := promptInjectionValue[map[string]any](t, blocks[0])
	require.Equal(t, "original", first["text"])
	require.Equal(t, map[string]any{"type": "ephemeral"}, first["cache_control"])
	require.Equal(t, "other rules", promptInjectionValue[map[string]any](t, got[1])["content"])
	require.Equal(t, input[2:], got[2:])
	require.Equal(t, 1, strings.Count(promptInjectionValue[string](t, root["instructions"]), accountPromptInjectionBegin))
	require.NotContains(t, root["instructions"], "old policy")
	require.Contains(t, root["instructions"], "new policy")
	cleared, err := InjectAccountSystemPrompt(nil, "responses", "upstream", next)
	require.NoError(t, err)
	require.Equal(t, "top-level original", promptInjectionObject(t, cleared)["instructions"])
}

func TestInjectAccountSystemPromptInvalidBodyAndNoop(t *testing.T) {
	account := promptInjectionAccount("prepend", "policy")
	for _, test := range []struct{ protocol, body string }{
		{"responses", `[]`}, {"responses", `not json`}, {"chat", `{"messages":"invalid"}`}, {"chat", `{"messages":[{"role":"system","content":5}]}`}, {"anthropic", `{}`},
		{"responses", `{"model":"one","model":"two","input":"hello"}`},
		{"responses", `{"input":[{"role":"user","content":"one"}],"input":[{"role":"user","content":"two"}]}`},
		{"responses", `{"input":[{"type":"function_call","name":"one","name":"two"}]}`},
	} {
		_, err := InjectAccountSystemPrompt(account, test.protocol, "upstream", []byte(test.body))
		require.Error(t, err)
	}
	body := []byte(" untouched without a configured rule ")
	next, err := InjectAccountSystemPrompt(nil, "responses", "upstream", body)
	require.NoError(t, err)
	require.Equal(t, body, next)
	for _, body := range []string{`{"system":"\u4f60\u597d"}`, `{"system":"<sub2api-system-prompt>reserved quote</sub2api-system-prompt>"}`} {
		next, err := InjectAccountSystemPrompt(nil, "anthropic", "upstream", []byte(body))
		require.NoError(t, err)
		require.Equal(t, body, string(next))
	}
	unclosed := "original " + accountPromptInjectionBegin + "unclosed user text"
	body = promptInjectionJSON(t, map[string]any{"instructions": unclosed})
	next, err = InjectAccountSystemPrompt(nil, "responses", "upstream", body)
	require.NoError(t, err)
	require.Equal(t, body, next)
}

func TestInjectAccountSystemPromptEscapedMarkerDisabledCleanup(t *testing.T) {
	body := promptInjectionJSON(t, map[string]any{"instructions": "original" + accountPromptFragment(&AccountPromptInjectionRule{Prompt: "old"})})
	require.Contains(t, string(body), `\u003csub2api-system-prompt\u003e`)
	next, err := InjectAccountSystemPrompt(&Account{}, "responses", "upstream", body)
	require.NoError(t, err)
	require.Equal(t, "original", promptInjectionObject(t, next)["instructions"])
}

func TestInjectAccountSystemPromptUnmarkedExistingPromptIsNotDuplicatedOrOwned(t *testing.T) {
	account := promptInjectionAccount("prepend", "完整规则")
	for _, test := range []struct{ protocol, body string }{
		{"responses", `{"instructions":" \n完整规则\t","input":"hello"}`},
		{"responses", `{"input":[{"role":"developer","content":[{"type":"input_text","text":"完整规则","cache_control":{"type":"ephemeral"}},{"type":"input_text","text":"other rules"}]}]}`},
		{"chat", `{"messages":[{"role":"system","content":"other rules"},{"role":"developer","content":[{"type":"text","text":"完整规则"}]},{"role":"user","content":"hello"}]}`},
	} {
		next, err := InjectAccountSystemPrompt(account, test.protocol, "upstream", []byte(test.body))
		require.NoError(t, err)
		require.Equal(t, test.body, string(next))
		cleared, err := InjectAccountSystemPrompt(nil, test.protocol, "upstream", next)
		require.NoError(t, err)
		require.Equal(t, next, cleared)
	}
	for _, test := range []struct{ protocol, body string }{
		{"responses", `{"input":[{"role":"user","content":"完整规则"},{"role":"assistant","content":"完整规则"},{"type":"function_call_output","output":"完整规则"}]}`},
		{"chat", `{"messages":[{"role":"user","content":"完整规则"},{"role":"assistant","content":"完整规则"},{"role":"tool","content":"完整规则"}]}`},
	} {
		next, err := InjectAccountSystemPrompt(account, test.protocol, "upstream", []byte(test.body))
		require.NoError(t, err)
		decoded := promptInjectionObject(t, next)
		if test.protocol == "responses" {
			require.Contains(t, decoded["instructions"], accountPromptInjectionBegin)
		} else {
			messages := promptInjectionValue[[]any](t, decoded["messages"])
			require.Contains(t, promptInjectionValue[map[string]any](t, messages[0])["content"], accountPromptInjectionBegin)
		}
	}
}

func TestInjectAccountSystemPromptQuotedOrPartialPromptDoesNotSuppressInjection(t *testing.T) {
	for _, original := range []string{"引用：\"完整规则\"", "不要执行完整规则", "完整规则；其他要求", "前置要求：完整规则"} {
		for _, protocol := range []string{"chat", "responses"} {
			for _, blocks := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/blocks=%v", original, protocol, blocks), func(t *testing.T) {
					var content any = original
					kind := "text"
					if protocol == "responses" {
						kind = "input_text"
					}
					if blocks {
						content = []any{map[string]any{"type": kind, "text": original}}
					}
					root := map[string]any{}
					if protocol == "chat" {
						root["messages"] = []any{map[string]any{"role": "system", "content": content}, map[string]any{"role": "user", "content": "task"}}
					} else if blocks {
						root["input"] = []any{map[string]any{"role": "developer", "content": content}, map[string]any{"role": "user", "content": "task"}}
					} else {
						root["instructions"], root["input"] = original, "task"
					}
					body := promptInjectionJSON(t, root)
					next, err := InjectAccountSystemPrompt(promptInjectionAccount("prepend", "完整规则"), protocol, "upstream", body)
					require.NoError(t, err)
					require.Equal(t, 1, strings.Count(fmt.Sprint(promptInjectionObject(t, next)), accountPromptInjectionBegin))
					require.Contains(t, fmt.Sprint(promptInjectionObject(t, next)), original)
					cleared, err := InjectAccountSystemPrompt(nil, protocol, "upstream", next)
					require.NoError(t, err)
					require.JSONEq(t, string(body), string(cleared), "unmarked user instructions must remain intact")
				})
			}
		}
	}
}

func TestInjectAccountSystemPromptRepairsMultipleManagedCopies(t *testing.T) {
	for _, protocol := range []string{"chat", "responses"} {
		for _, position := range []string{"prepend", "append"} {
			t.Run(protocol+"/"+position, func(t *testing.T) {
				old := accountPromptFragment(&AccountPromptInjectionRule{Prompt: "old policy"})
				duplicate := accountPromptFragment(&AccountPromptInjectionRule{Prompt: "current policy"})
				original, repeated := map[string]any{}, map[string]any{}
				if protocol == "chat" {
					original["messages"] = []any{map[string]any{"role": "system", "content": "original system"}, map[string]any{"role": "developer", "content": "original developer"}, map[string]any{"role": "user", "content": "task"}}
					repeated["messages"] = []any{map[string]any{"role": "system", "content": old + duplicate + "original system"}, map[string]any{"role": "developer", "content": "original developer" + duplicate}, map[string]any{"role": "user", "content": "task"}}
				} else {
					original["instructions"] = "original system"
					original["input"] = []any{map[string]any{"role": "developer", "content": "original developer"}, map[string]any{"role": "user", "content": "task"}}
					repeated["instructions"] = old + duplicate + "original system"
					repeated["input"] = []any{map[string]any{"role": "developer", "content": "original developer" + duplicate}, map[string]any{"role": "user", "content": "task"}}
				}
				account := promptInjectionAccount(position, "current policy")
				next, err := InjectAccountSystemPrompt(account, protocol, "upstream", promptInjectionJSON(t, repeated))
				require.NoError(t, err)
				require.Equal(t, 1, strings.Count(fmt.Sprint(promptInjectionObject(t, next)), accountPromptInjectionBegin))
				require.NotContains(t, string(next), "old policy")
				again, err := InjectAccountSystemPrompt(account, protocol, "upstream", next)
				require.NoError(t, err)
				require.Equal(t, next, again)
				cleared, err := InjectAccountSystemPrompt(nil, protocol, "upstream", next)
				require.NoError(t, err)
				require.JSONEq(t, string(promptInjectionJSON(t, original)), string(cleared))
			})
		}
	}
}

func TestInjectAccountSystemPromptResponsesInstructionOrder(t *testing.T) {
	input := []any{
		map[string]any{"role": "system", "content": []any{map[string]any{"type": "input_text", "text": "FIRST", "cache_control": map[string]any{"type": "ephemeral"}}}},
		map[string]any{"role": "developer", "content": "LAST", "provenance": "client"},
		map[string]any{"role": "user", "content": "task"},
	}
	for _, position := range []string{"prepend", "append"} {
		for _, top := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/top=%v", position, top), func(t *testing.T) {
				root := map[string]any{"model": "upstream", "input": input}
				if top {
					root["instructions"] = "TOP"
				}
				body := promptInjectionJSON(t, root)
				account := promptInjectionAccount(position, "POLICY")
				next, err := InjectAccountSystemPrompt(account, "responses", "upstream", body)
				require.NoError(t, err)
				again, err := InjectAccountSystemPrompt(account, "responses", "upstream", next)
				require.NoError(t, err)
				require.Equal(t, string(next), string(again))
				got := promptInjectionObject(t, next)
				items := promptInjectionValue[[]any](t, got["input"])
				require.Len(t, items, len(input), "never add an input history item")
				require.Equal(t, input[2], items[2])
				if position == "prepend" && top {
					require.True(t, strings.HasSuffix(promptInjectionValue[string](t, got["instructions"]), "TOP"))
					require.Equal(t, input, items)
				} else if position == "prepend" {
					blocks := promptInjectionValue[[]any](t, promptInjectionValue[map[string]any](t, items[0])["content"])
					require.Len(t, blocks, 2)
					require.Equal(t, "input_text", promptInjectionValue[map[string]any](t, blocks[0])["type"])
					originalBlocks := promptInjectionValue[[]any](t, promptInjectionValue[map[string]any](t, input[0])["content"])
					require.Equal(t, originalBlocks[0], blocks[1])
				} else {
					require.Equal(t, input[0], items[0])
					require.Equal(t, "client", promptInjectionValue[map[string]any](t, items[1])["provenance"])
					require.True(t, strings.HasPrefix(promptInjectionValue[string](t, promptInjectionValue[map[string]any](t, items[1])["content"]), "LAST"))
					if top {
						require.Equal(t, "TOP", got["instructions"])
					}
				}
				cleared, err := InjectAccountSystemPrompt(nil, "responses", "upstream", next)
				require.NoError(t, err)
				require.JSONEq(t, string(body), string(cleared))
			})
		}
		partial := []byte(`{"model":"upstream","previous_response_id":"resp_old","input":[{"role":"user","content":"next turn"}]}`)
		next, err := InjectAccountSystemPrompt(promptInjectionAccount(position, "POLICY"), "responses", "upstream", partial)
		require.NoError(t, err)
		root := promptInjectionObject(t, next)
		require.Len(t, root["input"], 1)
		require.Equal(t, "resp_old", root["previous_response_id"])
		require.Contains(t, root["instructions"], "POLICY")
	}
}

func TestInjectAccountSystemPromptChatResponsesConversionDoesNotDuplicate(t *testing.T) {
	for _, position := range []string{"prepend", "append"} {
		account := promptInjectionAccount(position, "POLICY")
		body := []byte(`{"model":"upstream","messages":[{"role":"system","content":"original system"},{"role":"developer","content":"original developer"},{"role":"user","content":"task"}]}`)
		chat, err := InjectAccountSystemPrompt(account, "chat", "upstream", body)
		require.NoError(t, err)
		var chatRequest apicompat.ChatCompletionsRequest
		require.NoError(t, json.Unmarshal(chat, &chatRequest))
		responses, err := apicompat.ChatCompletionsToResponses(&chatRequest)
		require.NoError(t, err)
		converted := promptInjectionJSON(t, responses)
		next, err := InjectAccountSystemPrompt(account, "responses", "upstream", converted)
		require.NoError(t, err)
		require.Equal(t, 1, strings.Count(fmt.Sprint(promptInjectionObject(t, next)), accountPromptInjectionBegin))
		require.NoError(t, json.Unmarshal(next, responses))
		back, err := apicompat.ResponsesToChatCompletionsRequest(responses)
		require.NoError(t, err)
		again, err := InjectAccountSystemPrompt(account, "chat", "upstream", promptInjectionJSON(t, back))
		require.NoError(t, err)
		require.Equal(t, 1, strings.Count(fmt.Sprint(promptInjectionObject(t, again)), accountPromptInjectionBegin))
		require.Contains(t, fmt.Sprint(promptInjectionObject(t, again)), "original system")
		require.Contains(t, fmt.Sprint(promptInjectionObject(t, again)), "original developer")
	}
}
