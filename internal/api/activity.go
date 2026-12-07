package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/oai"
)

// activity counts the requests passing through Loom to upstreams, for the mark that lights up while Loom
// is at work: in the UI (braid in app.js) and on the tray icon (desktop/mark.go).
type activity struct {
	mu      sync.Mutex
	current activityView
	changed chan struct{} // closed at the next change; nil until someone waits for one
}

type activityView struct {
	Seq      int64 `json:"seq"` // bumped on every change
	Inflight int   `json:"inflight"`
	// Started counts the requests since Loom started: one short enough to come and go between two polls
	// still shows.
	Started int64 `json:"started"`
}

func (a *activity) begin() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.current.Inflight++
	a.current.Started++
	a.signalChange()
}

func (a *activity) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.current.Inflight--
	a.signalChange()
}

// signalChange needs a.mu held.
func (a *activity) signalChange() {
	a.current.Seq++
	if a.changed != nil {
		close(a.changed)
		a.changed = nil
	}
}

func (a *activity) currentAndNextChange() (activityView, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.changed == nil {
		a.changed = make(chan struct{})
	}
	return a.current, a.changed
}

// activityPoll is GET /activity. With wait it long-polls: it answers as soon as the count's seq is not the one
// given, or with the count as it is when wait runs out.
func (s *Server) activityPoll(w http.ResponseWriter, r *http.Request) {
	const noSeqSeen = -1
	query := r.URL.Query()
	seenSeq, ok := intParamOrBadRequest(w, query, "seq", noSeqSeen, noSeqSeen, maxCursor)
	if !ok {
		return
	}
	waitSeconds, ok := intParamOrBadRequest(w, query, "wait", 0, 0, maxLongPollSeconds)
	if !ok {
		return
	}
	deadline := time.After(time.Duration(waitSeconds) * time.Second)
	for {
		current, changed := s.activity.currentAndNextChange()
		if current.Seq != seenSeq || waitSeconds == 0 {
			oai.WriteJSON(w, http.StatusOK, current)
			return
		}
		select {
		case <-changed:
		case <-deadline:
			oai.WriteJSON(w, http.StatusOK, current)
			return
		case <-s.stopping:
			oai.WriteJSON(w, http.StatusOK, current)
			return
		case <-r.Context().Done():
			return
		}
	}
}
