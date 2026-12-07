// The CLI reads and changes a running Loom over its admin API, as the admin UI does, so every write goes through
// the gateway's own checks.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/Zynoo71/loom/internal/agent"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/limits"
	"github.com/Zynoo71/loom/internal/media/dreamina"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
	"github.com/Zynoo71/loom/internal/vendors"
)

type Client struct {
	BaseURL string
}

func New(listenAddr string) *Client {
	return &Client{BaseURL: "http://" + DialAddr(listenAddr)}
}

const (
	loopbackHost   = "127.0.0.1"
	requestTimeout = time.Minute
	limitsTimeout  = 75 * time.Second
	testTimeout    = 2*time.Minute + 15*time.Second
	longPollGrace  = 10 * time.Second
)

// DialAddr turns a listen address into one to connect to: an unspecified host (":8488", "0.0.0.0:8488",
// "[::]:8488") means this machine, reached over loopback.
func DialAddr(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return listenAddr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = loopbackHost
	}
	return net.JoinHostPort(host, port)
}

// Error is an error the gateway answered with.
type Error struct {
	Status   int
	Code     string
	Message  string
	Problems []string // an invalid configuration: every problem
}

func (e *Error) Error() string { return e.Message }

var ErrNotRunning = errors.New("not running")

func (c *Client) Do(method, path string, jsonPayload any) ([]byte, error) {
	return c.DoContext(context.Background(), method, path, jsonPayload)
}

func (c *Client) DoContext(ctx context.Context, method, path string, jsonPayload any) ([]byte, error) {
	var body []byte
	var contentType string
	if jsonPayload != nil {
		encoded, err := json.Marshal(jsonPayload)
		if err != nil {
			return nil, err
		}
		body = encoded
		contentType = "application/json"
	}
	return c.doWithTimeout(ctx, requestTimeout, method, path, contentType, body)
}

func (c *Client) DoRawContext(ctx context.Context, method, path, contentType string, body []byte) ([]byte, error) {
	return c.doWithTimeout(ctx, requestTimeout, method, path, contentType, body)
}

