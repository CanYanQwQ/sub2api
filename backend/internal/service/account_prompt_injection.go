package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	AccountPromptInjectionExtraKey       = "system_prompt_injection"
	AccountPromptInjectionMaxPromptBytes = 64 << 10
	AccountPromptInjectionMaxModels      = 256
	accountPromptInjectionMaxConfigBytes = 1 << 20
	accountPromptInjectionMaxModelBytes  = 256
	accountPromptInjectionBegin          = "<sub2api-system-prompt>"
	accountPromptInjectionEnd            = "</sub2api-system-prompt>"
)

type AccountPromptInjectionRule struct {
	Enabled  bool   `json:"enabled"`
	Position string `json:"position"`
	Prompt   string `json:"prompt"`
}

type AccountPromptInjectionConfig struct {
	Enabled bool                                  `json:"enabled"`
	Mode    string                                `json:"mode,omitempty"`
	Default *AccountPromptInjectionRule           `json:"default,omitempty"`
	Models  map[string]AccountPromptInjectionRule `json:"models,omitempty"`
}

func ValidateAccountPromptInjectionExtra(extra map[string]any) error {
	_, err := parseAccountPromptInjectionExtra(extra)
	return err
}

func ParseAccountPromptInjectionConfig(account *Account) (AccountPromptInjectionConfig, error) {
	if account == nil {
		return AccountPromptInjectionConfig{}, nil
	}
	return parseAccountPromptInjectionExtra(account.Extra)
}

