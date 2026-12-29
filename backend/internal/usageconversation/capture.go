package usageconversation

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
)

type captureContextKey struct{}

type usageBinding struct {
	id         string
	upstreamWS bool
	submitted  bool
}

// Capture observes the client boundary, independently of upstream retries. A
// billing identity must also be observed before any text is queued for storage.
type Capture struct {
	mu          sync.Mutex
	collector   *Collector
	meta        Record
	enqueue     func(Record) bool
	bindings    []usageBinding
	finished    bool
	websocket   bool
	started     bool
	dropped     bool
	writeFailed bool
	turnAt      time.Time
	turnSaved   bool
	turns       map[string]Record
	onRelease   func()
	expiry      *time.Timer
	released    bool
}

// SetRelease keeps a process-wide admission slot until delayed billing has
// consumed the text. The deadline also bounds completed but unbilled captures.
func (c *Capture) SetRelease(release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onRelease = release
	c.expiry = time.AfterFunc(30*time.Minute, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.dropped = true
		c.releaseLocked()
	})
}

func (c *Capture) releaseLocked() {
	if c.released {
		return
	}
	c.released = true
	if c.expiry != nil {
		c.expiry.Stop()
		c.expiry = nil
	}
	c.collector = nil
	c.turns, c.bindings = nil, nil
	if c.onRelease != nil {
		c.onRelease()
		c.onRelease = nil
	}
}

func (c *Capture) waitForBillingLocked() {
	if c.expiry == nil {
		return
	}
	c.expiry.Stop()
	c.expiry = time.AfterFunc(30*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.dropped = true
		c.releaseLocked()
	})
}

func NewCapture(path string, meta Record, enqueue func(Record) bool) *Capture {
	return &Capture{
		collector: NewCollector(path),
		meta:      meta,
		enqueue:   enqueue,
		turns:     make(map[string]Record),
	}
}

func WithCapture(ctx context.Context, capture *Capture) context.Context {
	if capture == nil {
		return ctx
	}
	return context.WithValue(ctx, captureContextKey{}, capture)
}

func FromContext(ctx context.Context) *Capture {
	if ctx == nil {
		return nil
	}
	capture, _ := ctx.Value(captureContextKey{}).(*Capture)
	return capture
}

func CopyContext(parent, target context.Context) context.Context {
	return WithCapture(target, FromContext(parent))
}

func ObserveRequest(ctx context.Context, body []byte) {
	capture := FromContext(ctx)
	if capture == nil {
		return
	}
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if !capture.finished && !capture.dropped && !capture.released && !capture.websocket {
		capture.collector.SetRequest(body)
	}
}

func (c *Capture) WriteResponse(body []byte, contentType string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.finished && !c.dropped && !c.released && !c.websocket {
		c.collector.WriteResponse(body, contentType)
	}
}

func (c *Capture) MarkWriteFailure() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeFailed = true
}

// ObserveClientFrame is called on original client input, before account prompts
// or protocol transformations. Ambiguous pipelining disables only recording.
func ObserveClientFrame(ctx context.Context, body []byte) {
	c := FromContext(ctx)
	if c == nil || gjson.GetBytes(body, "type").String() != "response.create" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || c.dropped || c.released {
		return
	}
	c.websocket = true
	if c.started && !c.collector.TurnFinished() {
		c.dropped = true
		c.releaseLocked()
		return
	}
	if !c.collector.BeginTurn(body) {
		return
	}
	c.started = true
	c.turnSaved = false
	c.writeFailed = false
	c.turnAt = time.Now().UTC()
}

// DeliverClientFrame serializes a delivered terminal frame with the next
// inbound turn, so their question/answer pairs cannot be interchanged.
func DeliverClientFrame(ctx context.Context, body []byte, write func() error) error {
	c := FromContext(ctx)
	if c == nil {
		return write()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	err := write()
	if err != nil {
		c.writeFailed = true
	}
	if err != nil || c.finished || c.dropped || c.released || !c.websocket || !c.started {
		return err
	}
	c.collector.FeedFrame(body)
	if c.collector.TurnFinished() {
		c.rememberTurnLocked()
	}
	return err
}

// BindUsage uses the identity selected by the existing billing code. In
// particular, HTTP requests forwarded over an upstream WebSocket are billed by
// response ID rather than by the HTTP correlation ID.
func BindUsage(ctx context.Context, requestID string, apiKeyID, userID int64, upstreamWS bool) {
	c := FromContext(ctx)
	if c == nil || requestID == "" || len(requestID) > 512 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped || c.released || c.meta.APIKeyID != apiKeyID || c.meta.UserID != userID {
		return
	}
	for _, binding := range c.bindings {
		if binding.id == requestID {
			return
		}
	}
	// Bound delayed billing work without retaining an entire long-lived session.
	if len(c.bindings) >= 8 {
		c.bindings = c.bindings[1:]
	}
	c.bindings = append(c.bindings, usageBinding{id: requestID, upstreamWS: upstreamWS})
	if c.websocket {
		c.flushTurnLocked(requestID)
		if c.finished && len(c.turns) == 0 {
			c.releaseLocked()
		}
	} else if c.finished {
		c.flushHTTPLocked()
	}
}

func (c *Capture) Finish(status int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || c.dropped || c.released {
		return
	}
	c.finished = true
	c.collector.Finish(status)
	if c.websocket {
		if c.started {
			c.rememberTurnLocked()
		}
		if len(c.turns) == 0 {
			c.releaseLocked()
		} else {
			c.waitForBillingLocked()
		}
		return
	}
	c.flushHTTPLocked()
	if !c.released {
		c.waitForBillingLocked()
	}
}

func (c *Capture) flushHTTPLocked() {
	for index := range c.bindings {
		binding := &c.bindings[index]
		if binding.submitted {
			continue
		}
		if binding.upstreamWS && c.collector.ResponseID() != binding.id {
			continue
		}
		if !binding.upstreamWS && binding.id != c.meta.RequestID {
			continue
		}
		record := c.meta
		record.RequestID = binding.id
		record.Entry = c.collector.Entry()
		record.Entry.Complete = record.Entry.Complete && !c.writeFailed
		c.submitLocked(record)
		binding.submitted = true
		c.releaseLocked()
		return
	}
}

func (c *Capture) rememberTurnLocked() {
	if c.turnSaved {
		return
	}
	id := c.collector.ResponseID()
	if id == "" {
		return
	}
	if _, exists := c.turns[id]; !exists && len(c.turns) >= 8 {
		// Never guess an identity if asynchronous billing falls too far behind.
		for oldID := range c.turns {
			delete(c.turns, oldID)
			break
		}
	}
	record := c.meta
	record.RequestID, record.CreatedAt = id, c.turnAt
	record.Entry = c.collector.Entry()
	record.Entry.Complete = record.Entry.Complete && !c.writeFailed
	c.turns[id] = record
	c.turnSaved = true
	c.flushTurnLocked(id)
}

func (c *Capture) flushTurnLocked(id string) {
	record, exists := c.turns[id]
	if !exists {
		return
	}
	for index := range c.bindings {
		binding := &c.bindings[index]
		if binding.id == id {
			c.submitLocked(record)
			binding.submitted = true
			delete(c.turns, id)
			return
		}
	}
}

func (c *Capture) submitLocked(record Record) {
	entry := record.Entry
	if c.enqueue == nil || (entry.ExtractionVersion != currentExtractionVersion && strings.TrimSpace(entry.Question) == "" &&
		strings.TrimSpace(entry.Answer) == "" &&
		!entry.QuestionHasAttachments && !entry.AnswerHasAttachments) {
		return
	}
	c.enqueue(record)
}
