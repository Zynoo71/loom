// The connection pool lives in http.Transport and is keyed by proxy + scheme + host, so one Transport
// serves every upstream and only one is built. Nothing outside this file may create a Transport or a
// Client (the constraint test in cmd/loom checks).
package upstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
)

var UserAgent = "loom/dev"

const defaultAnthropicVersion = "2023-06-01"

var transport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          64,
	MaxIdleConnsPerHost:   8,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: time.Second,
	// Non-streaming requests get headers only after generation finishes; reasoning models can take minutes.
	ResponseHeaderTimeout: 10 * time.Minute,
}

// Client has no overall timeout because streams can run long; the request context cancels instead.
var Client = &http.Client{Transport: transport}

type KeyMissingError struct{ Provider, KeyEnv string }

func (e *KeyMissingError) Error() string {
	return fmt.Sprintf("%s: key variable %s is not set; put it in .env or the environment and it takes effect within 3 seconds", e.Provider, e.KeyEnv)
}

func NewRequest(ctx context.Context, p *provider.Provider, protocol provider.Protocol, method, path string, body io.Reader) (*http.Request, error) {
	key, found := PickKey(p, nil)
	if !found {
		return nil, &KeyMissingError{Provider: p.ID, KeyEnv: strings.Join(p.KeyEnvs(), ", ")}
	}
	return NewRequestWithKey(ctx, p, key, protocol, method, path, body)
}

// For a caller that switches keys when one is refused. A zero key sends no auth.
func NewRequestWithKey(ctx context.Context, p *provider.Provider, key provider.Key, protocol provider.Protocol, method, path string, body io.Reader) (*http.Request, error) {
	baseURL, speaksProtocol := p.Bases[protocol]
	if !speaksProtocol {
		return nil, fmt.Errorf("%s does not speak %s", p.ID, protocol)
	}
	request, err := http.NewRequestWithContext(ctx, method, baseURL+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("User-Agent", UserAgent)
	if key.Value != "" {
		request.Header.Set("Authorization", "Bearer "+key.Value)
	}
	if protocol == provider.Anthropic {
		// Anthropic's own header; the compatible upstreams take either, and a caller's version replaces this one.
		if key.Value != "" {
			request.Header.Set("X-Api-Key", key.Value)
		}
		request.Header.Set("Anthropic-Version", defaultAnthropicVersion)
	}
	// Provider headers go last so they can override the ones above when needed.
	for name, value := range p.Headers {
		request.Header.Set(name, value)
	}
	return request, nil
}

type BlockedError struct{ Addr netip.Addr }

func (e *BlockedError) Error() string {
	return fmt.Sprintf("refusing to connect to non-public address %s: media URLs must point to the public internet", e.Addr)
}

var (
	thisNetwork          = netip.MustParsePrefix("0.0.0.0/8")
	carrierGradeNAT      = netip.MustParsePrefix("100.64.0.0/10")
	reservedAndBroadcast = netip.MustParsePrefix("240.0.0.0/4")
)

// Addresses off the public internet are refused so callers cannot use Loom to reach the local network.
// 198.18.0.0/15 is deliberately allowed: fake-IP DNS setups (as on this machine) resolve public names into it.
func IsPublicAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsValid() || address.IsLoopback() || address.IsUnspecified() || address.IsPrivate() ||
		address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsInterfaceLocalMulticast() ||
		address.IsMulticast() {
		return false
	}
	return !thisNetwork.Contains(address) && !carrierGradeNAT.Contains(address) && !reservedAndBroadcast.Contains(address)
}

// NewFetchClient builds the client for caller-supplied URLs. The check runs at dial time on the real IP,
// so it also covers every redirect hop and DNS rebinding. It ignores proxy settings on purpose: through a
// proxy the dialer would only ever see the proxy's address.
func NewFetchClient(allow func(netip.Addr) bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, dialAddress string, _ syscall.RawConn) error {
			dialed, err := netip.ParseAddrPort(dialAddress)
			if err != nil {
				return fmt.Errorf("cannot parse dial address %s", dialAddress)
			}
			if !allow(dialed.Addr()) {
				return &BlockedError{Addr: dialed.Addr().Unmap()}
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 5 * time.Minute,
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			TLSHandshakeTimeout: 15 * time.Second,
			IdleConnTimeout:     90 * time.Second,
		},
	}
}

// PublicFetchClient is for caller-supplied URLs.
var PublicFetchClient = NewFetchClient(IsPublicAddress)

func IsBlocked(err error) (*BlockedError, bool) {
	var blocked *BlockedError
	return blocked, errors.As(err, &blocked)
}
