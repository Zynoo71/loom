package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/logos"
	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
	"github.com/Zynoo71/loom/internal/vendors"
)

const (
	defaultCallsLimit  = 50
	maxCallsLimit      = 500
	maxLongPollSeconds = 60
	// The largest id or sequence number a query parameter may carry.
	maxCursor = 1 << 62

	maxJSONBodyBytes = 4 << 20

	// The id of a provider being created on the admin UI, not saved yet.
	unsavedProviderID = "new"
)

type usageView struct {
	In         int64 `json:"in"`
	Out        int64 `json:"out"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Reasoning  int64 `json:"reasoning"`
}

type callView struct {
	ID            int64     `json:"id"`
	Time          time.Time `json:"time"`
	Model         string    `json:"model"`
	Provider      string    `json:"provider"`
	UpstreamModel string    `json:"upstream_model"`
	From          string    `json:"from"`
	To            string    `json:"to"`
	Stream        bool      `json:"stream"`
	Status        int       `json:"status"`
	MS            int64     `json:"ms"`
	TTFBMS        int64     `json:"ttfb_ms"`
	Usage         usageView `json:"usage"`
	Cost          float64   `json:"cost"`
	Currency      string    `json:"currency"`
	Priced        bool      `json:"priced"`
	Notice        string    `json:"notice,omitempty"`
	Error         string    `json:"error,omitempty"`
	KeyEnv        string    `json:"key_env,omitempty"`
	TaskID        string    `json:"task,omitempty"`
	Client        string    `json:"client"`                // store.ClientName of the User-Agent
	ClientLogo    string    `json:"client_logo,omitempty"` // store.ClientLogo of it
	UserAgent     string    `json:"user_agent,omitempty"`
	// Absent when the body was not recorded, or was cleared since.
	RequestBody  *string `json:"req_body,omitempty"`
	ResponseBody *string `json:"resp_body,omitempty"`
}

func callViewWithoutBodies(call store.Call) callView {
	return callView{ID: call.ID, Time: call.Time, Model: call.Model, Provider: call.Provider, UpstreamModel: call.UpstreamModel,
		From: call.CallerProtocol, To: call.UpstreamProtocol, Stream: call.Stream, Status: call.Status,
		MS: call.Duration.Milliseconds(), TTFBMS: call.TTFB.Milliseconds(),
		Usage: usageView{call.Usage.In, call.Usage.Out, call.Usage.CacheRead, call.Usage.CacheWrite, call.Usage.Reasoning},
		Cost:  call.Cost, Currency: call.Currency, Priced: call.Priced, Notice: call.Notice, Error: call.Error, KeyEnv: call.KeyEnv, TaskID: call.TaskID,
		Client: store.ClientName(call.UserAgent), ClientLogo: store.ClientLogo(call.UserAgent), UserAgent: call.UserAgent}
}

func callViewWithBodies(call store.Call) callView {
	view := callViewWithoutBodies(call)
	if call.RequestBody != nil {
		requestBody := string(call.RequestBody)
		view.RequestBody = &requestBody
	}
	if call.ResponseBody != nil {
		responseBody := string(call.ResponseBody)
		view.ResponseBody = &responseBody
	}
	return view
}

// calls is GET /calls: the calls between after and before, newest first. With wait it long-polls: it answers as
// soon as there are calls newer than after, or with an empty list when wait runs out.
func (s *Server) calls(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, ok := intParamOrBadRequest(w, query, "limit", defaultCallsLimit, 1, maxCallsLimit)
	if !ok {
		return
	}
	afterID, ok := intParamOrBadRequest(w, query, "after", 0, 0, maxCursor)
	if !ok {
		return
	}
	beforeID, ok := intParamOrBadRequest(w, query, "before", 0, 0, maxCursor)
	if !ok {
		return
	}
	waitSeconds, ok := intParamOrBadRequest(w, query, "wait", 0, 0, maxLongPollSeconds)
	if !ok {
		return
	}
	ctx := r.Context()
	if newestID, err := s.options.Store.MaxID(ctx); err == nil && afterID > newestID {
		// The records were pruned or the database replaced: start over.
		afterID = 0
	}
	writeNoCalls := func() { oai.WriteJSON(w, http.StatusOK, map[string]any{"calls": []callView{}}) }
	writeFailure := func(err error) {
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "calls_failed", "list calls: "+err.Error())
	}
	deadline := time.After(time.Duration(waitSeconds) * time.Second)
	for {
		// Taken before the query so no insert slips between them.
		changed := s.options.Store.Changed()
		calls, err := s.options.Store.List(ctx, afterID, beforeID, int(limit))
		if err != nil {
			writeFailure(err)
			return
		}
		if len(calls) > 0 || waitSeconds == 0 {
			total, err := s.options.Store.Count(ctx)
			if err != nil {
				writeFailure(err)
				return
			}
			views := make([]callView, 0, len(calls))
			for _, call := range calls {
				views = append(views, callViewWithoutBodies(call))
			}
			oai.WriteJSON(w, http.StatusOK, map[string]any{"calls": views, "total": total})
			return
		}
		select {
		case <-changed:
			// Records are written asynchronously; the insert that woke us is visible by now.
		case <-deadline:
			writeNoCalls()
			return
		case <-s.stopping:
			writeNoCalls()
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) call(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(lastSegment(r), 10, 64)
	if err != nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", "id", "call id must be a number")
		return
	}
	call, found, err := s.options.Store.Get(r.Context(), id)
	switch {
	case err != nil:
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "calls_failed", "get call: "+err.Error())
	case !found:
		oai.WriteError(w, http.StatusNotFound, "not_found_error", "not_found", fmt.Sprintf("no call %d (records are kept 30 days)", id))
	default:
		oai.WriteJSON(w, http.StatusOK, callViewWithBodies(call))
	}
}

// intParamOrBadRequest answers the request itself, and returns false, when the parameter is not valid.
func intParamOrBadRequest(w http.ResponseWriter, query url.Values, name string, defaultValue, lowest, highest int64) (int64, bool) {
	value, err := intParam(query, name, defaultValue, lowest, highest)
	if err != nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", name, err.Error())
		return 0, false
	}
	return value, true
}

func intParam(query url.Values, name string, defaultValue, lowest, highest int64) (int64, error) {
	text := query.Get(name)
	if text == "" {
		return defaultValue, nil
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < lowest || value > highest {
		return 0, fmt.Errorf("%s must be an integer from %d to %d", name, lowest, highest)
	}
	return value, nil
}

func lastSegment(r *http.Request) string {
	path := strings.TrimRight(r.URL.Path, "/")
	return path[strings.LastIndex(path, "/")+1:]
}

type healthView struct {
	ID        string                       `json:"id"`
	Name      string                       `json:"name"`
	Title     string                       `json:"title"` // what the app calls it (vendors.Title)
	Icon      string                       `json:"icon,omitempty"`
	Logo      string                       `json:"logo,omitempty"` // its vendor's tile's logo, whatever its icon (vendors.Logo)
	Protocols []provider.Protocol          `json:"protocols"`
	Serves    []provider.Protocol          `json:"serves"` // what callers can use it over: what it speaks, and responses over chat (Provider.Serves)
	Bases     map[provider.Protocol]string `json:"bases"`  // base URLs (the CLI command for Dreamina)
	Models    int                          `json:"models"`
	Keys      []keyView                    `json:"keys,omitempty"` // in the order they are tried
	// CLIMissing: the provider runs a CLI (Dreamina) that this process cannot find. An app opened from the
	// Finder has only the system PATH, so a command given by name may not be found there.
	CLIMissing bool `json:"cli_missing,omitempty"`
	store.ProviderHealth
}

// keyView never carries the key itself: only its variable, where the value comes from and a hint.
type keyView struct {
	Env  string `json:"env"`
	Note string `json:"note,omitempty"`
	config.KeyInfo
	// The key rests after the upstream refused it, and the next key serves meanwhile.
	IsCooling bool `json:"cooling,omitempty"`
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	healthByProvider, err := s.options.Store.Health(r.Context(), time.Now())
	if err != nil {
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "health_failed", "health: "+err.Error())
		return
	}
	views := []healthView{}
	for _, configured := range s.options.Catalog().Providers {
		views = append(views, s.healthViewOf(configured, healthByProvider[configured.ID]))
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{"providers": views})
}

func (s *Server) healthViewOf(configured *provider.Provider, health store.ProviderHealth) healthView {
	view := healthView{ID: configured.ID, Name: configured.Name, Title: vendors.Title(configured), Icon: configured.Icon,
		Logo: vendors.Logo(configured), Bases: configured.Bases, Models: len(configured.Models), ProviderHealth: health}
	view.Provider = configured.ID
	for _, proto := range provider.Protocols {
		if configured.Speaks(proto) {
			view.Protocols = append(view.Protocols, proto)
		}
		if configured.Serves(proto) {
			view.Serves = append(view.Serves, proto)
		}
	}
	for _, key := range configured.Keys {
		keyStatus := keyView{Env: key.Env, Note: key.Note, IsCooling: upstream.IsKeyCooling(configured, key)}
		if s.options.Config != nil {
			keyStatus.KeyInfo = s.options.Config.KeyInfo(key.Env)
		}
		view.Keys = append(view.Keys, keyStatus)
	}
	if cliCommand := configured.Bases[provider.Dreamina]; cliCommand != "" {
		_, err := exec.LookPath(cliCommand)
		view.CLIMissing = err != nil
	}
	return view
}

// getConfig returns providers.json as written. It never returns a key's value, only where each key variable is set.
func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	providersJSON, version, err := s.options.Config.ProvidersJSON()
	if err != nil {
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "config_failed", "read providers.json: "+err.Error())
		return
	}
	if !json.Valid(providersJSON) {
		// Hand-edited into invalid JSON: the UI shows the error and the text stays on disk.
		providersJSON = []byte("null")
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{
		"version":    version,
		"path":       s.options.Config.ProvidersPath(),
		"config":     json.RawMessage(providersJSON),
		"keys":       s.keyInfoByEnv(providersJSON),
		"presets":    provider.Presets(),
		"tiles":      vendors.Tiles(),
		"kind_words": provider.GuessWords(),
		"icons":      logos.Names,
		"warnings":   s.options.Catalog().Warnings,
	})
}

func (s *Server) keyInfoByEnv(providersJSON []byte) map[string]config.KeyInfo {
	var written struct {
		Providers []struct {
			KeyEnv provider.KeyVars `json:"key_env"`
		} `json:"providers"`
	}
	// Ignored: a file that does not parse names no key variables, and getConfig reports it as invalid.
	_ = json.Unmarshal(providersJSON, &written)
	keyInfoByEnv := map[string]config.KeyInfo{}
	for _, writtenProvider := range written.Providers {
		for _, env := range writtenProvider.KeyEnv.Names() {
			keyInfoByEnv[env] = s.options.Config.KeyInfo(env)
		}
	}
	return keyInfoByEnv
}

// putConfig replaces providers.json. An invalid config writes nothing and answers 400 with every problem; a stale
// version is a 409. With rename {from, to}, a provider's id has changed in config, and once it is saved
// everything else that names the provider follows (renameProvider).
func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version string          `json:"version"`
		Config  json.RawMessage `json:"config"`
		Rename  *struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"rename"`
	}
	if err := decodeBody(r, &body); err != nil {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", err.Error())
		return
	}
	rename := body.Rename
	if rename != nil && !hasProvider(s.options.Catalog(), rename.From) {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", "rename.from", "no provider "+rename.From+" to rename")
		return
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, body.Config, "", "  "); err != nil || len(bytes.TrimSpace(body.Config)) == 0 {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", "config", "config must be the providers.json object")
		return
	}
	indented.WriteByte('\n')
	catalog, err := s.options.Config.Write(body.Version, indented.Bytes())
	var invalid *config.InvalidError
	switch {
	case errors.Is(err, config.ErrConflict):
		oai.WriteError(w, http.StatusConflict, "invalid_request_error", "conflict", err.Error())
	case errors.As(err, &invalid):
		oai.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error":    oai.ErrorBody{Message: "the configuration was not saved: " + strings.Join(invalid.Problems, "; "), Type: "invalid_request_error", Code: "invalid_config"},
			"problems": invalid.Problems,
		})
	case err != nil:
		oai.WriteError(w, http.StatusInternalServerError, "server_error", "config_failed", "write providers.json: "+err.Error())
	case rename != nil && !isRenamedIn(catalog, rename.From, rename.To):
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", "rename",
			"the configuration was saved, but it does not rename "+rename.From+" to "+rename.To)
	default:
		_, version, _ := s.options.Config.ProvidersJSON()
		s.options.Log.Info("configuration saved from the admin UI", "providers", len(catalog.Providers))
		if rename != nil {
			if err := s.renameProvider(r, rename.From, rename.To); err != nil {
				oai.WriteError(w, http.StatusInternalServerError, "server_error", "rename_failed",
					"the configuration was saved, but "+err.Error())
				return
			}
		}
		oai.WriteJSON(w, http.StatusOK, map[string]any{"version": version, "warnings": catalog.Warnings})
	}
}

