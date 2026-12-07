// Package api is Loom's HTTP entry point: the route table, authentication, the error format and the
// admin endpoints.
package api

import (
	"crypto/subtle"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/limits"
	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/mcp"
	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/text"
)

const (
	baseURLPath = "/v1"
	mcpPath     = "/mcp"
)

type Access int

const (
	// Endpoints for callers: required once Loom has a key (set on the admin UI's Connect page).
	KeyRequired Access = iota
	// Admin endpoints: both the remote address and the Host header must be loopback, whether or not Loom has an
	// API key. Writes (any method but GET) are also guarded against CSRF.
	LocalOnly
)

type Route struct {
	Method string
	Path   string // as documented, e.g. /v1/models
	// Suffix, when set, matches by suffix (with a leading /) so callers whose base URL carries a prefix such
	// as /v1 or /api/v3 all land here; when empty, Path must match exactly. A final "/{name}" segment in
	// either matches any single non-empty path segment.
	Suffix   string
	Access   Access
	Summary  string
	Kinds    []provider.Kind   // the kinds of model the media endpoint serves; a protocol's endpoint serves its protocol's kinds
	Protocol provider.Protocol // what a caller endpoint needs its upstream to speak; empty when any will do
	handle   http.HandlerFunc
}

// kinds is nil for the endpoints every model shares.
func (rt Route) kinds() []provider.Kind {
	if rt.Protocol != "" {
		return rt.Protocol.Kinds()
	}
	return rt.Kinds
}

func (rt Route) canServe(model provider.Entry) bool {
	servedKinds := rt.kinds()
	servesKind := servedKinds == nil || slices.Contains(servedKinds, model.Model.Kind)
	providerSpeaksIt := rt.Protocol == "" || model.Provider.Serves(rt.Protocol)
	return servesKind && providerSpeaksIt
}

func (rt Route) forwardsToUpstream() bool { return rt.kinds() != nil }

func (rt Route) matches(path string) bool {
	pattern, matchesBySuffix := rt.Path, false
	if rt.Suffix != "" {
		pattern, matchesBySuffix = rt.Suffix, true
	}
	if placeholderStart := strings.LastIndex(pattern, "/{"); placeholderStart >= 0 && strings.HasSuffix(pattern, "}") {
		lastSlash := strings.LastIndex(path, "/")
		if lastSlash < 0 || lastSlash == len(path)-1 {
			return false
		}
		pattern, path = pattern[:placeholderStart], path[:lastSlash]
	}
	if matchesBySuffix {
		return strings.HasSuffix(path, pattern)
	}
	return path == pattern
}

func (rt Route) Name() string { return rt.Method + " " + rt.Path }

type Options struct {
	APIKey       func() string // the key callers must present, read on every request; nil or "" means none
	IsExposed    bool          // listening beyond this machine, so Loom must not run without a key
	Catalog      func() *provider.Catalog
	ListPrices   *listprice.Book // list prices for text calls nothing else prices; nil for none
	Config       *config.Store   // reads and writes providers.json and .env for the admin UI
	Store        *store.Store
	Backends     map[provider.Protocol]media.Backend
	MediaDir     string      // where the media tools save what they make, unless a call names a directory
	RecordBodies func() bool // whether calls' bodies are recorded, read on every call; nil for never
	Version      string
	Log          *slog.Logger
}

type Server struct {
	options Options
	routes  []Route
	// POST /config/test calls these directly, so its request is recorded like any call.
	textHandlerByProtocol map[provider.Protocol]*text.Passthrough
	stopping              chan struct{} // closed when the server shuts down, so long polls return at once
	stopOnce              sync.Once
	activity              activity
	limits                limits.Reader
	lastCLIStatuses       cliStatuses
}

// apiKey is "" when callers need none.
func (s *Server) apiKey() string {
	if s.options.APIKey == nil {
		return ""
	}
	return s.options.APIKey()
}

func (s *Server) isAgentHidden(name string) bool {
	return s.options.Config != nil && s.options.Config.IsAgentHidden(name)
}

