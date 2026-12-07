package text

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Zynoo71/loom/internal/store"
)

func TestChatToMessagesKeepsMeaningAndAddsPromptCaching(t *testing.T) {
	var req map[string]json.RawMessage
	json.Unmarshal([]byte(`{
		"model": "claude/sonnet", "stream": true, "stream_options": {"include_usage": true}, "store": false,
		"messages": [
			{"role": "system", "content": "Be brief."},
			{"role": "user", "content": [{"type": "text", "text": "Weather here?"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAA"}}, {"type": "image_url", "image_url": {"url": "https://x.test/a.jpg"}}]},
			{"role": "assistant", "content": "Checking.", "tool_calls": [
				{"id": "c1", "type": "function", "function": {"name": "weather", "arguments": "{\"city\":\"Paris\"}"}},
				{"id": "c2", "type": "function", "function": {"name": "now", "arguments": ""}}]},
			{"role": "tool", "tool_call_id": "c1", "content": "18C"},
			{"role": "tool", "tool_call_id": "c2", "content": [{"type": "text", "text": "noon"}]},
			{"role": "developer", "content": [{"type": "text", "text": "Use metric units."}]},
			{"role": "user", "content": "And tomorrow?"},
			{"role": "assistant", "content": ""}
		],
		"tools": [{"type": "function", "function": {"name": "weather", "description": "Weather of a city", "parameters": {"type": "object"}}}, {"type": "function", "function": {"name": "now"}}],
		"tool_choice": "required", "parallel_tool_calls": false,
		"max_completion_tokens": 300, "temperature": 0.5, "top_p": 1, "stop": "END", "user": "u1",
		"reasoning_effort": "minimal", "response_format": {"type": "json_schema", "json_schema": {"name": "w", "schema": {"type": "object"}}}
	}`), &req)
	got, notices, err := chatToMessages(req, "sonnet-up")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(notices, ",") != "dropped:temperature,dropped:top_p" {
		t.Errorf("notices = %v", notices)
	}
	if s, want := asJSON(got), compact(t, `{
		"model": "sonnet-up", "stream": true, "max_tokens": 300, "stop_sequences": ["END"],
		"output_config": {"effort": "low", "format": {"type": "json_schema", "schema": {"type": "object"}}},
		"cache_control": {"type": "ephemeral"},
		"system": "Be brief.\nUse metric units.",
		"messages": [
			{"role": "user", "content": [
				{"type": "text", "text": "Weather here?"},
				{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "AAA"}},
				{"type": "image", "source": {"type": "url", "url": "https://x.test/a.jpg"}}]},
			{"role": "assistant", "content": [
				{"type": "text", "text": "Checking."},
				{"type": "tool_use", "id": "c1", "name": "weather", "input": {"city": "Paris"}},
				{"type": "tool_use", "id": "c2", "name": "now", "input": {}}]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "c1", "content": [{"type": "text", "text": "18C"}]},
				{"type": "tool_result", "tool_use_id": "c2", "content": [{"type": "text", "text": "noon"}]},
				{"type": "text", "text": "And tomorrow?"}]}
		],
		"tools": [{"name": "weather", "description": "Weather of a city", "input_schema": {"type": "object"}}, {"name": "now", "input_schema": {"type": "object"}}],
		"tool_choice": {"type": "any", "disable_parallel_tool_use": true}
	}`); s != want {
		t.Errorf("request:\n got %s\nwant %s", s, want)
	}
}

func TestChatToMessagesRefuses(t *testing.T) {
	for body, param := range map[string]string{
		`{"messages": [{"role": "user", "content": [{"type": "input_audio", "input_audio": {}}]}]}`:                           "messages[0].content[0].type",
		`{"messages": [{"role": "assistant", "tool_calls": [{"id": "c", "function": {"name": "f", "arguments": "{oops"}}]}]}`: "messages[0].tool_calls[0].function.arguments",
		`{"messages": [{"role": "user", "content": "hi"}], "tools": [{"type": "custom", "custom": {"name": "f"}}]}`:           "tools[0].type",
		`{"messages": [{"role": "user", "content": "hi"}], "tool_choice": {"type": "allowed_tools"}}`:                         "tool_choice",
		`{"messages": [{"role": "function", "content": "hi"}]}`:                                                               "messages[0].role",
		`{"messages": [{"role": "user", "content": "hi"}], "response_format": {"type": "json_object"}}`:                       "response_format.type",
	} {
		var req map[string]json.RawMessage
		json.Unmarshal([]byte(body), &req)
		_, _, err := chatToMessages(req, "m")
		if u, ok := err.(*untranslatable); !ok || u.param != param {
			t.Errorf("%s: got %v, want a refusal of %s", body, err, param)
		}
	}
}

// A Messages stream as Anthropic sends it: thinking (omitted), text, a tool call whose input arrives in parts, and
// usage split between message_start and message_delta.
var messagesStream = []string{
	`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":5,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"EosnC"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"ping"}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Let me check."}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"weather","input":{}}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"Paris\"}"}}`,
	`{"type":"content_block_stop","index":2}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":30}}`,
	`{"type":"message_stop"}`,
}

// The test fails unless the stream ends with [DONE].
func chatChunks(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	blocks := strings.Split(strings.TrimSpace(body), "\n\n")
	if blocks[len(blocks)-1] != "data: [DONE]" {
		t.Fatalf("the stream should end with [DONE]: %q", body)
	}
	for _, b := range blocks[:len(blocks)-1] {
		var c map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(b, "data: ")), &c); err != nil {
			t.Fatalf("bad chunk %q: %v", b, err)
		}
		out = append(out, c)
	}
	return out
}

