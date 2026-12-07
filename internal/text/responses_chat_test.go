package text

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/store"
)

func TestResponsesToChatKeepsMeaningAndNamesWhatItDrops(t *testing.T) {
	var req map[string]json.RawMessage
	json.Unmarshal([]byte(`{
		"model": "chatonly/plain", "stream": true, "instructions": "Be brief.",
		"input": [
			{"role": "developer", "content": "Use metric units."},
			{"role": "user", "content": [{"type": "input_text", "text": "Weather here?"}, {"type": "input_image", "image_url": "data:image/png;base64,AAA", "detail": "low"}]},
			{"type": "reasoning", "id": "rs_1", "summary": []},
			{"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "Checking."}]},
			{"type": "function_call", "call_id": "c1", "name": "weather", "arguments": "{\"city\":\"Paris\"}"},
			{"type": "function_call", "call_id": "c2", "name": "weather", "arguments": "{\"city\":\"Rome\"}"},
			{"type": "function_call_output", "call_id": "c1", "output": "18C"},
			{"type": "function_call_output", "call_id": "c2", "output": [{"type": "input_text", "text": "25C"}]}
		],
		"tools": [{"type": "function", "name": "weather", "parameters": {"type": "object"}, "strict": true}],
		"tool_choice": {"type": "function", "name": "weather"},
		"reasoning": {"effort": "low", "summary": "auto"},
		"text": {"format": {"type": "json_schema", "name": "w", "schema": {"type": "object"}, "strict": true}, "verbosity": "low"},
		"max_output_tokens": 300, "store": true, "include": ["reasoning.encrypted_content"], "metadata": null
	}`), &req)
	chat, notices, err := responsesToChat(req, "plain-up")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := asJSON(chat["messages"]), compact(t, `[
		{"role": "system", "content": "Be brief."},
		{"role": "system", "content": "Use metric units."},
		{"role": "user", "content": [{"type": "text", "text": "Weather here?"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAA", "detail": "low"}}]},
		{"role": "assistant", "content": "Checking.", "tool_calls": [
			{"id": "c1", "type": "function", "function": {"name": "weather", "arguments": "{\"city\":\"Paris\"}"}},
			{"id": "c2", "type": "function", "function": {"name": "weather", "arguments": "{\"city\":\"Rome\"}"}}]},
		{"role": "tool", "tool_call_id": "c1", "content": "18C"},
		{"role": "tool", "tool_call_id": "c2", "content": "25C"}
	]`); got != want {
		t.Errorf("messages:\n got %s\nwant %s", got, want)
	}
	checks := map[string]string{
		"model":            `"plain-up"`,
		"stream_options":   `{"include_usage":true}`,
		"tools":            `[{"function":{"name":"weather","parameters":{"type":"object"},"strict":true},"type":"function"}]`,
		"tool_choice":      `{"function":{"name":"weather"},"type":"function"}`,
		"reasoning_effort": `"low"`,
		"max_tokens":       `300`,
		"response_format":  `{"json_schema":{"name":"w","schema":{"type":"object"},"strict":true},"type":"json_schema"}`,
	}
	for k, want := range checks {
		if got := asJSON(chat[k]); got != want {
			t.Errorf("%s = %s, want %s", k, got, want)
		}
	}
	if want := []string{"dropped:include", "dropped:store", "dropped:text.verbosity", "dropped:input.reasoning"}; !slices.Equal(notices, want) {
		t.Errorf("notices = %v, want %v", notices, want)
	}
}

// The request is as Codex 0.154 sends it (call 1366).
func TestResponsesToChatSendsCodexCustomToolAsFunction(t *testing.T) {
	var req map[string]json.RawMessage
	json.Unmarshal([]byte(`{
		"model": "chatonly/plain", "client_metadata": {"x": "y"},
		"input": [
			{"role": "user", "content": "Fix it."},
			{"type": "custom_tool_call", "call_id": "c1", "name": "apply_patch", "input": "*** Begin Patch\n*** End Patch\n"},
			{"type": "custom_tool_call_output", "call_id": "c1", "output": "Done."}
		],
		"tools": [
			{"type": "function", "name": "exec_command", "parameters": {"type": "object"}},
			{"type": "custom", "name": "apply_patch", "description": "Edit files.", "format": {"type": "grammar", "syntax": "lark", "definition": "start: x"}},
			{"type": "tool_search"}, {"type": "web_search"}
		],
		"tool_choice": "auto"
	}`), &req)
	chat, notices, err := responsesToChat(req, "plain-up")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dropped:client_metadata", "dropped:tools.tool_search", "dropped:tools.web_search"}; !slices.Equal(notices, want) {
		t.Errorf("notices = %v, want %v", notices, want)
	}
	if got, want := asJSON(chat["tools"]), compact(t, `[
		{"type": "function", "function": {"name": "exec_command", "parameters": {"type": "object"}}},
		{"type": "function", "function": {"name": "apply_patch",
			"description": "Edit files.\n\nCall it with the whole input as the string argument \"input\". The input follows this lark grammar:\nstart: x",
			"parameters": {"type": "object", "properties": {"input": {"type": "string"}}, "required": ["input"], "additionalProperties": false}}}
	]`); got != want {
		t.Errorf("tools:\n got %s\nwant %s", got, want)
	}
	if got, want := asJSON(chat["messages"]), compact(t, `[
		{"role": "user", "content": "Fix it."},
		{"role": "assistant", "content": null, "tool_calls": [
			{"id": "c1", "type": "function", "function": {"name": "apply_patch", "arguments": "{\"input\":\"*** Begin Patch\\n*** End Patch\\n\"}"}}]},
		{"role": "tool", "tool_call_id": "c1", "content": "Done."}
	]`); got != want {
		t.Errorf("messages:\n got %s\nwant %s", got, want)
	}
}

