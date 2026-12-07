package direct

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/store"
)

// planAgentByPiProvider are the providers in pi and omp that call the coding agents' own subscription plans. Calls
// through Loom have provider "loom", and so are left out.
var planAgentByPiProvider = map[string]known.Agent{
	"anthropic":          known.ClaudeCode,
	"openai-codex":       known.Codex,
	"xai-oauth":          known.Grok,
	"google-antigravity": known.Antigravity,
}

func piFiles(dir string) ([]string, error) {
	return filesNamed(filepath.Join(dir, "sessions"), "*.jsonl")
}

// readPi reads a pi or omp session's answers on one of the coding agents' plans: each assistant message tells its
// provider, model and usage (input less its cached parts, output with its reasoning, which pi calls reasoning and
// omp reasoningTokens). An answer aborted before any tokens are used has an empty usage.
func readPi(path string) ([]store.Direct, error) {
	session := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	var rows []store.Direct
	err := forEachLine(path, func(line []byte) {
		if !bytes.Contains(line, []byte(`"usage"`)) {
			return
		}
		var entry struct {
			Type      string    `json:"type"`
			ID        string    `json:"id"`
			Timestamp time.Time `json:"timestamp"`
			Message   struct {
				Role     string `json:"role"`
				Provider string `json:"provider"`
				Model    string `json:"model"`
				Usage    *struct {
					Input           int64 `json:"input"`
					Output          int64 `json:"output"`
					CacheRead       int64 `json:"cacheRead"`
					CacheWrite      int64 `json:"cacheWrite"`
					Reasoning       int64 `json:"reasoning"`
					ReasoningTokens int64 `json:"reasoningTokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		message := &entry.Message
		if json.Unmarshal(line, &entry) != nil || entry.Type != "message" || message.Role != "assistant" || message.Usage == nil || entry.ID == "" {
			return
		}
		planAgent, isOnPlan := planAgentByPiProvider[message.Provider]
		if !isOnPlan {
			return
		}
		usage := store.Usage{In: message.Usage.Input, Out: message.Usage.Output, CacheRead: message.Usage.CacheRead,
			CacheWrite: message.Usage.CacheWrite, Reasoning: max(message.Usage.Reasoning, message.Usage.ReasoningTokens)}
		if usage == (store.Usage{}) {
			return
		}
		rows = append(rows, store.Direct{Source: planAgent.Name, Key: session + ":" + entry.ID, Time: entry.Timestamp, Model: message.Model,
			Calls: 1, Usage: usage})
	})
	return rows, err
}
