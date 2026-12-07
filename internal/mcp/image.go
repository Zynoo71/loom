package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Zynoo71/loom/internal/media"
)

type imageArguments struct {
	Model          string                     `json:"model"`
	Prompt         string                     `json:"prompt"`
	Images         []string                   `json:"images"`
	Mask           string                     `json:"mask"`
	Size           string                     `json:"size"`
	Ratio          string                     `json:"ratio"`
	N              int                        `json:"n"`
	NegativePrompt string                     `json:"negative_prompt"`
	UpstreamFields map[string]json.RawMessage `json:"upstream_fields"`
	OutputDir      string                     `json:"output_dir"`
}

type imageOutcome struct {
	Model    string   `json:"model"`
	Files    []string `json:"files"`
	URLs     []string `json:"urls,omitempty"`
	Problems []string `json:"problems,omitempty"`
}

func (s *Server) generateImage(ctx context.Context, from caller, rawArguments json.RawMessage) (any, error) {
	var arguments imageArguments
	if err := decodeArgumentsRefusingUnknown(rawArguments, &arguments); err != nil {
		return nil, err
	}
	outputDirs, err := s.outputDirs(from, arguments.OutputDir)
	if err != nil {
		return nil, err
	}
	fields, err := requestFields(arguments.UpstreamFields, map[string]any{
		"model": arguments.Model, "prompt": arguments.Prompt, "size": arguments.Size, "ratio": arguments.Ratio, "n": arguments.N,
		"negative_prompt": arguments.NegativePrompt,
		"response_format": "", "image": "", "mask": "",
	})
	if err != nil {
		return nil, err
	}
	generationContext, cancel := context.WithTimeout(ctx, upstreamTimeout)
	defer cancel()
	answer, err := s.makeImages(generationContext, from, fields, arguments)
	if err != nil {
		return nil, err
	}
	return s.saveImages(ctx, answer, arguments.Model, outputDirs)
}

func (s *Server) makeImages(ctx context.Context, from caller, fields map[string]json.RawMessage, arguments imageArguments) ([]byte, error) {
	if len(arguments.Images) == 0 {
		if arguments.Mask != "" {
			return nil, fmt.Errorf("mask: a mask marks where to edit an image, so give the image too")
		}
		body, _ := json.Marshal(fields)
		return s.Media.GenerateImages(ctx, from.userAgent, body)
	}
	edit := media.Edit{Fields: fields}
	for i, source := range arguments.Images {
		image, err := readSource(ctx, from, source)
		if err != nil {
			return nil, fmt.Errorf("images[%d]: %w", i, err)
		}
		edit.Images = append(edit.Images, image)
	}
	if arguments.Mask != "" {
		mask, err := readSource(ctx, from, arguments.Mask)
		if err != nil {
			return nil, fmt.Errorf("mask: %w", err)
		}
		edit.Mask = &mask
	}
	return s.Media.EditImages(ctx, from.userAgent, edit)
}

type answeredImage struct {
	URL     string `json:"url"`
	B64JSON string `json:"b64_json"`
	Error   *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (image answeredImage) isMade() bool { return image.URL != "" || image.B64JSON != "" }

// whyNotMade is what the upstream said of an image it left out of a set, as Ark does for one it refuses.
func (image answeredImage) whyNotMade() string {
	if image.Error == nil {
		return "the upstream's answer holds neither a link nor the image"
	}
	return strings.TrimSpace(image.Error.Code + " " + image.Error.Message)
}

func (s *Server) saveImages(ctx context.Context, answer []byte, model string, outputDirs []string) (imageOutcome, error) {
	var answered struct {
		Data []answeredImage `json:"data"`
	}
	_ = json.Unmarshal(answer, &answered)
	outcome := imageOutcome{Model: model, Files: []string{}}
	baseName := newOutputBaseName(model)
	madeCount := 0
	for i, image := range answered.Data {
		if !image.isMade() {
			outcome.Problems = append(outcome.Problems, fmt.Sprintf("image %d was not made: %s", i+1, image.whyNotMade()))
			continue
		}
		madeCount++
		path, err := saveIntoFirst(outputDirs, func(dir string) (string, error) {
			return saveImage(ctx, image, dir, fmt.Sprintf("%s-%d", baseName, i+1))
		})
		if image.URL != "" {
			outcome.URLs = append(outcome.URLs, image.URL)
		}
		if err != nil {
			s.Log.Warn("an image was made but not saved", "model", model, "err", err)
			outcome.Problems = append(outcome.Problems, fmt.Sprintf("image %d was made but not saved: %v", i+1, err))
			continue
		}
		outcome.Files = append(outcome.Files, path)
	}
	if madeCount == 0 {
		reason := "its answer has no data"
		if len(outcome.Problems) > 0 {
			reason = strings.Join(outcome.Problems, "; ")
		}
		return outcome, &media.UpstreamError{Status: http.StatusBadGateway, NoRetry: true, Message: "the upstream answered without an image: " + reason}
	}
	return outcome, nil
}

func saveImage(ctx context.Context, image answeredImage, dir, baseName string) (string, error) {
	if image.URL != "" {
		return downloadInto(ctx, image.URL, dir, baseName)
	}
	content, err := base64.StdEncoding.DecodeString(image.B64JSON)
	if err != nil {
		return "", err
	}
	return writeInto(content, dir, baseName)
}
