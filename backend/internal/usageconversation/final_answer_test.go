package usageconversation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCollectorResponsesSelectsOnlyFinalAnswerJSON(t *testing.T) {
	for _, test := range []struct {
		name, output, answer string
		attachments          bool
	}{
		{"phased final", `[{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"private progress"},{"type":"image"}]},{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"final head"},{"type":"output_text","text":"final tail"}]}]`, "final head\nfinal tail", false},
		{"last explicit final", `[{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"superseded answer"},{"type":"image"}]},{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"final answer"}]}]`, "final answer", false},
		{"single legacy message", `[{"type":"reasoning","content":[{"type":"output_text","text":"private reasoning"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"legacy answer"}]}]`, "legacy answer", false},
		{"ambiguous legacy messages", `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"first message"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"second message"},{"type":"image"}]}]`, "", false},
		{"commentary only", `[{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"private progress"},{"type":"image"}]}]`, "", false},
		{"unknown phase", `[{"type":"message","role":"assistant","phase":"analysis","content":[{"type":"output_text","text":"private unknown phase"},{"type":"image"}]}]`, "", false},
		{"unknown type", `[{"type":"unknown","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"private unknown type"},{"type":"image"}]}]`, "", false},
		{"tool continuation", `[{"type":"function_call","arguments":"private tool arguments"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"tool preamble"},{"type":"image"}]}]`, "", false},
		{"hosted tool without final", `[{"type":"web_search_call","action":{"query":"private tool query"}},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"tool preamble"}]}]`, "", false},
		{"tool and explicit final", `[{"type":"function_call","arguments":"private tool arguments"},{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"final answer"}]}]`, "final answer", false},
		{"empty explicit final", `[{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"private progress"}]},{"type":"message","role":"assistant","phase":"final_answer","content":[]}]`, "", false},
		{"selected attachment", `[{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"final answer"},{"type":"image"}]}]`, "final answer", true},
		{"generated attachment", `[{"type":"image_generation_call","result":"private binary"}]`, "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			collector := NewCollector("/v1/responses")
			collector.SetRequest([]byte(`{"input":"question"}`))
			collector.WriteResponse([]byte(`{"id":"r","status":"completed","output":`+test.output+`}`), "application/json")
			entry := collector.Finish(200)
			if entry.Answer != test.answer || entry.AnswerHasAttachments != test.attachments || !entry.Complete {
				t.Fatalf("unexpected final selection: %#v", entry)
			}
		})
	}
}

