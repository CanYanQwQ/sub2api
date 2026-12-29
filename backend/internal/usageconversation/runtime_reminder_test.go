package usageconversation

import (
	"encoding/json"
	"strings"
	"testing"
)

const syntheticTimeReminder = "<system-reminder>\n" +
	"Time sampled while preparing turn 4, step 5: 2000-01-02T03:04:05Z[UTC]\n" +
	"Browser time zone for this request: unavailable. Ask the user to clarify otherwise-unqualified dates and times.\n" +
	"Elapsed since the preceding step context: unavailable.\n" +
	"</system-reminder>"

func TestCollectorSkipsStandaloneClientTimeReminder(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		body map[string]any
	}{
		{"chat", "/v1/chat/completions", map[string]any{"messages": []any{
			map[string]any{"role": "user", "content": "actual question"},
			map[string]any{"role": "user", "content": syntheticTimeReminder},
			map[string]any{"role": "user", "content": syntheticTimeReminder},
		}}},
		{"responses", "/v1/responses", map[string]any{"input": []any{
			map[string]any{"role": "system", "content": "private instructions"},
			map[string]any{"role": "user", "content": "actual question"},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "input_text", "text": syntheticTimeReminder}}},
		}}},
		{"anthropic tool envelope", "/v1/messages", map[string]any{"messages": []any{
			map[string]any{"role": "user", "content": "actual question"},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "content": "private tool result"},
				map[string]any{"type": "text", "text": syntheticTimeReminder},
			}},
		}}},
		{"gemini", "/v1/models/test:generateContent", map[string]any{"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "actual question"}}},
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": syntheticTimeReminder}}},
		}}},
		{"interactions", "/v1/interactions", map[string]any{"input": []any{
			map[string]any{"role": "user", "content": "actual question"},
			map[string]any{"role": "user", "content": syntheticTimeReminder},
		}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, err := json.Marshal(test.body)
			if err != nil {
				t.Fatal(err)
			}
			collector := NewCollector(test.path)
			collector.SetRequest(body)
			if entry := collector.Finish(200); entry.Question != "actual question" || entry.QuestionHasAttachments {
				t.Fatalf("did not select the same request's actual question: %+v", entry)
			}
		})
	}
}

func TestExtractQuestionReminderWithoutHistory(t *testing.T) {
	for _, test := range []struct {
		name      string
		protocol  conversationProtocol
		websocket bool
		body      map[string]any
	}{
		{"string input", protocolResponses, false, map[string]any{"input": syntheticTimeReminder}},
		{"messages", protocolChat, false, map[string]any{"messages": []any{map[string]any{"role": "user", "content": syntheticTimeReminder}}}},
		{"roleless interaction", protocolInteractions, false, map[string]any{"input": []any{map[string]any{"type": "text", "text": syntheticTimeReminder}}}},
		{"wrapped websocket", protocolResponses, true, map[string]any{"type": "response.create", "response": map[string]any{"input": syntheticTimeReminder}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, err := json.Marshal(test.body)
			if err != nil {
				t.Fatal(err)
			}
			question, valid := extractQuestion(test.protocol, body, test.websocket)
			if !valid || question.text != "" || question.attachments || !question.blocked {
				t.Fatalf("must not invent a question for a reminder-only request: %+v, valid=%v", question, valid)
			}
		})
	}
}

func TestExtractQuestionPreservesUserContentAroundReminders(t *testing.T) {
	for _, text := range []string{
		"```text\n" + syntheticTimeReminder + "\n```",
		"Please explain `<system-reminder>` and user prompts.",
	} {
		body, err := json.Marshal(map[string]any{"input": []any{
			map[string]any{"role": "user", "content": "older question"},
			map[string]any{"role": "user", "content": text},
		}})
		if err != nil {
			t.Fatal(err)
		}
		question, valid := extractQuestion(protocolResponses, body, false)
		if !valid || question.text != text {
			t.Fatalf("ordinary or quoted user content was filtered: got %q", question.text)
		}
	}

	body, err := json.Marshal(map[string]any{"input": []any{
		map[string]any{"role": "user", "content": "older question"},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": syntheticTimeReminder},
			map[string]any{"type": "input_image", "image_url": "https://example.invalid/synthetic.png"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	question, valid := extractQuestion(protocolResponses, body, false)
	if !valid || question.text != "" || !question.attachments || !question.blocked {
		t.Fatal("ambiguous attachment-bearing user question must stay empty without reusing older text")
	}
}

func TestClientTimeReminderFormatBoundaries(t *testing.T) {
	for _, text := range []string{
		syntheticTimeReminder,
		" \n" + strings.ReplaceAll(syntheticTimeReminder, "\n", "\r\n") + "\n ",
		strings.Replace(syntheticTimeReminder, "2000-01-02T03:04:05Z[UTC]", "2000-01-02T03:04:05.123+08:00[Asia/Shanghai]", 1),
	} {
		if got := filterDisplayQuestion(conversationText{text: text}); got.text != "" || got.blocked {
			t.Fatal("known standalone reminder was retained")
		}
	}
	if got := filterDisplayQuestion(conversationText{text: syntheticTimeReminder, truncated: true}); got.text != "" || !got.truncated || !got.blocked {
		t.Fatal("truncated template must not be displayed or lose its flag")
	}
	collector := NewCollector("/v1/responses")
	collector.SetRequest([]byte(`{"input":"ordinary question"}`))
	response, err := json.Marshal(map[string]any{"id": "resp_synthetic_reminder", "output": []any{
		map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": syntheticTimeReminder}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	collector.WriteResponse(response, "application/json")
	if entry := collector.Finish(200); entry.Answer != syntheticTimeReminder {
		t.Fatal("reminder filtering must not change the AI answer")
	}
}