// A graceful shutdown need not wait for the long polls: use it with http.Server.RegisterOnShutdown.
func (s *Server) EndLongPolls() { s.stopOnce.Do(func() { close(s.stopping) }) }

func New(options Options) *Server {
	s := &Server{options: options, stopping: make(chan struct{})}
	s.limits.IsAgentHidden = s.isAgentHidden
	if options.Config != nil {
		configDir := filepath.Dir(options.Config.ProvidersPath())
		s.limits.Path = filepath.Join(configDir, "limits.json")
		s.lastCLIStatuses.path = filepath.Join(configDir, "dreamina-status.json")
	}
	s.textHandlerByProtocol = map[provider.Protocol]*text.Passthrough{}
	for _, proto := range provider.Protocols {
		if !proto.IsMedia() {
			s.textHandlerByProtocol[proto] = &text.Passthrough{Protocol: proto, Catalog: options.Catalog, ListPrices: options.ListPrices, Store: options.Store, Log: options.Log, RecordBodies: options.RecordBodies}
		}
	}
	chat, responses, anthropic := s.textHandlerByProtocol[provider.Chat], s.textHandlerByProtocol[provider.Responses], s.textHandlerByProtocol[provider.Anthropic]
	systemOne, decisions := s.textHandlerByProtocol[provider.SystemOne], s.textHandlerByProtocol[provider.Decisions]
	mediaTools := &mcp.Server{
		Media:   &media.Handler{Catalog: options.Catalog, Store: options.Store, Backends: options.Backends, Log: options.Log, RecordBodies: options.RecordBodies},
		Catalog: options.Catalog, DefaultOutputDir: options.MediaDir, Version: options.Version, Log: options.Log,
		IsFromThisMachine: func(r *http.Request) bool { return whyNotLocal(r) == "" },
	}
	// Order matters: routes match in order and the first match wins.
	s.routes = []Route{
		{Method: "GET", Path: "/", Access: LocalOnly, Summary: "connection info", handle: s.info},
		{Method: "GET", Path: "/usage", Access: LocalOnly, Summary: "usage summary", handle: s.usage},
		{Method: "GET", Path: "/calls", Access: LocalOnly, Summary: "recent calls (long poll)", handle: s.calls},
		{Method: "GET", Path: "/calls/{id}", Access: LocalOnly, Summary: "one call with bodies", handle: s.call},
		{Method: "GET", Path: "/activity", Access: LocalOnly, Summary: "requests in flight (long poll)", handle: s.activityPoll},
		{Method: "GET", Path: "/healthz", Access: LocalOnly, Summary: "provider health", handle: s.healthz},
		{Method: "GET", Path: "/config", Access: LocalOnly, Summary: "configuration", handle: s.getConfig},
		{Method: "PUT", Path: "/config", Access: LocalOnly, Summary: "save configuration", handle: s.putConfig},
		{Method: "GET", Path: "/config/keys/{name}", Access: LocalOnly, Summary: "read a configured key's value", handle: s.getKey},
		{Method: "PUT", Path: "/config/keys/{name}", Access: LocalOnly, Summary: "set a key in .env", handle: s.putKey},
		{Method: "GET", Path: "/config/api-key", Access: LocalOnly, Summary: "Loom's API key", handle: s.getAPIKey},
		{Method: "PUT", Path: "/config/api-key", Access: LocalOnly, Summary: "set Loom's API key", handle: s.putAPIKey},
		{Method: "GET", Path: "/config/recording", Access: LocalOnly, Summary: "whether calls' bodies are recorded, and for how long", handle: s.getRecording},
		{Method: "PUT", Path: "/config/recording", Access: LocalOnly, Summary: "record calls' bodies or not, and for how long", handle: s.putRecording},
		{Method: "GET", Path: "/config/agents", Access: LocalOnly, Summary: "the coding agents on this machine, and which are hidden", handle: s.getAgentsShown},
		{Method: "PUT", Path: "/config/agents", Access: LocalOnly, Summary: "hide coding agents from Loom", handle: s.putAgentsShown},
		{Method: "POST", Path: "/config/fetch-models", Access: LocalOnly, Summary: "fetch an upstream's model list", handle: s.fetchModels},
		{Method: "POST", Path: "/config/test", Access: LocalOnly, Summary: "test a provider", handle: s.testProvider},
		{Method: "POST", Path: "/config/icons", Access: LocalOnly, Summary: "upload a provider icon", handle: s.postIcon},
		{Method: "GET", Path: "/config/icons/{name}", Access: LocalOnly, Summary: "an uploaded provider icon", handle: s.getIcon},
		{Method: "GET", Path: "/agents", Access: LocalOnly, Summary: "local coding agents", handle: s.agents},
		{Method: "PUT", Path: "/agents/{name}", Access: LocalOnly, Summary: "point an agent at a Loom model", handle: s.putAgent},
		{Method: "GET", Path: "/limits", Access: LocalOnly, Summary: "agents' plan limits", handle: s.getLimits},
		{Method: "POST", Path: "/limits/claude-code", Access: LocalOnly, Summary: "Claude Code's limits, passed on by its statusline", handle: s.postClaudeLimits},
		{Method: "GET", Path: "/v1/models", Suffix: "/models", Access: KeyRequired, Summary: "model list", handle: s.models},
		{Method: "POST", Path: "/v1/chat/completions", Suffix: "/chat/completions", Access: KeyRequired, Summary: "chat (passthrough)", Protocol: provider.Chat, handle: chat.ServeHTTP},
		{Method: "POST", Path: "/v1/responses", Suffix: "/responses", Access: KeyRequired, Summary: "responses (passthrough)", Protocol: provider.Responses, handle: responses.ServeHTTP},
		{Method: "POST", Path: "/v1/messages/count_tokens", Suffix: "/messages/count_tokens", Access: KeyRequired, Summary: "Anthropic token count (relayed)", Protocol: provider.Anthropic, handle: anthropic.CountTokens},
		{Method: "POST", Path: "/v1/messages", Suffix: "/messages", Access: KeyRequired, Summary: "Anthropic messages (passthrough)", Protocol: provider.Anthropic, handle: anthropic.ServeHTTP},
		{Method: "POST", Path: "/v1/systemone", Suffix: "/systemone", Access: KeyRequired, Summary: "decisions in the TypeSafe format (passthrough)", Protocol: provider.SystemOne, handle: systemOne.ServeHTTP},
		{Method: "POST", Path: "/v1/decisions", Suffix: "/decisions", Access: KeyRequired, Summary: "decisions in OpenAI's format (passthrough)", Protocol: provider.Decisions, handle: decisions.ServeHTTP},
		{Method: "POST", Path: mcpPath, Access: KeyRequired, Summary: "image and video tools (MCP over Streamable HTTP)", Kinds: []provider.Kind{provider.KindImage, provider.KindVideo}, handle: s.refusingOtherHostsWithoutKey(mediaTools.ServeHTTP)},
	}
	return s
}

