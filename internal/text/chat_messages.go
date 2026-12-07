package text

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
)

// Chat served over Messages (chat_via.go): a chat request becomes a Messages request with automatic prompt caching
// (a top-level cache_control, which moves the breakpoint to the last cacheable block), and the events of Messages'
// stream go to the chat encoder.

// defaultMaxTokens fills max_tokens, which Messages requires and chat callers often leave out: the most every
// Claude model still offered writes (Haiku 4.5's 64K; the current ones write 128K).
const defaultMaxTokens = 64000

type messagesEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage json.RawMessage `json:"usage"`
	} `json:"message"` // message_start
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"` // content_block_start
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"` // content_block_delta, message_delta
	Usage json.RawMessage `json:"usage"` // message_delta
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (h *Passthrough) readMessages(ex *exchange, p *provider.Provider, response *http.Response, encoder *chatEncoder) (usage json.RawMessage, breakReason string) {
	feedEvent := func(data []byte) (isDone bool, breakReason string) {
		var event messagesEvent
		if json.Unmarshal(data, &event) != nil {
			return false, ""
		}
		switch event.Type {
		case "message_start":
			usage = mergeAnthropicUsage(usage, event.Message.Usage)
		case "content_block_start":
			if event.ContentBlock.Type == "tool_use" {
				encoder.toolCall(event.Index, event.ContentBlock.ID, event.ContentBlock.Name, "")
			}
		case "content_block_delta":
			switch event.Delta.Type {
			case "text_delta":
				encoder.text(event.Delta.Text)
			case "thinking_delta":
				encoder.reasoning(event.Delta.Thinking) // empty unless the caller asked for thinking shown
			case "input_json_delta":
				encoder.toolCall(event.Index, "", "", event.Delta.PartialJSON)
			}
		case "message_delta":
			usage = mergeAnthropicUsage(usage, event.Usage)
			if event.Delta.StopReason != "" {
				encoder.finish(chatFinishReason(event.Delta.StopReason))
			}
		case "message_stop":
			return true, ""
		case "error":
			if event.Error != nil {
				return true, fmt.Sprintf("%s: %s", p.ID, event.Error.Message)
			}
		}
		return false, ""
	}

	return usage, readStream(ex, p, response, p.ID+": the stream ended before message_stop", feedEvent)
}

func chatFinishReason(stopReason string) string {
	switch stopReason {
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default: // end_turn, stop_sequence, pause_turn
		return "stop"
	}
}

// Fields Messages has no room for are left out, as Anthropic's own chat endpoint ignores them; the provider's rejects
// were refused before. The sampling settings are dropped and named in the returned notices: every current Claude
// model refuses them (the Claude API docs, 2026-10-11), and chat clients send them by default.
func chatToMessages(request map[string]json.RawMessage, model string) (map[string]any, []string, error) {
	translated := map[string]any{"model": model, "stream": true, "max_tokens": defaultMaxTokens,
		"cache_control": map[string]string{"type": "ephemeral"}}
	var notices []string
	var toolChoice map[string]any
	outputConfig := map[string]any{}
	for _, field := range slices.Sorted(maps.Keys(request)) {
		raw := request[field]
		if string(raw) == "null" {
			continue
		}
		switch field {
		case "max_tokens", "max_completion_tokens":
			translated["max_tokens"] = raw
		case "temperature", "top_p", "top_k":
			notices = append(notices, "dropped:"+field)
		case "thinking":
			translated[field] = raw
		case "reasoning_effort":
			switch effort := stringOrEmpty(raw); effort {
			case "none": // Claude thinks only when thinking asks it to
			case "minimal": // OpenAI's, below Claude's lowest
				outputConfig["effort"] = "low"
			default:
				outputConfig["effort"] = effort
			}
		case "response_format":
			var responseFormat struct {
				Type       string `json:"type"`
				JSONSchema struct {
					Schema json.RawMessage `json:"schema"`
				} `json:"json_schema"`
			}
			if json.Unmarshal(raw, &responseFormat) != nil {
				return nil, nil, refuse(field, "should be an object like {\"type\": \"json_schema\", \"json_schema\": {…}}")
			}
			switch responseFormat.Type {
			case "text":
			case "json_schema":
				if !isPresent(responseFormat.JSONSchema.Schema) {
					return nil, nil, refuse(field+".json_schema.schema", "is missing")
				}
				outputConfig["format"] = map[string]any{"type": "json_schema", "schema": responseFormat.JSONSchema.Schema}
			default:
				return nil, nil, refuse(field+".type", "%q has no Messages equivalent: Claude takes a JSON schema (json_schema), not plain JSON mode", responseFormat.Type)
			}
		case "stop":
			var singleStop string
			if json.Unmarshal(raw, &singleStop) == nil {
				translated["stop_sequences"] = []string{singleStop}
			} else {
				translated["stop_sequences"] = raw
			}
		case "tools":
			var tools []struct {
				Type     string `json:"type"`
				Function struct {
					Name        string          `json:"name"`
					Description string          `json:"description"`
					Parameters  json.RawMessage `json:"parameters"`
				} `json:"function"`
			}
			if json.Unmarshal(raw, &tools) != nil {
				return nil, nil, refuse(field, "should be a list of tools")
			}
			messagesTools := make([]map[string]any, 0, len(tools))
			for i, chatTool := range tools {
				if chatTool.Type != "function" {
					return nil, nil, refuse(fmt.Sprintf("tools[%d].type", i), "only function tools can be sent to Messages")
				}
				schema := chatTool.Function.Parameters
				if !isPresent(schema) {
					schema = json.RawMessage(`{"type":"object"}`)
				}
				tool := map[string]any{"name": chatTool.Function.Name, "input_schema": schema}
				if chatTool.Function.Description != "" {
					tool["description"] = chatTool.Function.Description
				}
				messagesTools = append(messagesTools, tool)
			}
			translated["tools"] = messagesTools
		case "tool_choice":
			switch s := stringOrEmpty(raw); s {
			case "auto", "none":
				toolChoice = map[string]any{"type": s}
			case "required":
				toolChoice = map[string]any{"type": "any"}
			default:
				var named struct {
					Function struct{ Name string } `json:"function"`
				}
				if json.Unmarshal(raw, &named) != nil || named.Function.Name == "" {
					return nil, nil, refuse(field, "should be auto, none, required or {\"type\": \"function\", \"function\": {\"name\": …}}")
				}
				toolChoice = map[string]any{"type": "tool", "name": named.Function.Name}
			}
		}
	}
	if string(request["parallel_tool_calls"]) == "false" && isPresent(request["tools"]) {
		if toolChoice == nil {
			toolChoice = map[string]any{"type": "auto"}
		}
		if toolChoice["type"] != "none" {
			toolChoice["disable_parallel_tool_use"] = true
		}
	}
	if toolChoice != nil {
		translated["tool_choice"] = toolChoice
	}
	if len(outputConfig) > 0 {
		translated["output_config"] = outputConfig
	}
	system, messages, err := messagesOf(request["messages"])
	if err != nil {
		return nil, nil, err
	}
	if system != "" {
		translated["system"] = system
	}
	translated["messages"] = messages
	return translated, notices, nil
}

