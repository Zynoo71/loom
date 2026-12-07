package text

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

// A Responses request served over chat, for a provider that speaks chat but not responses (text.md §3). The request
// becomes a chat request, the upstream always streams, and its chunks are encoded back as Responses events,
// or gathered into one response for a caller that did not ask to stream.

func (h *Passthrough) responsesViaChat(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage) {
	p := entry.Provider
	ex.call.UpstreamProtocol = string(provider.Chat)
	isStreaming := isTrue(request["stream"])
	ex.call.Stream = isStreaming

	chatRequest, notices, err := responsesToChat(request, entry.Model.Upstream)
	var refusal *untranslatable
	if errors.As(err, &refusal) {
		ex.failParam(http.StatusBadRequest, "untranslatable", refusal.param,
			fmt.Sprintf("%s: %s speaks only chat, and %s", refusal.param, p.ID, refusal.why))
		return
	}
	body, err := json.Marshal(chatRequest)
	if err != nil {
		ex.fail(http.StatusInternalServerError, "server_error", "rewrite_failed", "translate request: "+err.Error())
		return
	}
	var chatFields map[string]json.RawMessage
	_ = json.Unmarshal(body, &chatFields)
	if rejectedField := p.FirstRejectedField(chatFields); rejectedField != "" {
		ex.failParam(http.StatusBadRequest, "unsupported_field", rejectedField,
			fmt.Sprintf("field %s (translated from the Responses request): %s silently ignores it, so Loom rejects it instead", rejectedField, p.ID))
		return
	}
	vendors.Of(p).AdaptChatRequest(entry.Model.Upstream, chatFields)
	if body, err = json.Marshal(chatFields); err != nil {
		ex.fail(http.StatusInternalServerError, "server_error", "rewrite_failed", "translate request: "+err.Error())
		return
	}
	response := h.sendTranslated(ex, p, provider.Chat, body, notices)
	if response == nil {
		return
	}
	defer response.Body.Close()

	var sendEvent func([]byte) bool // nil unless the caller streams
	var emitEvent func(event string, data []byte)
	if isStreaming {
		sendEvent = ex.startSSE(http.StatusOK)
		emitEvent = func(event string, data []byte) {
			sendEvent(append(append(append(append([]byte("event: "), event...), "\ndata: "...), data...), "\n\n"...))
		}
	}
	encoder := newResponsesEncoder(ex.responseModel(entry.Name), request, emitEvent)
	encoder.start()

	rawUsage, finishReason, breakReason := h.readChat(ex, p, response, encoder)
	if h.endIfBrokenOff(ex, sendEvent, breakReason) {
		return
	}
	usage, wasReported := h.recordUsageAndPrice(ex, p, catalog, rawUsage)
	ex.hasEnded.Store(true)
	finalResponse := encoder.finish(finishReason, usage, wasReported)
	if !isStreaming {
		ex.replyJSON(finalResponse)
	}
}

func (h *Passthrough) readChat(ex *exchange, p *provider.Provider, response *http.Response, encoder *responsesEncoder) (usage json.RawMessage, finishReason, breakReason string) {
	indexByCallID := map[string]int{} // for calls that come without an index (Gemini's)
	breakReason = readStream(ex, p, response, "", func(data []byte) (bool, string) {
		var chunk chatChunk
		if json.Unmarshal(data, &chunk) != nil {
			return false, ""
		}
		if chunk.Error != nil {
			return true, fmt.Sprintf("%s: %s", p.ID, chunk.Error.Message)
		}
		if isPresent(chunk.Usage) {
			usage = chunk.Usage
		}
		for _, choice := range chunk.Choices {
			if choice.Index != 0 {
				continue
			}
			if delta := choice.Delta; delta != nil {
				if reasoning := delta.ReasoningContent + delta.Reasoning; reasoning != "" {
					encoder.reasoning(reasoning)
				}
				if delta.Content != "" {
					encoder.text(delta.Content)
				}
				for _, call := range delta.ToolCalls {
					index, ok := 0, false
					if call.Index != nil {
						index = *call.Index
					} else if index, ok = indexByCallID[call.ID]; !ok {
						index = len(indexByCallID)
						indexByCallID[call.ID] = index
					}
					encoder.toolCall(index, call.ID, call.Function.Name, call.Function.Arguments)
				}
			}
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
		}
		return false, ""
	})
	return usage, finishReason, breakReason
}