func hasProvider(catalog *provider.Catalog, id string) bool {
	_, ok := catalog.Provider(id)
	return ok
}

func isRenamedIn(catalog *provider.Catalog, oldID, newID string) bool {
	return hasProvider(catalog, newID) && !hasProvider(catalog, oldID)
}

// renameProvider has everything that names a provider outside providers.json follow its new id: its calls, its
// plan and balance as last read, and the agents using its models. The agents that list Loom's models list them by
// their new names first, so the model each starts with is renamed among them.
func (s *Server) renameProvider(r *http.Request, oldID, newID string) error {
	if err := s.options.Store.RenameProvider(r.Context(), oldID, newID); err != nil {
		return fmt.Errorf("its calls kept the old id: %v", err)
	}
	s.limits.RenameProvider(oldID, newID)
	s.SyncAgents()
	if err := s.agentManager().RenameProvider(oldID, newID, s.loomFor(r)); err != nil {
		return fmt.Errorf("an agent still uses the old names: %v", err)
	}
	s.options.Log.Info("provider renamed", "from", oldID, "to", newID)
	return nil
}

func (s *Server) getKey(w http.ResponseWriter, r *http.Request) {
	name := lastSegment(r)
	if !provider.IsEnvVarName(name) {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_key", fmt.Sprintf("%q is not an environment variable name", name))
		return
	}
	if !s.isConfiguredKey(name) {
		oai.WriteError(w, http.StatusNotFound, "not_found_error", "not_found", name+" is not a configured key")
		return
	}
	value, _ := s.options.Config.LookupEnv(name)
	oai.WriteJSON(w, http.StatusOK, map[string]any{"name": name, "value": value})
}

