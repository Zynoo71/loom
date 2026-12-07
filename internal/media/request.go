// Package media is the media line: image generation and video tasks. Requests come in the Ark dialect (which
// OpenAI Images also fits), from the MCP tools; relayed upstreams get them as they are, the others parse them
// into Request for their Backend.
package media

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

type Reference struct {
	URL  string // http(s) or data:
	Role string // images only: first_frame | last_frame | reference_image | ""
}

// Transition describes one segment of a multi-image story (image i → image i+1).
type Transition struct {
	Prompt          string  `json:"prompt"`
	DurationSeconds float64 `json:"duration"`
}

const (
	ResponseFormatURL     = "url"
	ResponseFormatB64JSON = "b64_json"
)

type Request struct {
	Model  string // as the caller wrote it
	Prompt string

	Images []Reference
	Videos []Reference
	Audios []Reference

	// Video only.
	Resolution      string // 480p | 720p | 1080p | 4k
	Ratio           string // 16:9 …; "adaptive" means follow the first frame
	DurationSeconds int
	Mode            string // Dreamina extension: pick the generation mode explicitly
	Transitions     []Transition

	// Image only.
	Size           string // 2k | 4k | 1.5k | 1k | WxH
	N              int
	ResponseFormat string // ResponseFormatURL | ResponseFormatB64JSON

	NegativePrompt string
}

type BadRequestError struct {
	Param, Message string
}

func (e *BadRequestError) Error() string { return e.Message }

func badRequestf(param, format string, args ...any) error {
	return &BadRequestError{Param: param, Message: fmt.Sprintf(format, args...)}
}

// A top-level field Loom cannot pass on is a 400, not something silently dropped.
func decodeRejectingUnknownFields(body []byte, into any, knownFields ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return badRequestf("", "request body is not a JSON object: %v", err)
	}
	if err := rejectUnknownFields(fields, knownFields); err != nil {
		return err
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(into); err != nil {
		return badRequestf("", "request body does not match the expected shape: %v", err)
	}
	return nil
}

func rejectUnknownFields(fields map[string]json.RawMessage, knownFields []string) error {
	var unknownFields []string
	for field := range fields {
		if !slices.Contains(knownFields, field) {
			unknownFields = append(unknownFields, field)
		}
	}
	if len(unknownFields) == 0 {
		return nil
	}
	sort.Strings(unknownFields)
	return badRequestf(unknownFields[0], "unsupported field(s): %s; supported: %s", strings.Join(unknownFields, ", "), strings.Join(knownFields, ", "))
}

func peekModel(body []byte) (string, error) {
	var modelOnly struct {
		Model any `json:"model"`
	}
	if err := json.Unmarshal(body, &modelOnly); err != nil {
		return "", badRequestf("", "request body is not a JSON object: %v", err)
	}
	model, isString := modelOnly.Model.(string)
	if modelOnly.Model != nil && !isString {
		return "", badRequestf("model", "model must be a string")
	}
	return model, nil
}

const callbackUnsupported = "callback_url is not supported: the upstream would call back with its own task id, which callers cannot match to Loom's; poll the task instead"

type urlObject struct {
	URL string `json:"url"`
}

type contentItem struct {
	Type     string     `json:"type"`
	Text     string     `json:"text"`
	ImageURL *urlObject `json:"image_url"`
	VideoURL *urlObject `json:"video_url"`
	AudioURL *urlObject `json:"audio_url"`
	Role     string     `json:"role"`
}

type videoBody struct {
	Model          string        `json:"model"`
	Content        []contentItem `json:"content"`
	Resolution     string        `json:"resolution"`
	Ratio          string        `json:"ratio"`
	Duration       int           `json:"duration"`
	NegativePrompt string        `json:"negative_prompt"`
	CallbackURL    string        `json:"callback_url"`
	Mode           string        `json:"mode"`
	Transitions    []Transition  `json:"transitions"`
}

