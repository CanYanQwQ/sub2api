package usageconversation

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxConversationJSONBytes = 2 << 20
	maxConversationDepth     = 32
	maxConversationFields    = 8192
	maxConversationTokens    = 65536
	maxConversationSegments  = 64
)

type conversationProtocol uint8

const (
	protocolUnknown conversationProtocol = iota
	protocolChat
	protocolResponses
	protocolAnthropic
	protocolGemini
	protocolInteractions
)

// SupportedPath includes only text-conversation entry points. Media, token
// counting, remote compaction and background endpoints are deliberately absent.
func SupportedPath(path string) bool { return protocolForPath(path) != protocolUnknown }

func protocolForPath(path string) conversationProtocol {
	path, _, _ = strings.Cut(path, "?")
	path = strings.TrimRight(path, "/")
	switch {
	case path == "chat" || strings.HasSuffix(path, "/chat/completions"):
		return protocolChat
	case path == "responses" || strings.HasSuffix(path, "/responses"):
		return protocolResponses
	case path == "anthropic" || strings.HasSuffix(path, "/messages"):
		return protocolAnthropic
	case path == "gemini" || strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent"):
		return protocolGemini
	case path == "interactions" || strings.HasSuffix(path, "/interactions"):
		return protocolInteractions
	default:
		return protocolUnknown
	}
}

// validateConversationJSON rejects ambiguous keys and limits parser work even
// when the normal inference endpoint accepts a much larger request.
func validateConversationJSON(body []byte) bool {
	if len(body) == 0 || len(body) > maxConversationJSONBytes || !utf8.Valid(body) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	fields, tokens := 0, 0
	var value func(int) bool
	value = func(depth int) bool {
		if depth > maxConversationDepth || tokens >= maxConversationTokens {
			return false
		}
		token, err := decoder.Token()
		tokens++
		if err != nil {
			return false
		}
		delim, compound := token.(json.Delim)
		if !compound {
			return true
		}
		switch delim {
		case '{':
			seen := make(map[string]struct{})
			for decoder.More() {
				key, err := decoder.Token()
				tokens++
				fields++
				name, ok := key.(string)
				if err != nil || !ok || fields > maxConversationFields || tokens >= maxConversationTokens {
					return false
				}
				// encoding/json matches struct fields case-insensitively,
				// including Unicode fold aliases. Reject the same ambiguity
				// here instead of reading a different role from the gateway.
				folded := strings.Map(func(r rune) rune {
					smallest := r
					for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
						if next < smallest {
							smallest = next
						}
					}
					return smallest
				}, name)
				if _, duplicate := seen[folded]; duplicate {
					return false
				}
				seen[folded] = struct{}{}
				if !value(depth + 1) {
					return false
				}
			}
			end, err := decoder.Token()
			return err == nil && end == json.Delim('}')
		case '[':
			for decoder.More() {
				if !value(depth + 1) {
					return false
				}
			}
			end, err := decoder.Token()
			return err == nil && end == json.Delim(']')
		default:
			return false
		}
	}
	if !value(0) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

type conversationMessage struct {
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	Refusal string          `json:"refusal"`
	Content json.RawMessage `json:"content"`
	Parts   json.RawMessage `json:"parts"`
}

type conversationText struct {
	text        string
	attachments bool
	truncated   bool
}

var clientTimeReminder = regexp.MustCompile(`^<system-reminder>\r?\n` +
	`Time sampled while preparing turn [0-9]+, step [0-9]+: [0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})(\[[A-Za-z0-9_+./-]+\])?\r?\n` +
	`Browser time zone for this request: unavailable\. Ask the user to clarify otherwise-unqualified dates and times\.\r?\n` +
	`Elapsed since the preceding step context: unavailable\.\r?\n</system-reminder>$`)

func filterClientTimeReminder(content conversationText) conversationText {
	// shortcut: only this known standalone runtime format is recognized; extend with verified client fixtures.
	if !content.attachments && !content.truncated && clientTimeReminder.MatchString(strings.TrimSpace(content.text)) {
		return conversationText{}
	}
	return content
}

