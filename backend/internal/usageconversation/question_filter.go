package usageconversation

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var displayQuestionTag = regexp.MustCompile(`^</?[A-Za-z_][A-Za-z0-9_.:-]*(?:[ \t\r\n][^>]*)?/?(?:>|$)`)

func filterDisplayQuestion(content conversationText) conversationText {
	block := func() conversationText {
		content.text, content.blocked = "", true
		return content
	}
	if content.blocked {
		return block()
	}
	text := strings.TrimSpace(content.text)
	if text == "" {
		return content
	}
	if strings.HasPrefix(text, "<send_user_message_question_reply>") {
		if content.attachments || content.truncated {
			return block()
		}
		answer, valid := displayQuestionReply(text)
		if !valid || strings.TrimSpace(answer) == "" || displayQuestionHasTemplate(answer) {
			return block()
		}
		content.text = answer
		return content
	}
	if !content.attachments && !content.truncated && displayQuestionOnlyMetadata(text) {
		content.text = ""
		return content
	}
	if displayQuestionHasTemplate(text) {
		return block()
	}
	return content
}

func displayQuestionReply(text string) (string, bool) {
	body, tail, valid := displayQuestionBlock(text, "send_user_message_question_reply")
	if !valid || tail != "" || !validateConversationJSON([]byte(body)) {
		return "", false
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &items) != nil || len(items) == 0 || len(items) > maxConversationSegments {
		return "", false
	}
	answers := make([]string, 0, len(items))
	for _, item := range items {
		if len(item) != 3 {
			return "", false
		}
		values := make(map[string]string, 3)
		for _, key := range []string{"questionItemId", "question", "answer"} {
			raw := item[key]
			var value string
			if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
				return "", false
			}
			values[key] = value
		}
		idText := []byte(values["questionItemId"])
		var id []json.RawMessage
		if !validateConversationJSON(idText) || json.Unmarshal(idText, &id) != nil || len(id) != 3 {
			return "", false
		}
		var tool, call string
		if json.Unmarshal(id[0], &tool) != nil || tool != "request_user_input_async" ||
			json.Unmarshal(id[1], &call) != nil || strings.TrimSpace(call) == "" {
			return "", false
		}
		if _, err := strconv.ParseUint(string(id[2]), 10, 64); err != nil {
			return "", false
		}
		answers = append(answers, values["answer"])
	}
	return strings.Join(answers, "\n"), true
}

func displayQuestionBlock(text, tag string) (body, tail string, valid bool) {
	open, close := "<"+tag+">", "</"+tag+">"
	if !strings.HasPrefix(text, open) {
		return "", text, false
	}
	body, tail, valid = strings.Cut(text[len(open):], close)
	return body, strings.TrimSpace(tail), valid && !strings.Contains(body, open)
}

func displayQuestionOnlyMetadata(text string) bool {
	if line, rest, found := strings.Cut(text, "\n"); found && strings.TrimSpace(line) == "# AGENTS.md instructions" {
		text = strings.TrimSpace(rest)
	}
	for text != "" {
		matched := false
		for _, tag := range []string{"system-reminder", "environment_context", "INSTRUCTIONS", "turn_context"} {
			body, tail, valid := displayQuestionBlock(text, tag)
			if !valid {
				continue
			}
			if tag == "turn_context" {
				children := 0
				for body = strings.TrimSpace(body); body != ""; {
					childFound := false
					for _, child := range []string{"memory-tools-guide", "user-persona", "scene-navigation"} {
						if _, rest, ok := displayQuestionBlock(body, child); ok {
							body, childFound = rest, true
							children++
							break
						}
					}
					if !childFound {
						return false
					}
				}
				if children == 0 {
					return false
				}
			}
			text, matched = tail, true
			break
		}
		if !matched {
			return false
		}
	}
	return true
}

func displayQuestionHasTemplate(text string) bool {
	fence := ""
	language, fidelity := false, false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			width := len(line) - len(strings.TrimLeft(line, line[:1]))
			if fence == "" {
				fence = line[:width]
			} else if strings.HasPrefix(line, fence) && strings.TrimSpace(line[width:]) == "" {
				fence = ""
			}
			continue
		}
		if fence != "" || strings.HasPrefix(line, ">") {
			continue
		}
		if displayQuestionTag.MatchString(line) || strings.HasPrefix(line, "# AGENTS.md instructions") {
			return true
		}
		for _, tag := range []string{"system-reminder", "environment_context", "INSTRUCTIONS", "send_user_message_question_reply", "turn_context"} {
			if start := strings.Index(line, "<"+tag+">"); start >= 0 && strings.Contains(line[start:], "</"+tag+">") {
				return true
			}
		}
		language = language || strings.HasPrefix(line, "**Output language / 输出语言:")
		fidelity = fidelity || strings.HasPrefix(line, "**保真 / Fidelity**")
	}
	return language && fidelity
}