func (s *Server) isConfiguredKey(name string) bool {
	if s.options.Config.KeyInfo(name).Source == config.KeyDotenv {
		return true
	}
	providersJSON, _, err := s.options.Config.ProvidersJSON()
	if err != nil {
		return false
	}
	_, configured := s.keyInfoByEnv(providersJSON)[name]
	return configured
}

func (s *Server) putKey(w http.ResponseWriter, r *http.Request) {
	name := lastSegment(r)
	var body struct {
		Value *string `json:"value"`
	}
	if err := decodeBody(r, &body); err != nil || body.Value == nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", "value", `body must be {"value": "<key>"}; an empty value removes it`)
		return
	}
	err := s.options.Config.SetKey(name, strings.TrimSpace(*body.Value))
	var fromProcess *config.KeyFromProcessError
	switch {
	case errors.As(err, &fromProcess):
		oai.WriteError(w, http.StatusConflict, "invalid_request_error", "key_from_env", err.Error())
	case err != nil:
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_key", err.Error())
	default:
		// The name only: a key's value is never logged.
		s.options.Log.Info("key updated from the admin UI", "name", name)
		oai.WriteJSON(w, http.StatusOK, map[string]any{"name": name, "key": s.options.Config.KeyInfo(name)})
	}
}

// Unlike upstream keys, Loom's own API key is handed out: callers need it, and only this machine can ask.
func (s *Server) getAPIKey(w http.ResponseWriter, r *http.Request) {
	oai.WriteJSON(w, http.StatusOK, map[string]string{"key": s.apiKey()})
}

