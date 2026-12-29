package usageconversation

import "testing"

func TestCollectorResponsesEmptySnapshotsKeepDeliveredText(t *testing.T) {
	tests := []struct {
		name, delta, snapshot string
	}{
		{"text done empty", "response.output_text.delta", `{"type":"response.output_text.done","text":""}`},
		{"text done missing", "response.output_text.delta", `{"type":"response.output_text.done"}`},
		{"text done null", "response.output_text.delta", `{"type":"response.output_text.done","text":null}`},
		{"refusal done empty", "response.refusal.delta", `{"type":"response.refusal.done","refusal":""}`},
		{"refusal done missing", "response.refusal.delta", `{"type":"response.refusal.done"}`},
		{"refusal done null", "response.refusal.delta", `{"type":"response.refusal.done","refusal":null}`},
		{"item empty", "response.output_text.delta", `{"type":"response.output_item.done","item":{"type":"message","role":"assistant","content":[]}}`},
		{"item missing", "response.output_text.delta", `{"type":"response.output_item.done","item":{"type":"message","role":"assistant"}}`},
		{"item null", "response.output_text.delta", `{"type":"response.output_item.done","item":{"type":"message","role":"assistant","content":null}}`},
		{"completed empty", "response.output_text.delta", `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[]}]}}`},
		{"completed missing", "response.output_text.delta", `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"message","role":"assistant"}]}}`},
		{"completed null", "response.output_text.delta", `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":null}]}}`},
		{"full response empty", "response.output_text.delta", `{"type":"response","id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[]}]}`},
		{"hidden content", "response.output_text.delta", `{"type":"response.output_item.done","item":{"type":"message","role":"assistant","content":[{"type":"reasoning_text","text":"private reasoning"},{"type":"tool_result","text":"private tool result"},{"type":"output_text","thought":true,"text":"private thought"},{"type":"unknown","text":"private unknown"}]}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, websocket := range []bool{false, true} {
				collector := NewCollector("/v1/responses")
				if websocket {
					collector.BeginTurn([]byte(`{"type":"response.create","input":"question"}`))
				} else {
					collector.SetRequest([]byte(`{"input":"question"}`))
				}
				for _, event := range []string{
					`{"type":"response.created","response":{"id":"r"}}`,
					`{"type":"` + test.delta + `","delta":"visible answer"}`,
					test.snapshot,
					`{"type":"response.completed","response":{"id":"r","status":"completed"}}`,
				} {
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
				if entry.Answer != "visible answer" || !entry.Complete || entry.Truncated {
					t.Fatalf("websocket=%v: delivered text lost or hidden text leaked: %#v", websocket, entry)
				}
			}
		})
	}
}

func TestCollectorResponsesFinalSnapshotsReplaceOnlyTheirOutput(t *testing.T) {
	collector := NewCollector("/v1/responses")
	collector.SetRequest([]byte(`{"input":"question"}`))
	collector.WriteResponse([]byte(sseEvents(
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"old head"}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":1,"delta":"old tail"}`,
		`{"type":"response.refusal.delta","output_index":1,"delta":"partial refusal"}`,
		`{"type":"response.refusal.done","output_index":1,"refusal":"final refusal"}`,
		`{"type":"response.output_text.done","output_index":0,"content_index":0,"text":"intermediate snapshot"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"final head"},{"type":"output_text","text":"final tail"}]}}`,
		`{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"final head"},{"type":"output_text","text":"final tail"}]},{"type":"message","role":"assistant","phase":"commentary","content":[]}]}}`,
	)), "text/event-stream")
	if entry := collector.Finish(200); entry.Answer != "final head\nfinal tail" || !entry.Complete || entry.Truncated {
		t.Fatalf("final snapshots duplicated text or replaced another output: %#v", entry)
	}
}

func TestCollectorResponsesHiddenOnlyOutputStaysEmpty(t *testing.T) {
	collector := NewCollector("/v1/responses")
	collector.SetRequest([]byte(`{"input":"question"}`))
	collector.WriteResponse([]byte(sseEvents(
		`{"type":"response.reasoning_text.delta","delta":"private reasoning"}`,
		`{"type":"response.function_call_arguments.delta","delta":"private tool arguments"}`,
		`{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","arguments":"private tool arguments"}}`,
		`{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"private reasoning"}]},{"type":"function_call","arguments":"private tool arguments"},{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"image","data":"private attachment"}]}]}}`,
	)), "text/event-stream")
	if entry := collector.Finish(200); entry.Answer != "" || !entry.Complete || !entry.AnswerHasAttachments {
		t.Fatalf("tool or reasoning content was used as a visible answer: %#v", entry)
	}
}
