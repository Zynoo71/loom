package api

import (
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zynoo71/loom/internal/store"
)

var update = flag.Bool("update", false, "write the app's fixtures (macos/Tests/Fixtures) again")

// fixtures are the answers the app decodes with Swift types of its own, each kept in macos/Tests/Fixtures under its
// name for the app's tests to decode.
var fixtures = map[string]string{
	"info":          "/",
	"healthz":       "/healthz",
	"usage":         "/usage?period=7d",
	"calls":         "/calls?limit=50",
	"call":          "/calls/1",
	"config":        "/config",
	"agents":        "/agents",
	"config-agents": "/config/agents",
	"recording":     "/config/recording",
}

// The app's types are written by hand to match the gateway's answers. Each answer's shape (its fields and their
// types) must match the fixture the app's tests decode: a field added, renamed or retyped here fails until the
// fixtures are written again (go test ./internal/api -run AppFixtures -update), and then the app's tests until its
// types follow.
func TestAppFixtures(t *testing.T) {
	dir := t.TempDir()
	providersPath := filepath.Join(dir, "providers.json")
	os.WriteFile(providersPath, []byte(`{
	  "providers": [
	    {"id": "relay", "name": "Relay", "chat": "https://relay.example.com/v1", "anthropic": "https://relay.example.com",
	     "key_env": ["RELAY_KEY", {"env": "RELAY_KEY_2", "note": "backup"}], "models": ["flash", {"id": "fast", "upstream": "flash-2"}]},
	    {"id": "ts", "systemone": "https://ts.example.com", "key_env": "TS_KEY", "models": ["jev-1"]},
	    {"id": "dm", "cli": "no-such-dreamina-cli", "models": [{"id": "v", "kind": "video"}]}
	  ],
	  "aliases": {"quick": {"models": ["relay/flash", "relay/fast"]}},
	  "prices": {"relay/flash": {"unit": "mtok", "in": 2, "out": 8, "currency": "CNY"}}
	}`), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("RELAY_KEY=sk-relay-0123456789\n"), 0o600)
	for _, env := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(env, t.TempDir()) // every agent is here, and set up as new
	}
	configStore, db := openConfigAndDB(t, providersPath)
	now := time.Now()
	db.Insert(t.Context(), store.Call{Time: now, Model: "relay/flash", Provider: "relay", UpstreamModel: "flash", CallerProtocol: "chat", UpstreamProtocol: "chat",
		Stream: true, Status: 200, Duration: time.Second, TTFB: 300 * time.Millisecond, Usage: store.Usage{In: 100, Out: 20, CacheRead: 50, CacheWrite: 10},
		Cost: 0.0004, Currency: "CNY", Priced: true, KeyEnv: "RELAY_KEY", UserAgent: "claude-cli/2.1.0 (external, cli)", Notice: "dropped:temperature"})
	db.Insert(t.Context(), store.Call{Time: now, Model: "quick", Provider: "relay", UpstreamModel: "flash-2", CallerProtocol: "responses", UpstreamProtocol: "chat",
		Status: 502, Duration: 2 * time.Second, Error: "relay: upstream stream broke", UserAgent: ""})
	db.PutDirect(t.Context(), "codex", "/sessions/a.jsonl", "1", []store.Direct{{Key: "a", Time: now, Model: "gpt-6", Calls: 1,
		Usage: store.Usage{In: 1000, Out: 200}}})
	s := New(Options{APIKey: configStore.APIKey, Catalog: configStore.Catalog, Config: configStore, Store: db, Version: "test", Log: discardLog})

	for name, path := range fixtures {
		w := do(s, req{path: path})
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
			continue
		}
		got := strings.ReplaceAll(w.Body.String(), dir, "/tmp/loom")
		file := filepath.Join("..", "..", "macos", "Tests", "Fixtures", name+".json")
		if *update {
			var answer any
			json.Unmarshal([]byte(got), &answer)
			indented, _ := json.MarshalIndent(answer, "", "  ")
			os.MkdirAll(filepath.Dir(file), 0o755)
			if err := os.WriteFile(file, append(indented, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		kept, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: no fixture; write them with go test ./internal/api -run AppFixtures -update", name)
			continue
		}
		if currentShape, keptShape := shapeOf(t, []byte(got)), shapeOf(t, kept); !reflect.DeepEqual(currentShape, keptShape) {
			currentJSON, _ := json.MarshalIndent(currentShape, "", "  ")
			keptJSON, _ := json.MarshalIndent(keptShape, "", "  ")
			t.Errorf("GET %s changed shape; write the fixtures again (go test ./internal/api -run AppFixtures -update) and have "+
				"the app's types follow (swift test --package-path macos).\nnow:\n%s\nfixture:\n%s", path, currentJSON, keptJSON)
		}
	}
}

// shapeOf is a JSON value's shape: an object's fields with theirs, an array's elements' shapes together, and each
// value's type.
func shapeOf(t *testing.T, jsonText []byte) any {
	var value any
	if err := json.Unmarshal(jsonText, &value); err != nil {
		t.Fatal(err)
	}
	return shape(value)
}

func shape(value any) any {
	switch value := value.(type) {
	case map[string]any:
		fieldShapes := map[string]any{}
		for field, fieldValue := range value {
			fieldShapes[field] = shape(fieldValue)
		}
		return fieldShapes
	case []any:
		var elementShape any
		for _, element := range value {
			elementShape = mergeShapes(elementShape, shape(element))
		}
		return []any{elementShape}
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "bool"
	}
	return "null"
}

// mergeShapes is the shape of two elements of one array: an object has the fields of either.
func mergeShapes(a, b any) any {
	fieldsA, isObjectA := a.(map[string]any)
	fieldsB, isObjectB := b.(map[string]any)
	switch {
	case a == nil:
		return b
	case isObjectA && isObjectB:
		merged := map[string]any{}
		for field, fieldShape := range fieldsA {
			merged[field] = fieldShape
		}
		for field, fieldShape := range fieldsB {
			merged[field] = mergeShapes(merged[field], fieldShape)
		}
		return merged
	case reflect.DeepEqual(a, b):
		return a
	}
	return "mixed"
}