func parseAccountPromptInjectionExtra(extra map[string]any) (AccountPromptInjectionConfig, error) {
	var cfg AccountPromptInjectionConfig
	value, exists := extra[AccountPromptInjectionExtraKey]
	if !exists || value == nil {
		return cfg, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return cfg, fmt.Errorf("system prompt injection: encode config: %w", err)
	}
	if len(raw) > accountPromptInjectionMaxConfigBytes {
		return cfg, fmt.Errorf("system prompt injection config exceeds %d bytes", accountPromptInjectionMaxConfigBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("system prompt injection: invalid config: %w", err)
	}
	if err := parseAccountPromptInjectionMode(cfg.Mode); err != nil {
		return cfg, err
	}
	validateRule := func(rule AccountPromptInjectionRule) error {
		if rule.Position != "prepend" && rule.Position != "append" && (rule.Enabled || rule.Position != "") {
			return fmt.Errorf("system prompt injection position must be prepend or append")
		}
		if cfg.Mode != AccountPojiaMode && cfg.Enabled && rule.Enabled && strings.TrimSpace(rule.Prompt) == "" {
			return fmt.Errorf("enabled system prompt injection requires a prompt")
		}
		if len(rule.Prompt) > AccountPromptInjectionMaxPromptBytes {
			return fmt.Errorf("system prompt injection prompt exceeds %d bytes", AccountPromptInjectionMaxPromptBytes)
		}
		if strings.Contains(rule.Prompt, accountPromptInjectionBegin) || strings.Contains(rule.Prompt, accountPromptInjectionEnd) {
			return fmt.Errorf("system prompt injection prompt contains a reserved marker")
		}
		return nil
	}
	if cfg.Default != nil {
		if err := validateRule(*cfg.Default); err != nil {
			return cfg, err
		}
	}
	if len(cfg.Models) > AccountPromptInjectionMaxModels {
		return cfg, fmt.Errorf("system prompt injection has more than %d model rules", AccountPromptInjectionMaxModels)
	}
	for model, rule := range cfg.Models {
		if model == "" || model != strings.TrimSpace(model) || len(model) > accountPromptInjectionMaxModelBytes {
			return cfg, fmt.Errorf("system prompt injection model name must be nonempty, trimmed and at most %d bytes", accountPromptInjectionMaxModelBytes)
		}
		if err := validateRule(rule); err != nil {
			return cfg, fmt.Errorf("system prompt injection model %q: %w", model, err)
		}
	}
	return cfg, nil
}

func parseAccountPromptInjectionMode(mode string) error {
	switch mode {
	case "", AccountPojiaModeNormal, AccountPojiaMode:
		return nil
	default:
		return fmt.Errorf("system prompt injection mode must be normal or %s", AccountPojiaMode)
	}
}

// selectAccountPromptRule resolves the effective rule for one outbound model:
// a per-model override wins, otherwise the account default applies.
func selectAccountPromptRule(cfg AccountPromptInjectionConfig, model string) *AccountPromptInjectionRule {
	if !cfg.Enabled {
		return nil
	}
	if specific, exists := cfg.Models[model]; exists {
		if specific.Enabled {
			rule := specific
			return &rule
		}
		return nil
	}
	if cfg.Default != nil && cfg.Default.Enabled {
		return cfg.Default
	}
	return nil
}

// InjectAccountSystemPrompt operates on the final outbound protocol and model.
// Only reserved fragments in instruction fields are removed; conversation and
// tool content are not searched. Responses instructions avoid growing input history.
func InjectAccountSystemPrompt(account *Account, protocol, model string, body []byte) ([]byte, error) {
	cfg, err := ParseAccountPromptInjectionConfig(account)
	if err != nil {
		return body, err
	}
	if err := parseAccountPromptInjectionMode(cfg.Mode); err != nil {
		return body, err
	}
	rule := selectAccountPromptRule(cfg, model)
	if protocol != "chat" && protocol != "responses" {
		if rule == nil {
			return body, nil
		}
		return body, fmt.Errorf("unsupported system prompt injection protocol %q", protocol)
	}
	if rule == nil && !bytes.Contains(body, []byte(accountPromptInjectionBegin)) && !bytes.Contains(body, []byte(`\u`)) {
		return body, nil
	}
	if !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return body, fmt.Errorf("system prompt injection requires unambiguous UTF-8 JSON")
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return body, fmt.Errorf("system prompt injection requires a JSON object")
	}
	changed := false
	switch protocol {
	case "responses":
		if input, modified, err := cleanAccountPromptResponsesInput(root["input"]); err != nil {
			return body, err
		} else if modified {
			root["input"], changed = input, true
		}
		next, modified, err := rewriteAccountPromptContent(root["instructions"], nil)
		if err != nil {
			return body, err
		}
		if modified {
			root["instructions"], changed = next, true
		}
		if rule != nil && !accountPromptContentContains(root["instructions"], rule.Prompt) && !accountPromptResponsesInputContains(root["input"], rule.Prompt) {
			var instructions string
			raw := root["instructions"]
			if len(raw) != 0 && string(raw) != "null" && json.Unmarshal(raw, &instructions) != nil {
				return body, fmt.Errorf("system prompt injection requires Responses instructions to be a string")
			}
			// Top-level instructions precede input instruction messages in the
			// protocol bridges. Modify an existing input item when it is the
			// first/last instruction; never append a new history message.
			useTop := rule.Position == "prepend" && strings.TrimSpace(instructions) != ""
			if !useTop {
				input, found, err := injectAccountPromptResponsesInput(root["input"], rule)
				if err != nil {
					return body, err
				}
				if found {
					root["input"], changed = input, true
				} else {
					useTop = true
				}
			}
			if useTop {
				next, _, err := rewriteAccountPromptContent(root["instructions"], rule)
				if err != nil {
					return body, err
				}
				root["instructions"], changed = next, true
			}
		}
	case "chat":
		var messages []map[string]json.RawMessage
		if raw := root["messages"]; len(raw) != 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &messages); err != nil {
				return body, fmt.Errorf("system prompt injection requires chat messages: %w", err)
			}
		}
		cleaned := make([]map[string]json.RawMessage, 0, len(messages)+1)
		for _, message := range messages {
			var role string
			_ = json.Unmarshal(message["role"], &role)
			if role == "system" || role == "developer" {
				next, modified, err := rewriteAccountPromptContent(message["content"], nil)
				if err != nil {
					return body, err
				}
				if modified {
					changed = true
					message["content"] = next
					if string(next) == `""` && len(message) == 2 {
						continue
					}
				}
			}
			cleaned = append(cleaned, message)
		}
		alreadyPresent := false
		if rule != nil {
			for _, message := range cleaned {
				var role string
				_ = json.Unmarshal(message["role"], &role)
				if (role == "system" || role == "developer") && accountPromptContentContains(message["content"], rule.Prompt) {
					alreadyPresent = true
					break
				}
			}
		}
		if rule != nil && !alreadyPresent {
			selected := -1
			for i, message := range cleaned {
				var role string
				_ = json.Unmarshal(message["role"], &role)
				if role == "system" || role == "developer" {
					selected = i
					if rule.Position == "prepend" {
						break
					}
				}
			}
			if selected == -1 {
				content, _, _ := rewriteAccountPromptContent(nil, rule)
				cleaned = append([]map[string]json.RawMessage{{"role": json.RawMessage(`"system"`), "content": content}}, cleaned...)
			} else {
				content, _, err := rewriteAccountPromptContent(cleaned[selected]["content"], rule)
				if err != nil {
					return body, err
				}
				cleaned[selected]["content"] = content
			}
			changed = true
		}
		if changed {
			root["messages"], _ = json.Marshal(cleaned)
		}
	default:
		return body, fmt.Errorf("unsupported system prompt injection protocol %q", protocol)
	}
	if !changed {
		return body, nil
	}
	next, err := json.Marshal(root)
	if err != nil {
		return body, err
	}
	if bytes.Equal(next, body) {
		return body, nil
	}
	return next, nil
}