func (c *Client) doWithTimeout(ctx context.Context, timeout time.Duration, method, path, contentType string, body []byte) ([]byte, error) {
	var requestBody io.Reader
	if body != nil {
		requestBody = bytes.NewReader(body)
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	request, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, requestBody)
	if err != nil {
		return nil, err
	}
	// Admin writes are guarded against cross-site requests; these headers are how a local client passes.
	request.Header.Set("X-Loom-UI", "1")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := upstream.Client.Do(request)
	if err != nil {
		return nil, c.wrapConnectionError(err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if !isSuccess(response.StatusCode) {
		return nil, gatewayError(method, path, response.StatusCode, responseBody)
	}
	return responseBody, nil
}

func (c *Client) wrapConnectionError(err error) error {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("%w: no Loom at %s; start it with `loom` or `loom serve`", ErrNotRunning, c.BaseURL)
	}
	return err
}

func isSuccess(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

func gatewayError(method, path string, status int, responseBody []byte) *Error {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Problems []string `json:"problems"`
	}
	if json.Unmarshal(responseBody, &envelope) != nil || envelope.Error.Message == "" {
		return &Error{Status: status, Message: fmt.Sprintf("%s %s: HTTP %d", method, path, status)}
	}
	return &Error{Status: status, Code: envelope.Error.Code, Message: envelope.Error.Message, Problems: envelope.Problems}
}

func (c *Client) getJSON(path string, decoded any) error {
	return c.getJSONContext(context.Background(), path, decoded)
}

func (c *Client) getJSONContext(ctx context.Context, path string, decoded any) error {
	responseBody, err := c.DoContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(responseBody, decoded)
}

// Activity counts the requests passing through the gateway to upstreams.
type Activity struct {
	Seq      int64 `json:"seq"` // bumped on every change
	Inflight int   `json:"inflight"`
	Started  int64 `json:"started"` // since the gateway started
}

// Activity long-polls: the gateway answers once its seq is not lastSeenSeq, or after waitSeconds. A negative
// lastSeenSeq answers at once.
func (c *Client) Activity(lastSeenSeq int64, waitSeconds int) (Activity, error) {
	return c.ActivityContext(context.Background(), lastSeenSeq, waitSeconds)
}

func (c *Client) ActivityContext(ctx context.Context, lastSeenSeq int64, waitSeconds int) (Activity, error) {
	path := fmt.Sprintf("/activity?wait=%d", waitSeconds)
	if lastSeenSeq >= 0 {
		path += fmt.Sprintf("&seq=%d", lastSeenSeq)
	}
	timeout := max(requestTimeout, time.Duration(waitSeconds)*time.Second+longPollGrace)
	responseBody, err := c.doWithTimeout(ctx, timeout, http.MethodGet, path, "", nil)
	if err != nil {
		return Activity{}, err
	}
	var activity Activity
	return activity, json.Unmarshal(responseBody, &activity)
}

type InfoAPI struct {
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Kinds    []string `json:"kinds,omitempty"`
	Protocol string   `json:"protocol,omitempty"`
}

type InfoModel struct {
	ID   string   `json:"id"`
	Kind string   `json:"kind"`
	APIs []string `json:"apis"`
}

type Info struct {
	Version string      `json:"version"`
	BaseURL string      `json:"base_url"`
	MCPURL  string      `json:"mcp_url"`
	Auth    bool        `json:"auth"`
	APIs    []InfoAPI   `json:"apis"`
	Models  []InfoModel `json:"models"`
}

func (info Info) MCPURLFor(model InfoModel) string {
	parsed, err := url.Parse(info.MCPURL)
	if info.MCPURL == "" || err != nil || !slices.Contains(model.APIs, parsed.Path) {
		return ""
	}
	return info.MCPURL
}

func (c *Client) Info() (Info, error) {
	return c.InfoContext(context.Background())
}

func (c *Client) InfoContext(ctx context.Context) (Info, error) {
	var info Info
	return info, c.getJSONContext(ctx, "/", &info)
}

type Provider struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Title      string            `json:"title"`
	Protocols  []string          `json:"protocols"`
	Serves     []string          `json:"serves"`
	Bases      map[string]string `json:"bases"`
	ModelCount int               `json:"models"`
	Keys       []Key             `json:"keys"` // in the order they are tried
	CLIMissing bool              `json:"cli_missing"`
	store.ProviderHealth
}

type Key struct {
	Env  string `json:"env"`
	Note string `json:"note"`
	config.KeyInfo
	IsCooling bool `json:"cooling"` // after the upstream refused it; the next key serves meanwhile
}

const (
	healthOK      = "ok"
	healthFailing = "failing"
	healthIdle    = "idle"
	healthNoKey   = "nokey"
	healthNoCLI   = "nocli"
)

// Health tells how a provider is doing the way the admin UI does.
func (p Provider) Health() string {
	switch {
	case p.CLIMissing:
		return healthNoCLI
	case p.needsKeyButHasNoneSet():
		return healthNoKey
	case p.LastOK.IsZero() && p.LastFail.IsZero():
		return healthIdle
	case p.LastFail.After(p.LastOK):
		return healthFailing
	}
	return healthOK
}

func (p Provider) needsKeyButHasNoneSet() bool {
	isSet := func(key Key) bool { return key.Source != config.KeyUnset }
	return len(p.Keys) > 0 && !slices.ContainsFunc(p.Keys, isSet)
}

func (c *Client) Providers() ([]Provider, error) {
	return c.ProvidersContext(context.Background())
}

func (c *Client) ProvidersContext(ctx context.Context) ([]Provider, error) {
	var health struct {
		Providers []Provider `json:"providers"`
	}
	return health.Providers, c.getJSONContext(ctx, "/healthz", &health)
}