type chatChunk struct {
	Choices []struct {
		Index        int         `json:"index"`
		Delta        *chatOutput `json:"delta"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type chatOutput struct {
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content"` // DeepSeek and most others
	Reasoning        string `json:"reasoning"`         // OpenRouter
	ToolCalls        []struct {
		Index    *int   `json:"index"` // Gemini gives none: it sends each call whole, with its id
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

// Fields chat has no room for but that do not change the answer are dropped and named in the returned notices; the
// rest are refused.
func responsesToChat(request map[string]json.RawMessage, model string) (map[string]any, []string, error) {
	translated := map[string]any{"model": model, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	var notices []string
	noteDropped := func(field string) { notices = append(notices, "dropped:"+field) }
	for _, field := range slices.Sorted(maps.Keys(request)) {
		raw := request[field]
		if string(raw) == "null" {
			continue
		}
		switch field {
		case "model", "stream", "input", "instructions": // the caller's and chatMessages' business
		case "temperature", "top_p", "parallel_tool_calls", "user":
			translated[field] = raw
		case "max_output_tokens":
			translated["max_tokens"] = raw
		case "tools":
			tools, builtIn, err := chatTools(raw)
			if err != nil {
				return nil, nil, err
			}
			for _, toolType := range builtIn {
				noteDropped("tools." + toolType)
			}
			if len(tools) > 0 {
				translated["tools"] = tools
			}
		case "tool_choice":
			choice, err := chatToolChoice(raw)
			if err != nil {
				return nil, nil, err
			}
			translated["tool_choice"] = choice
		case "reasoning":
			var reasoning struct {
				Effort *string `json:"effort"`
			}
			if json.Unmarshal(raw, &reasoning) != nil {
				return nil, nil, refuse(field, "should be an object like {\"effort\": \"low\"}")
			}
			if reasoning.Effort != nil {
				translated["reasoning_effort"] = *reasoning.Effort
			}
		case "text":
			var text struct {
				Format *struct {
					Type        string          `json:"type"`
					Name        string          `json:"name"`
					Description string          `json:"description"`
					Schema      json.RawMessage `json:"schema"`
					Strict      *bool           `json:"strict"`
				} `json:"format"`
				Verbosity json.RawMessage `json:"verbosity"`
			}
			if json.Unmarshal(raw, &text) != nil {
				return nil, nil, refuse(field, "should be an object like {\"format\": {\"type\": \"text\"}}")
			}
			if format := text.Format; format != nil {
				switch format.Type {
				case "", "text":
				case "json_object":
					translated["response_format"] = map[string]string{"type": "json_object"}
				case "json_schema":
					schema := map[string]any{"name": format.Name, "schema": format.Schema}
					if format.Description != "" {
						schema["description"] = format.Description
					}
					if format.Strict != nil {
						schema["strict"] = *format.Strict
					}
					translated["response_format"] = map[string]any{"type": "json_schema", "json_schema": schema}
				default:
					return nil, nil, refuse("text.format.type", "%q has no chat equivalent; use text, json_object or json_schema", format.Type)
				}
			}
			if isPresent(text.Verbosity) {
				noteDropped("text.verbosity")
			}
		case "store":
			if isTrue(raw) {
				noteDropped(field)
			}
		case "truncation":
			if string(raw) != `"disabled"` {
				noteDropped(field)
			}
		case "include", "metadata", "client_metadata", "prompt_cache_key", "prompt_cache_retention", "safety_identifier", "stream_options":
			noteDropped(field)
		case "background":
			if isTrue(raw) {
				return nil, nil, refuse(field, "a background response is stored to be fetched later, and Loom keeps no responses")
			}
		case "service_tier":
			if s := stringOrEmpty(raw); s != "auto" && s != "default" {
				return nil, nil, refuse(field, "chat upstreams take no service tier; remove it")
			}
		case "top_logprobs":
			if string(raw) != "0" {
				return nil, nil, refuse(field, "the translated response carries no logprobs; remove it")
			}
		case "previous_response_id", "conversation":
			return nil, nil, refuse(field, "Loom keeps no conversation history; send the whole conversation in input instead")
		case "prompt":
			return nil, nil, refuse(field, "prompt templates live with OpenAI; send instructions and input instead")
		case "max_tool_calls":
			return nil, nil, refuse(field, "chat has no limit on tool calls; remove it")
		default:
			return nil, nil, refuse(field, "Loom cannot translate this field to chat; remove it, or use a provider that speaks responses")
		}
	}
	messages, droppedReasoning, err := chatMessages(request["instructions"], request["input"])
	if err != nil {
		return nil, nil, err
	}
	if droppedReasoning {
		noteDropped("input.reasoning")
	}
	translated["messages"] = messages
	return translated, notices, nil
}

// Reasoning items are dropped: chat has no place for them, and upstreams answer the same without them.
func chatMessages(instructions, input json.RawMessage) ([]map[string]any, bool, error) {
	var messages []map[string]any
	if s := stringOrEmpty(instructions); s != "" {
		messages = append(messages, map[string]any{"role": "system", "content": s})
	}
	var text string
	if json.Unmarshal(input, &text) == nil {
		return append(messages, map[string]any{"role": "user", "content": text}), false, nil
	}
	var items []map[string]json.RawMessage
	if isPresent(input) && json.Unmarshal(input, &items) != nil {
		return nil, false, refuse("input", "should be a string or a list of items")
	}
	droppedReasoning := false
	for i, item := range items {
		fieldPath := fmt.Sprintf("input[%d]", i)
		itemType := stringOrEmpty(item["type"])
		if itemType == "" && isPresent(item["role"]) {
			itemType = "message"
		}
		switch itemType {
		case "message":
			role := stringOrEmpty(item["role"])
			switch role {
			case "user", "assistant":
			case "system", "developer":
				role = "system"
			default:
				return nil, false, refuse(fieldPath+".role", "%q is not user, assistant, system or developer", role)
			}
			content, err := chatContent(item["content"], fieldPath+".content", role == "assistant")
			if err != nil {
				return nil, false, err
			}
			messages = append(messages, map[string]any{"role": role, "content": content})
		case "function_call", "custom_tool_call":
			arguments := stringOrEmpty(item["arguments"])
			if itemType == "custom_tool_call" { // as the function it was sent as (chatTools)
				b, _ := json.Marshal(map[string]string{customToolInputArgument: stringOrEmpty(item["input"])})
				arguments = string(b)
			}
			call := map[string]any{"id": stringOrEmpty(item["call_id"]), "type": "function",
				"function": map[string]string{"name": stringOrEmpty(item["name"]), "arguments": arguments}}
			// Calls made in one turn go on one assistant message, after anything it said.
			if n := len(messages); n > 0 && messages[n-1]["role"] == "assistant" {
				calls, _ := messages[n-1]["tool_calls"].([]map[string]any)
				messages[n-1]["tool_calls"] = append(calls, call)
			} else {
				messages = append(messages, map[string]any{"role": "assistant", "content": nil, "tool_calls": []map[string]any{call}})
			}
		case "function_call_output", "custom_tool_call_output":
			content, err := chatContent(item["output"], fieldPath+".output", true)
			if err != nil {
				return nil, false, err
			}
			messages = append(messages, map[string]any{"role": "tool", "tool_call_id": stringOrEmpty(item["call_id"]), "content": content})
		case "reasoning":
			droppedReasoning = true
		default:
			return nil, false, refuse(fieldPath+".type", "%q items have no chat equivalent", itemType)
		}
	}
	return messages, droppedReasoning, nil
}

// Content that must be text in chat (an assistant turn, a tool result) is joined into one string, and an image
// there is refused.
func chatContent(raw json.RawMessage, fieldPath string, isTextOnly bool) (any, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Refusal  string `json:"refusal"`
		ImageURL string `json:"image_url"`
		Detail   string `json:"detail"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil, refuse(fieldPath, "should be a string or a list of content parts")
	}
	var chatParts []map[string]any
	var texts []string
	for i, part := range parts {
		switch part.Type {
		case "input_text", "output_text", "refusal":
			text := part.Text + part.Refusal
			chatParts = append(chatParts, map[string]any{"type": "text", "text": text})
			texts = append(texts, text)
		case "input_image":
			partPath := fmt.Sprintf("%s[%d]", fieldPath, i)
			if isTextOnly {
				return nil, refuse(partPath, "chat takes images only in user and system turns")
			}
			if part.ImageURL == "" {
				return nil, refuse(partPath, "an image by file_id cannot be sent to a chat upstream; give image_url (a URL or a data: URI)")
			}
			image := map[string]any{"url": part.ImageURL}
			if part.Detail != "" {
				image["detail"] = part.Detail
			}
			chatParts = append(chatParts, map[string]any{"type": "image_url", "image_url": image})
		default:
			return nil, refuse(fmt.Sprintf("%s[%d].type", fieldPath, i), "%q content cannot be sent to a chat upstream: only text and images can", part.Type)
		}
	}
	if isTextOnly || (len(chatParts) == 1 && len(texts) == 1) {
		return strings.Join(texts, ""), nil
	}
	return chatParts, nil
}

const customToolInputArgument = "input"

// A custom tool (freeform input, as Codex's apply_patch) goes as a function taking its input as one string, its
// grammar in the description; the encoder turns calls to it back into custom tool calls. Built-in tools (web_search,
// tool_search …) are left out: Loom runs none and a chat upstream has none, and the model works without them.
func chatTools(raw json.RawMessage) (functions []map[string]any, builtInTypes []string, err error) {
	var tools []map[string]json.RawMessage
	if json.Unmarshal(raw, &tools) != nil {
		return nil, nil, refuse("tools", "should be a list of tools")
	}
	for _, tool := range tools {
		function := map[string]any{}
		switch toolType := stringOrEmpty(tool["type"]); toolType {
		case "function":
			for _, k := range []string{"name", "description", "parameters", "strict"} {
				if isPresent(tool[k]) {
					function[k] = tool[k]
				}
			}
		case "custom":
			var format struct{ Type, Syntax, Definition string }
			_ = json.Unmarshal(tool["format"], &format)
			description := stringOrEmpty(tool["description"])
			if format.Type == "grammar" {
				description += fmt.Sprintf("\n\nCall it with the whole input as the string argument %q. The input follows this %s grammar:\n%s", customToolInputArgument, format.Syntax, format.Definition)
			}
			function["name"], function["description"] = stringOrEmpty(tool["name"]), description
			function["parameters"] = map[string]any{"type": "object", "required": []string{customToolInputArgument}, "additionalProperties": false,
				"properties": map[string]any{customToolInputArgument: map[string]string{"type": "string"}}}
		default:
			builtInTypes = append(builtInTypes, toolType)
			continue
		}
		functions = append(functions, map[string]any{"type": "function", "function": function})
	}
	return functions, builtInTypes, nil
}

func customToolNames(raw json.RawMessage) map[string]bool {
	var tools []struct{ Type, Name string }
	_ = json.Unmarshal(raw, &tools)
	names := map[string]bool{}
	for _, t := range tools {
		if t.Type == "custom" {
			names[t.Name] = true
		}
	}
	return names
}

func chatToolChoice(raw json.RawMessage) (any, error) {
	if s := stringOrEmpty(raw); s == "auto" || s == "none" || s == "required" {
		return s, nil
	}
	var named struct{ Type, Name string }
	if json.Unmarshal(raw, &named) == nil && (named.Type == "function" || named.Type == "custom") && named.Name != "" {
		return map[string]any{"type": "function", "function": map[string]string{"name": named.Name}}, nil
	}
	return nil, refuse("tool_choice", "only auto, none, required or a function or custom tool by name can be sent to a chat upstream")
}

// responsesEncoder keeps the whole response as it emits the events: the response ends the stream, and is all a
// non-streaming caller gets. Reasoning goes out as a summary, which clients show (Codex shows raw reasoning text only
// when asked to).
type responsesEncoder struct {
	emitEvent           func(event string, data []byte) // nil when the caller does not stream
	response            map[string]any
	sequenceNumber      int
	outputItems         []*openItem
	openTextItem        *openItem
	callItemByChatIndex map[int]*openItem // tool calls stay open to the end
	isCustomTool        map[string]bool
}

type openItem struct {
	outputIndex int
	item        map[string]any
	text        strings.Builder // reasoning text, message text or call arguments
}

// A response echoes the request's settings, with Responses' defaults for those left out.
func newResponsesEncoder(model string, request map[string]json.RawMessage, emitEvent func(string, []byte)) *responsesEncoder {
	echo := func(field string, fallback any) any {
		if isPresent(request[field]) {
			return request[field]
		}
		return fallback
	}
	return &responsesEncoder{emitEvent: emitEvent, callItemByChatIndex: map[int]*openItem{}, isCustomTool: customToolNames(request["tools"]), response: map[string]any{
		"id":                   newID("resp_"),
		"object":               "response",
		"created_at":           time.Now().Unix(),
		"status":               "in_progress",
		"model":                model,
		"output":               []any{},
		"error":                nil,
		"incomplete_details":   nil,
		"usage":                nil,
		"instructions":         echo("instructions", nil),
		"max_output_tokens":    echo("max_output_tokens", nil),
		"parallel_tool_calls":  echo("parallel_tool_calls", true),
		"previous_response_id": nil,
		"reasoning":            echo("reasoning", map[string]any{"effort": nil, "summary": nil}),
		"store":                false,
		"temperature":          echo("temperature", nil),
		"top_p":                echo("top_p", nil),
		"text":                 echo("text", map[string]any{"format": map[string]string{"type": "text"}}),
		"tool_choice":          echo("tool_choice", "auto"),
		"tools":                echo("tools", []any{}),
		"truncation":           "disabled",
		"metadata":             echo("metadata", map[string]any{}),
		"user":                 echo("user", nil),
	}}
}

func (e *responsesEncoder) emit(eventType string, fields map[string]any) {
	fields["type"], fields["sequence_number"] = eventType, e.sequenceNumber
	e.sequenceNumber++
	if e.emitEvent != nil {
		b, _ := json.Marshal(fields)
		e.emitEvent(eventType, b)
	}
}

func (e *responsesEncoder) start() {
	e.emit("response.created", map[string]any{"response": e.response})
	e.emit("response.in_progress", map[string]any{"response": e.response})
}

func (e *responsesEncoder) addItem(item map[string]any) *openItem {
	added := &openItem{outputIndex: len(e.outputItems), item: item}
	e.outputItems = append(e.outputItems, added)
	e.emit("response.output_item.added", map[string]any{"output_index": added.outputIndex, "item": item})
	return added
}

func (e *responsesEncoder) reasoning(delta string) {
	if e.openTextItem == nil || e.openTextItem.item["type"] != "reasoning" {
		e.closeOpenTextItem()
		e.openTextItem = e.addItem(map[string]any{"id": newID("rs_"), "type": "reasoning", "summary": []any{}})
		e.emit("response.reasoning_summary_part.added", map[string]any{"item_id": e.openTextItem.item["id"], "output_index": e.openTextItem.outputIndex, "summary_index": 0,
			"part": map[string]any{"type": "summary_text", "text": ""}})
	}
	e.openTextItem.text.WriteString(delta)
	e.emit("response.reasoning_summary_text.delta", map[string]any{"item_id": e.openTextItem.item["id"], "output_index": e.openTextItem.outputIndex, "summary_index": 0, "delta": delta})
}

func (e *responsesEncoder) text(delta string) {
	if e.openTextItem == nil || e.openTextItem.item["type"] != "message" {
		e.closeOpenTextItem()
		e.openTextItem = e.addItem(map[string]any{"id": newID("msg_"), "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}})
		e.emit("response.content_part.added", map[string]any{"item_id": e.openTextItem.item["id"], "output_index": e.openTextItem.outputIndex, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
	}
	e.openTextItem.text.WriteString(delta)
	e.emit("response.output_text.delta", map[string]any{"item_id": e.openTextItem.item["id"], "output_index": e.openTextItem.outputIndex, "content_index": 0, "delta": delta, "logprobs": []any{}})
}

func (e *responsesEncoder) toolCall(chatIndex int, id, name, argumentsDelta string) {
	callItem, ok := e.callItemByChatIndex[chatIndex]
	if !ok {
		e.closeOpenTextItem()
		if e.isCustomTool[name] {
			callItem = e.addItem(map[string]any{"id": newID("ctc_"), "type": "custom_tool_call", "call_id": id, "name": name, "input": "", "status": "in_progress"})
		} else {
			callItem = e.addItem(map[string]any{"id": newID("fc_"), "type": "function_call", "call_id": id, "name": name, "arguments": "", "status": "in_progress"})
		}
		e.callItemByChatIndex[chatIndex] = callItem
	}
	callItem.text.WriteString(argumentsDelta)
	if argumentsDelta != "" && callItem.item["type"] == "function_call" { // a custom call's input is known only once its arguments are whole
		e.emit("response.function_call_arguments.delta", map[string]any{"item_id": callItem.item["id"], "output_index": callItem.outputIndex, "delta": argumentsDelta})
	}
}

func (e *responsesEncoder) closeOpenTextItem() {
	item := e.openTextItem
	if item == nil {
		return
	}
	e.openTextItem = nil
	id, text := item.item["id"], item.text.String()
	if item.item["type"] == "reasoning" {
		part := map[string]any{"type": "summary_text", "text": text}
		e.emit("response.reasoning_summary_text.done", map[string]any{"item_id": id, "output_index": item.outputIndex, "summary_index": 0, "text": text})
		e.emit("response.reasoning_summary_part.done", map[string]any{"item_id": id, "output_index": item.outputIndex, "summary_index": 0, "part": part})
		item.item["summary"] = []any{part}
	} else {
		part := map[string]any{"type": "output_text", "text": text, "annotations": []any{}}
		e.emit("response.output_text.done", map[string]any{"item_id": id, "output_index": item.outputIndex, "content_index": 0, "text": text, "logprobs": []any{}})
		e.emit("response.content_part.done", map[string]any{"item_id": id, "output_index": item.outputIndex, "content_index": 0, "part": part})
		item.item["status"], item.item["content"] = "completed", []any{part}
	}
	e.emit("response.output_item.done", map[string]any{"output_index": item.outputIndex, "item": item.item})
}

func (e *responsesEncoder) finish(finishReason string, usage store.Usage, hasUsage bool) map[string]any {
	e.closeOpenTextItem()
	output := make([]any, 0, len(e.outputItems))
	for _, item := range e.outputItems {
		switch arguments := item.text.String(); item.item["type"] {
		case "function_call":
			e.emit("response.function_call_arguments.done", map[string]any{"item_id": item.item["id"], "output_index": item.outputIndex, "arguments": arguments})
			item.item["arguments"], item.item["status"] = arguments, "completed"
			e.emit("response.output_item.done", map[string]any{"output_index": item.outputIndex, "item": item.item})
		case "custom_tool_call":
			// The arguments are {"input": …}, as the function was declared; any other shape goes as it came.
			input := arguments
			var wrapped map[string]*string
			if json.Unmarshal([]byte(arguments), &wrapped) == nil && wrapped[customToolInputArgument] != nil {
				input = *wrapped[customToolInputArgument]
			}
			e.emit("response.custom_tool_call_input.delta", map[string]any{"item_id": item.item["id"], "output_index": item.outputIndex, "delta": input})
			e.emit("response.custom_tool_call_input.done", map[string]any{"item_id": item.item["id"], "output_index": item.outputIndex, "input": input})
			item.item["input"], item.item["status"] = input, "completed"
			e.emit("response.output_item.done", map[string]any{"output_index": item.outputIndex, "item": item.item})
		}
		output = append(output, item.item)
	}
	e.response["output"], e.response["status"] = output, "completed"
	switch finishReason {
	case "length":
		e.response["status"], e.response["incomplete_details"] = "incomplete", map[string]string{"reason": "max_output_tokens"}
	case "content_filter":
		e.response["status"], e.response["incomplete_details"] = "incomplete", map[string]string{"reason": "content_filter"}
	}
	if hasUsage {
		inputTokens := usage.In + usage.CacheRead + usage.CacheWrite
		e.response["usage"] = map[string]any{
			"input_tokens": inputTokens, "input_tokens_details": map[string]int64{"cached_tokens": usage.CacheRead},
			"output_tokens": usage.Out, "output_tokens_details": map[string]int64{"reasoning_tokens": usage.Reasoning},
			"total_tokens": inputTokens + usage.Out,
		}
	}
	e.emit("response."+e.response["status"].(string), map[string]any{"response": e.response})
	return e.response
}