func (s *Server) getRecording(w http.ResponseWriter, r *http.Request) {
	oai.WriteJSON(w, http.StatusOK, s.options.Config.Recording())
}

func (s *Server) putRecording(w http.ResponseWriter, r *http.Request) {
	var recording config.Recording
	if err := decodeBody(r, &recording); err != nil {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", err.Error())
		return
	}
	if err := s.options.Config.SetRecording(recording); err != nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", "days", err.Error())
		return
	}
	s.options.Log.Info("recording of bodies updated from the admin UI", "on", recording.On, "days", recording.Days)
	oai.WriteJSON(w, http.StatusOK, recording)
}

func (s *Server) putAPIKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key *string `json:"key"`
	}
	if err := decodeBody(r, &body); err != nil || body.Key == nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", "key", `body must be {"key": "<key>"}; an empty key turns authentication off`)
		return
	}
	key := strings.TrimSpace(*body.Key)
	if key == "" && s.options.IsExposed {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "key_required", "key",
			"Loom listens beyond this machine, so it needs an API key; change LOOM_ADDR to a loopback address before removing it")
		return
	}
	if err := s.options.Config.SetAPIKey(key); err != nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_key", "key", err.Error())
		return
	}
	s.options.Log.Info("API key updated from the admin UI", "set", key != "")
	oai.WriteJSON(w, http.StatusOK, map[string]string{"key": key})
}

