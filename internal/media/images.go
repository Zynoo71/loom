package media

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
	"github.com/Zynoo71/loom/internal/vendors"
)

// Upstreams that speak OpenAI's images API are relayed, not translated: callers write OpenAI's request, and
// only what an upstream does differently is changed on the way (probed 2026-09-28, see aigc.md §4.2):
//
//   - OpenAI (and relays in front of it) answers an unknown field or a bad value with 400 before any charge,
//     so only model changes.
//   - xAI, OpenRouter and SiliconFlow drop fields they do not use without a word. Each has a dialect, its
//     vendor's (vendors.ImageDialect): the OpenAI fields it drops are answered with 400 here, size becomes the
//     aspect_ratio and resolution the first two take instead, and SiliconFlow's links are fetched when the
//     caller asked for b64_json.
//
// Their own fields (aspect_ratio, seed, negative_prompt …) pass through, for callers that know them. The
// answer comes back as it is, with created added where missing.

// imageFetchClient fetches the images of an upstream that answers with links alone; upstream.PublicFetchClient
// reaches public addresses only.
var imageFetchClient = upstream.PublicFetchClient

const imageFetchTimeout = time.Minute

// linkedImages says what becomes of the images an answer gives by link.
type linkedImages int

const (
	keepLinks linkedImages = iota
	fetchIntoB64JSON
)

func (h *Handler) relayOpenAIImages(ctx context.Context, call *store.Call, route upstreamRoute, body []byte, path string) ([]byte, error) {
	p := route.entry.Provider
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, badRequestf("", "request body is not a JSON object: %v", err)
	}
	if asksToStream(fields) {
		return nil, badRequestf("stream", "stream is not supported for image generation yet; omit it")
	}
	if ignoredField := p.FirstRejectedField(fields); ignoredField != "" {
		return nil, badRequestf(ignoredField, "field %s: %s silently ignores it, so Loom rejects it instead. Remove it, or use a provider that supports it", ignoredField, p.ID)
	}
	dialect := vendors.Of(p).ImageDialect()
	var responseFormat string
	_ = json.Unmarshal(fields["response_format"], &responseFormat)
	if dialect != nil {
		if err := rewriteForDialect(dialect, p.ID, fields, responseFormat); err != nil {
			return nil, err
		}
	}
	fields["model"], _ = json.Marshal(route.entry.Model.Upstream)
	answer, err := relayJSON(ctx, p, provider.Images, http.MethodPost, path, fields)
	if err != nil {
		return nil, err
	}
	links := keepLinks
	if dialect != nil && dialect.AnswersURLsOnly && responseFormat == ResponseFormatB64JSON {
		links = fetchIntoB64JSON
	}
	return h.answerImages(ctx, call, p, answer, links)
}

// answerImages settles an OpenAI images answer: its tokens and cost go on the call, and it is made OpenAI's.
func (h *Handler) answerImages(ctx context.Context, call *store.Call, p *provider.Provider, answer []byte, links linkedImages) ([]byte, error) {
	var answered struct {
		Usage json.RawMessage `json:"usage"`
	}
	var tokens struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	}
	_ = json.Unmarshal(answer, &answered)
	_ = json.Unmarshal(answered.Usage, &tokens)
	call.Usage.In, call.Usage.Out = tokens.InputTokens, tokens.OutputTokens
	if reportedCost := vendors.Of(p).ReportedCostUSD(answered.Usage); reportedCost != nil {
		call.Cost, call.Currency, call.Priced = *reportedCost, "USD", true // what the upstream charged, per image
	} else {
		h.priceByTokens(call)
	}
	answer, err := completeImagesAnswer(ctx, p.ID, answer, links)
	if err != nil {
		// The images exist and may be paid for: say so, and do not invite a retry.
		return nil, &UpstreamError{Status: http.StatusBadGateway, Message: err.Error(), NoRetry: true}
	}
	return answer, nil
}