func TestCustomToolCallComesBackUnwrapped(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"apply_patch","arguments":"{\"input\":"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"*** Begin Patch\\n\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`[DONE]`)
	})
	answer := rig.callResponses(`{"model":"chatonly/plain","stream":true,"input":"Fix it.","tools":[{"type":"custom","name":"apply_patch"}]}`)
	names, datas := sseEvents(t, answer.Body.String())
	want := []string{"response.created", "response.in_progress", "response.output_item.added",
		"response.custom_tool_call_input.delta", "response.custom_tool_call_input.done", "response.output_item.done", "response.completed"}
	if !slices.Equal(names, want) {
		t.Fatalf("events:\n got %v\nwant %v", names, want)
	}
	if got := asJSON(datas[5]["item"]); !strings.Contains(got, `"type":"custom_tool_call"`) || !strings.Contains(got, `"call_id":"call_1"`) ||
		!strings.Contains(got, `"input":"*** Begin Patch\n"`) || !strings.Contains(got, `"status":"completed"`) {
		t.Errorf("custom call: %s", got)
	}
}

func TestResponsesToChatRefusesWhatWouldChangeTheAnswer(t *testing.T) {
	for field, body := range map[string]string{
		"previous_response_id":     `{"previous_response_id": "resp_1", "input": "hi"}`,
		"tool_choice":              `{"tools": [{"type": "web_search"}], "tool_choice": {"type": "web_search"}, "input": "hi"}`,
		"input[0].content[0].type": `{"input": [{"role": "user", "content": [{"type": "input_file", "file_id": "f"}]}]}`,
		"input[0].content[0]":      `{"input": [{"role": "assistant", "content": [{"type": "input_image", "image_url": "https://x/y.png"}]}]}`,
		"background":               `{"background": true, "input": "hi"}`,
		"seed":                     `{"seed": 1, "input": "hi"}`,
	} {
		var req map[string]json.RawMessage
		json.Unmarshal([]byte(body), &req)
		_, _, err := responsesToChat(req, "m")
		var bad *untranslatable
		if !errors.As(err, &bad) || bad.param != field {
			t.Errorf("%s should be refused: %v", body, err)
		}
	}

	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) { t.Error("the upstream should not be called") })
	answer := rig.callResponses(`{"model":"chatonly/plain","previous_response_id":"resp_1","input":"hi"}`)
	if e := errorOf(t, answer); answer.Code != 400 || e.Code != "untranslatable" || e.Param == nil || *e.Param != "previous_response_id" ||
		!strings.Contains(e.Message, "speaks only chat") {
		t.Errorf("the caller should get a 400 naming the field: %d %+v", answer.Code, e)
	}
}

// The test fails unless each data's type matches its event name and the sequence numbers count up from 0.
func sseEvents(t *testing.T, body string) ([]string, []map[string]any) {
	t.Helper()
	var names []string
	var datas []map[string]any
	for _, block := range strings.Split(strings.TrimSpace(body), "\n\n") {
		name, data, _ := strings.Cut(block, "\ndata: ")
		name = strings.TrimPrefix(name, "event: ")
		var d map[string]any
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			t.Fatalf("bad event %q: %v", block, err)
		}
		if d["type"] != name || d["sequence_number"] != float64(len(names)) {
			t.Errorf("event %d %s: type %v, sequence_number %v", len(names), name, d["type"], d["sequence_number"])
		}
		names = append(names, name)
		datas = append(datas, d)
	}
	return names, datas
}

