package vendors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

// openAICompatible is a vendor that does nothing its own way: OpenAI's API, and only it. Every vendor starts
// from it, and a provider of no known vendor (a relay, a host of its own) is one.
type openAICompatible struct{}

// ErrNoModels: the provider has no model list to fetch, so its models are entered by hand. The error a vendor
// returns is one (errors.Is) whose text says why.
var ErrNoModels = errors.New("no model list")

type noModelsBecause string

func (e noModelsBecause) Error() string      { return string(e) }
func (noModelsBecause) Is(target error) bool { return target == ErrNoModels }

const (
	modelListTimeout            = 15 * time.Second
	maxModelListBytes           = 8 << 20
	maxSystemOneModelListBytes  = 1 << 20
	maxQuotedUpstreamErrorBytes = 300
)

func (openAICompatible) Models(ctx context.Context, p *provider.Provider) ([]Model, error) {
	for _, protocol := range []provider.Protocol{provider.Chat, provider.Responses, provider.Images} {
		if p.Speaks(protocol) {
			request, err := upstream.NewRequest(ctx, p, protocol, http.MethodGet, "/models", nil)
			if err != nil {
				return nil, err
			}
			return listModels(request)
		}
	}
	if p.Speaks(provider.SystemOne) {
		return listSystemOneModels(ctx, p)
	}
	return nil, noModelsBecause("it speaks no OpenAI-compatible protocol, so it has no model list to fetch; enter model ids by hand")
}

func (openAICompatible) Balance(*provider.Provider) BalanceReader { return nil }

func (openAICompatible) Plan(*provider.Provider) PlanReader { return nil }

// Without a catalog of its own, listprice looks a model up among the makers' (MakerCatalogs).
func (openAICompatible) Catalog(*provider.Provider) (string, map[string]string) { return "", nil }

func (openAICompatible) MakesOwnModels() bool { return false }

func (openAICompatible) ResellsOtherMakers() bool { return false }

// listModels reads {"data": [{"id": …}]}, as OpenAI and Anthropic both answer. The list says nothing of kinds, so
// each is guessed from the name.
func listModels(request *http.Request) ([]Model, error) {
	ctx, cancel := context.WithTimeout(request.Context(), modelListTimeout)
	defer cancel()
	response, err := upstream.Client.Do(request.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %v", request.URL, err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxModelListBytes))
	if response.StatusCode != http.StatusOK {
		message := strings.TrimSpace(string(body))
		if len(message) > maxQuotedUpstreamErrorBytes {
			message = message[:maxQuotedUpstreamErrorBytes] + "…"
		}
		return nil, fmt.Errorf("GET %s returned HTTP %d: %s", request.URL, response.StatusCode, message)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("GET %s did not return a model list", request.URL)
	}
	ids := []string{}
	for _, listed := range list.Data {
		if listed.ID != "" {
			ids = append(ids, listed.ID)
		}
	}
	slices.Sort(ids)
	models := []Model{}
	for _, id := range slices.Compact(ids) {
		models = append(models, Model{ID: id, Kind: string(provider.GuessKind(id))})
	}
	return models, nil
}

// listSystemOneModels reads {"models": [{"name": …}]}, as TypeSafe answers: the aliases (jev-latest, jev-preview);
// the versions they point to are taken too, though not listed. An upstream without the list (404) has its models
// entered by hand.
func listSystemOneModels(ctx context.Context, p *provider.Provider) ([]Model, error) {
	request, err := upstream.NewRequest(ctx, p, provider.SystemOne, http.MethodGet, "/v1/models", nil)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()
	response, err := upstream.Client.Do(request.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %v", request.URL, err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxSystemOneModelListBytes))
	if response.StatusCode == http.StatusNotFound {
		return nil, noModelsBecause(fmt.Sprintf("GET %s is not there, so it has no model list to fetch; enter model ids by hand", request.URL))
	}
	if response.StatusCode != http.StatusOK {
		message, _, _ := upstream.ErrorMessage(response.StatusCode, body)
		return nil, fmt.Errorf("GET %s returned HTTP %d: %s", request.URL, response.StatusCode, message)
	}
	var list struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("GET %s did not return a model list", request.URL)
	}
	models := []Model{}
	for _, listed := range list.Models {
		models = append(models, Model{ID: listed.Name, Kind: string(provider.KindDecision)})
	}
	return models, nil
}

func (openAICompatible) ReportedCostUSD(json.RawMessage) *float64 { return nil }

func (openAICompatible) ImageDialect() *ImageDialect { return nil }

func (openAICompatible) AdaptChatRequest(string, map[string]json.RawMessage) {}

func (openAICompatible) ChatProtocol(string, map[string]json.RawMessage) provider.Protocol {
	return provider.Chat
}

func (openAICompatible) AcceptsEffortNone() bool { return false }

// TypeSafe's path, which every other upstream of its format copies.
func (openAICompatible) SystemOne(model string) (string, string) {
	return provider.SystemOne.Endpoint(), model
}

func (openAICompatible) SystemOneRequest(map[string]json.RawMessage) error { return nil }

func (openAICompatible) SystemOneAuth(http.Header, string) {}

func (openAICompatible) SystemOneResult(_ string, body []byte) []byte { return body }

func (openAICompatible) ListPrice(string) (provider.Price, bool) { return provider.Price{}, false }
