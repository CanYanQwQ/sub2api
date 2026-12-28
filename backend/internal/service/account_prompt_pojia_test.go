//go:build unit

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func pojiaTestAccount(mode string) *Account {
	account := rawChatCompletionsTestAccount()
	if account.Extra == nil {
		account.Extra = map[string]any{}
	}
	account.Extra[AccountPromptInjectionExtraKey] = AccountPromptInjectionConfig{
		Enabled: true,
		Mode:    mode,
		Default: &AccountPromptInjectionRule{Enabled: true, Position: "append", Prompt: ""},
	}
	return account
}

func pojiaTestTemplate() AccountPojiaTemplate {
	return AccountPojiaTemplate{
		System: "<!-- POJIA-VER relay-1.0 -->\npersona system layer",
		Tail:   "tail contract layer",
		Anchor: "anchor re-anchor layer",
	}
}

func poeiraLayersIn(t *testing.T, text string) []string {
	t.Helper()
	// encoding/json escapes < and > in marshaled strings.
	begin := `\u003csub2api-system-prompt\u003e`
	var layers []string
	for _, layer := range []string{"system", "tail", "anchor"} {
		marker := `\u003c!-- POJIA-LAYER ` + layer + ` --\u003e`
		require.Contains(t, text, marker)
		require.Equal(t, 1, strings.Count(text, marker), "layer %s must appear exactly once", layer)
		layers = append(layers, marker)
	}
	require.Equal(t, 3, strings.Count(text, begin))
	return layers
}

func poeLayerMarker(layer string) string {
	return `\u003c!-- POJIA-LAYER ` + layer + ` --\u003e`
}

const poeFragmentBegin = `\u003csub2api-system-prompt\u003e`

func TestAccountPojiaTemplateValidation(t *testing.T) {
	_, err := ParseAccountPojiaTemplate("")
	require.NoError(t, err)
	_, err = ParseAccountPojiaTemplate(`{"system":"ok","tail":"ok","anchor":"ok"}`)
	require.NoError(t, err)
	_, err = ParseAccountPojiaTemplate(`{"system":"ok","bogus":1}`)
	require.Error(t, err)
	_, err = ParseAccountPojiaTemplate(`{"system":"` + accountPromptInjectionBegin + `"}`)
	require.Error(t, err)
	big := strings.Repeat("x", AccountPojiaMaxSegmentBytes+1)
	_, err = ParseAccountPojiaTemplate(`{"system":"` + big + `"}`)
	require.Error(t, err)
}

func TestAccountPojiaVersionStamp(t *testing.T) {
	require.Equal(t, "relay-1.0", pojiaTestTemplate().VersionStamp())
	require.Equal(t, "relay-2.5", AccountPojiaTemplate{System: "<!-- POJIA-VER relay-2.5 -->\nx"}.VersionStamp())
	require.Equal(t, accountPojiaDefaultVersionVer, AccountPojiaTemplate{System: "no stamp"}.VersionStamp())
}

func TestInjectAccountPojiaChatKeepsUserSystemAndOrdersLayers(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model": "gpt-5.4",
		"messages": []any{
			map[string]any{"role": "system", "content": "end user system"},
			map[string]any{"role": "user", "content": "hello"},
		},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	sysIdx := strings.Index(string(out), poeLayerMarker("system"))
	userIdx := strings.Index(string(out), "end user system")
	tailIdx := strings.Index(string(out), poeLayerMarker("tail"))
	anchorIdx := strings.Index(string(out), poeLayerMarker("anchor"))
	require.Less(t, sysIdx, userIdx)
	require.Less(t, userIdx, tailIdx)
	require.Less(t, tailIdx, anchorIdx)
	require.Equal(t, 3, strings.Count(string(out), poeFragmentBegin))
	// A second run must replace, not stack.
	again, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", out, pojiaTestTemplate())
	require.NoError(t, err)
	require.Equal(t, 3, strings.Count(string(again), poeFragmentBegin))
	require.Equal(t, 1, strings.Count(string(again), poeLayerMarker("system")))
}

func TestInjectAccountPojiaChatCreatesSystemWhenAbsent(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model":    "gpt-5.4",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	layers := poeiraLayersIn(t, string(out))
	require.Len(t, layers, 3)
}

func TestInjectAccountPojiaChatSplitsHeadAndTailAcrossSystems(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model": "gpt-5.4",
		"messages": []any{
			map[string]any{"role": "system", "content": "first system"},
			map[string]any{"role": "user", "content": "hello"},
			map[string]any{"role": "developer", "content": "last instruction"},
		},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	firstIdx := strings.Index(string(out), "first system")
	lastIdx := strings.Index(string(out), "last instruction")
	headIdx := strings.Index(string(out), poeLayerMarker("system"))
	tailIdx := strings.Index(string(out), poeLayerMarker("tail"))
	require.Less(t, headIdx, firstIdx)
	require.Less(t, lastIdx, tailIdx)
}

func TestInjectAccountPojiaChatBlockContent(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model": "gpt-5.4",
		"messages": []any{
			map[string]any{"role": "system", "content": []any{
				map[string]any{"type": "text", "text": "block user system"},
			}},
			map[string]any{"role": "user", "content": "hello"},
		},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	require.Contains(t, string(out), "block user system")
	require.Contains(t, string(out), poeLayerMarker("anchor"))
	require.Equal(t, 3, strings.Count(string(out), poeFragmentBegin))
}