func TestChatOverMessagesStreamsBackAsChatChunksWithCacheCounts(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) { sse(w, messagesStream...) })
	answer := rig.call(`{"model":"claude/sonnet","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"Weather in Paris?"}]}`)

	if rig.lastUpstreamRequest.URL.Path != "/anthropic/v1/messages" || rig.lastUpstreamRequest.Header.Get("X-Api-Key") != "k-up" || rig.lastUpstreamRequest.Header.Get("Anthropic-Version") == "" {
		t.Errorf("the upstream should get a Messages request: %s %v", rig.lastUpstreamRequest.URL.Path, rig.lastUpstreamRequest.Header)
	}
	if rig.lastUpstreamBody["model"] != "sonnet" || rig.lastUpstreamBody["stream"] != true || asJSON(rig.lastUpstreamBody["cache_control"]) != `{"type":"ephemeral"}` {
		t.Errorf("sent: %v", rig.lastUpstreamBody["_raw"])
	}
	var deltas []string
	chunks := chatChunks(t, answer.Body.String())
	for _, c := range chunks[:len(chunks)-1] {
		deltas = append(deltas, asJSON(c["choices"]))
	}
	want := []string{
		`[{"delta":{"content":"Let me check.","role":"assistant"},"finish_reason":null,"index":0}]`,
		`[{"delta":{"tool_calls":[{"function":{"arguments":"","name":"weather"},"id":"toolu_1","index":0,"type":"function"}]},"finish_reason":null,"index":0}]`,
		`[{"delta":{"tool_calls":[{"function":{"arguments":"{\"city\":"},"index":0}]},"finish_reason":null,"index":0}]`,
		`[{"delta":{"tool_calls":[{"function":{"arguments":"\"Paris\"}"},"index":0}]},"finish_reason":null,"index":0}]`,
		`[{"delta":{},"finish_reason":"tool_calls","index":0}]`,
	}
	if !slices.Equal(deltas, want) {
		t.Errorf("chunks:\n got %v\nwant %v", deltas, want)
	}
	last := chunks[len(chunks)-1]
	if asJSON(last["choices"]) != `[]` || asJSON(last["usage"]) !=
		`{"completion_tokens":30,"prompt_tokens":115,"prompt_tokens_details":{"cache_write_tokens":5,"cached_tokens":100},"total_tokens":145}` {
		t.Errorf("the usage chunk the caller asked for: %v", last)
	}
	if chunks[0]["object"] != "chat.completion.chunk" || chunks[0]["model"] != "claude/sonnet" {
		t.Errorf("chunk: %v", chunks[0])
	}
	call := rig.latestCall()
	if call.CallerProtocol != "chat" || call.UpstreamProtocol != "anthropic" || !call.Stream || call.Status != 200 ||
		call.Usage != (store.Usage{In: 10, Out: 30, CacheRead: 100, CacheWrite: 5}) {
		t.Errorf("record: %+v", call)
	}
}

func TestChatOverMessagesGathersOneCompletionForNonStreamingCaller(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"type":"message_start","message":{"usage":{"input_tokens":5,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Partial "}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ans"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":3}}`,
			`{"type":"message_stop"}`)
	})
	answer := rig.call(`{"model":"claude/sonnet","max_tokens":3,"messages":[{"role":"user","content":"hi"}]}`)
	var got map[string]any
	if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil || answer.Code != 200 {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if got["object"] != "chat.completion" || asJSON(got["choices"]) != `[{"finish_reason":"length","index":0,"message":{"content":"Partial ans","role":"assistant"}}]` ||
		asJSON(got["usage"]) != `{"completion_tokens":3,"prompt_tokens":5,"prompt_tokens_details":{"cache_write_tokens":0,"cached_tokens":0},"total_tokens":8}` {
		t.Errorf("completion: %s", answer.Body)
	}
	if rig.lastUpstreamBody["stream"] != true || rig.lastUpstreamBody["max_tokens"] != float64(3) {
		t.Errorf("the upstream is always asked to stream: %v", rig.lastUpstreamBody["_raw"])
	}

	answer = rig.call(`{"model":"claude/sonnet","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	for _, c := range chatChunks(t, answer.Body.String()) {
		if c["usage"] != nil {
			t.Errorf("no usage chunk was asked for: %v", c)
		}
	}
}

func TestChatOverMessagesAnswersErrorsInChatShape(t *testing.T) {
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too large"}}`))
	})
	answer := rig.call(`{"model":"claude/sonnet","messages":[{"role":"user","content":"hi"}]}`)
	if e := errorOf(t, answer); answer.Code != 400 || e.Message != "claude: max_tokens: too large" {
		t.Errorf("%d %+v", answer.Code, e)
	}

	rig.reply = func(w http.ResponseWriter, req *http.Request) {
		sse(w, `{"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
			`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
	}
	answer = rig.call(`{"model":"claude/sonnet","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if body := answer.Body.String(); !strings.Contains(body, `"content":"Hel"`) || !strings.Contains(body, `claude: Overloaded`) || strings.Contains(body, "[DONE]") {
		t.Errorf("stream: %s", body)
	}
	if c := rig.latestCall(); c.Error != "claude: Overloaded" {
		t.Errorf("record: %+v", c)
	}

	answer = rig.call(`{"model":"claude/sonnet","messages":[{"role":"user","content":[{"type":"input_audio"}]}]}`)
	if e := errorOf(t, answer); answer.Code != 400 || e.Param == nil || *e.Param != "messages[0].content[0].type" {
		t.Errorf("%d %+v", answer.Code, e)
	}
}
