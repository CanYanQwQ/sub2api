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
	Content json.RawMessage `json:"content"`
}

func (c *Collector) responseOutput(items []responseOutputMessage) {
	for index, item := range items {
		switch item.Type {
		case "image_generation_call", "output_audio", "audio", "image", "file":
			c.entry.AnswerHasAttachments = true
		}
		if item.Type != "message" || item.Role != "assistant" {
			continue
		}
		content := readContent(item.Content, false, true)
		c.text(conversationSegment{output: index}, content.text, true)
		c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
		c.entry.Truncated = c.entry.Truncated || content.truncated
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
	case "response.output_text.delta", "response.refusal.delta":
		c.text(key, response.Delta, false)
	case "response.output_text.done":
		c.text(key, response.Text, true)
	case "response.refusal.done":
		c.text(key, response.Refusal, true)
	case "response.content_part.added", "response.content_part.done":
		// Text deltas and final message snapshots are authoritative. Ignoring
		// generic content parts prevents unknown types from leaking here.
	case "response.output_item.done":
		if response.Item.Type == "message" && response.Item.Role == "assistant" {
			c.replaceResponseMessage(response.OutputIndex, response.Item.Content)
		} else if response.Item.Type == "image_generation_call" {
			c.entry.AnswerHasAttachments = true
		}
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
			for index, item := range inner.Output {
				if item.Type == "image_generation_call" {
					c.entry.AnswerHasAttachments = true
				}
				if item.Type == "message" && item.Role == "assistant" {
					c.replaceResponseMessage(index, item.Content)
				}
			}
		}
		c.terminal = true
		c.incomplete = response.Type != "response.completed" && response.Type != "response.done" ||
			inner.Error != nil || inner.Status != "" && inner.Status != "completed"
	}
}

func (c *Collector) replaceResponseMessage(index int, raw json.RawMessage) {
	for key, text := range c.segments {
		if key.output == index {
			c.total -= len(text)
			delete(c.segments, key)
		}
	}
	content := readContent(raw, false, true)
	c.text(conversationSegment{output: index}, content.text, true)
	c.entry.AnswerHasAttachments = c.entry.AnswerHasAttachments || content.attachments
	c.entry.Truncated = c.entry.Truncated || content.truncated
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