func TestResponsesViaChatStream(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Think"}}]}`,
			`{"choices":[{"index":0,"delta":{"reasoning_content":"ing."}}]}`,
			`{"choices":[{"index":0,"delta":{"content":"Let me check."}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"weather","arguments":""}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":20},"completion_tokens_details":{"reasoning_tokens":10}}}`,
			`[DONE]`)
	})
	answer := rig.callResponses(`{"model":"chatonly/plain","stream":true,"input":"Weather in Paris?","store":true}`)

	if rig.lastUpstreamRequest.URL.Path != "/v1/chat/completions" || rig.lastUpstreamBody["model"] != "plain" || rig.lastUpstreamBody["stream"] != true {
		t.Errorf("the upstream should get a streaming chat request: %s %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamBody)
	}
	if answer.Header().Get("X-Loom-Notice") != "dropped:store" || answer.Header().Get("Content-Type") != "text/event-stream" {
		t.Errorf("headers: %v", answer.Header())
	}
	names, datas := sseEvents(t, answer.Body.String())
	want := []string{"response.created", "response.in_progress",
		"response.output_item.added", "response.reasoning_summary_part.added", "response.reasoning_summary_text.delta", "response.reasoning_summary_text.delta",
		"response.reasoning_summary_text.done", "response.reasoning_summary_part.done", "response.output_item.done",
		"response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.done", "response.content_part.done", "response.output_item.done",
		"response.output_item.added", "response.function_call_arguments.delta", "response.function_call_arguments.delta", "response.function_call_arguments.done", "response.output_item.done",
		"response.completed"}
	if !slices.Equal(names, want) {
		t.Fatalf("events:\n got %v\nwant %v", names, want)
	}
	final := datas[len(datas)-1]["response"].(map[string]any)
	output := asJSON(final["output"])
	for _, s := range []string{`"type":"reasoning"`, `"text":"Thinking."`, `"text":"Let me check."`, `"call_id":"call_1"`, `"arguments":"{\"city\":\"Paris\"}"`} {
		if !strings.Contains(output, s) {
			t.Errorf("output should contain %s: %s", s, output)
		}
	}
	if final["status"] != "completed" || final["model"] != "chatonly/plain" || asJSON(final["usage"]) !=
		`{"input_tokens":50,"input_tokens_details":{"cached_tokens":20},"output_tokens":30,"output_tokens_details":{"reasoning_tokens":10},"total_tokens":80}` {
		t.Errorf("final response: %s", asJSON(final))
	}
	call := rig.latestCall()
	if call.CallerProtocol != "responses" || call.UpstreamProtocol != "chat" || !call.Stream || call.Status != 200 || call.Notice != "dropped:store" ||
		call.Usage != (store.Usage{In: 30, Out: 30, CacheRead: 20, Reasoning: 10}) {
		t.Errorf("record: %+v", call)
	}
}

func TestInterleavedParallelToolCallsEachGetTheirOwnItem(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"weather","arguments":""}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"c1","type":"function","function":{"name":"weather","arguments":""}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":\"Paris\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"city\":\"Rome\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`[DONE]`)
	})
	answer := rig.callResponses(`{"model":"chatonly/plain","stream":true,"input":"Weather in Paris and Rome?"}`)
	names, datas := sseEvents(t, answer.Body.String())
	want := []string{"response.created", "response.in_progress",
		"response.output_item.added", "response.output_item.added",
		"response.function_call_arguments.delta", "response.function_call_arguments.delta",
		"response.function_call_arguments.done", "response.output_item.done",
		"response.function_call_arguments.done", "response.output_item.done",
		"response.completed"}
	if !slices.Equal(names, want) {
		t.Fatalf("events:\n got %v\nwant %v", names, want)
	}
	if d := datas[5]; d["output_index"] != float64(1) || d["delta"] != `{"city":"Rome"}` {
		t.Errorf("Rome's arguments should go to the second item: %v", d)
	}
	output := asJSON(datas[len(datas)-1]["response"].(map[string]any)["output"])
	for _, s := range []string{`"arguments":"{\"city\":\"Paris\"}","call_id":"c0"`, `"arguments":"{\"city\":\"Rome\"}","call_id":"c1"`} {
		if !strings.Contains(output, s) {
			t.Errorf("output should contain %s: %s", s, output)
		}
	}
}

