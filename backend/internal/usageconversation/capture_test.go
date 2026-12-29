package usageconversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type recordedConversations struct {
	mu      sync.Mutex
	records []Record
}

func (r *recordedConversations) enqueue(record Record) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, record)
	return true
}

func (r *recordedConversations) snapshot() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Record(nil), r.records...)
}

func newConversationCapture(path string, records *recordedConversations) (*Capture, context.Context) {
	capture := NewCapture(path, Record{RequestID: "client:internal-id", APIKeyID: 10, UserID: 20, CreatedAt: time.Now().UTC()}, records.enqueue)
	return capture, WithCapture(context.Background(), capture)
}

func TestCaptureHTTPBindsBeforeOrAfterFinishOnce(t *testing.T) {
	for _, beforeFinish := range []bool{true, false} {
		t.Run(map[bool]string{true: "before", false: "after"}[beforeFinish], func(t *testing.T) {
			var records recordedConversations
			capture, ctx := newConversationCapture("/v1/chat/completions", &records)
			ObserveRequest(ctx, []byte(`{"messages":[{"role":"user","content":"question"}]}`))
			ObserveRequest(ctx, []byte(`{"messages":[{"role":"system","content":"do not capture rewritten input"}]}`))
			capture.WriteResponse([]byte(`{"id":"response-id","choices":[{"index":0,"message":{"role":"assistant","content":"answer"},"finish_reason":"stop"}]}`), "application/json")
			if beforeFinish {
				BindUsage(ctx, "client:internal-id", 10, 20, false)
				if len(records.snapshot()) != 0 {
					t.Fatal("stored an HTTP response before it finished")
				}
			}
			capture.Finish(200)
			BindUsage(ctx, "client:internal-id", 10, 20, false)
			BindUsage(ctx, "client:internal-id", 10, 20, false)
			capture.Finish(200)
			got := records.snapshot()
			if len(got) != 1 || got[0].RequestID != "client:internal-id" || got[0].Entry.Question != "question" || got[0].Entry.Answer != "answer" || !got[0].Entry.Complete {
				t.Fatalf("unexpected stored HTTP records: %#v", got)
			}
		})
	}
}

func TestCaptureRequiresMatchingPrincipalAndBillingIdentity(t *testing.T) {
	var records recordedConversations
	capture, ctx := newConversationCapture("/v1/responses", &records)
	ObserveRequest(ctx, []byte(`{"input":"question"}`))
	capture.WriteResponse([]byte(`{"id":"resp-final","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`), "application/json")
	BindUsage(ctx, "resp-final", 11, 20, true)
	BindUsage(ctx, "resp-final", 10, 21, true)
	BindUsage(ctx, "resp-failed-attempt", 10, 20, true)
	capture.Finish(200)
	if len(records.snapshot()) != 0 {
		t.Fatal("conversation bound to another principal or failed response")
	}
	BindUsage(ctx, "resp-final", 10, 20, true)
	got := records.snapshot()
	if len(got) != 1 || got[0].RequestID != "resp-final" {
		t.Fatalf("final response identity not stored: %#v", got)
	}
}

func TestCaptureStoresUncertainTurnAsEmptyMarkerWithoutBackgroundAnswer(t *testing.T) {
	var records recordedConversations
	capture, ctx := newConversationCapture("/v1/responses", &records)
	ObserveRequest(ctx, []byte(`{"input":"<send_user_message_question_reply>invalid</send_user_message_question_reply>"}`))
	capture.WriteResponse([]byte(`{"id":"resp-synthetic-background","status":"completed","output":[{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"background task output"}]}]}`), "application/json")
	BindUsage(ctx, "client:internal-id", 10, 20, false)
	capture.Finish(200)
	got := records.snapshot()
	if len(got) != 1 || got[0].Entry.ExtractionVersion != currentExtractionVersion || got[0].Entry.Question != "" || got[0].Entry.Answer != "" {
		t.Fatalf("uncertain task body must be suppressed while keeping its recording marker: %#v", got)
	}
}

func TestCaptureHTTPInternalIdentityAndWriteFailure(t *testing.T) {
	var records recordedConversations
	capture, ctx := newConversationCapture("/v1/responses", &records)
	ObserveRequest(ctx, []byte(`{"input":"question"}`))
	capture.WriteResponse([]byte(`{"id":"resp","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`), "application/json")
	BindUsage(ctx, "forced:separate-billing-event", 10, 20, false)
	capture.MarkWriteFailure()
	capture.Finish(200)
	if len(records.snapshot()) != 0 {
		t.Fatal("conversation attached to a separate billing event")
	}
	BindUsage(ctx, "client:internal-id", 10, 20, false)
	got := records.snapshot()
	if len(got) != 1 || got[0].Entry.Answer != "answer" || got[0].Entry.Complete {
		t.Fatalf("flush failure not marked incomplete: %#v", got)
	}
}

