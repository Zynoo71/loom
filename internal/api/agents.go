package api

import (
	"io"
	"net/http"
	"path/filepath"
	"slices"

	"github.com/Zynoo71/loom/internal/agent"
	"github.com/Zynoo71/loom/internal/agent/known"
	"github.com/Zynoo71/loom/internal/limits"
	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
)

const maxStatuslineBytes = 1 << 20

// agentManager keeps what it saves (agents.json, agent-backups/) next to providers.json.
func (s *Server) agentManager() agent.Manager {
	return agent.Manager{ConfigDir: filepath.Dir(s.options.Config.ProvidersPath())}
}

// loomFor is what an agent needs to reach this Loom, at the address the request reached it.
func (s *Server) loomFor(r *http.Request) agent.Loom {
	return agent.Loom{BaseURL: "http://" + r.Host, APIKey: s.apiKey()}
}

func (s *Server) agents(w http.ResponseWriter, r *http.Request) {
	statuses, err := s.agentManager().List(s.loomFor(r))
	if err != nil {
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "agents_failed", "read the agents' settings: "+err.Error())
		return
	}
	statuses = slices.DeleteFunc(statuses, func(status agent.Status) bool { return s.isAgentHidden(status.Name) })
	oai.WriteJSON(w, http.StatusOK, map[string]any{"agents": statuses})
}

type installedAgent struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Logo   string `json:"logo"`
	Hidden bool   `json:"hidden"`
}

func (s *Server) getAgentsShown(w http.ResponseWriter, r *http.Request) {
	installed := []installedAgent{}
	for _, knownAgent := range known.Agents {
		if knownAgent.Installed() || s.isAgentHidden(knownAgent.Name) {
			installed = append(installed, installedAgent{Name: knownAgent.Name, Title: knownAgent.Title, Logo: knownAgent.Logo, Hidden: s.isAgentHidden(knownAgent.Name)})
		}
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{"agents": installed})
}

func (s *Server) putAgentsShown(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Hidden []string `json:"hidden"`
	}
	if err := decodeBody(r, &body); err != nil {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", err.Error())
		return
	}
	for _, name := range body.Hidden {
		if _, ok := known.Named(name); !ok {
			oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", "hidden", "no coding agent "+name)
			return
		}
	}
	if err := s.options.Config.SetHiddenAgents(body.Hidden); err != nil {
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "write_failed", err.Error())
		return
	}
	s.options.Log.Info("agents hidden updated from the admin UI", "hidden", body.Hidden)
	s.getAgentsShown(w, r)
}

func textModelsServedOver(proto provider.Protocol, catalog *provider.Catalog) []agent.Model {
	var models []agent.Model
	for _, entry := range append(catalog.Entries(), catalog.AliasEntries()...) {
		if entry.Model.Kind == provider.KindText && entry.Provider.Serves(proto) {
			models = append(models, agent.Model{ID: entry.Name, Upstream: entry.Model.Upstream})
		}
	}
	return models
}

// SyncAgents lists Loom's models anew in the agents that list them (pi, Grok), at the address each has. Call it
// when the configuration took effect again: models were added or taken away, or the key changed.
func (s *Server) SyncAgents() {
	loom := agent.Loom{APIKey: s.apiKey(), Models: textModelsServedOver(provider.Chat, s.options.Catalog())}
	if err := s.agentManager().Sync(loom); err != nil {
		s.options.Log.Warn("could not list Loom's models in an agent again", "err", err)
	}
}