type fetchModelsRequest struct {
	Provider string            `json:"provider"`
	Preset   string            `json:"preset"`
	Resource string            `json:"resource"`
	KeyEnv   string            `json:"key_env"`
	Headers  map[string]string `json:"headers"`
	// Bases is keyed by providers.json field (provider.Protocol.BaseURLField); its cli is the Dreamina CLI's command.
	Bases map[string]string `json:"bases"`
}

func (s *Server) fetchModels(w http.ResponseWriter, r *http.Request) {
	var body fetchModelsRequest
	if err := decodeBody(r, &body); err != nil {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", err.Error())
		return
	}
	target, ok := s.providerToFetchFrom(w, body)
	if !ok {
		return
	}
	offered, err := vendors.Of(target).Models(r.Context(), target)
	if errors.Is(err, vendors.ErrNoModels) {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "no_model_list", "provider", err.Error())
		return
	}
	if err != nil {
		oai.WriteError(w, http.StatusBadGateway, "upstream_error", "upstream_failed", err.Error())
		return
	}
	models := []fetchedModel{}
	for _, model := range offered {
		models = append(models, fetchedModel(model))
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{"models": models})
}

// providerToFetchFrom answers the request itself, and returns false, when the body names no provider it can ask.
func (s *Server) providerToFetchFrom(w http.ResponseWriter, body fetchModelsRequest) (*provider.Provider, bool) {
	if body.Provider != "" {
		configured, ok := s.options.Catalog().Provider(body.Provider)
		if !ok {
			oai.WriteParamError(w, http.StatusNotFound, "invalid_request_error", "not_found", "provider", body.Provider+" is not configured")
		}
		return configured, ok
	}
	var unsaved *provider.Provider
	if cliCommand := body.Bases[provider.Dreamina.BaseURLField()]; cliCommand != "" {
		unsaved = &provider.Provider{ID: unsavedProviderID, Bases: map[provider.Protocol]string{provider.Dreamina: cliCommand}}
	} else {
		bases, ok := unsavedProviderBases(w, body)
		if !ok {
			return nil, false
		}
		unsaved = &provider.Provider{ID: unsavedProviderID, Bases: bases, Headers: body.Headers}
		if body.KeyEnv != "" {
			key, _ := s.options.Config.LookupEnv(body.KeyEnv)
			unsaved.Keys = []provider.Key{{Env: body.KeyEnv, Value: key}}
		}
	}
	unsaved.SetVendor(body.Preset)
	return unsaved, true
}

