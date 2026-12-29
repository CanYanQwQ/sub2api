package usageconversation

import "encoding/json"

func (c *Collector) chat(body []byte, streamed bool) {
	var response struct {
		ID      string `json:"id"`
		Error   any    `json:"error"`
		Choices []struct {
			Index        int                 `json:"index"`
			Message      conversationMessage `json:"message"`
			Delta        conversationMessage `json:"delta"`
			FinishReason *string             `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &response) != nil || response.Error != nil {
		c.terminal, c.incomplete = true, true
		return
	}
	if !c.identify(response.ID) {
		return
	}
	for _, choice := range response.Choices {
		if choice.Index != 0 {
			continue
		}
		message := choice.Message
		if streamed {
			message = choice.Delta
		}
		if message.Role == "" || message.Role == "assistant" {
			content := readContent(message.Content, false, true)
			if content.text == "" && message.Refusal != "" {
				content.text, content.truncated = limitConversationText(message.Refusal, maxTextBytes)
			}
			c.text(conversationSegment{}, content.text, !streamed)
			c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
			c.entry.Truncated = c.entry.Truncated || content.truncated
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			if *choice.FinishReason == "tool_calls" || *choice.FinishReason == "function_call" {
				c.blockAnswer()
			}
			c.incomplete = *choice.FinishReason == "length" || *choice.FinishReason == "content_filter" || *choice.FinishReason == "error"
			// Keep reading until [DONE] in HTTP streams; later malformed frames
			// must not silently become a fully recorded answer.
			if !streamed {
				c.terminal = true
			}
		}
		break
	}
	if !streamed && len(response.Choices) > 0 {
		c.terminal = true
	}
}

type responseOutputMessage struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	Phase   string          `json:"phase"`
	Content json.RawMessage `json:"content"`
}

type responseOutputState struct {
	id, kind, role, phase string
	seen                  bool
	attachments           bool
}

func (item *responseOutputState) answerCandidate() bool {
	return (!item.seen || item.kind == "message" && item.role == "assistant") &&
		(item.phase == "" || item.phase == "final_answer")
}

func (item *responseOutputState) standaloneAttachment() bool {
	if item.phase != "" && item.phase != "final_answer" {
		return false
	}
	switch item.kind {
	case "image_generation_call", "output_audio", "audio", "image", "file":
		return true
	}
	return false
}

func (c *Collector) responseItem(index int) *responseOutputState {
	if index < 0 || index > 4096 {
		c.invalid = true
		c.blockAnswer()
		return nil
	}
	if item := c.responseItems[index]; item != nil {
		return item
	}
	if len(c.responseItems) >= maxConversationSegments {
		c.entry.Truncated, c.invalid = true, true
		c.blockAnswer()
		return nil
	}
	if c.responseItems == nil {
		c.responseItems = make(map[int]*responseOutputState)
	}
	item := &responseOutputState{}
	c.responseItems[index] = item
	return item
}

func (c *Collector) finalResponseOutput() int {
	final, candidate, count := -1, -1, 0
	for index, item := range c.responseItems {
		if !item.answerCandidate() {
			continue
		}
		if item.phase == "final_answer" {
			if index > final {
				final = index
			}
		} else {
			candidate, count = index, count+1
		}
	}
	if final >= 0 {
		return final
	}
	if count == 1 && !c.responseToolCall {
		return candidate
	}
	return -1
}

func (c *Collector) clearResponseOutput(index int) {
	for key, text := range c.segments {
		if key.output == index {
			c.total -= len(text)
			delete(c.segments, key)
		}
	}
}

func (c *Collector) responseOutput(items []responseOutputMessage) {
	for index, item := range items {
		c.replaceResponseMessage(index, item)
	}
}

func (c *Collector) responses(body []byte, streamed bool) {
	var response struct {
		ID           string                  `json:"id"`
		Type         string                  `json:"type"`
		Status       string                  `json:"status"`
		Error        any                     `json:"error"`
		Output       []responseOutputMessage `json:"output"`
		Delta        string                  `json:"delta"`
		Text         string                  `json:"text"`
		Refusal      string                  `json:"refusal"`
		OutputIndex  int                     `json:"output_index"`
		ContentIndex int                     `json:"content_index"`
		Item         responseOutputMessage   `json:"item"`
		Response     json.RawMessage         `json:"response"`
	}
	if json.Unmarshal(body, &response) != nil {
		c.invalid = true
		return
	}
	if len(response.Response) > 0 {
		var inner struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(response.Response, &inner) == nil && !c.identify(inner.ID) {
			return
		}
	}
	if response.Error != nil || response.Type == "error" || response.Type == "response.failed" {
		c.terminal, c.incomplete = true, true
		return
	}
	if response.Type == "" || response.Type == "response" {
		if !c.identify(response.ID) {
			return
		}
		c.responseOutput(response.Output)
		c.terminal = true
		c.incomplete = response.Status != "" && response.Status != "completed"
		return
	}
	key := conversationSegment{response.OutputIndex, response.ContentIndex}
	if key.output < 0 || key.content < 0 || key.output > 4096 || key.content > 4096 {
		c.invalid = true
		return
	}
	switch response.Type {
	case "response.function_call_arguments.delta", "response.function_call_arguments.done", "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
		c.responseToolCall = true
	case "response.output_text.delta", "response.refusal.delta":
		c.text(key, response.Delta, false)
	case "response.output_text.done":
		if response.Text != "" {
			c.text(key, response.Text, true)
		}
	case "response.refusal.done":
		if response.Refusal != "" {
			c.text(key, response.Refusal, true)
		}
	case "response.content_part.added", "response.content_part.done":
		// Text deltas and final message snapshots are authoritative. Ignoring
		// generic content parts prevents unknown types from leaking here.
	case "response.output_item.added", "response.output_item.done":
		c.replaceResponseMessage(response.OutputIndex, response.Item)
	case "response.created", "response.in_progress":
		var inner struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(response.Response, &inner) == nil {
			c.identify(inner.ID)
		}
	case "response.completed", "response.done", "response.incomplete", "response.cancelled", "response.canceled":
		var inner struct {
			ID     string                  `json:"id"`
			Status string                  `json:"status"`
			Output []responseOutputMessage `json:"output"`
			Error  any                     `json:"error"`
		}
		if json.Unmarshal(response.Response, &inner) != nil || !c.identify(inner.ID) {
			c.invalid = true
		} else {
			c.responseOutput(inner.Output)
		}
		c.terminal = true
		c.incomplete = response.Type != "response.completed" && response.Type != "response.done" ||
			inner.Error != nil || inner.Status != "" && inner.Status != "completed"
	}
}

func (c *Collector) replaceResponseMessage(index int, message responseOutputMessage) {
	item := c.responseItem(index)
	if item == nil {
		return
	}
	for _, field := range []struct {
		old  *string
		next string
	}{
		{&item.id, message.ID}, {&item.kind, message.Type},
		{&item.role, message.Role}, {&item.phase, message.Phase},
	} {
		if len(field.next) > 256 || *field.old != "" && field.next != "" && *field.old != field.next {
			c.invalid = true
			c.blockAnswer()
			return
		}
		if field.next != "" {
			*field.old = field.next
		}
	}
	item.seen = true
	if item.kind != "message" && item.kind != "reasoning" && !item.standaloneAttachment() {
		c.responseToolCall = true
	}
	if item.standaloneAttachment() {
		item.attachments = true
	}
	if !item.answerCandidate() {
		c.clearResponseOutput(index)
		if !item.standaloneAttachment() {
			item.attachments = false
		}
		return
	}
	if item.phase == "final_answer" {
		selected := c.finalResponseOutput()
		for other, pending := range c.responseItems {
			if other != selected && (other < selected || pending.seen) {
				c.clearResponseOutput(other)
			}
		}
	}
	content := readContent(message.Content, false, true)
	item.attachments = item.attachments || content.attachments
	c.entry.Truncated = c.entry.Truncated || content.truncated
	// Compatibility providers may omit text already delivered in deltas.
	if content.text == "" {
		return
	}
	c.clearResponseOutput(index)
	c.text(conversationSegment{output: index}, content.text, true)
}

func (c *Collector) anthropic(body []byte, streamed bool) {
	var response struct {
		ID           string          `json:"id"`
		Type         string          `json:"type"`
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		Index        int             `json:"index"`
		StopReason   string          `json:"stop_reason"`
		ContentBlock struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content_block"`
		Delta struct {
			Type       string `json:"type"`
			Text       string `json:"text"`
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
		Message struct {
			ID      string          `json:"id"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &response) != nil {
		c.invalid = true
		return
	}
	if response.Error != nil || response.Type == "error" {
		c.terminal, c.incomplete = true, true
		return
	}
	if !streamed {
		if response.Type != "message" || response.Role != "assistant" || !c.identify(response.ID) {
			return
		}
		content := readContent(response.Content, false, true)
		c.text(conversationSegment{}, content.text, true)
		c.entry.AnswerHasAttachments = content.attachments
		c.entry.Truncated = c.entry.Truncated || content.truncated
		c.terminal = true
		c.incomplete = response.StopReason == "max_tokens"
		if response.StopReason == "tool_use" || response.StopReason == "pause_turn" {
			c.blockAnswer()
		}
		return
	}
	if response.Index < 0 || response.Index > 4096 {
		c.invalid = true
		return
	}
	key := conversationSegment{content: response.Index}
	switch response.Type {
	case "message_start":
		c.identify(response.Message.ID)
	case "content_block_start":
		if c.steps == nil {
			c.steps = make(map[int]bool)
		}
		if len(c.steps) >= maxConversationSegments {
			c.entry.Truncated = true
			return
		}
		c.steps[response.Index] = response.ContentBlock.Type == "text"
		if c.steps[response.Index] {
			c.text(key, response.ContentBlock.Text, true)
		}
	case "content_block_delta":
		if c.steps[response.Index] && response.Delta.Type == "text_delta" {
			c.text(key, response.Delta.Text, false)
		}
	case "message_delta":
		c.incomplete = c.incomplete || response.Delta.StopReason == "max_tokens"
		if response.Delta.StopReason == "tool_use" || response.Delta.StopReason == "pause_turn" {
			c.blockAnswer()
		}
	case "message_stop":
		c.terminal = true
	}
}

func (c *Collector) gemini(body []byte, streamed bool) {
	var response struct {
		ResponseID string `json:"responseId"`
		Error      any    `json:"error"`
		Candidates []struct {
			Index        int                 `json:"index"`
			Content      conversationMessage `json:"content"`
			FinishReason string              `json:"finishReason"`
		} `json:"candidates"`
	}
	if json.Unmarshal(body, &response) != nil {
		c.invalid = true
		return
	}
	if response.Error != nil {
		c.terminal, c.incomplete = true, true
		return
	}
	if !c.identify(response.ResponseID) {
		return
	}
	for _, candidate := range response.Candidates {
		if candidate.Index != 0 || candidate.Content.Role != "" && candidate.Content.Role != "model" {
			continue
		}
		var parts []struct {
			FunctionCall json.RawMessage `json:"functionCall"`
		}
		if json.Unmarshal(candidate.Content.Parts, &parts) == nil {
			for _, part := range parts {
				if len(part.FunctionCall) > 0 && string(part.FunctionCall) != "null" {
					c.blockAnswer()
				}
			}
		}
		content := readContent(candidate.Content.Parts, true, true)
		c.text(conversationSegment{}, content.text, !streamed)
		c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
		c.entry.Truncated = c.entry.Truncated || content.truncated
		if candidate.FinishReason != "" {
			c.terminal = true
			c.incomplete = candidate.FinishReason != "STOP"
		}
		break
	}
	if !streamed && len(response.Candidates) > 0 {
		c.terminal = true
	}
}

func (c *Collector) interactions(body []byte, streamed bool) {
	var response struct {
		ID          string          `json:"id"`
		EventType   string          `json:"event_type"`
		Status      string          `json:"status"`
		Outputs     json.RawMessage `json:"outputs"`
		Interaction json.RawMessage `json:"interaction"`
		Index       int             `json:"index"`
		Content     int             `json:"content_index"`
		Step        struct {
			Type string `json:"type"`
		} `json:"step"`
		Delta json.RawMessage `json:"delta"`
		Steps []struct {
			Type    string          `json:"type"`
			Outputs json.RawMessage `json:"outputs"`
		} `json:"steps"`
	}
	if json.Unmarshal(body, &response) != nil {
		c.invalid = true
		return
	}
	if response.EventType == "error" {
		c.terminal, c.incomplete = true, true
		return
	}
	if !streamed || response.EventType == "" {
		if !c.identify(response.ID) {
			return
		}
		// outputs and steps can contain the same final answer; outputs wins.
		// A terminal event that omits both must preserve already sent deltas.
		if len(response.Outputs) > 0 || len(response.Steps) > 0 {
			c.segments = make(map[conversationSegment]string)
			c.total = 0
			if len(response.Outputs) > 0 {
				content := readContent(response.Outputs, false, true)
				c.text(conversationSegment{}, content.text, true)
				c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
				c.entry.Truncated = c.entry.Truncated || content.truncated
			} else {
				for index, step := range response.Steps {
					if step.Type != "model_output" {
						continue
					}
					content := readContent(step.Outputs, false, true)
					c.text(conversationSegment{output: index}, content.text, true)
					c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
					c.entry.Truncated = c.entry.Truncated || content.truncated
				}
			}
		}
		c.terminal = true
		c.incomplete = response.Status != "" && response.Status != "completed"
		return
	}
	if response.Index < 0 || response.Index > 4096 || response.Content < 0 || response.Content > 4096 {
		c.invalid = true
		return
	}
	switch response.EventType {
	case "interaction.created":
		var inner struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(response.Interaction, &inner) == nil {
			c.identify(inner.ID)
		}
	case "step.start":
		if c.steps == nil {
			c.steps = make(map[int]bool)
		}
		if len(c.steps) >= maxConversationSegments {
			c.entry.Truncated = true
			return
		}
		c.steps[response.Index] = response.Step.Type == "model_output"
	case "step.delta":
		if c.steps[response.Index] {
			wrapped := append([]byte{'['}, response.Delta...)
			wrapped = append(wrapped, ']')
			content := readContent(wrapped, false, true)
			c.text(conversationSegment{response.Index, response.Content}, content.text, false)
			c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
		}
	case "interaction.completed", "interaction.complete", "interaction.failed", "interaction.incomplete":
		var inner struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if json.Unmarshal(response.Interaction, &inner) != nil || !c.identify(inner.ID) {
			c.invalid = true
		}
		completed := response.EventType == "interaction.completed" || response.EventType == "interaction.complete"
		if completed && len(response.Interaction) > 0 {
			c.interactions(response.Interaction, false)
		}
		c.terminal = true
		c.incomplete = !completed || inner.Status != "" && inner.Status != "completed"
	}
}