func ParseVideo(body []byte) (*Request, error) {
	var video videoBody
	if err := decodeRejectingUnknownFields(body, &video, "model", "content", "resolution", "ratio", "duration",
		"negative_prompt", "callback_url", "mode", "transitions"); err != nil {
		return nil, err
	}
	if video.CallbackURL != "" {
		return nil, badRequestf("callback_url", "%s", callbackUnsupported)
	}
	request := &Request{Model: video.Model, Resolution: video.Resolution, Ratio: video.Ratio, DurationSeconds: video.Duration,
		Mode: video.Mode, Transitions: video.Transitions, NegativePrompt: video.NegativePrompt}
	var texts []string
	for i, item := range video.Content {
		param := fmt.Sprintf("content[%d]", i)
		switch item.Type {
		case "text":
			if text := strings.TrimSpace(item.Text); text != "" {
				texts = append(texts, text)
			}
		case "image_url":
			if item.ImageURL == nil || item.ImageURL.URL == "" {
				return nil, badRequestf(param, "%s is image_url but has no image_url.url", param)
			}
			request.Images = append(request.Images, Reference{URL: item.ImageURL.URL, Role: item.Role})
		case "video_url":
			if item.VideoURL == nil || item.VideoURL.URL == "" {
				return nil, badRequestf(param, "%s is video_url but has no video_url.url", param)
			}
			request.Videos = append(request.Videos, Reference{URL: item.VideoURL.URL})
		case "audio_url":
			if item.AudioURL == nil || item.AudioURL.URL == "" {
				return nil, badRequestf(param, "%s is audio_url but has no audio_url.url", param)
			}
			request.Audios = append(request.Audios, Reference{URL: item.AudioURL.URL})
		default:
			return nil, badRequestf(param, "%s has type %q; supported: text, image_url, video_url, audio_url", param, item.Type)
		}
	}
	request.Prompt = strings.Join(texts, "\n")
	return request, nil
}

type imageBody struct {
	Model          string          `json:"model"`
	Prompt         string          `json:"prompt"`
	Size           string          `json:"size"`
	Ratio          string          `json:"ratio"`
	Image          json.RawMessage `json:"image"`
	N              int             `json:"n"`
	ResponseFormat string          `json:"response_format"`
	NegativePrompt string          `json:"negative_prompt"`
	Sequential     *struct {
		MaxImages int `json:"max_images"`
	} `json:"sequential_image_generation_options"`
	SequentialMode string `json:"sequential_image_generation"`
}

// ParseImage takes OpenAI's image generation request, with Ark's additions.
func ParseImage(body []byte) (*Request, error) {
	var image imageBody
	if err := decodeRejectingUnknownFields(body, &image, "model", "prompt", "size", "ratio", "image", "n", "response_format",
		"negative_prompt", "sequential_image_generation", "sequential_image_generation_options"); err != nil {
		return nil, err
	}
	request := &Request{Model: image.Model, Prompt: strings.TrimSpace(image.Prompt), Size: image.Size, Ratio: image.Ratio,
		N: image.N, ResponseFormat: image.ResponseFormat, NegativePrompt: image.NegativePrompt}
	if image.Sequential != nil && image.Sequential.MaxImages > 0 {
		if request.N > 0 && request.N != image.Sequential.MaxImages {
			return nil, badRequestf("n", "n=%d and sequential_image_generation_options.max_images=%d disagree", request.N, image.Sequential.MaxImages)
		}
		request.N = image.Sequential.MaxImages
	}
	switch request.ResponseFormat {
	case "", ResponseFormatURL, ResponseFormatB64JSON:
	default:
		return nil, badRequestf("response_format", "response_format %q is not supported; use url or b64_json", request.ResponseFormat)
	}
	imageURLs, err := oneOrManyURLs(image.Image)
	if err != nil {
		return nil, err
	}
	for _, imageURL := range imageURLs {
		request.Images = append(request.Images, Reference{URL: imageURL})
	}
	return request, nil
}

func oneOrManyURLs(image json.RawMessage) ([]string, error) {
	if len(image) == 0 || string(image) == "null" {
		return nil, nil
	}
	var one string
	if json.Unmarshal(image, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if json.Unmarshal(image, &many) == nil {
		return many, nil
	}
	return nil, badRequestf("image", "image must be a URL or a list of URLs")
}
