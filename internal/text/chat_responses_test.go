package text

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestChatToResponsesKeepsMeaningAndStoresNothing(t *testing.T) {
	var req map[string]json.RawMessage
	json.Unmarshal([]byte(`{
		"model": "az/gpt-5.6-terra", "stream": true, "stream_options": {"include_usage": true}, "store": true,
		"messages": [
			{"role": "developer", "content": "Be brief."},
			{"role": "user", "content": [{"type": "text", "text": "Weather here?"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAA", "detail": "low"}}]},
			{"role": "assistant", "content": "Checking.", "tool_calls": [
				{"id": "c1", "type": "function", "function": {"name": "weather", "arguments": "{\"city\":\"Paris\"}"}}]},
			{"role": "tool", "tool_call_id": "c1", "content": "18C"},
			{"role": "assistant", "content": null, "reasoning_content": "", "tool_calls": [
				{"id": "c2", "type": "function", "function": {"name": "now", "arguments": "{}"}}]},
			{"role": "tool", "tool_call_id": "c2", "content": [{"type": "text", "text": "noon"}]}
		],
		"tools": [{"type": "function", "function": {"name": "weather", "description": "Weather of a city", "parameters": {"type": "object"}, "strict": true}}, {"type": "function", "function": {"name": "now"}}],
		"tool_choice": {"type": "function", "function": {"name": "weather"}}, "parallel_tool_calls": false,
		"max_completion_tokens": 300, "temperature": 1, "user": "u1", "prompt_cache_key": "s1",
		"reasoning_effort": "medium", "response_format": {"type": "json_schema", "json_schema": {"name": "w", "schema": {"type": "object"}, "strict": true}}
	}`), &req)
	got, notices, err := chatToResponses(req, "gpt-5.6-terra")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(notices, ",") != "dropped:store" {
		t.Errorf("notices = %v", notices)
	}
	if s, want := asJSON(got), compact(t, `{
		"input": [
			{"content": "Be brief.", "role": "developer"},
			{"content": [{"text": "Weather here?", "type": "input_text"}, {"detail": "low", "image_url": "data:image/png;base64,AAA", "type": "input_image"}], "role": "user"},
			{"content": "Checking.", "role": "assistant"},
			{"arguments": "{\"city\":\"Paris\"}", "call_id": "c1", "name": "weather", "type": "function_call"},
			{"call_id": "c1", "output": "18C", "type": "function_call_output"},
			{"arguments": "{}", "call_id": "c2", "name": "now", "type": "function_call"},
			{"call_id": "c2", "output": [{"text": "noon", "type": "input_text"}], "type": "function_call_output"}
		],
		"max_output_tokens": 300, "model": "gpt-5.6-terra", "parallel_tool_calls": false, "prompt_cache_key": "s1",
		"reasoning": {"effort": "medium"}, "store": false, "stream": true, "temperature": 1,
		"text": {"format": {"name": "w", "schema": {"type": "object"}, "strict": true, "type": "json_schema"}},
		"tool_choice": {"name": "weather", "type": "function"},
		"tools": [
			{"description": "Weather of a city", "name": "weather", "parameters": {"type": "object"}, "strict": true, "type": "function"},
			{"name": "now", "type": "function"}
		],
		"user": "u1"
	}`); s != want {
		t.Errorf("request:\n got %s\nwant %s", s, want)
	}
}

func TestChatToResponsesRefusesWhatWouldChangeTheReply(t *testing.T) {
	for body, param := range map[string]string{
		`{"messages": [], "stop": "END"}`: "stop",
		`{"messages": [], "n": 2}`:        "n",
		`{"messages": [], "tools": [{"type": "custom", "custom": {"name": "x"}}]}`:                             "tools[0].type",
		`{"messages": [{"role": "user", "content": [{"type": "input_audio", "input_audio": {}}]}]}`:            "messages[0].content[0].type",
		`{"messages": [{"role": "assistant", "content": [{"type": "image_url", "image_url": {"url": "x"}}]}]}`: "messages[0].content[0].type",
		`{"messages": [{"role": "function", "content": "x"}]}`:                                                 "messages[0].role",
	} {
		var req map[string]json.RawMessage
		json.Unmarshal([]byte(body), &req)
		_, _, err := chatToResponses(req, "m")
		if bad, ok := err.(*untranslatable); !ok || bad.param != param {
			t.Errorf("%s: %v, want a refusal of %s", body, err, param)
		}
	}
}

const responsesToolStream = `{"type":"response.created","response":{}}
{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning"}}
{"type":"response.reasoning_summary_text.delta","output_index":0,"delta":"Look it up."}
{"type":"response.output_item.added","output_index":1,"item":{"type":"message"}}
{"type":"response.output_text.delta","output_index":1,"delta":"Checking."}
{"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","call_id":"c1","name":"weather"}}
{"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"city\":"}
{"type":"response.function_call_arguments.delta","output_index":2,"delta":"\"Paris\"}"}
{"type":"response.completed","response":{"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":40},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":8}}}}`