func (s *Server) Routes() []Route { return slices.Clone(s.routes) }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	var allowedMethods []string
	for _, route := range s.routes {
		if !route.matches(path) {
			continue
		}
		if route.Method != r.Method {
			allowedMethods = append(allowedMethods, route.Method)
			continue
		}
		if !s.admit(w, r, route) {
			return
		}
		if route.forwardsToUpstream() {
			s.activity.begin()
			defer s.activity.end()
		}
		route.handle(w, r)
		return
	}
	if len(allowedMethods) > 0 {
		w.Header().Set("Allow", strings.Join(allowedMethods, ", "))
		oai.WriteError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method_not_allowed",
			fmt.Sprintf("%s does not support %s, only %s", r.URL.Path, r.Method, strings.Join(allowedMethods, ", ")))
		return
	}
	var routeNames []string
	for _, route := range s.routes {
		routeNames = append(routeNames, route.Name())
	}
	oai.WriteError(w, http.StatusNotFound, "invalid_request_error", "unknown_path",
		fmt.Sprintf("no such endpoint: %s %s. Supported: %s", r.Method, r.URL.Path, strings.Join(routeNames, ", ")))
}

// admit answers the request itself when it refuses it.
func (s *Server) admit(w http.ResponseWriter, r *http.Request, route Route) bool {
	switch route.Access {
	case LocalOnly:
		return admitLocal(w, r, route)
	case KeyRequired:
		return s.admitWithKey(w, r)
	}
	return true
}

