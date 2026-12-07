package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/media/dreamina"
	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

const (
	probeTimeout = 2 * time.Minute
	// Anthropic requires max_tokens; this leaves room for a model that thinks first.
	probeMaxTokens      = 1024
	maxProbeDetailBytes = 200

	probePrompt              = "Reply with just: ok"
	probeDecisionText        = "The sky is blue."
	probeDecisionQuestion    = "Does the text say what colour the sky is?"
	probeDecisionName        = "ok"
	probabilityOfYesAsDetail = "yes: %.3f"

	cliStatusFileMode = 0o644
)

type probeResult struct {
	Protocol provider.Protocol `json:"protocol"`
	Model    string            `json:"model"`
	Status   int               `json:"status"`
	TookMS   int64             `json:"took_ms"`
	Detail   string            `json:"detail"` // the reply, or why it failed
}

// testProvider sends one minimal request to a provider: an answer shows its key and address work. The request goes
// through Loom's own handlers, so it is recorded like any call and the provider's health follows. Media models are
// not tried: each would pay for an image.
// A provider that runs the Dreamina CLI (or {cli}, for one not saved yet) gets the CLI's status instead, which
// costs no credits.
func (s *Server) testProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		CLI      string `json:"cli"`
		Cached   bool   `json:"cached"`
	}
	if err := decodeBody(r, &body); err != nil {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", err.Error())
		return
	}
	var target *provider.Provider
	cliCommand := body.CLI
	if cliCommand == "" {
		var ok bool
		if target, ok = s.options.Catalog().Provider(body.Provider); !ok {
			oai.WriteParamError(w, http.StatusNotFound, "invalid_request_error", "not_found", "provider", body.Provider+" is not configured")
			return
		}
		cliCommand = target.Bases[provider.Dreamina]
	}
	if cliCommand != "" {
		if body.Cached {
			s.writeLastCLIStatus(w, cliCommand)
		} else {
			s.writeFreshCLIStatus(w, r, cliCommand)
		}
		return
	}
	kind, model := provider.KindText, firstModelOfKind(target, provider.KindText)
	if model == "" {
		kind, model = provider.KindDecision, firstModelOfKind(target, provider.KindDecision)
	}
	results := []probeResult{}
	if model == "" {
		oai.WriteJSON(w, http.StatusOK, map[string]any{"results": results,
			"note": target.ID + " has no text or decision models; media models are not tested, since each try pays for an image"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	defer cancel()
	for _, proto := range provider.Protocols {
		if slices.Contains(proto.Kinds(), kind) && target.Speaks(proto) {
			results = append(results, s.probe(ctx, proto, model))
			break
		}
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{"results": results})
}

// writeLastCLIStatus answers at once, with no status when none was checked yet, for a page to show while it checks
// again.
func (s *Server) writeLastCLIStatus(w http.ResponseWriter, cliCommand string) {
	answer := map[string]any{"results": []probeResult{}}
	if status, ok := s.lastCLIStatuses.get(cliCommand); ok {
		answer["cli"] = status
	}
	oai.WriteJSON(w, http.StatusOK, answer)
}

func (s *Server) writeFreshCLIStatus(w http.ResponseWriter, r *http.Request, cliCommand string) {
	status := s.lastCLIStatuses.put(cliCommand, dreamina.CheckStatus(r.Context(), cliCommand))
	oai.WriteJSON(w, http.StatusOK, map[string]any{"results": []probeResult{}, "cli": status})
}

func firstModelOfKind(configured *provider.Provider, kind provider.Kind) string {
	for _, model := range configured.Models {
		if model.Kind == kind {
			return configured.ID + "/" + model.ID
		}
	}
	return ""
}

// probe asks a decision model one yes or no question, and its detail is the probability of yes.
func (s *Server) probe(ctx context.Context, proto provider.Protocol, model string) probeResult {
	path, requestFields := probeRequest(proto, model)
	requestBody, _ := json.Marshal(requestFields)
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(requestBody))
	request.Header.Set("Content-Type", "application/json")
	// Loom's own User-Agent marks the call as Loom's test (store.ClientName).
	request.Header.Set("User-Agent", upstream.UserAgent)
	response := &capturedResponse{header: http.Header{}, status: http.StatusOK}
	start := time.Now()
	s.textHandlerByProtocol[proto].ServeHTTP(response, request)
	return probeResult{Protocol: proto, Model: model, Status: response.status, TookMS: time.Since(start).Milliseconds(),
		Detail: clipProbeDetail(replyTextOrError(proto, response))}
}

// probeRequest does not cap the output length on chat: some models accept only max_tokens and others only
// max_completion_tokens, and picking the wrong one fails the probe.
func probeRequest(proto provider.Protocol, model string) (path string, fields map[string]any) {
	messages := []map[string]string{{"role": "user", "content": probePrompt}}
	switch proto {
	case provider.Chat:
		return "/v1/chat/completions", map[string]any{"model": model, "messages": messages}
	case provider.Anthropic:
		return "/v1/messages", map[string]any{"model": model, "max_tokens": probeMaxTokens, "messages": messages}
	case provider.SystemOne:
		return "/v1/systemone", map[string]any{"model": model, "state": probeDecisionText,
			"questions": map[string]any{probeDecisionName: map[string]string{"type": "noul", "instructions": probeDecisionQuestion}}}
	case provider.Decisions:
		return "/v1/decisions", map[string]any{"model": model, "input": probeDecisionText,
			"questions": []map[string]string{{"type": "predicate", "name": probeDecisionName, "instructions": probeDecisionQuestion}}}
	}
	return "/v1/responses", map[string]any{"model": model, "input": probePrompt}
}

func replyTextOrError(proto provider.Protocol, response *capturedResponse) string {
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"` // anthropic
		Answers json.RawMessage `json:"answers"` // decisions
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	// Ignored: whatever does not parse stays empty, and the detail with it.
	_ = json.Unmarshal(response.body.Bytes(), &reply)
	var detail string
	switch {
	case response.status != http.StatusOK:
		detail = reply.Error.Message
	case len(reply.Choices) > 0:
		detail = reply.Choices[0].Message.Content
	case proto == provider.SystemOne:
		var answers struct {
			OK struct {
				Noul *float64 `json:"noul"`
			} `json:"ok"`
		}
		if json.Unmarshal(reply.Answers, &answers) == nil && answers.OK.Noul != nil {
			detail = fmt.Sprintf(probabilityOfYesAsDetail, *answers.OK.Noul)
		}
	case proto == provider.Decisions:
		var answers []struct {
			Probability *float64 `json:"probability"`
		}
		if json.Unmarshal(reply.Answers, &answers) == nil && len(answers) == 1 && answers[0].Probability != nil {
			detail = fmt.Sprintf(probabilityOfYesAsDetail, *answers[0].Probability)
		}
	case proto == provider.Anthropic:
		for _, block := range reply.Content {
			// Thinking blocks are not the reply.
			if block.Type == "text" {
				detail += block.Text
			}
		}
	default:
		for _, item := range reply.Output {
			// Reasoning items carry text too.
			if item.Type != "message" {
				continue
			}
			for _, part := range item.Content {
				detail += part.Text
			}
		}
	}
	return detail
}

func clipProbeDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	if len(detail) > maxProbeDetailBytes {
		return detail[:maxProbeDetailBytes] + "…"
	}
	return detail
}

type capturedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capturedResponse) Header() http.Header            { return c.header }
func (c *capturedResponse) WriteHeader(status int)         { c.status = status }
func (c *capturedResponse) Write(body []byte) (int, error) { return c.body.Write(body) }

// cliStatuses keeps the last status of each Dreamina CLI command, in memory and in a file next to
// providers.json, so the admin UI shows it at once, even after a restart, and checks again behind it.
type cliStatuses struct {
	path          string // dreamina-status.json; "" keeps them in memory only
	mu            sync.Mutex
	isLoaded      bool
	lastByCommand map[string]cliStatus
}

type cliStatus struct {
	dreamina.Status
	Checked time.Time `json:"checked_at"`
}

func (c *cliStatuses) get(command string) (cliStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadOnce()
	status, ok := c.lastByCommand[command]
	return status, ok
}

func (c *cliStatuses) put(command string, status dreamina.Status) cliStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadOnce()
	c.lastByCommand[command] = cliStatus{status, time.Now()}
	if c.path != "" {
		if fileContent, err := json.MarshalIndent(c.lastByCommand, "", "  "); err == nil {
			// Ignored: the status is still kept in memory, only lost at the next restart.
			_ = config.WriteAtomic(c.path, append(fileContent, '\n'), cliStatusFileMode)
		}
	}
	return c.lastByCommand[command]
}

// loadOnce needs c.mu held.
func (c *cliStatuses) loadOnce() {
	if c.isLoaded {
		return
	}
	c.isLoaded, c.lastByCommand = true, map[string]cliStatus{}
	if fileContent, err := os.ReadFile(c.path); c.path != "" && err == nil {
		// Ignored: what does not parse is left out, and the next check writes the file anew.
		_ = json.Unmarshal(fileContent, &c.lastByCommand)
	}
}
