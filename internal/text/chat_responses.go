package text

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/Zynoo71/loom/internal/provider"
)

// Chat served over Responses (chat_via.go), for models whose chat falls short of it (Azure's OpenAI models take
// function tools with reasoning only there): a chat request becomes a Responses request that is stored nowhere,
// and the events of its stream go to the chat encoder.

var fieldsResponsesTakesUnchanged = map[string]bool{"temperature": true, "top_p": true, "user": true, "parallel_tool_calls": true,
	"prompt_cache_key": true, "prompt_cache_retention": true, "safety_identifier": true, "service_tier": true, "metadata": true}

// A field Responses has no room for that would change the reply is refused; store goes, as nothing is stored (named
// in the notices when it asked to be), and stream_options too, since the stream's usage always comes.
func chatToResponses(request map[string]json.RawMessage, model string) (map[string]any, []string, error) {
	translated := map[string]any{"model": model, "stream": true, "store": false}
	var notices []string
	for _, field := range slices.Sorted(maps.Keys(request)) {
		raw := request[field]
		if string(raw) == "null" {
			continue
		}
		switch {
		case field == "model", field == "messages", field == "stream", field == "stream_options":
		case field == "store":
			if isTrue(raw) {
				notices = append(notices, "dropped:store")
			}
		case fieldsResponsesTakesUnchanged[field]:
			translated[field] = raw
		case field == "max_tokens", field == "max_completion_tokens":
			translated["max_output_tokens"] = raw
		case field == "reasoning_effort":
			translated["reasoning"] = map[string]json.RawMessage{"effort": raw}
		case field == "response_format":
			var responseFormat struct {
				Type       string `json:"type"`
				JSONSchema struct {
					Name        string          `json:"name"`
					Description string          `json:"description"`
					Schema      json.RawMessage `json:"schema"`
					Strict      *bool           `json:"strict"`
				} `json:"json_schema"`
			}
			if json.Unmarshal(raw, &responseFormat) != nil {
				return nil, nil, refuse(field, "should be an object like {\"type\": \"json_schema\", \"json_schema\": {…}}")
			}
			switch responseFormat.Type {
			case "text":
			case "json_object":
				translated["text"] = map[string]any{"format": map[string]string{"type": "json_object"}}
			case "json_schema":
				format := map[string]any{"type": "json_schema", "name": responseFormat.JSONSchema.Name, "schema": responseFormat.JSONSchema.Schema}
				if responseFormat.JSONSchema.Description != "" {
					format["description"] = responseFormat.JSONSchema.Description
				}
				if responseFormat.JSONSchema.Strict != nil {
					format["strict"] = *responseFormat.JSONSchema.Strict
				}
				translated["text"] = map[string]any{"format": format}
			default:
				return nil, nil, refuse(field+".type", "%q has no Responses equivalent", responseFormat.Type)
			}
		case field == "tools":
			var tools []struct {
				Type     string `json:"type"`
				Function struct {
					Name        string          `json:"name"`
					Description string          `json:"description"`
					Parameters  json.RawMessage `json:"parameters"`
					Strict      *bool           `json:"strict"`
				} `json:"function"`
			}
			if json.Unmarshal(raw, &tools) != nil {
				return nil, nil, refuse(field, "should be a list of tools")
			}
			responsesTools := make([]map[string]any, 0, len(tools))
			for i, chatTool := range tools {
				if chatTool.Type != "function" {
					return nil, nil, refuse(fmt.Sprintf("tools[%d].type", i), "only function tools can be sent to Responses")
				}
				tool := map[string]any{"type": "function", "name": chatTool.Function.Name}
				if chatTool.Function.Description != "" {
					tool["description"] = chatTool.Function.Description
				}
				if isPresent(chatTool.Function.Parameters) {
					tool["parameters"] = chatTool.Function.Parameters
				}
				if chatTool.Function.Strict != nil {
					tool["strict"] = *chatTool.Function.Strict
				}
				responsesTools = append(responsesTools, tool)
			}
			translated["tools"] = responsesTools
		case field == "tool_choice":
			switch s := stringOrEmpty(raw); s {
			case "auto", "none", "required":
				translated[field] = s
			default:
				var named struct {
					Function struct{ Name string } `json:"function"`
				}
				if json.Unmarshal(raw, &named) != nil || named.Function.Name == "" {
					return nil, nil, refuse(field, "should be auto, none, required or {\"type\": \"function\", \"function\": {\"name\": …}}")
				}
				translated[field] = map[string]string{"type": "function", "name": named.Function.Name}
			}
		default:
			return nil, nil, refuse(field, "has no Responses equivalent; remove it")
		}
	}
	input, err := responsesInput(request["messages"])
	if err != nil {
		return nil, nil, err
	}
	translated["input"] = input
	return translated, notices, nil
}

