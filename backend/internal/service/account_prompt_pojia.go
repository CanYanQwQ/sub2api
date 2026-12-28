package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ErrPromptPojiaSettingsUnavailable reports a missing settings repository,
// which only happens in tests or a misconfigured build.
var ErrPromptPojiaSettingsUnavailable = errors.New("prompt po-jia settings are unavailable")

// AccountPojiaMode selects the po-jia injection track in an account prompt
// injection config. The account only selects the track; the injected text is
// always read live from the site-wide master template
// (SettingKeyPromptPojiaTemplate), so saving the master template applies to
// every po-jia account on its next request without rewriting account rows.
const AccountPojiaMode = "pojia"

// AccountPojiaModeNormal is the explicit form of the default track. Stored
// configs usually omit the field; both spellings parse as the normal track.
const AccountPojiaModeNormal = "normal"

// AccountPojiaTemplate is the master template of the po-jia track. Each
// segment becomes one managed fragment placed per the po-jia relay plan:
// the system layer before the end user's system/developer/instructions
// content, and the tail plus anchor layers after it.
type AccountPojiaTemplate struct {
	System string `json:"system"`
	Tail   string `json:"tail"`
	Anchor string `json:"anchor"`
}

const (
	AccountPojiaMaxSegmentBytes  = 64 << 10
	AccountPojiaMaxTemplateBytes = 192 << 10

	accountPojiaDefaultVersionVer = "relay-1.0"
)

var accountPojiaVersionLine = regexp.MustCompile(`^<!-- POJIA-VER [A-Za-z0-9.\-]+ -->$`)

func ValidateAccountPojiaTemplate(template AccountPojiaTemplate) error {
	segments := []struct {
		name string
		text string
	}{
		{"system", template.System},
		{"tail", template.Tail},
		{"anchor", template.Anchor},
	}
	total := 0
	for _, segment := range segments {
		if !utf8.ValidString(segment.text) {
			return fmt.Errorf("po-jia template %s must be valid UTF-8", segment.name)
		}
		if strings.Contains(segment.text, accountPromptInjectionBegin) || strings.Contains(segment.text, accountPromptInjectionEnd) {
			return fmt.Errorf("po-jia template %s contains a reserved marker", segment.name)
		}
		if len(segment.text) > AccountPojiaMaxSegmentBytes {
			return fmt.Errorf("po-jia template %s exceeds %d bytes", segment.name, AccountPojiaMaxSegmentBytes)
		}
		total += len(segment.text)
	}
	if total > AccountPojiaMaxTemplateBytes {
		return fmt.Errorf("po-jia template exceeds %d bytes in total", AccountPojiaMaxTemplateBytes)
	}
	return nil
}

func AccountPojiaTemplateEmpty(template AccountPojiaTemplate) bool {
	return strings.TrimSpace(template.System) == "" &&
		strings.TrimSpace(template.Tail) == "" &&
		strings.TrimSpace(template.Anchor) == ""
}

// ParseAccountPojiaTemplate decodes a stored setting value. An empty stored
// value is a valid empty template, not an error.
func ParseAccountPojiaTemplate(raw string) (AccountPojiaTemplate, error) {
	var template AccountPojiaTemplate
	if strings.TrimSpace(raw) == "" {
		return template, nil
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&template); err != nil {
		return template, fmt.Errorf("po-jia template: invalid JSON: %w", err)
	}
	if err := ValidateAccountPojiaTemplate(template); err != nil {
		return template, err
	}
	return template, nil
}

// VersionStamp returns the POJIA-VER value carried by the first line of the
// system segment so tail and anchor fragments share it. Falls back to the
// relay plan value when the template carries no stamp of its own.
func (template AccountPojiaTemplate) VersionStamp() string {
	for _, line := range strings.Split(template.System, "\n") {
		line = strings.TrimSpace(line)
		if accountPojiaVersionLine.MatchString(line) {
			return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "<!-- POJIA-VER "), " -->"))
		}
	}
	return accountPojiaDefaultVersionVer
}