func accountPromptContentContains(raw json.RawMessage, prompt string) bool {
	// A quotation or negation containing the prompt is not an existing rule.
	// Only a whole instruction string or text block can stand in for it.
	prompt = strings.TrimSpace(prompt)
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text) == prompt
	}
	var blocks []map[string]json.RawMessage
	if json.Unmarshal(raw, &blocks) == nil {
		for _, block := range blocks {
			if accountPromptIsTextBlock(block) && json.Unmarshal(block["text"], &text) == nil && strings.TrimSpace(text) == prompt {
				return true
			}
		}
	}
	return false
}

func accountPromptResponsesInputContains(raw json.RawMessage, prompt string) bool {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		if accountPromptIsInstructionMessage(item) && accountPromptContentContains(item["content"], prompt) {
			return true
		}
	}
	return false
}

func accountPromptIsInstructionMessage(item map[string]json.RawMessage) bool {
	var role, kind string
	_ = json.Unmarshal(item["role"], &role)
	_ = json.Unmarshal(item["type"], &kind)
	return (role == "system" || role == "developer") && (kind == "" || kind == "message")
}

func injectAccountPromptResponsesInput(raw json.RawMessage, rule *AccountPromptInjectionRule) (json.RawMessage, bool, error) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return raw, false, nil
	}
	selected := -1
	var fields map[string]json.RawMessage
	for i, item := range items {
		var candidate map[string]json.RawMessage
		if json.Unmarshal(item, &candidate) == nil && accountPromptIsInstructionMessage(candidate) {
			selected, fields = i, candidate
			if rule.Position == "prepend" {
				break
			}
		}
	}
	if selected == -1 {
		return raw, false, nil
	}
	content, _, err := rewriteAccountPromptContentWithBlockType(fields["content"], rule, "input_text")
	if err != nil {
		return raw, false, err
	}
	fields["content"] = content
	items[selected], _ = json.Marshal(fields)
	next, _ := json.Marshal(items)
	return next, true, nil
}

func accountPromptIsTextBlock(block map[string]json.RawMessage) bool {
	var kind string
	_ = json.Unmarshal(block["type"], &kind)
	return kind == "text" || kind == "input_text" || kind == "output_text"
}

