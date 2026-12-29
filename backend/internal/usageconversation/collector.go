package usageconversation

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

const (
	maxConversationEventBytes = 512 << 10
	maxConversationWireBytes  = 8 << 20
)

type conversationSegment struct{ output, content int }

// Collector observes only original client input and successfully delivered
// output. It retains bounded extracted text, never a copy of the full traffic.
type Collector struct {
	mu sync.Mutex
	collectorState
}

type collectorState struct {
	protocol conversationProtocol
	entry    Entry
	segments map[conversationSegment]string
	total    int

	requestSet       bool
	active           bool
	closed           bool
	terminal         bool
	incomplete       bool
	invalid          bool
	websocket        bool
	responseID       string
	answerBlocked    bool
	responseItems    map[int]*responseOutputState
	responseToolCall bool

	mode       byte // 0: detect, j: JSON, s: SSE, x: rejected
	prefix     []byte
	raw        []byte
	line       []byte
	event      []byte
	lineDrop   bool
	eventDrop  bool
	previousCR bool
	wireBytes  int
	steps      map[int]bool
}

func NewCollector(path string) *Collector {
	return &Collector{collectorState: collectorState{protocol: protocolForPath(path), segments: make(map[conversationSegment]string)}}
}

// SetRequest accepts only the first body: later helper calls can see a body
// already rewritten for an upstream provider and must not replace the source.
func (c *Collector) SetRequest(body []byte) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.requestSet || c.closed {
		return
	}
	c.setRequest(body, false)
}

func (c *Collector) setRequest(body []byte, websocket bool) bool {
	c.requestSet = true
	question, valid := extractQuestion(c.protocol, body, websocket)
	c.entry.Question = question.text
	c.entry.QuestionHasAttachments = question.attachments
	c.entry.Truncated = question.truncated || len(body) > maxConversationJSONBytes
	c.answerBlocked = question.blocked
	if question.blocked {
		c.entry.Question, c.entry.QuestionHasAttachments = "", false
	}
	if valid {
		c.entry.ExtractionVersion = currentExtractionVersion
	}
	c.invalid = !valid
	c.active = valid
	return valid
}

// BeginTurn starts a serial Responses WebSocket turn. Callers must stop
// collecting a pipelined connection when this returns false.
func (c *Collector) BeginTurn(body []byte) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.protocol != protocolResponses {
		return false
	}
	if c.active && !c.terminal && !c.closed {
		c.invalid = true
		return false
	}
	protocol := c.protocol
	c.collectorState = collectorState{protocol: protocol, websocket: true, segments: make(map[conversationSegment]string)}
	return c.setRequest(body, true)
}

func (c *Collector) WriteResponse(p []byte, contentType string) {
	if c == nil || len(p) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.closed || c.terminal || c.protocol == protocolUnknown {
		return
	}
	if len(p) > maxConversationWireBytes-c.wireBytes {
		c.entry.Truncated, c.invalid = true, true
		c.mode = 'x'
		return
	}
	c.wireBytes += len(p)
	if c.mode == 0 && strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		c.mode = 's'
	}
	for c.mode == 0 && len(p) > 0 {
		c.prefix = append(c.prefix, p[0])
		p = p[1:]
		head := bytes.TrimLeft(c.prefix, " \t\r\n")
		if len(head) == 0 {
			if len(c.prefix) > 64 {
				c.mode, c.invalid = 'x', true
			}
			continue
		}
		if bytes.HasPrefix([]byte{0xef, 0xbb, 0xbf}, head) && len(head) < 3 {
			continue
		}
		head = bytes.TrimPrefix(head, []byte{0xef, 0xbb, 0xbf})
		if len(head) == 0 {
			c.prefix = nil
			continue
		}
		switch head[0] {
		case '{', '[':
			c.mode = 'j'
		case 'd', 'e', ':', 'i', 'r':
			c.mode = 's'
		default:
			c.mode, c.invalid = 'x', true
		}
		c.writeDetected(head)
		c.prefix = nil
	}
	c.writeDetected(p)
}

func (c *Collector) writeDetected(p []byte) {
	switch c.mode {
	case 'j':
		if len(p) > maxConversationJSONBytes-len(c.raw) {
			c.entry.Truncated, c.invalid, c.mode = true, true, 'x'
			c.raw = nil
			return
		}
		c.raw = append(c.raw, p...)
	case 's':
		for _, b := range p {
			if c.terminal {
				return
			}
			if b == '\n' && c.previousCR {
				c.previousCR = false
				continue
			}
			c.previousCR = b == '\r'
			if b == '\n' || b == '\r' {
				c.endLine()
				continue
			}
			if c.lineDrop {
				continue
			}
			if len(c.line) >= maxConversationEventBytes {
				c.lineDrop, c.eventDrop, c.entry.Truncated = true, true, true
				c.line = nil
				continue
			}
			c.line = append(c.line, b)
		}
	}
}

func (c *Collector) endLine() {
	if len(c.line) == 0 && !c.lineDrop {
		c.endEvent()
	} else if !c.lineDrop && bytes.HasPrefix(c.line, []byte("data:")) {
		data := bytes.TrimPrefix(c.line[5:], []byte(" "))
		if len(c.event)+len(data)+1 > maxConversationEventBytes {
			c.eventDrop, c.entry.Truncated = true, true
		} else if !c.eventDrop {
			c.event = append(c.event, data...)
			c.event = append(c.event, '\n')
		}
	}
	c.line, c.lineDrop = c.line[:0], false
}