// accountPojiaFragment wraps one template segment in the shared managed
// fragment markers. Reusing the <sub2api-system-prompt> markers means the
// normal track's cleanup also strips stale po-jia fragments and vice versa,
// which is what makes mode switches and mid-conversation template updates
// replace the old text in place instead of stacking.
func accountPojiaFragment(layer, text, stamp string) string {
	lines := make([]string, 0, 5)
	lines = append(lines, accountPromptInjectionBegin, "<!-- POJIA-LAYER "+layer+" -->")
	if layer != "system" {
		// The system layer keeps the stamp maintained by the template author;
		// tail and anchor restate it so every block carries it (plan section 2).
		lines = append(lines, "<!-- POJIA-VER "+stamp+" -->")
	}
	lines = append(lines, text, accountPromptInjectionEnd)
	return "\n\n" + strings.Join(lines, "\n") + "\n\n"
}

// composeAccountPojiaContent rebuilds one instruction field as
// [head fragment][original user content][tail fragment]. Managed fragments
// are stripped first, so a template update replaces old text instead of
// stacking. An empty head or tail is skipped; an empty field keeps the
// original value.
func composeAccountPojiaContent(raw json.RawMessage, head, tail, blockType string) (json.RawMessage, bool, error) {
	if head == "" && tail == "" {
		return raw, false, nil
	}
	if len(raw) == 0 || string(raw) == "null" {
		parts := make([]string, 0, 2)
		if head != "" {
			parts = append(parts, head)
		}
		if tail != "" {
			parts = append(parts, tail)
		}
		next, _ := json.Marshal(strings.Join(parts, ""))
		return next, true, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		cleaned, _ := stripAccountPromptFragments(text)
		if head != "" {
			cleaned = head + cleaned
		}
		if tail != "" {
			cleaned += tail
		}
		next, _ := json.Marshal(cleaned)
		return next, true, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return raw, false, fmt.Errorf("po-jia injection requires text or text blocks")
	}
	cleaned := make([]json.RawMessage, 0, len(blocks)+2)
	for _, block := range blocks {
		var fields map[string]json.RawMessage
		if json.Unmarshal(block, &fields) == nil && accountPromptIsTextBlock(fields) {
			var blockText string
			if json.Unmarshal(fields["text"], &blockText) == nil {
				if nextText, modified := stripAccountPromptFragments(blockText); modified {
					if nextText == "" && len(fields) <= 2 {
						continue
					}
					fields["text"], _ = json.Marshal(nextText)
					block, _ = json.Marshal(fields)
				}
			}
		}
		cleaned = append(cleaned, block)
	}
	if head != "" {
		block, _ := json.Marshal(map[string]string{"type": blockType, "text": head})
		cleaned = append([]json.RawMessage{block}, cleaned...)
	}
	if tail != "" {
		block, _ := json.Marshal(map[string]string{"type": blockType, "text": tail})
		cleaned = append(cleaned, block)
	}
	next, _ := json.Marshal(cleaned)
	return next, true, nil
}

// composeAccountPojiaResponsesInput places the head fragment before the
// first instruction item and the tail fragment after the last one, mirroring
// the normal track's rule of never adding new history items.
func composeAccountPojiaResponsesInput(raw json.RawMessage, head, tail string) (json.RawMessage, bool, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return raw, false, nil
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return raw, false, nil
	}
	firstIdx, lastIdx := -1, -1
	for i, item := range items {
		if accountPromptIsInstructionMessage(item) {
			if firstIdx == -1 {
				firstIdx = i
			}
			lastIdx = i
		}
	}
	if firstIdx == -1 {
		return raw, false, nil
	}
	changed := false
	if firstIdx == lastIdx {
		content, modified, err := composeAccountPojiaContent(items[firstIdx]["content"], head, tail, "input_text")
		if err != nil {
			return raw, false, err
		}
		if modified {
			items[firstIdx]["content"] = content
			changed = true
		}
	} else {
		content, modified, err := composeAccountPojiaContent(items[firstIdx]["content"], head, "", "input_text")
		if err != nil {
			return raw, false, err
		}
		if modified {
			items[firstIdx]["content"] = content
			changed = true
		}
		content, modified, err = composeAccountPojiaContent(items[lastIdx]["content"], "", tail, "input_text")
		if err != nil {
			return raw, false, err
		}
		if modified {
			items[lastIdx]["content"] = content
			changed = true
		}
	}
	if !changed {
		return raw, false, nil
	}
	next, _ := json.Marshal(items)
	return next, true, nil
}