func (c *Client) Usage(period string) (store.Report, error) {
	return c.UsageContext(context.Background(), period)
}

func (c *Client) UsageContext(ctx context.Context, period string) (store.Report, error) {
	var report store.Report
	return report, c.getJSONContext(ctx, "/usage?period="+url.QueryEscape(period), &report)
}

// The bodies come only from GET /calls/{id}, not from the list.
type Call struct {
	ID               int64     `json:"id"`
	Time             time.Time `json:"time"`
	Model            string    `json:"model"`
	Provider         string    `json:"provider"`
	UpstreamModel    string    `json:"upstream_model"`
	CallerProtocol   string    `json:"from"`
	UpstreamProtocol string    `json:"to"`
	Stream           bool      `json:"stream"`
	Status           int       `json:"status"`
	MS               int64     `json:"ms"`
	TTFBMS           int64     `json:"ttfb_ms"`
	Usage            struct {
		In         int64 `json:"in"`
		Out        int64 `json:"out"`
		CacheRead  int64 `json:"cache_read"`
		CacheWrite int64 `json:"cache_write"`
		Reasoning  int64 `json:"reasoning"`
	} `json:"usage"`
	Cost         float64 `json:"cost"`
	Currency     string  `json:"currency"`
	Priced       bool    `json:"priced"`
	Notice       string  `json:"notice"`
	Error        string  `json:"error"`
	KeyEnv       string  `json:"key_env"`
	TaskID       string  `json:"task"`
	Client       string  `json:"client"`
	UserAgent    string  `json:"user_agent"`
	RequestBody  *string `json:"req_body"`
	ResponseBody *string `json:"resp_body"`
}

type CallsQuery struct {
	Limit       int
	After       int64
	Before      int64
	WaitSeconds int
}

type CallsPage struct {
	Calls []Call `json:"calls"`
	Total int64  `json:"total"`
}

func (c *Client) Calls(limit int) ([]Call, error) {
	page, _, err := c.ListCalls(context.Background(), CallsQuery{Limit: limit})
	return page.Calls, err
}

func (c *Client) ListCalls(ctx context.Context, query CallsQuery) (CallsPage, []byte, error) {
	params := url.Values{}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.After > 0 {
		params.Set("after", strconv.FormatInt(query.After, 10))
	}
	if query.Before > 0 {
		params.Set("before", strconv.FormatInt(query.Before, 10))
	}
	if query.WaitSeconds > 0 {
		params.Set("wait", strconv.Itoa(query.WaitSeconds))
	}
	path := "/calls"
	if encoded := params.Encode(); encoded != "" {
		path += "?" + encoded
	}
	timeout := max(requestTimeout, time.Duration(query.WaitSeconds)*time.Second+longPollGrace)
	raw, err := c.doWithTimeout(ctx, timeout, http.MethodGet, path, "", nil)
	if err != nil {
		return CallsPage{}, nil, err
	}
	var page CallsPage
	return page, raw, json.Unmarshal(raw, &page)
}

func (c *Client) Call(id int64) (Call, error) {
	var call Call
	return call, c.getJSON("/calls/"+strconv.FormatInt(id, 10), &call)
}

// Config is providers.json as written, and what the admin UI needs to edit it.
type Config struct {
	Version  string                       `json:"version"`
	Path     string                       `json:"path"`
	Config   json.RawMessage              `json:"config"`
	Keys     map[string]config.KeyInfo    `json:"keys"`
	Presets  map[string]map[string]string `json:"presets"` // preset → protocol → base URL (the command for cli)
	Tiles    []vendors.Tile               `json:"tiles"`
	Warnings []string                     `json:"warnings"`
}

func (c *Client) Config() (Config, error) {
	return c.ConfigContext(context.Background())
}

func (c *Client) ConfigContext(ctx context.Context) (Config, error) {
	var readConfig Config
	return readConfig, c.getJSONContext(ctx, "/config", &readConfig)
}