func (c *Collector) endEvent() {
	if c.eventDrop {
		c.invalid = true
	} else if body := bytes.TrimSpace(c.event); len(body) > 0 {
		if bytes.Equal(body, []byte("[DONE]")) {
			c.terminal = true
		} else {
			c.consume(body, true)
		}
	}
	c.event, c.eventDrop = c.event[:0], false
}

// FeedFrame observes a WebSocket frame only after the downstream write succeeds.
func (c *Collector) FeedFrame(body []byte) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.terminal || c.closed {
		return
	}
	if len(body) > maxConversationWireBytes-c.wireBytes {
		c.entry.Truncated, c.invalid = true, true
		return
	}
	c.wireBytes += len(body)
	c.consume(body, true)
}

func (c *Collector) Finish(status int) Entry {
	if c == nil {
		return Entry{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		switch c.mode {
		case 'j':
			if status >= 200 && status < 300 {
				c.consume(c.raw, false)
			}
		case 's':
			unfinished := len(c.line) > 0 || c.lineDrop || len(c.event) > 0 || c.eventDrop
			if len(c.line) > 0 || c.lineDrop {
				c.endLine()
			}
			c.endEvent()
			if unfinished {
				c.incomplete = true
			}
		}
		c.raw, c.line, c.event, c.prefix = nil, nil, nil, nil
		c.closed = true
	}
	if (status < 200 || status >= 300) && (!c.websocket || status != 101) {
		c.incomplete = true
	}
	return c.snapshot()
}

func (c *Collector) Entry() Entry {
	if c == nil {
		return Entry{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot()
}

func (c *Collector) TurnFinished() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminal
}

func (c *Collector) ResponseID() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.responseID
}

func (c *Collector) snapshot() Entry {
	entry := c.entry
	entry.Complete = c.terminal && !c.incomplete && !c.invalid
	if c.answerBlocked {
		entry.Answer, entry.AnswerHasAttachments = "", false
		return entry
	}
	selected := -1
	if c.protocol == protocolResponses {
		selected = c.finalResponseOutput()
		entry.AnswerHasAttachments = false
		for index, item := range c.responseItems {
			if index == selected || item.standaloneAttachment() {
				entry.AnswerHasAttachments = entry.AnswerHasAttachments || item.attachments
			}
		}
	}
	keys := make([]conversationSegment, 0, len(c.segments))
	for key := range c.segments {
		if c.protocol == protocolResponses && key.output != selected {
			continue
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].output < keys[j].output || keys[i].output == keys[j].output && keys[i].content < keys[j].content
	})
	var text strings.Builder
	for _, key := range keys {
		if c.segments[key] == "" {
			continue
		}
		if text.Len() > 0 {
			_ = text.WriteByte('\n')
		}
		_, _ = text.WriteString(c.segments[key])
	}
	var truncated bool
	entry.Answer, truncated = limitConversationText(text.String(), maxTextBytes)
	entry.Truncated = entry.Truncated || truncated
	return entry
}

func (c *Collector) text(key conversationSegment, text string, snapshot bool) {
	if c.answerBlocked {
		return
	}
	if c.protocol == protocolResponses {
		item := c.responseItem(key.output)
		if item == nil || !item.answerCandidate() {
			return
		}
		if selected := c.finalResponseOutput(); selected >= 0 && c.responseItems[selected].phase == "final_answer" && key.output != selected {
			if item.seen || key.output < selected {
				return
			}
		}
	}
	old, exists := c.segments[key]
	if !exists && len(c.segments) >= maxConversationSegments {
		c.entry.Truncated = true
		return
	}
	limit := maxTextBytes - c.total + len(old)
	var next string
	var truncated bool
	if snapshot {
		next, truncated = limitConversationText(text, limit)
	} else {
		next, truncated = appendConversationText(old, text, limit)
	}
	c.total += len(next) - len(old)
	c.segments[key] = next
	c.entry.Truncated = c.entry.Truncated || truncated
}

func (c *Collector) blockAnswer() {
	c.answerBlocked = true
	c.segments = nil
	c.total = 0
	c.entry.AnswerHasAttachments = false
}

func (c *Collector) identify(id string) bool {
	if id == "" {
		return true
	}
	if len(id) > 256 || strings.ContainsAny(id, "\r\n\x00") {
		c.invalid = true
		return false
	}
	if c.responseID != "" && c.responseID != id {
		c.invalid = true
		return false
	}
	c.responseID = id
	return true
}

func (c *Collector) consume(body []byte, streamed bool) {
	if !validateConversationJSON(body) {
		c.invalid = true
		return
	}
	if c.protocol == protocolGemini && len(body) > 0 && body[0] == '[' {
		var chunks []json.RawMessage
		if json.Unmarshal(body, &chunks) != nil {
			c.invalid = true
			return
		}
		for _, chunk := range chunks {
			c.gemini(chunk, true)
		}
		return
	}
	switch c.protocol {
	case protocolChat:
		c.chat(body, streamed)
	case protocolResponses:
		c.responses(body, streamed)
	case protocolAnthropic:
		c.anthropic(body, streamed)
	case protocolGemini:
		c.gemini(body, streamed)
	case protocolInteractions:
		c.interactions(body, streamed)
	}
}