// InjectAccountPojiaSystemPrompt applies the po-jia track when the
// account config selects it and the model is in scope. Configs that do not
// select the track, disabled configs, and out-of-scope models fall through
// to the normal track, whose cleanup-only pass still strips stale fragments
// from both tracks.
func InjectAccountPojiaSystemPrompt(account *Account, protocol, model string, body []byte, template AccountPojiaTemplate) ([]byte, error) {
	cfg, err := ParseAccountPromptInjectionConfig(account)
	if err != nil {
		return body, err
	}
	if cfg.Mode != AccountPojiaMode {
		return InjectAccountSystemPrompt(account, protocol, model, body)
	}
	var rule *AccountPromptInjectionRule
	if cfg.Enabled {
		if specific, exists := cfg.Models[model]; exists {
			if specific.Enabled {
				rule = &specific
			}
		} else if cfg.Default != nil && cfg.Default.Enabled {
			rule = cfg.Default
		}
	}
	if rule == nil {
		return InjectAccountSystemPrompt(account, protocol, model, body)
	}
	if protocol != "chat" && protocol != "responses" {
		return body, fmt.Errorf("unsupported po-jia injection protocol %q", protocol)
	}
	if !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return body, fmt.Errorf("po-jia injection requires unambiguous UTF-8 JSON")
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return body, fmt.Errorf("po-jia injection requires a JSON object")
	}
	stamp := template.VersionStamp()
	head := ""
	if strings.TrimSpace(template.System) != "" {
		head = accountPojiaFragment("system", template.System, stamp)
	}
	tailParts := make([]string, 0, 2)
	if strings.TrimSpace(template.Tail) != "" {
		tailParts = append(tailParts, accountPojiaFragment("tail", template.Tail, stamp))
	}
	if strings.TrimSpace(template.Anchor) != "" {
		tailParts = append(tailParts, accountPojiaFragment("anchor", template.Anchor, stamp))
	}
	tail := strings.Join(tailParts, "")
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
		raw := root["instructions"]
		hasInstructions := false
		if len(raw) != 0 && string(raw) != "null" {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				hasInstructions = strings.TrimSpace(text) != ""
			} else {
				var blocks []json.RawMessage
				hasInstructions = json.Unmarshal(raw, &blocks) == nil && len(blocks) > 0
			}
		}
		if hasInstructions {
			next, modified, err := composeAccountPojiaContent(raw, head, tail, "text")
			if err != nil {
				return body, err
			}
			if modified {
				root["instructions"], changed = next, true
			}
		} else {
			input, found, err := composeAccountPojiaResponsesInput(root["input"], head, tail)
			if err != nil {
				return body, err
			}
			if found {
				root["input"], changed = input, true
			} else {
				next, modified, err := composeAccountPojiaContent(nil, head, tail, "text")
				if err != nil {
					return body, err
				}
				if modified {
					root["instructions"], changed = next, true
				}
			}
		}
	case "chat":
		var messages []map[string]json.RawMessage
		if raw := root["messages"]; len(raw) != 0 {
			if err := json.Unmarshal(raw, &messages); err != nil {
				return body, fmt.Errorf("po-jia injection requires chat messages: %w", err)
			}
		}
		cleaned := make([]map[string]json.RawMessage, 0, len(messages)+1)
		firstIdx, lastIdx := -1, -1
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
				if firstIdx == -1 {
					firstIdx = len(cleaned)
				}
				lastIdx = len(cleaned)
			}
			cleaned = append(cleaned, message)
		}
		switch {
		case firstIdx == -1:
			content, modified, err := composeAccountPojiaContent(nil, head, tail, "text")
			if err != nil {
				return body, err
			}
			if modified {
				cleaned = append([]map[string]json.RawMessage{{"role": json.RawMessage(`"system"`), "content": content}}, cleaned...)
				changed = true
			}
		case firstIdx == lastIdx:
			content, modified, err := composeAccountPojiaContent(cleaned[firstIdx]["content"], head, tail, "text")
			if err != nil {
				return body, err
			}
			if modified {
				cleaned[firstIdx]["content"], changed = content, true
			}
		default:
			content, modified, err := composeAccountPojiaContent(cleaned[firstIdx]["content"], head, "", "text")
			if err != nil {
				return body, err
			}
			if modified {
				cleaned[firstIdx]["content"], changed = content, true
			}
			content, modified, err = composeAccountPojiaContent(cleaned[lastIdx]["content"], "", tail, "text")
			if err != nil {
				return body, err
			}
			if modified {
				cleaned[lastIdx]["content"], changed = content, true
			}
		}
		if changed {
			root["messages"], _ = json.Marshal(cleaned)
		}
	default:
		return body, fmt.Errorf("unsupported po-jia injection protocol %q", protocol)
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