// A converted or client-replayed Chat request can carry an old managed system
// fragment in input. Clean only instruction messages; do not add history items.
func cleanAccountPromptResponsesInput(raw json.RawMessage) (json.RawMessage, bool, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return raw, false, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return raw, false, err
	}
	changed := false
	cleaned := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var fields map[string]json.RawMessage
		if json.Unmarshal(item, &fields) == nil && fields != nil {
			if accountPromptIsInstructionMessage(fields) {
				next, modified, err := rewriteAccountPromptContent(fields["content"], nil)
				if err != nil {
					return raw, false, err
				}
				if modified {
					changed = true
					fields["content"] = next
					if string(next) == `""` && (len(fields) == 2 || (len(fields) == 3 && string(fields["type"]) == `"message"`)) {
						continue
					}
					item, _ = json.Marshal(fields)
				}
			}
		}
		cleaned = append(cleaned, item)
	}
	if !changed {
		return raw, false, nil
	}
	next, _ := json.Marshal(cleaned)
	return next, true, nil
}

// The surrounding newlines belong to the managed fragment. Removing a fragment
// must restore the original text without accumulating separators on every turn.
func accountPromptFragment(rule *AccountPromptInjectionRule) string {
	return "\n\n" + accountPromptInjectionBegin + "\n" + rule.Prompt + "\n" + accountPromptInjectionEnd + "\n\n"
}

func stripAccountPromptFragments(text string) (string, bool) {
	changed := false
	for {
		start := strings.Index(text, accountPromptInjectionBegin)
		if start == -1 {
			return text, changed
		}
		end := strings.Index(text[start+len(accountPromptInjectionBegin):], accountPromptInjectionEnd)
		if end == -1 {
			return text, changed
		}
		end += start + len(accountPromptInjectionBegin) + len(accountPromptInjectionEnd)
		if start >= 2 && text[start-2:start] == "\n\n" {
			start -= 2
		}
		if strings.HasPrefix(text[end:], "\n\n") {
			end += 2
		}
		text = text[:start] + text[end:]
		changed = true
	}
}

func rewriteAccountPromptContent(raw json.RawMessage, rule *AccountPromptInjectionRule) (json.RawMessage, bool, error) {
	return rewriteAccountPromptContentWithBlockType(raw, rule, "text")
}

func rewriteAccountPromptContentWithBlockType(raw json.RawMessage, rule *AccountPromptInjectionRule, blockType string) (json.RawMessage, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		if rule == nil {
			return raw, false, nil
		}
		next, _ := json.Marshal(accountPromptFragment(rule))
		return next, true, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		cleaned, changed := stripAccountPromptFragments(text)
		if rule != nil {
			if rule.Position == "prepend" {
				cleaned = accountPromptFragment(rule) + cleaned
			} else {
				cleaned += accountPromptFragment(rule)
			}
			changed = true
		}
		if !changed {
			return raw, false, nil
		}
		next, _ := json.Marshal(cleaned)
		return next, true, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		if rule == nil {
			return raw, false, nil
		}
		return raw, false, fmt.Errorf("system prompt injection requires text or text blocks")
	}
	cleaned := make([]json.RawMessage, 0, len(blocks)+1)
	changed := false
	for _, block := range blocks {
		var fields map[string]json.RawMessage
		if json.Unmarshal(block, &fields) == nil && accountPromptIsTextBlock(fields) && json.Unmarshal(fields["text"], &text) == nil {
			if nextText, modified := stripAccountPromptFragments(text); modified {
				changed = true
				if nextText == "" && len(fields) <= 2 && (fields["type"] != nil || len(fields) == 1) {
					continue
				}
				fields["text"], _ = json.Marshal(nextText)
				block, _ = json.Marshal(fields)
			}
		}
		cleaned = append(cleaned, block)
	}
	if rule != nil {
		block, _ := json.Marshal(map[string]string{"type": blockType, "text": accountPromptFragment(rule)})
		if rule.Position == "prepend" {
			cleaned = append([]json.RawMessage{block}, cleaned...)
		} else {
			cleaned = append(cleaned, block)
		}
		changed = true
	}
	if !changed {
		return raw, false, nil
	}
	next, _ := json.Marshal(cleaned)
	return next, true, nil
}