func TestCollectorResponsesFinalAnswerStreamMetadata(t *testing.T) {
	for _, test := range []struct {
		name, answer string
		events       []string
		incomplete   bool
	}{
		{"added metadata", "final answer", []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","phase":"commentary","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"private progress"}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":1,"delta":"final answer"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"image"}]}}`,
			`{"type":"response.output_item.done","output_index":1,"item":{"type":"message","role":"assistant","content":[]}}`,
		}, false},
		{"late done metadata", "final answer", []string{
			`{"type":"response.output_text.delta","output_index":0,"delta":"private progress"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"image"}]}}`,
			`{"type":"response.output_text.delta","output_index":1,"delta":"final answer"}`,
			`{"type":"response.output_item.done","output_index":1,"item":{"type":"message","role":"assistant","phase":"final_answer","content":null}}`,
		}, false},
		{"late completed metadata", "final answer", []string{
			`{"type":"response.output_text.delta","output_index":0,"delta":"private progress"}`,
			`{"type":"response.output_text.delta","output_index":1,"delta":"final answer"}`,
			`{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","phase":"commentary","content":[]},{"type":"message","role":"assistant","phase":"final_answer","content":[]}]}}`,
		}, false},
		{"unknown type after delta", "", []string{
			`{"type":"response.output_text.delta","delta":"private unknown item"}`,
			`{"type":"response.output_item.done","item":{"type":"unknown","role":"assistant","phase":"final_answer","content":[]}}`,
		}, false},
		{"unknown phase after delta", "", []string{
			`{"type":"response.output_text.delta","delta":"private unknown phase"}`,
			`{"type":"response.output_item.done","item":{"type":"message","role":"assistant","phase":"future_phase","content":[]}}`,
		}, false},
		{"conflicting phase", "", []string{
			`{"type":"response.output_item.added","item":{"type":"message","role":"assistant","phase":"commentary","content":[]}}`,
			`{"type":"response.output_text.delta","delta":"private progress"}`,
			`{"type":"response.output_item.done","item":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"do not guess"}]}}`,
		}, true},
		{"ambiguous unclassified deltas", "", []string{
			`{"type":"response.output_text.delta","output_index":0,"delta":"first message"}`,
			`{"type":"response.output_text.delta","output_index":1,"delta":"second message"}`,
		}, false},
		{"function delta without item metadata", "", []string{
			`{"type":"response.output_text.delta","delta":"tool preamble"}`,
			`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"private tool arguments"}`,
		}, false},
		{"function done without item metadata", "", []string{
			`{"type":"response.output_text.delta","delta":"tool preamble"}`,
			`{"type":"response.function_call_arguments.done","output_index":1,"arguments":"private tool arguments"}`,
		}, false},
		{"custom delta without item metadata", "", []string{
			`{"type":"response.output_text.delta","delta":"tool preamble"}`,
			`{"type":"response.custom_tool_call_input.delta","output_index":1,"delta":"private tool input"}`,
		}, false},
		{"custom done without item metadata", "", []string{
			`{"type":"response.output_text.delta","delta":"tool preamble"}`,
			`{"type":"response.custom_tool_call_input.done","output_index":1,"input":"private tool input"}`,
		}, false},
		{"explicit final survives tool delta", "final answer", []string{
			`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"private tool arguments"}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":1,"delta":"final answer"}`,
		}, false},
		{"later final metadata after its deltas", "later final answer", []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"superseded answer"}`,
			`{"type":"response.output_text.delta","output_index":2,"delta":"later final answer"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[]}}`,
			`{"type":"response.output_item.done","output_index":2,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
		}, false},
		{"later commentary metadata after its deltas", "final answer", []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"final answer"}`,
			`{"type":"response.output_text.delta","output_index":2,"delta":"private later commentary"}`,
			`{"type":"response.output_item.done","output_index":2,"item":{"type":"message","role":"assistant","phase":"commentary","content":[]}}`,
		}, false},
		{"last explicit final with internal parts", "final head\nfinal tail", []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"superseded answer"}`,
			`{"type":"response.output_item.added","output_index":2,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":2,"content_index":0,"delta":"final head"}`,
			`{"type":"response.output_text.delta","output_index":2,"content_index":1,"delta":"final tail"}`,
			`{"type":"response.output_item.done","output_index":2,"item":{"type":"message","role":"assistant","content":[]}}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"superseded answer"},{"type":"image"}]}}`,
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, websocket := range []bool{false, true} {
				collector := NewCollector("/v1/responses")
				if websocket {
					collector.BeginTurn([]byte(`{"type":"response.create","input":"question"}`))
				} else {
					collector.SetRequest([]byte(`{"input":"question"}`))
				}
				events := append([]string{`{"type":"response.created","response":{"id":"r"}}`}, test.events...)
				events = append(events, `{"type":"response.completed","response":{"id":"r","status":"completed"}}`)
				for _, event := range events {
					if websocket {
						collector.FeedFrame([]byte(event))
					} else {
						collector.WriteResponse([]byte(sseEvents(event)), "text/event-stream")
					}
				}
				status := 200
				if websocket {
					status = 101
				}
				entry := collector.Finish(status)
				if entry.Answer != test.answer || entry.AnswerHasAttachments || entry.Complete == test.incomplete {
					t.Fatalf("websocket=%v: unexpected final selection: %#v", websocket, entry)
				}
			}
		})
	}
}