func TestCaptureWebSocketSerialTurnsWithDelayedBilling(t *testing.T) {
	var records recordedConversations
	capture, ctx := newConversationCapture("/v1/responses", &records)
	send := func(payload string) {
		t.Helper()
		if err := DeliverClientFrame(ctx, []byte(payload), func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	ObserveClientFrame(ctx, []byte(`{"type":"response.create","input":"question 1"}`))
	send(`{"type":"response.created","response":{"id":"resp-1"}}`)
	send(`{"type":"response.output_text.delta","delta":"answer 1"}`)
	send(`{"type":"response.completed","response":{"id":"resp-1","status":"completed"}}`)

	ObserveClientFrame(ctx, []byte(`{"type":"response.create","input":"question 2"}`))
	send(`{"type":"response.created","response":{"id":"resp-2"}}`)
	send(`{"type":"response.output_text.delta","delta":"answer 2"}`)
	// First-turn billing can arrive while the second turn is in progress.
	BindUsage(ctx, "resp-1", 10, 20, true)
	BindUsage(ctx, "resp-2", 10, 20, true)
	send(`{"type":"response.completed","response":{"id":"resp-2","status":"completed"}}`)
	// A final protocol keepalive and connection finish must not enqueue twice.
	send(`{"type":"ping"}`)
	capture.Finish(101)
	BindUsage(ctx, "resp-2", 10, 20, true)

	got := records.snapshot()
	if len(got) != 2 {
		t.Fatalf("stored records = %#v", got)
	}
	for index, record := range got {
		want := []string{"1", "2"}[index]
		if record.RequestID != "resp-"+want || record.Entry.Question != "question "+want || record.Entry.Answer != "answer "+want || !record.Entry.Complete {
			t.Fatalf("WebSocket turns interchanged: %#v", got)
		}
	}
}

func TestCaptureWebSocketOverlapAndUnwrittenFrames(t *testing.T) {
	t.Run("overlap", func(t *testing.T) {
		var records recordedConversations
		capture, ctx := newConversationCapture("/v1/responses", &records)
		ObserveClientFrame(ctx, []byte(`{"type":"response.create","input":"first"}`))
		ObserveClientFrame(ctx, []byte(`{"type":"response.create","input":"second"}`))
		_ = DeliverClientFrame(ctx, []byte(`{"type":"response.completed","response":{"id":"ambiguous","status":"completed"}}`), func() error { return nil })
		BindUsage(ctx, "ambiguous", 10, 20, true)
		capture.Finish(101)
		if len(records.snapshot()) != 0 {
			t.Fatal("pipelined turns must not produce guessed conversation records")
		}
	})
	t.Run("downstream failure", func(t *testing.T) {
		var records recordedConversations
		capture, ctx := newConversationCapture("/v1/responses", &records)
		ObserveClientFrame(ctx, []byte(`{"type":"response.create","input":"question"}`))
		_ = DeliverClientFrame(ctx, []byte(`{"type":"response.created","response":{"id":"partial"}}`), func() error { return nil })
		_ = DeliverClientFrame(ctx, []byte(`{"type":"response.output_text.delta","delta":"delivered"}`), func() error { return nil })
		writeErr := errors.New("write failed")
		err := DeliverClientFrame(ctx, []byte(`{"type":"response.output_text.delta","delta":"not delivered"}`), func() error { return writeErr })
		if !errors.Is(err, writeErr) {
			t.Fatal("capture changed downstream failure")
		}
		BindUsage(ctx, "partial", 10, 20, true)
		capture.Finish(101)
		got := records.snapshot()
		if len(got) != 1 || got[0].Entry.Answer != "delivered" || got[0].Entry.Complete {
			t.Fatalf("undelivered output retained: %#v", got)
		}
	})
}

func TestCaptureContextPropagationAndNilSafety(t *testing.T) {
	var records recordedConversations
	capture, parent := newConversationCapture("/v1/responses", &records)
	child := CopyContext(parent, context.Background())
	if FromContext(context.Background()) != nil || FromContext(child) != capture {
		t.Fatal("capture context not preserved")
	}
	ObserveRequest(context.Background(), []byte(`{"input":"ignored"}`))
	ObserveClientFrame(context.Background(), []byte(`{"type":"response.create"}`))
	BindUsage(context.Background(), "ignored", 10, 20, true)
	if err := DeliverClientFrame(context.Background(), nil, func() error { return errors.New("sentinel") }); err == nil {
		t.Fatal("nil capture changed write result")
	}
}

func TestCaptureConcurrentFinishAndBilling(t *testing.T) {
	for range 25 {
		var records recordedConversations
		capture, ctx := newConversationCapture("/v1/responses", &records)
		ObserveRequest(ctx, []byte(`{"input":"question"}`))
		capture.WriteResponse([]byte(`{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`), "application/json")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			capture.Finish(200)
		}()
		go func() {
			defer wg.Done()
			BindUsage(ctx, "r", 10, 20, true)
		}()
		wg.Wait()
		got := records.snapshot()
		if len(got) != 1 || got[0].Entry.Answer != "answer" {
			t.Fatalf("finish/billing race lost or duplicated text: %#v", got)
		}
	}
}

func TestCaptureHoldsAdmissionUntilDelayedBillingAndReleasesText(t *testing.T) {
	var records recordedConversations
	capture, ctx := newConversationCapture("/v1/responses", &records)
	released := 0
	capture.SetRelease(func() { released++ })
	ObserveRequest(ctx, []byte(`{"input":"question"}`))
	capture.WriteResponse([]byte(`{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`), "application/json")
	capture.Finish(200)
	if released != 0 || capture.collector == nil {
		t.Fatal("released admission while billing still retains text")
	}
	BindUsage(ctx, "client:internal-id", 10, 20, false)
	if released != 1 || capture.collector != nil || capture.turns != nil {
		t.Fatal("did not release admission and text after submission")
	}
	BindUsage(ctx, "client:internal-id", 10, 20, false)
	capture.Finish(200)
	ObserveRequest(ctx, []byte(`{"input":"ignored after release"}`))
	if released != 1 || len(records.snapshot()) != 1 {
		t.Fatal("release or storage repeated")
	}
}