func limitConversationText(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	if limit < 0 {
		limit = 0
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}

func appendConversationText(current, text string, limit int) (string, bool) {
	part, truncated := limitConversationText(text, limit-len(current))
	return current + part, truncated
}

// readContent is an allow-list, not a recursive text-field search. It never
// descends into tool results, reasoning blocks, URLs, or attachment payloads.
func readContent(raw json.RawMessage, gemini bool, output bool) conversationText {
	var result conversationText
	if len(raw) == 0 {
		return result
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		result.text, result.truncated = limitConversationText(plain, maxTextBytes)
		return result
	}
	var blocks []struct {
		Type             string          `json:"type"`
		Text             string          `json:"text"`
		Refusal          string          `json:"refusal"`
		Thought          bool            `json:"thought"`
		InlineData       json.RawMessage `json:"inlineData"`
		InlineDataSnake  json.RawMessage `json:"inline_data"`
		FileData         json.RawMessage `json:"fileData"`
		FileDataSnake    json.RawMessage `json:"file_data"`
		FunctionCall     json.RawMessage `json:"functionCall"`
		FunctionResponse json.RawMessage `json:"functionResponse"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return result
	}
	for _, block := range blocks {
		if block.Thought {
			continue
		}
		text := ""
		if gemini {
			if len(block.FunctionCall) > 0 || len(block.FunctionResponse) > 0 {
				continue
			}
			text = block.Text
			result.attachments = result.attachments || len(block.InlineData) > 0 || len(block.InlineDataSnake) > 0 || len(block.FileData) > 0 || len(block.FileDataSnake) > 0
		} else {
			switch block.Type {
			case "text":
				text = block.Text
			case "input_text":
				if !output {
					text = block.Text
				}
			case "output_text":
				if output {
					text = block.Text
				}
			case "refusal":
				if output {
					text = block.Refusal
				}
			case "image", "image_url", "input_image", "file", "input_file", "audio", "input_audio", "video":
				result.attachments = true
			}
		}
		if text == "" {
			continue
		}
		if result.text != "" {
			result.text, _ = appendConversationText(result.text, "\n", maxTextBytes)
		}
		var cut bool
		result.text, cut = appendConversationText(result.text, text, maxTextBytes)
		result.truncated = result.truncated || cut
	}
	return result
}

func extractQuestion(protocol conversationProtocol, body []byte, websocket bool) (conversationText, bool) {
	var empty conversationText
	if !validateConversationJSON(body) {
		return empty, false
	}
	var request struct {
		Type     string                `json:"type"`
		Messages []conversationMessage `json:"messages"`
		Input    json.RawMessage       `json:"input"`
		Contents []conversationMessage `json:"contents"`
		Response json.RawMessage       `json:"response"`
	}
	if json.Unmarshal(body, &request) != nil {
		return empty, false
	}
	if websocket {
		if request.Type != "response.create" {
			return empty, false
		}
		if len(request.Response) > 0 {
			// Some Responses clients wrap response.create input in response.
			if len(request.Input) > 0 || json.Unmarshal(request.Response, &request) != nil {
				return empty, false
			}
		}
	}
	var messages []conversationMessage
	switch protocol {
	case protocolChat, protocolAnthropic:
		messages = request.Messages
	case protocolGemini:
		messages = request.Contents
	case protocolResponses, protocolInteractions:
		var plain string
		if json.Unmarshal(request.Input, &plain) == nil {
			empty.text, empty.truncated = limitConversationText(plain, maxTextBytes)
			return filterClientTimeReminder(empty), true
		}
		if json.Unmarshal(request.Input, &messages) != nil {
			return empty, true
		}
		if protocol == protocolInteractions {
			hasRole := false
			for _, message := range messages {
				hasRole = hasRole || message.Role != ""
			}
			if !hasRole {
				return filterClientTimeReminder(readContent(request.Input, false, false)), true
			}
		}
	default:
		return empty, false
	}
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		user := message.Role == "user" || protocol == protocolGemini && message.Role == ""
		if !user || (message.Type != "" && message.Type != "message") {
			continue
		}
		var content conversationText
		if protocol == protocolGemini {
			content = readContent(message.Parts, true, false)
		} else {
			content = readContent(message.Content, false, false)
		}
		content = filterClientTimeReminder(content)
		// Tool replies can be wrapped in a user envelope by Claude/Gemini.
		// Keep looking within this request for an actual visible user question.
		// An attachment-only question is still the latest real question.
		if strings.TrimSpace(content.text) == "" && !content.attachments {
			continue
		}
		return content, true
	}
	return empty, true
}