// Messages has one system prompt, first: system and developer messages are joined into it wherever they stand.
// Turns of one role in a row are merged into one.
func messagesOf(raw json.RawMessage) (string, []map[string]any, error) {
	var turns []struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolCallID string          `json:"tool_call_id"`
		ToolCalls  []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(raw, &turns) != nil {
		return "", nil, refuse("messages", "should be a list of messages")
	}
	var system []string
	var messages []map[string]any
	appendTurn := func(role string, blocks []map[string]any) {
		if len(blocks) == 0 {
			return
		}
		if n := len(messages); n > 0 && messages[n-1]["role"] == role {
			messages[n-1]["content"] = append(messages[n-1]["content"].([]map[string]any), blocks...)
			return
		}
		messages = append(messages, map[string]any{"role": role, "content": blocks})
	}
	for i, turn := range turns {
		fieldPath := fmt.Sprintf("messages[%d]", i)
		blocks, err := contentBlocks(turn.Content, fieldPath+".content")
		if err != nil {
			return "", nil, err
		}
		switch turn.Role {
		case "system", "developer":
			for _, block := range blocks {
				if block["type"] != "text" {
					return "", nil, refuse(fieldPath+".content", "a system message can hold only text")
				}
				system = append(system, block["text"].(string))
			}
		case "user":
			appendTurn("user", blocks)
		case "assistant":
			for _, block := range blocks {
				if block["type"] != "text" {
					return "", nil, refuse(fieldPath+".content", "an assistant message can hold only text")
				}
			}
			for j, call := range turn.ToolCalls {
				input := json.RawMessage(call.Function.Arguments)
				if strings.TrimSpace(call.Function.Arguments) == "" {
					input = json.RawMessage("{}")
				} else if !json.Valid(input) {
					return "", nil, refuse(fmt.Sprintf("%s.tool_calls[%d].function.arguments", fieldPath, j), "is not JSON")
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": input})
			}
			appendTurn("assistant", blocks)
		case "tool":
			result := map[string]any{"type": "tool_result", "tool_use_id": turn.ToolCallID}
			if len(blocks) > 0 {
				result["content"] = blocks
			}
			appendTurn("user", []map[string]any{result})
		default:
			return "", nil, refuse(fieldPath+".role", "%q is not system, developer, user, assistant or tool", turn.Role)
		}
	}
	return strings.Join(system, "\n"), messages, nil
}

// Empty text is left out, as Messages refuses it.
func contentBlocks(raw json.RawMessage, fieldPath string) ([]map[string]any, error) {
	if !isPresent(raw) {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil, nil
		}
		return []map[string]any{{"type": "text", "text": text}}, nil
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil, refuse(fieldPath, "should be a string or a list of content parts")
	}
	var blocks []map[string]any
	for i, part := range parts {
		switch part.Type {
		case "text":
			if part.Text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": part.Text})
			}
		case "image_url":
			source := map[string]string{"type": "url", "url": part.ImageURL.URL}
			if rest, ok := strings.CutPrefix(part.ImageURL.URL, "data:"); ok {
				mediaType, data, ok := strings.Cut(rest, ";base64,")
				if !ok {
					return nil, refuse(fmt.Sprintf("%s[%d].image_url.url", fieldPath, i), "a data: URI must be base64")
				}
				source = map[string]string{"type": "base64", "media_type": mediaType, "data": data}
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": source})
		default:
			return nil, refuse(fmt.Sprintf("%s[%d].type", fieldPath, i), "%q content cannot be sent to Messages: only text and images can", part.Type)
		}
	}
	return blocks, nil
}