func TestChatWithToolsAndReasoningFallsBackToResponsesAndLearns(t *testing.T) {
	var paths []string
	rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		paths = append(paths, req.URL.Path)
		if req.URL.Path == "/v1/chat/completions" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-real in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'."}}`))
			return
		}
		if req.URL.Path != "/v1/responses" {
			http.Error(w, "wrong path "+req.URL.Path, 404)
			return
		}
		sse(w, strings.Split(responsesToolStream, "\n")...)
	})
	// Works for any OpenAI-compatible relay, even when reasoning_effort is omitted on a default-reasoning model.
	answer := rig.call(`{"model":"up/fast","stream":true,"stream_options":{"include_usage":true},"store":false,
		"messages":[{"role":"user","content":"Weather in Paris?"}],"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object"}}}]}`)
	if answer.Code != 200 {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	if len(paths) != 2 || paths[0] != "/v1/chat/completions" || paths[1] != "/v1/responses" {
		t.Fatalf("first call paths = %v, want [chat, responses]", paths)
	}
	if rig.lastUpstreamBody["store"] != false || rig.lastUpstreamBody["reasoning"] != nil || rig.lastUpstreamBody["stream"] != true {
		t.Errorf("sent: %s", rig.lastUpstreamBody["_raw"])
	}
	out := answer.Body.String()
	for _, s := range []string{`"reasoning_content":"Look it up."`, `"content":"Checking."`,
		`"tool_calls":[{"function":{"arguments":"","name":"weather"},"id":"c1","index":0,"type":"function"}]`,
		`"tool_calls":[{"function":{"arguments":"\"Paris\"}"},"index":0}]`, `"finish_reason":"tool_calls"`,
		`"usage":{"completion_tokens":20,"prompt_tokens":100,`, "data: [DONE]\n\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("stream should contain %s:\n%s", s, out)
		}
	}
	if c := rig.latestCall(); c.UpstreamProtocol != "responses" || !strings.Contains(c.Notice, "up chat refers gpt-real to /responses; sent there") ||
		c.Usage.In != 60 || c.Usage.CacheRead != 40 || c.Usage.Out != 20 || c.Usage.Reasoning != 8 {
		t.Errorf("call: to %s, notice %q, usage %+v", c.UpstreamProtocol, c.Notice, c.Usage)
	}

	// Second call with tools goes straight to /v1/responses without paying another 400.
	paths = nil
	second := rig.call(`{"model":"up/fast","stream":true,"reasoning_effort":"low","messages":[{"role":"user","content":"Paris?"}],` +
		`"tools":[{"type":"function","function":{"name":"weather"}}]}`)
	if second.Code != 200 || len(paths) != 1 || paths[0] != "/v1/responses" || asJSON(rig.lastUpstreamBody["reasoning"]) != `{"effort":"low"}` {
		t.Fatalf("second call: %d paths=%v body=%s", second.Code, paths, rig.lastUpstreamBody["_raw"])
	}
	if c := rig.latestCall(); c.UpstreamProtocol != "responses" || strings.Contains(c.Notice, "refers") {
		t.Errorf("learned call should not repeat referral notice: to %s notice %q", c.UpstreamProtocol, c.Notice)
	}
}