func TestCollectorResponsesReclaimsNonFinalBudget(t *testing.T) {
	for _, finalPhase := range []string{"commentary", "final_answer", ""} {
		t.Run("old phase "+finalPhase, func(t *testing.T) {
			collector := NewCollector("/v1/responses")
			collector.SetRequest([]byte(`{"input":"question"}`))
			large, err := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": strings.Repeat("x", maxTextBytes)})
			if err != nil {
				t.Fatal(err)
			}
			collector.WriteResponse([]byte(sseEvents(string(large))), "text/event-stream")
			if finalPhase != "" {
				collector.WriteResponse([]byte(sseEvents(fmt.Sprintf(`{"type":"response.output_item.done","item":{"type":"message","role":"assistant","phase":%q,"content":[]}}`, finalPhase))), "text/event-stream")
			}
			collector.WriteResponse([]byte(sseEvents(
				`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
				`{"type":"response.output_text.delta","output_index":0,"delta":"more excluded text"}`,
				`{"type":"response.output_text.delta","output_index":1,"delta":"final answer"}`,
				`{"type":"response.completed","response":{"id":"r","status":"completed"}}`,
			)), "text/event-stream")
			if entry := collector.Finish(200); entry.Answer != "final answer" || collector.total != len("final answer") {
				t.Fatalf("discarded output used the selected answer budget: %#v total=%d", entry, collector.total)
			}
		})
	}
}

func TestCollectorResponsesMetadataBoundAndTurnReset(t *testing.T) {
	collector := NewCollector("/v1/responses")
	collector.BeginTurn([]byte(`{"type":"response.create","input":"question"}`))
	for i := 0; i <= maxConversationSegments; i++ {
		collector.FeedFrame([]byte(fmt.Sprintf(`{"type":"response.output_item.added","output_index":%d,"item":{"type":"message","role":"assistant","phase":"commentary","content":[]}}`, i)))
	}
	collector.FeedFrame([]byte(`{"type":"response.completed","response":{"id":"r1","status":"completed"}}`))
	if entry := collector.Finish(101); entry.Answer != "" || !entry.Truncated || len(collector.responseItems) > maxConversationSegments {
		t.Fatalf("metadata capture exceeded its bound: %#v items=%d", entry, len(collector.responseItems))
	}
	if !collector.BeginTurn([]byte(`{"type":"response.create","input":"next question"}`)) {
		t.Fatal("could not begin a new serial turn")
	}
	collector.FeedFrame([]byte(`{"type":"response.output_text.delta","delta":"next answer"}`))
	collector.FeedFrame([]byte(`{"type":"response.completed","response":{"id":"r2","status":"completed"}}`))
	if entry := collector.Finish(101); entry.Answer != "next answer" || entry.Truncated || !entry.Complete || entry.ExtractionVersion != currentExtractionVersion {
		t.Fatalf("selection metadata leaked into the next turn: %#v", entry)
	}
}

func TestCollectorExcludesToolContinuationPreambles(t *testing.T) {
	for _, test := range []struct{ name, path, request, response string }{
		{"chat tool calls", "/v1/chat/completions", `{"messages":[{"role":"user","content":"question"}]}`, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"tool preamble"},"finish_reason":"tool_calls"}]}`},
		{"chat function call", "/v1/chat/completions", `{"messages":[{"role":"user","content":"question"}]}`, sseEvents(`{"id":"c","choices":[{"index":0,"delta":{"content":"tool preamble"}}]}`, `{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"function_call"}]}`, `[DONE]`)},
		{"claude tool use", "/v1/messages", `{"messages":[{"role":"user","content":"question"}]}`, `{"id":"c","type":"message","role":"assistant","content":[{"type":"text","text":"tool preamble"},{"type":"image"}],"stop_reason":"tool_use"}`},
		{"claude pause", "/v1/messages", `{"messages":[{"role":"user","content":"question"}]}`, sseEvents(`{"type":"message_start","message":{"id":"c","role":"assistant"}}`, `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"tool preamble"}}`, `{"type":"message_delta","delta":{"stop_reason":"pause_turn"}}`, `{"type":"message_stop"}`)},
		{"gemini function", "/v1/models/test:generateContent", `{"contents":[{"role":"user","parts":[{"text":"question"}]}]}`, `{"responseId":"g","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"tool preamble"},{"functionCall":{"name":"synthetic_tool","args":{}}}]},"finishReason":"STOP"}]}`},
		{"gemini late function", "/v1/models/test:streamGenerateContent", `{"contents":[{"role":"user","parts":[{"text":"question"}]}]}`, sseEvents(`{"responseId":"g","candidates":[{"index":0,"content":{"parts":[{"text":"tool preamble"}]}}]}`, `{"responseId":"g","candidates":[{"index":0,"content":{"parts":[{"functionCall":{"name":"synthetic_tool","args":{}}}]} ,"finishReason":"STOP"}]}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			collector := NewCollector(test.path)
			collector.SetRequest([]byte(test.request))
			collector.WriteResponse([]byte(test.response), "")
			if entry := collector.Finish(200); entry.Answer != "" || entry.AnswerHasAttachments || !entry.Complete {
				t.Fatalf("tool continuation was shown as a final answer: %#v", entry)
			}
		})
	}
}

func TestCollectorBlockedQuestionDoesNotCollectAnswerOrAttachments(t *testing.T) {
	collector := NewCollector("/v1/responses")
	collector.SetRequest([]byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"<unknown-client-template>private instructions</unknown-client-template>"},{"type":"input_image","image_url":"https://example.invalid/synthetic.png"}]}]}`))
	collector.WriteResponse([]byte(`{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"private background answer"},{"type":"image"}]},{"type":"image_generation_call","result":"private binary"}]}`), "application/json")
	entry := collector.Finish(200)
	if entry.Question != "" || entry.Answer != "" || entry.QuestionHasAttachments || entry.AnswerHasAttachments || entry.ExtractionVersion != currentExtractionVersion || collector.total != 0 {
		t.Fatalf("blocked input retained a question, answer or attachment: %#v total=%d", entry, collector.total)
	}
}