// SaveConfig is refused as a conflict when providers.json is no longer at the version it was read at.
func (c *Client) SaveConfig(versionReadAt string, providersJSON any) error {
	_, err := c.Do(http.MethodPut, "/config", map[string]any{"version": versionReadAt, "config": providersJSON})
	return err
}

func (c *Client) SaveConfigWithRename(versionReadAt string, providersJSON any, fromID, toID string) error {
	_, err := c.Do(http.MethodPut, "/config", map[string]any{
		"version": versionReadAt,
		"config":  providersJSON,
		"rename":  map[string]string{"from": fromID, "to": toID},
	})
	return err
}

// SetKey writes a key variable into .env; an empty value removes it.
func (c *Client) SetKey(name, value string) (config.KeyInfo, error) {
	var written struct {
		Key config.KeyInfo `json:"key"`
	}
	responseBody, err := c.Do(http.MethodPut, "/config/keys/"+url.PathEscape(name), map[string]string{"value": value})
	if err != nil {
		return written.Key, err
	}
	return written.Key, json.Unmarshal(responseBody, &written)
}

// Model is a model an upstream offers: for Dreamina also the CLI's name for it and its kind.
type Model struct {
	ID       string `json:"id"`
	Upstream string `json:"upstream,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// FetchModels asks an upstream for its models. whichProvider is {provider}, or NewProvider.FetchBody.
func (c *Client) FetchModels(whichProvider any) ([]Model, error) {
	var offered struct {
		Models []Model `json:"models"`
	}
	responseBody, err := c.Do(http.MethodPost, "/config/fetch-models", whichProvider)
	if err != nil {
		return nil, err
	}
	return offered.Models, json.Unmarshal(responseBody, &offered)
}

type ProbeResult struct {
	Protocol string `json:"protocol"`
	Model    string `json:"model"`
	Status   int    `json:"status"`
	TookMS   int64  `json:"took_ms"`
	Detail   string `json:"detail"`
}

// TestResult is what testing a provider found; Note says why nothing was tried. A provider that runs the
// Dreamina CLI has its status in CLI instead of results.
type TestResult struct {
	Results []ProbeResult    `json:"results"`
	Note    string           `json:"note,omitempty"`
	CLI     *dreamina.Status `json:"cli,omitempty"`
}

// TestProvider sends one minimal request to the provider, over the first text protocol it speaks, through the gateway.
func (c *Client) TestProvider(id string) (result TestResult, rawResponse []byte, err error) {
	return c.TestProviderContext(context.Background(), id)
}

func (c *Client) TestProviderContext(ctx context.Context, id string) (result TestResult, rawResponse []byte, err error) {
	return c.testProvider(ctx, map[string]any{"provider": id})
}

func (c *Client) TestProviderCached(id string) (result TestResult, rawResponse []byte, err error) {
	return c.TestProviderCachedContext(context.Background(), id)
}

func (c *Client) TestProviderCachedContext(ctx context.Context, id string) (result TestResult, rawResponse []byte, err error) {
	return c.testProvider(ctx, map[string]any{"provider": id, "cached": true})
}

func (c *Client) testProvider(ctx context.Context, payload map[string]any) (result TestResult, rawResponse []byte, err error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return result, nil, err
	}
	rawResponse, err = c.doWithTimeout(ctx, testTimeout, http.MethodPost, "/config/test", "application/json", encoded)
	if err != nil {
		return result, nil, err
	}
	return result, rawResponse, json.Unmarshal(rawResponse, &result)
}

func (c *Client) APIKey() (string, error) {
	var current struct {
		Key string `json:"key"`
	}
	return current.Key, c.getJSON("/config/api-key", &current)
}

// SetAPIKey sets Loom's own API key; "" turns authentication off.
func (c *Client) SetAPIKey(key string) error {
	_, err := c.Do(http.MethodPut, "/config/api-key", map[string]string{"key": key})
	return err
}

type LimitsMode string

const (
	LimitsCached LimitsMode = ""
	LimitsWait   LimitsMode = "wait"
	LimitsFresh  LimitsMode = "fresh"
)

type LimitsReply struct {
	Limits    []limits.Report `json:"limits"`
	Balances  []limits.Report `json:"balances"`
	IsReading bool            `json:"reading"`
}

func (c *Client) Limits(ctx context.Context, mode LimitsMode) (LimitsReply, []byte, error) {
	path := "/limits"
	switch mode {
	case LimitsWait:
		path += "?wait=1"
	case LimitsFresh:
		path += "?fresh=1"
	}
	raw, err := c.doWithTimeout(ctx, limitsTimeout, http.MethodGet, path, "", nil)
	if err != nil {
		return LimitsReply{}, nil, err
	}
	var reply LimitsReply
	return reply, raw, json.Unmarshal(raw, &reply)
}

func (c *Client) PushClaudeLimits(ctx context.Context, payload []byte) error {
	_, err := c.DoRawContext(ctx, http.MethodPost, "/limits/claude-code", "application/json", payload)
	return err
}

type InstalledAgent struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Logo     string `json:"logo"`
	IsHidden bool   `json:"hidden"`
}

func (c *Client) Agents() ([]agent.Status, error) {
	var reply struct {
		Agents []agent.Status `json:"agents"`
	}
	return reply.Agents, c.getJSON("/agents", &reply)
}

func (c *Client) InstalledAgents() ([]InstalledAgent, error) {
	var reply struct {
		Agents []InstalledAgent `json:"agents"`
	}
	return reply.Agents, c.getJSON("/config/agents", &reply)
}

func (c *Client) SetHiddenAgents(hidden []string) ([]InstalledAgent, error) {
	raw, err := c.Do(http.MethodPut, "/config/agents", map[string][]string{"hidden": hidden})
	if err != nil {
		return nil, err
	}
	var reply struct {
		Agents []InstalledAgent `json:"agents"`
	}
	return reply.Agents, json.Unmarshal(raw, &reply)
}

func (c *Client) UseAgent(name string, choice agent.Choice) (agent.Status, error) {
	return c.putAgent(name, choice)
}

func (c *Client) RestoreAgent(name string) (agent.Status, error) {
	return c.putAgent(name, map[string]bool{"restore": true})
}

func (c *Client) ListAgentModels(name string) (agent.Status, error) {
	return c.putAgent(name, map[string]bool{"list": true})
}

func (c *Client) UnlistAgentModels(name string) (agent.Status, error) {
	return c.putAgent(name, map[string]bool{"list": false})
}

func (c *Client) putAgent(name string, payload any) (agent.Status, error) {
	raw, err := c.Do(http.MethodPut, "/agents/"+url.PathEscape(name), payload)
	if err != nil {
		return agent.Status{}, err
	}
	var status agent.Status
	return status, json.Unmarshal(raw, &status)
}

func (c *Client) Recording() (config.Recording, error) {
	var recording config.Recording
	return recording, c.getJSON("/config/recording", &recording)
}

func (c *Client) SetRecording(recording config.Recording) (config.Recording, error) {
	raw, err := c.Do(http.MethodPut, "/config/recording", recording)
	if err != nil {
		return config.Recording{}, err
	}
	var updated config.Recording
	return updated, json.Unmarshal(raw, &updated)
}

func (c *Client) OpenChatStream(ctx context.Context, apiKey, userAgent string, body any) (*http.Response, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/chat/completions", bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if userAgent != "" {
		request.Header.Set("User-Agent", userAgent)
	}
	response, err := upstream.Client.Do(request)
	if err != nil {
		return nil, c.wrapConnectionError(err)
	}
	if !isSuccess(response.StatusCode) {
		defer response.Body.Close()
		responseBody, err := io.ReadAll(response.Body)
		if err != nil {
			return nil, err
		}
		return nil, gatewayError(http.MethodPost, "/v1/chat/completions", response.StatusCode, responseBody)
	}
	return response, nil
}