func TestChatOverResponsesGathersOneCompletionAndPlainChatStaysOnChat(t *testing.T) {
	var rig *rig
	rig = newRig(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/chat/completions" {
			if rig.lastUpstreamBody["tools"] != nil &&
				!strings.Contains(fmt.Sprint(rig.lastUpstreamBody["_raw"]), `"tools":[]`) &&
				rig.lastUpstreamBody["reasoning_effort"] != "none" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-5.6-terra in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'."}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(nonStreamReply))
			return
		}
		sse(w, strings.Split(responsesToolStream, "\n")...)
	})
	tools := `"tools":[{"type":"function","function":{"name":"weather"}}]`
	answer := rig.call(`{"model":"az/gpt-5.6-terra","reasoning_effort":"high","messages":[{"role":"user","content":"Paris?"}],` + tools + `}`)
	var got struct {
		Object  string
		Choices []struct {
			Message struct {
				Content          string
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
			FinishReason string `json:"finish_reason"`
		}
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil || answer.Code != 200 || len(got.Choices) != 1 {
		t.Fatalf("%d %s", answer.Code, answer.Body)
	}
	m := got.Choices[0].Message
	if got.Object != "chat.completion" || got.Choices[0].FinishReason != "tool_calls" || m.Content != "Checking." ||
		m.ReasoningContent != "Look it up." || len(m.ToolCalls) != 1 ||
		m.ToolCalls[0].ID != "c1" || m.ToolCalls[0].Function.Arguments != `{"city":"Paris"}` {
		t.Errorf("completion: %s", answer.Body)
	}
	for _, body := range []string{
		`{"model":"az/gpt-5.6-terra","reasoning_effort":"none","messages":[{"role":"user","content":"Paris?"}],` + tools + `}`,
		`{"model":"az/gpt-5.6-terra","reasoning_effort":"high","messages":[{"role":"user","content":"Paris?"}],"tools":[]}`,
		`{"model":"az/gpt-5.6-terra","messages":[{"role":"user","content":"Paris?"}]}`,
	} {
		if w := rig.call(body); w.Code != 200 || rig.lastUpstreamRequest.URL.Path != "/v1/chat/completions" {
			t.Errorf("%s: %d to %s", body, w.Code, rig.lastUpstreamRequest.URL.Path)
		}
	}
}

func TestChatToResponsesFallbackEdgeCases(t *testing.T) {
	t.Run("untranslatable field on remembered model tries chat first and refuses if chat also rejects", func(t *testing.T) {
		var paths []string
		rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
			paths = append(paths, req.URL.Path)
			if req.URL.Path == "/v1/chat/completions" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"message":"Function tools with reasoning_effort are not supported. Use /v1/responses."}}`))
				return
			}
			sse(w, strings.Split(responsesToolStream, "\n")...)
		})
		tools := `"tools":[{"type":"function","function":{"name":"weather"}}]`
		if w := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],` + tools + `}`); w.Code != 200 {
			t.Fatalf("warmup failed: %d %s", w.Code, w.Body)
		}
		paths = nil
		answer := rig.call(`{"model":"up/fast","stop":["END"],"messages":[{"role":"user","content":"hi"}],` + tools + `}`)
		if e := errorOf(t, answer); answer.Code != 400 || e.Code != "untranslatable" || *e.Param != "stop" || !strings.Contains(e.Message, "chat refused") {
			t.Errorf("stop should try chat and fail with untranslatable: %d %+v", answer.Code, e)
		}
		if len(paths) != 1 || paths[0] != "/v1/chat/completions" {
			t.Errorf("paths = %v, want [/v1/chat/completions]", paths)
		}
	})

	t.Run("relay lacking responses returns original chat 400 without looping", func(t *testing.T) {
		var paths []string
		rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
			paths = append(paths, req.URL.Path)
			if req.URL.Path == "/v1/chat/completions" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"message":"Function tools require /v1/responses"}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"message":"Not Found"}}`))
		})
		answer := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`)
		if e := errorOf(t, answer); answer.Code != 400 || !strings.Contains(e.Message, "/responses returned 404") || len(paths) != 2 {
			t.Errorf("got %d %+v paths=%v", answer.Code, e, paths)
		}
	})

	t.Run("remembered model forgets and falls back to chat if responses later returns 404", func(t *testing.T) {
		var paths []string
		responsesGone := false
		rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
			paths = append(paths, req.URL.Path)
			if req.URL.Path == "/v1/chat/completions" && !responsesGone {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"message":"use /v1/responses"}}`))
				return
			}
			if req.URL.Path == "/v1/responses" {
				if responsesGone {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				sse(w, strings.Split(responsesToolStream, "\n")...)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(nonStreamReply))
		})
		if w := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`); w.Code != 200 {
			t.Fatalf("learn failed: %d", w.Code)
		}
		responsesGone = true
		paths = nil
		answer := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`)
		if answer.Code != 200 || len(paths) != 2 || paths[0] != "/v1/responses" || paths[1] != "/v1/chat/completions" {
			t.Fatalf("self-heal failed: %d paths=%v body=%s", answer.Code, paths, answer.Body)
		}
		paths = nil
		if w := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`); w.Code != 200 || len(paths) != 1 || paths[0] != "/v1/chat/completions" {
			t.Errorf("should forget preference: %d paths=%v", w.Code, paths)
		}
	})

	t.Run("responses-only model without tools learns always", func(t *testing.T) {
		var paths []string
		rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
			paths = append(paths, req.URL.Path)
			if req.URL.Path == "/v1/chat/completions" {
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{"error":{"message":"This model is only supported in v1/responses and not in v1/chat/completions."}}`))
				return
			}
			sse(w, strings.Split(responsesToolStream, "\n")...)
		})
		if w := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}]}`); w.Code != 200 || len(paths) != 2 {
			t.Fatalf("first plain call failed: %d paths=%v %s", w.Code, paths, w.Body)
		}
		paths = nil
		if w := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}]}`); w.Code != 200 || len(paths) != 1 || paths[0] != "/v1/responses" {
			t.Errorf("second plain call should go straight to responses: %d paths=%v", w.Code, paths)
		}
	})

	t.Run("broken responses stream during fallback is not memorized", func(t *testing.T) {
		var paths []string
		rig := newRig(t, func(w http.ResponseWriter, req *http.Request) {
			paths = append(paths, req.URL.Path)
			if req.URL.Path == "/v1/chat/completions" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"message":"use /v1/responses"}}`))
				return
			}
			sse(w, `{"type":"error","message":"boom"}`)
		})
		first := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`)
		if first.Code != 502 {
			t.Fatalf("broken fallback stream: %d %s", first.Code, first.Body)
		}
		paths = nil
		second := rig.call(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather"}}]}`)
		if second.Code != 502 || len(paths) != 2 || paths[0] != "/v1/chat/completions" || paths[1] != "/v1/responses" {
			t.Errorf("should not memorize failed fallback: %d paths=%v", second.Code, paths)
		}
	})
}