func admitLocal(w http.ResponseWriter, r *http.Request, route Route) bool {
	if reason := whyNotLocal(r); reason != "" {
		oai.WriteError(w, http.StatusForbidden, "permission_error", "local_only",
			route.Path+" is an admin endpoint for this machine only: "+reason)
		return false
	}
	if r.Method == http.MethodGet {
		return true
	}
	if reason := whyCrossSite(r); reason != "" {
		oai.WriteError(w, http.StatusForbidden, "permission_error", "csrf", "refused as a possible cross-site request: "+reason)
		return false
	}
	return true
}

// With no key, the Host check is all that stops a web page from calling the tools through DNS rebinding.
func (s *Server) refusingOtherHostsWithoutKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if reason := whyNotLocal(r); reason != "" && s.apiKey() == "" {
			oai.WriteError(w, http.StatusForbidden, "permission_error", "local_only", "Loom has no API key, so "+mcpPath+" is for this machine only: "+reason)
			return
		}
		next(w, r)
	}
}

func (s *Server) admitWithKey(w http.ResponseWriter, r *http.Request) bool {
	key := s.apiKey()
	if key == "" && s.options.IsExposed {
		// Fail closed: the key was removed from .env by hand while Loom listens beyond this machine.
		oai.WriteError(w, http.StatusUnauthorized, "authentication_error", "no_api_key",
			"Loom listens beyond this machine but has no API key; set one on the Connect page of the admin UI")
		return false
	}
	if key == "" {
		return true
	}
	presentedKey := bearerToken(r)
	if presentedKey == "" {
		presentedKey = r.Header.Get("X-Api-Key")
	}
	if subtle.ConstantTimeCompare([]byte(presentedKey), []byte(key)) != 1 {
		oai.WriteError(w, http.StatusUnauthorized, "authentication_error", "invalid_api_key",
			"wrong key: send Loom's API key (on the Connect page of the admin UI) as Authorization: Bearer <key> or X-Api-Key: <key>")
		return false
	}
	return true
}

// whyNotLocal is "" for a local request. The Host check stops DNS rebinding: a malicious page resolves its own
// domain to 127.0.0.1, so the remote address is loopback but the Host header is its domain.
func whyNotLocal(r *http.Request) string {
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remoteHost = r.RemoteAddr
	}
	if !config.IsLoopbackHost(remoteHost) {
		return "remote address " + remoteHost + " is not loopback"
	}
	requestedHost := r.Host
	if hostWithoutPort, _, err := net.SplitHostPort(requestedHost); err == nil {
		requestedHost = hostWithoutPort
	}
	if !config.IsLoopbackHost(requestedHost) {
		return "Host header " + r.Host + " is neither localhost nor a loopback address"
	}
	return ""
}

// whyCrossSite is "" when a write to an admin endpoint cannot come from another site. A page on another origin can
// make the browser POST to 127.0.0.1 (the remote address and Host both look local), but it cannot add a custom
// header without a CORS preflight, which Loom never allows.
func whyCrossSite(r *http.Request) string {
	if r.Header.Get("X-Loom-UI") != "1" {
		return "the X-Loom-UI: 1 header is missing"
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return "Origin " + origin + " is not http://" + r.Host
	}
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		return "Content-Type must be application/json"
	}
	return ""
}

func bearerToken(r *http.Request) string {
	const scheme = "Bearer "
	authorization := r.Header.Get("Authorization")
	if len(authorization) > len(scheme) && strings.EqualFold(authorization[:len(scheme)], scheme) {
		return strings.TrimSpace(authorization[len(scheme):])
	}
	return ""
}