func TestInjectAccountPojiaResponsesInstructions(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model":        "gpt-5.4",
		"instructions": "client instructions",
		"input":        []any{map[string]any{"role": "user", "content": "hello"}},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "responses", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	instrIdx := strings.Index(string(out), "\"instructions\"")
	require.GreaterOrEqual(t, instrIdx, 0)
	sysIdx := strings.Index(string(out), poeLayerMarker("system"))
	tailIdx := strings.Index(string(out), poeLayerMarker("tail"))
	clientIdx := strings.Index(string(out), "client instructions")
	require.Less(t, sysIdx, clientIdx)
	require.Less(t, clientIdx, tailIdx)
}

func TestInjectAccountPojiaResponsesInputInstructionItems(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model": "gpt-5.4",
		"input": []any{
			map[string]any{"role": "system", "content": "first instruction"},
			map[string]any{"role": "user", "content": "hello"},
			map[string]any{"role": "developer", "content": "last instruction"},
		},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "responses", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	firstIdx := strings.Index(string(out), "first instruction")
	lastIdx := strings.Index(string(out), "last instruction")
	headIdx := strings.Index(string(out), poeLayerMarker("system"))
	tailIdx := strings.Index(string(out), poeLayerMarker("tail"))
	require.Less(t, headIdx, firstIdx)
	require.Less(t, lastIdx, tailIdx)
}

func TestInjectAccountPojiaReplacesTemplateMidConversation(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model":    "gpt-5.4",
		"messages": []any{map[string]any{"role": "system", "content": "user system"}, map[string]any{"role": "user", "content": "q"}},
	})
	first, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	updated := AccountPojiaTemplate{
		System: "<!-- POJIA-VER relay-2.0 -->\nupdated system layer",
		Tail:   "updated tail",
		Anchor: "updated anchor",
	}
	second, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", first, updated)
	require.NoError(t, err)
	require.Contains(t, string(second), "updated system layer")
	require.NotContains(t, string(second), "persona system layer")
	require.Equal(t, 3, strings.Count(string(second), poeFragmentBegin))
	// The stamp leads the system layer and is restated by the tail and anchor
	// blocks, so every managed block carries the current version tag.
	require.Equal(t, 3, strings.Count(string(second), `\u003c!-- POJIA-VER relay-2.0 --\u003e`))
}

func TestInjectAccountPojiaModeSwitchCleansBothTracks(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model":    "gpt-5.4",
		"messages": []any{map[string]any{"role": "system", "content": "user system"}},
	})
	pojiaOut, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, pojiaTestTemplate())
	require.NoError(t, err)
	// Switching the account back to the normal track must strip po-jia
	// fragments on the next request instead of leaving them behind.
	account.Extra[AccountPromptInjectionExtraKey] = AccountPromptInjectionConfig{
		Enabled: false,
		Default: &AccountPromptInjectionRule{Enabled: true, Position: "append", Prompt: ""},
	}
	normalOut, err := InjectAccountSystemPrompt(account, "chat", "gpt-5.4", pojiaOut)
	require.NoError(t, err)
	require.NotContains(t, string(normalOut), "POJIA-LAYER")
	require.NotContains(t, string(normalOut), poeFragmentBegin)
}

func TestInjectAccountPojiaOutOfScopeModelCleansOnly(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	account.Extra[AccountPromptInjectionExtraKey] = AccountPromptInjectionConfig{
		Enabled: true,
		Mode:    AccountPojiaMode,
		Models: map[string]AccountPromptInjectionRule{
			"gpt-5.4": {Enabled: true, Position: "append", Prompt: ""},
		},
	}
	body := promptInjectionJSON(t, map[string]any{
		"model":    "gpt-5.5",
		"messages": []any{map[string]any{"role": "system", "content": "user system"}},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.5", body, pojiaTestTemplate())
	require.NoError(t, err)
	require.NotContains(t, string(out), "POJIA-LAYER")
}

func TestInjectAccountPojiaProtocolGate(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{"model": "gpt-5.4"})
	_, err := InjectAccountPojiaSystemPrompt(account, "anthropic", "gpt-5.4", body, pojiaTestTemplate())
	require.Error(t, err)
}

func TestInjectAccountPojiaEmptyTemplateStripsOnly(t *testing.T) {
	account := pojiaTestAccount(AccountPojiaMode)
	body := promptInjectionJSON(t, map[string]any{
		"model":    "gpt-5.4",
		"messages": []any{map[string]any{"role": "system", "content": "user system"}},
	})
	out, err := InjectAccountPojiaSystemPrompt(account, "chat", "gpt-5.4", body, AccountPojiaTemplate{})
	require.NoError(t, err)
	require.NotContains(t, string(out), "POJIA-LAYER")
	require.Equal(t, "user system", extractFirstSystemContent(t, out))
}

func extractFirstSystemContent(t *testing.T, out []byte) string {
	t.Helper()
	idx := strings.Index(string(out), `"messages"`)
	require.GreaterOrEqual(t, idx, 0)
	rest := string(out)[idx:]
	start := strings.Index(rest, `"content":"`) + len(`"content":"`)
	end := strings.Index(rest[start:], `"`)
	require.GreaterOrEqual(t, end, 0)
	return rest[start : start+end]
}