// Gemini sends each parallel call whole and without an index.
func TestToolCallsWithoutIndexAreSeparateCalls(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"id":"c0","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}},{"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"b\"}"}}]},"finish_reason":"stop"}]}`,
			`[DONE]`)
	})
	answer := rig.callResponses(`{"model":"chatonly/plain","input":"Read a and b"}`)
	var got struct{ Output []map[string]any }
	if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil || len(got.Output) != 2 {
		t.Fatalf("two calls: %d %s", answer.Code, answer.Body)
	}
	if got.Output[0]["call_id"] != "c0" || got.Output[0]["arguments"] != `{"path":"a"}` || got.Output[1]["call_id"] != "c1" || got.Output[1]["arguments"] != `{"path":"b"}` {
		t.Errorf("output: %v", got.Output)
	}
}

func TestResponsesViaChatGathersWholeResponseForNonStreamingCaller(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"Partial ans"},"finish_reason":"length"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3}}`, `[DONE]`)
	})
	answer := rig.callResponses(`{"model":"chatonly/plain","input":"hi","max_output_tokens":3}`)
	var got map[string]any
	if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil || answer.Code != 200 {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if got["object"] != "response" || got["status"] != "incomplete" || asJSON(got["incomplete_details"]) != `{"reason":"max_output_tokens"}` ||
		got["max_output_tokens"] != float64(3) || !strings.Contains(asJSON(got["output"]), `"text":"Partial ans"`) ||
		asJSON(got["usage"]) != `{"input_tokens":5,"input_tokens_details":{"cached_tokens":0},"output_tokens":3,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":8}` {
		t.Errorf("response: %s", answer.Body)
	}
	if rig.lastUpstreamBody["stream"] != true || answer.Header().Get("X-Loom-Notice") != "" {
		t.Errorf("the upstream is always asked to stream; nothing was dropped: %v %v", rig.lastUpstreamBody["stream"], answer.Header())
	}
}

func TestResponsesViaChatStreamBroken(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"par"}}]}`)
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	})
	out := rig.callResponses(`{"model":"chatonly/plain","stream":true,"input":"hi"}`).Body.String()
	if !strings.Contains(out, "event: error\ndata: ") || strings.Contains(out, "response.completed") {
		t.Errorf("a break should end the stream with an error event and no completion:\n%s", out)
	}
	if c := rig.latestCall(); c.Error == "" {
		t.Error("the break should be recorded")
	}
}

func TestResponsesFallsBackToChatWhenUpstreamHasNoResponses(t *testing.T) {
	var paths []string
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		paths = append(paths, req.URL.Path)
		if strings.HasSuffix(req.URL.Path, "/responses") {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"message":"Not Found"}}`))
			return
		}
		sse(w, `{"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`, `[DONE]`)
	})
	answer := rig.callResponses(`{"model":"up/fast","input":"hi"}`)
	if answer.Code != 200 || !strings.Contains(answer.Body.String(), `"text":"hi"`) || len(paths) != 2 || !strings.HasSuffix(paths[1], "/chat/completions") {
		t.Fatalf("%d %s %v", answer.Code, answer.Body, paths)
	}
	if c := rig.latestCall(); c.UpstreamProtocol != "chat" || !strings.Contains(c.Notice, "up has no /responses; translated to chat") {
		t.Errorf("the call: %+v", c)
	}
}

func TestChatIsTranslatedWhenProviderSpeaksOnlyResponses(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/responses" {
			http.Error(w, "wrong path "+req.URL.Path, 404)
			return
		}
		sse(w, `{"type":"response.created","response":{}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"hi"}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":2}}}`)
	})
	answer := rig.call(`{"model":"resonly/r","messages":[{"role":"user","content":"hi"}]}`)
	if answer.Code != 200 || !strings.Contains(answer.Body.String(), `"content":"hi"`) {
		t.Errorf("%d %s", answer.Code, answer.Body)
	}
	if c := rig.latestCall(); c.UpstreamProtocol != "responses" {
		t.Errorf("to = %s, want responses", c.UpstreamProtocol)
	}
}

type callerHangingUpAfterMarker struct {
	*httptest.ResponseRecorder
	marker string
	isGone bool
}

func (h *callerHangingUpAfterMarker) Write(b []byte) (int, error) {
	if h.isGone {
		return 0, errors.New("caller gone")
	}
	h.isGone = strings.Contains(string(b), h.marker)
	return h.ResponseRecorder.Write(b)
}

// Callers often hang up as soon as they have response.completed; that is a finished call, not a 499.
func TestResponsesViaChatCallerHangsUpAtTheEnd(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`, `[DONE]`)
	})
	caller := &callerHangingUpAfterMarker{ResponseRecorder: httptest.NewRecorder(), marker: "response.output_text.done"}
	rig.responses.ServeHTTP(caller, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"chatonly/plain","stream":true,"input":"hi"}`)))
	if c := rig.latestCall(); c.Status != 200 || c.Error != "" {
		t.Errorf("a caller leaving during the closing events should not be a disconnect: %d %q", c.Status, c.Error)
	}
}