func responsesInput(raw json.RawMessage) ([]map[string]any, error) {
	var turns []struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolCallID string          `json:"tool_call_id"`
		ToolCalls  []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(raw, &turns) != nil {
		return nil, refuse("messages", "should be a list of messages")
	}
	var items []map[string]any
	for i, turn := range turns {
		fieldPath := fmt.Sprintf("messages[%d]", i)
		content, err := responsesContent(turn.Content, fieldPath+".content", turn.Role == "assistant")
		if err != nil {
			return nil, err
		}
		switch turn.Role {
		case "system", "developer", "user":
			items = append(items, map[string]any{"role": turn.Role, "content": content})
		case "assistant":
			if s, ok := content.(string); !ok || s != "" {
				items = append(items, map[string]any{"role": "assistant", "content": content})
			}
			for j, call := range turn.ToolCalls {
				if call.Type != "" && call.Type != "function" {
					return nil, refuse(fmt.Sprintf("%s.tool_calls[%d].type", fieldPath, j), "only function calls can be sent to Responses")
				}
				items = append(items, map[string]any{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments})
			}
		case "tool":
			items = append(items, map[string]any{"type": "function_call_output", "call_id": turn.ToolCallID, "output": content})
		default:
			return nil, refuse(fieldPath+".role", "%q is not system, developer, user, assistant or tool", turn.Role)
		}
	}
	return items, nil
}

// An assistant's content can be only text, which it gives as one string.
func responsesContent(raw json.RawMessage, fieldPath string, isTextOnly bool) (any, error) {
	if !isPresent(raw) {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL    string `json:"url"`
			Detail string `json:"detail"`
		} `json:"image_url"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil, refuse(fieldPath, "should be a string or a list of content parts")
	}
	var text string
	responsesParts := make([]map[string]any, 0, len(parts))
	for i, part := range parts {
		switch {
		case part.Type == "text":
			text += part.Text
			responsesParts = append(responsesParts, map[string]any{"type": "input_text", "text": part.Text})
		case part.Type == "image_url" && !isTextOnly:
			image := map[string]any{"type": "input_image", "image_url": part.ImageURL.URL}
			if part.ImageURL.Detail != "" {
				image["detail"] = part.ImageURL.Detail
			}
			responsesParts = append(responsesParts, image)
		default:
			return nil, refuse(fmt.Sprintf("%s[%d].type", fieldPath, i), "%q content cannot be sent to Responses here", part.Type)
		}
	}
	if isTextOnly {
		return text, nil
	}
	return responsesParts, nil
}

type responsesEvent struct {
	Type        string `json:"type"`
	OutputIndex int    `json:"output_index"`
	Delta       string `json:"delta"`
	Item        struct {
		Type   string `json:"type"`
		CallID string `json:"call_id"`
		Name   string `json:"name"`
	} `json:"item"` // output_item.added
	Response struct {
		Usage             json.RawMessage `json:"usage"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"response"` // completed, incomplete, failed
	Message string `json:"message"` // error
}

func (h *Passthrough) readResponses(ex *exchange, p *provider.Provider, response *http.Response, encoder *chatEncoder) (usage json.RawMessage, breakReason string) {
	feedEvent := func(data []byte) (isDone bool, breakReason string) {
		var event responsesEvent
		if json.Unmarshal(data, &event) != nil {
			return false, ""
		}
		switch event.Type {
		case "response.output_item.added":
			if event.Item.Type == "function_call" {
				encoder.toolCall(event.OutputIndex, event.Item.CallID, event.Item.Name, "")
			}
		case "response.function_call_arguments.delta":
			encoder.toolCall(event.OutputIndex, "", "", event.Delta)
		case "response.output_text.delta":
			encoder.text(event.Delta)
		case "response.reasoning_summary_text.delta":
			encoder.reasoning(event.Delta)
		case "response.completed", "response.incomplete":
			usage = event.Response.Usage
			finishReason := "stop"
			switch {
			case event.Response.IncompleteDetails != nil && event.Response.IncompleteDetails.Reason == "content_filter":
				finishReason = "content_filter"
			case event.Response.IncompleteDetails != nil:
				finishReason = "length"
			case len(encoder.calls) > 0:
				finishReason = "tool_calls"
			}
			encoder.finish(finishReason)
			return true, ""
		case "response.failed":
			message := "the response failed"
			if event.Response.Error != nil {
				message = event.Response.Error.Message
			}
			return true, fmt.Sprintf("%s: %s", p.ID, message)
		case "error":
			return true, fmt.Sprintf("%s: %s", p.ID, event.Message)
		}
		return false, ""
	}
	return usage, readStream(ex, p, response, p.ID+": the stream ended before response.completed", feedEvent)
}