// rewriteForDialect turns the OpenAI fields of a request into what the dialect's upstream does with them.
func rewriteForDialect(dialect *vendors.ImageDialect, providerID string, fields map[string]json.RawMessage, responseFormat string) error {
	for _, field := range slices.Concat(dialect.IgnoredFields, arkImageExtensions) {
		if _, ok := fields[field]; ok {
			return badRequestf(field, "field %s: %s does not take it and would silently ignore it, so Loom rejects it instead. Remove it, or use a provider that supports it", field, providerID)
		}
	}
	if dialect.AnswersB64Only && responseFormat == ResponseFormatURL {
		return badRequestf("response_format", "%s answers with b64_json only; omit response_format or ask for b64_json", providerID)
	}
	rawSize, ok := fields["size"]
	if !ok || dialect.AspectRatios == nil {
		return nil
	}
	var size string
	if json.Unmarshal(rawSize, &size) != nil {
		return badRequestf("size", "size should be a string like 1024x1024")
	}
	delete(fields, "size")
	if size == sizeAuto {
		return nil
	}
	ratio, longSidePixels, err := closestDialectRatio(dialect, size)
	if err != nil {
		return badRequestf("size", "size %s: %v", size, err)
	}
	fields["aspect_ratio"], _ = json.Marshal(ratio)
	resolution, err := dialect.Resolution(longSidePixels)
	if err != nil {
		return badRequestf("size", "size %s: %v", size, err)
	}
	if resolution != "" {
		fields["resolution"], _ = json.Marshal(resolution)
	}
	return nil
}

var widthByHeightPattern = regexp.MustCompile(`^(\d+)x(\d+)$`)

// A size no ratio comes within 3% of is refused rather than made in another shape.
var maxRatioLogGap = math.Log(1.03)

func closestDialectRatio(dialect *vendors.ImageDialect, size string) (ratio string, longSidePixels int, err error) {
	widthAndHeight := widthByHeightPattern.FindStringSubmatch(size)
	if widthAndHeight == nil {
		return "", 0, fmt.Errorf("it should be width x height, like 1024x1024, or auto")
	}
	width, _ := strconv.Atoi(widthAndHeight[1])
	height, _ := strconv.Atoi(widthAndHeight[2])
	if width == 0 || height == 0 {
		return "", 0, fmt.Errorf("width and height must be above 0")
	}
	ratio, logGap := nearestRatio(width, height, dialect.AspectRatios)
	if logGap > maxRatioLogGap {
		return "", 0, fmt.Errorf("%s takes the ratios %s, and none is within 3%% of it", dialect.Name, strings.Join(dialect.AspectRatios, ", "))
	}
	return ratio, max(width, height), nil
}

// nearestRatio picks among ratios written like "3:2"; logGap is the log of the quotient of the two shapes.
func nearestRatio(width, height int, ratios []string) (nearest string, logGap float64) {
	wantedLog := math.Log(float64(width) / float64(height))
	logGap = math.Inf(1)
	for _, ratio := range ratios {
		widthPart, heightPart, _ := strings.Cut(ratio, ":")
		ratioWidth, _ := strconv.ParseFloat(widthPart, 64)
		ratioHeight, _ := strconv.ParseFloat(heightPart, 64)
		if gap := math.Abs(math.Log(ratioWidth/ratioHeight) - wantedLog); gap < logGap {
			nearest, logGap = ratio, gap
		}
	}
	return nearest, logGap
}

// completeImagesAnswer makes an answer OpenAI's: created is added where missing, and linked images are
// fetched when asked. An answer that needs neither comes back untouched.
func completeImagesAnswer(ctx context.Context, providerID string, answer []byte, links linkedImages) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(answer, &fields) != nil {
		return answer, nil
	}
	_, hasCreated := fields["created"]
	if hasCreated && links == keepLinks {
		return answer, nil
	}
	if !hasCreated {
		fields["created"], _ = json.Marshal(time.Now().Unix())
	}
	if links == fetchIntoB64JSON {
		data, err := fetchLinkedImages(ctx, providerID, fields["data"])
		if err != nil {
			return nil, err
		}
		fields["data"] = data
	}
	return json.Marshal(fields)
}

func fetchLinkedImages(ctx context.Context, providerID string, data json.RawMessage) (json.RawMessage, error) {
	var images []map[string]json.RawMessage
	_ = json.Unmarshal(data, &images)
	for _, image := range images {
		var link string
		if json.Unmarshal(image["url"], &link) != nil || link == "" {
			continue
		}
		b64, err := fetchImageAsBase64(ctx, link)
		if err != nil {
			return nil, fmt.Errorf("%s: fetching the image for b64_json: %w", providerID, err)
		}
		image["b64_json"], _ = json.Marshal(b64)
		delete(image, "url")
	}
	return json.Marshal(images)
}

func fetchImageAsBase64(ctx context.Context, link string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, imageFetchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	response, err := imageFetchClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	image, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err == nil && response.StatusCode != http.StatusOK {
		err = fmt.Errorf("HTTP %d", response.StatusCode)
	}
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(image), nil
}