// unsavedProviderBases is the preset's base URLs, its templates filled in with the resource, under the ones given:
// the vendor's list may be on any of its protocols (Anthropic's). It answers the request itself, and returns
// false, when a given base is not usable or none is left.
func unsavedProviderBases(w http.ResponseWriter, body fetchModelsRequest) (map[provider.Protocol]string, bool) {
	bases := provider.Presets()[body.Preset]
	if bases == nil {
		bases = map[provider.Protocol]string{}
	}
	if body.Resource != "" {
		for proto, base := range bases {
			bases[proto] = strings.ReplaceAll(base, provider.ResourcePlaceholder, body.Resource)
		}
	}
	for _, proto := range provider.Protocols {
		givenBase, param := body.Bases[proto.BaseURLField()], "bases."+proto.BaseURLField()
		if givenBase == "" {
			continue
		}
		if !isHTTPURL(givenBase) {
			oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", param, param+" must be an http(s) URL")
			return nil, false
		}
		if provider.IsTemplate(givenBase) {
			oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_param", param,
				"enter your resource, or your own base URL with "+provider.ResourcePlaceholder+" replaced, to fetch its models")
			return nil, false
		}
		bases[proto] = strings.TrimRight(givenBase, "/")
	}
	for proto, base := range bases {
		// A protocol the provider will not speak until its own URL is given.
		if provider.IsTemplate(base) {
			delete(bases, proto)
		}
	}
	if len(bases) == 0 {
		oai.WriteError(w, http.StatusBadRequest, "invalid_request_error", "bad_body",
			"give provider, or for a provider not saved yet its bases or its preset (and resource, when the preset's base URLs are templates)")
		return nil, false
	}
	return bases, true
}

func isHTTPURL(text string) bool {
	parsed, err := url.Parse(text)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

type fetchedModel struct {
	ID       string `json:"id"`
	Upstream string `json:"upstream,omitempty"` // the Dreamina CLI's name for the model
	Kind     string `json:"kind,omitempty"`
}

func decodeBody(r *http.Request, into any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return fmt.Errorf("request body: %v", err)
	}
	return nil
}

// postIcon answers {icon: "icons/<file>"}, the value for the provider's "icon"; providers.json itself is not
// touched.
func (s *Server) postIcon(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Data string `json:"data"`
	}
	err := decodeBody(r, &body)
	var image []byte
	if err == nil {
		image, err = base64.StdEncoding.DecodeString(body.Data)
	}
	if err != nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_body", "data", `body must be {"data": "<the image, base64>"}`)
		return
	}
	icon, err := s.options.Config.SaveIcon(image)
	if err != nil {
		oai.WriteParamError(w, http.StatusBadRequest, "invalid_request_error", "bad_icon", "data", err.Error())
		return
	}
	oai.WriteJSON(w, http.StatusOK, map[string]any{"icon": icon})
}

// An SVG could carry script, so every icon is served sandboxed with nothing allowed to load or run.
func (s *Server) getIcon(w http.ResponseWriter, r *http.Request) {
	path, err := s.options.Config.IconPath(lastSegment(r))
	var image []byte
	if err == nil {
		image, err = os.ReadFile(path)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(path))
	if filepath.Ext(path) == ".svg" {
		contentType = "image/svg+xml"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(image)
}
