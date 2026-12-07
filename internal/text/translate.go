package text

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

// untranslatable is a request field the protocol it is translated to cannot honour. The caller gets a 400 that
// names it: dropping it would silently change what the model is asked for.
type untranslatable struct{ param, why string }

func (e *untranslatable) Error() string { return e.param + ": " + e.why }

func refuse(param, format string, args ...any) error {
	return &untranslatable{param: param, why: fmt.Sprintf(format, args...)}
}

// A nil return means the exchange is over (dispatch).
func (h *Passthrough) sendTranslated(ex *exchange, p *provider.Provider, protocol provider.Protocol, body []byte, notices []string) *http.Response {
	response := h.dispatch(ex, p, protocol, protocol.Endpoint(), body, "text/event-stream")
	if response == nil {
		return nil
	}
	copyResponseHeaders(ex.writer.Header(), response.Header) // request ids; the content type is set by the reply
	for _, notice := range notices {
		ex.tellCaller(notice)
	}
	return response
}

// breakReasonAtEOF is empty for a protocol whose stream may end with no end event: a chat stream may lack its [DONE].
func readStream(ex *exchange, p *provider.Provider, response *http.Response, breakReasonAtEOF string, feedEvent func(data []byte) (isDone bool, breakReason string)) string {
	bodyReader := bufio.NewReaderSize(response.Body, streamBufferBytes)
	firstBytes, _ := bodyReader.Peek(sseSniffBytes)
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") && !looksLikeSSE(firstBytes) {
		return p.ID + " was asked to stream and did not"
	}
	for isFirstLine := true; ; isFirstLine = false {
		line, err := readLine(bodyReader)
		if isFirstLine {
			ex.call.TTFB = time.Since(ex.startedAt)
		}
		if data, ok := sseData(bytes.TrimRight(line, "\r\n")); ok {
			if bytes.Equal(data, doneMarker) {
				return ""
			}
			if isDone, breakReason := feedEvent(data); isDone || breakReason != "" {
				return breakReason
			}
			if ex.isCallerGone() {
				return ""
			}
		}
		if err == io.EOF {
			return breakReasonAtEOF
		}
		if err != nil {
			if ex.hasEnded.Load() {
				return ""
			}
			if ex.request.Context().Err() != nil {
				ex.markCallerGone()
			}
			return fmt.Sprintf("%s: upstream stream broke: %v", p.ID, err)
		}
	}
}

// It reports whether the exchange is over: the reply broke off, or the caller hung up.
func (h *Passthrough) endIfBrokenOff(ex *exchange, sendEvent func([]byte) bool, breakReason string) bool {
	switch {
	case ex.isCallerGone():
		return true
	case breakReason != "" && sendEvent != nil:
		ex.call.Error = breakReason
		sendEvent(h.streamErrorEvent(breakReason))
		return true
	case breakReason != "":
		ex.fail(http.StatusBadGateway, "upstream_error", "stream_broken", breakReason)
		return true
	}
	return false
}

func (ex *exchange) replyJSON(reply any) {
	b, _ := json.Marshal(reply)
	ex.writer.Header().Set("Content-Type", "application/json")
	ex.writer.WriteHeader(http.StatusOK)
	ex.call.Status = http.StatusOK
	if _, err := ex.writer.Write(b); err == nil {
		ex.sentBody.Write(b)
	}
}

// The length OpenAI's own ids have after their prefix, in hex.
const idRandomBytes = 24

func newID(prefix string) string {
	random := make([]byte, idRandomBytes)
	_, _ = rand.Read(random)
	return prefix + hex.EncodeToString(random)
}

func stringOrEmpty(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func isPresent(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }
