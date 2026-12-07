package direct

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/store"
)

// claudeFiles are Claude Code's transcripts, a session's and its subagents'.
func claudeFiles(dir string) ([]string, error) {
	return filesNamed(filepath.Join(dir, "projects"), "*.jsonl")
}

// readClaude reads a transcript's answers. Each line of an assistant message carries the message's usage, and a
// message streamed in several blocks has a line each, so its id keys it and the fullest line stands (the one with
// the most output). Only Claude's models count: through Loom, the answers are the upstream's models (DeepSeek's,
// Kimi's). One through Loom to Anthropic's own API is not told apart, and counts here too.
func readClaude(path string) ([]store.Direct, error) {
	var rows []store.Direct
	rowIndexByMessageID := map[string]int{}
	err := forEachLine(path, func(line []byte) {
		if !bytes.Contains(line, []byte(`"usage"`)) {
			return
		}
		var entry struct {
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Message   struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Usage *struct {
					Input       int64 `json:"input_tokens"`
					Output      int64 `json:"output_tokens"`
					CacheRead   int64 `json:"cache_read_input_tokens"`
					CacheCreate int64 `json:"cache_creation_input_tokens"`
					Details     struct {
						Thinking int64 `json:"thinking_tokens"`
					} `json:"output_tokens_details"`
					Cache struct {
						Hour int64 `json:"ephemeral_1h_input_tokens"`
					} `json:"cache_creation"`
				} `json:"usage"`
			} `json:"message"`
		}
		message := &entry.Message
		if json.Unmarshal(line, &entry) != nil || entry.Type != "assistant" || message.Usage == nil || message.ID == "" ||
			!strings.HasPrefix(message.Model, "claude-") {
			return
		}
		usage := message.Usage
		row := store.Direct{Key: message.ID, Time: entry.Timestamp, Model: message.Model, Calls: 1, Usage: store.Usage{
			In: usage.Input, Out: usage.Output, CacheRead: usage.CacheRead, CacheWrite: usage.CacheCreate,
			Reasoning: usage.Details.Thinking}, HourCacheWriteTokens: usage.Cache.Hour}
		rowIndex, isLaterBlock := rowIndexByMessageID[message.ID]
		if !isLaterBlock {
			rowIndexByMessageID[message.ID] = len(rows)
			rows = append(rows, row)
			return
		}
		if row.Usage.Out >= rows[rowIndex].Usage.Out {
			answerBeganAt := rows[rowIndex].Time
			row.Time = answerBeganAt
			rows[rowIndex] = row
		}
	})
	return rows, err
}

const lineReadBufferBytes = 1 << 20

// forEachLine reads with ReadBytes, not a Scanner: a transcript's line holds whole tool results, of any length.
func forEachLine(path string, handleLine func(line []byte)) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, lineReadBufferBytes)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			handleLine(line)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