// putAgent switches an agent: {model, aliases} points it at Loom, {restore: true} puts back what it had before.
// An agent that lists Loom's models (pi, Grok) takes {list: true} or {list: false} instead.
func (s *Server) putAgent(w http.ResponseWriter, r *http.Request) {
	manager := s.agentManager()
	name := lastSegment(r)
	target, ok := manager.Find(name)
	if !ok {
		oai.WriteError(w, http.StatusNotFound, "invalid_request_error", "not_found", "no agent "+name+" on this machine")
		return
	}
	var body struct {
		agent.Choice
		Restore bool  `json:"restore"`
		List    *bool `json:"list"`
	}
	if err := decodeBody(r, &body); err != nil || target.ListsLoomModels != (body.List != nil) {
		expectedBody := `{"model": "<provider/model>", "aliases": {…}} or {"restore": true}`
		if target.ListsLoomModels {
			expectedBody = `{"list": true} or {"list": false}`
		}
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", "", target.Title+": body must be "+expectedBody)
		return
	}
	loom := s.loomFor(r)
	var status agent.Status
	var err error
	switch {
	case body.List != nil:
		loom.Models = textModelsServedOver(target.Protocol, s.options.Catalog())
		if *body.List {
			status, err = manager.ListLoomModels(name, loom)
		} else {
			status, err = manager.UnlistLoomModels(name)
		}
	case body.Restore:
		status, err = manager.Restore(name, loom)
	default:
		for slot := range body.Choice.Aliases {
			if !slices.Contains(target.AliasSlots, slot) {
				oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", "aliases."+slot,
					target.Title+" has no alias slot "+slot)
				return
			}
		}
		if field, model, ok := s.firstUnusableModel(target, body.Choice); ok {
			oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "unknown_model", field,
				model+" is not one of Loom's text models that "+target.Title+" can use ("+string(target.Protocol)+")")
			return
		}
		status, err = manager.Use(name, loom, body.Choice)
	}
	if err != nil {
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "agent_failed", target.Title+": "+err.Error())
		return
	}
	s.options.Log.Info("agent switched from the admin UI", "agent", name, "model", status.Model, "loom", status.ThroughLoom, "listed", status.ListedModelCount)
	oai.WriteJSON(w, http.StatusOK, status)
}

// firstUnusableModel returns the body field that chose the model, too. An alias slot may be left empty; the main
// model may not.
func (s *Server) firstUnusableModel(target agent.Info, choice agent.Choice) (string, string, bool) {
	isUsable := map[string]bool{}
	for _, usable := range textModelsServedOver(target.Protocol, s.options.Catalog()) {
		isUsable[usable.ID] = true
	}
	const mainModelField = "model"
	chosenByField := map[string]string{mainModelField: choice.Model}
	for _, slot := range target.AliasSlots {
		chosenByField["aliases."+slot] = choice.Aliases[slot]
	}
	for field, model := range chosenByField {
		isRequired := field == mainModelField
		if (model != "" || isRequired) && !isUsable[model] {
			return field, model, true
		}
	}
	return "", "", false
}

// getLimits reports the plan limits of the agents signed in to an official subscription, and of the providers on
// a plan whose key reads its limits (Kimi Code, the GLM Coding Plan), and apart from them the balances of the
// providers whose key reads one (DeepSeek, OpenRouter, Kimi's API). It answers at once with what was read last,
// reading again in the background when that is five minutes old; ?wait=1 answers once that read has ended,
// ?fresh=1 reads again now (at most once a minute) and answers after.
func (s *Server) getLimits(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	mode := limits.ShowLastReading
	switch {
	case query.Get("fresh") == "1":
		mode = limits.ForceFreshReading
	case query.Get("wait") == "1":
		mode = limits.WaitForReading
	}
	reports, reading := s.limits.Read(r.Context(), s.options.Catalog(), mode)
	plans, balances := []limits.Report{}, []limits.Report{}
	for _, report := range reports {
		if report.Kind == limits.KindBalance {
			balances = append(balances, report)
		} else {
			plans = append(plans, report)
		}
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{"limits": plans, "balances": balances, "reading": reading})
}

// postClaudeLimits takes Claude Code's statusline input, which carries its limits: the statusline command
// passes on what it was handed, as it was handed it.
func (s *Server) postClaudeLimits(w http.ResponseWriter, r *http.Request) {
	statuslineInput, err := io.ReadAll(io.LimitReader(r.Body, maxStatuslineBytes))
	if err == nil {
		err = s.limits.TakeClaudeStatusline(statuslineInput)
	}
	if err != nil {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_statusline", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
