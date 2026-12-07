package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
)

const (
	generateImageTool = "generate_image"
	generateVideoTool = "generate_video"
	getVideoTaskTool  = "get_video_task"
)

const (
	sourceDescription    = "An http(s) link, a data: URI, or the absolute path of a file on this machine."
	outputDirDescription = "Absolute path of the directory to save into; by default Loom's media directory. " +
		"Only for a client on the machine Loom runs on."
	upstreamFieldsDescription = "Fields of the upstream's own API that have no argument here (e.g. Ark's watermark or seed, " +
		"OpenAI's quality or background), sent as they are. A field the upstream would ignore is refused."
)

func (s *Server) tools() []map[string]any {
	imageModels, videoModels := s.mediaModels()
	tools := []map[string]any{}
	if len(imageModels) > 0 {
		tools = append(tools, map[string]any{
			"name":  generateImageTool,
			"title": "Generate an image",
			"description": "Generates images from a prompt, or edits images when images are given, and saves them as files. " +
				"Returns the files' paths, and the upstream's links where it gives them. Takes up to a few minutes.",
			"inputSchema": objectSchema([]string{"model", "prompt"}, map[string]any{
				"model":           modelSchema(imageModels),
				"prompt":          stringSchema("What to make, or what to change in the images given."),
				"images":          map[string]any{"type": "array", "items": stringSchema(sourceDescription), "description": "Images to edit or take as reference. " + sourceDescription},
				"mask":            stringSchema("OpenAI's models only: where to edit the first image, as a PNG whose transparent pixels mark it. " + sourceDescription),
				"size":            stringSchema("Width x height (1024x1024), or a resolution tier some models take (2k, 4k), or auto."),
				"ratio":           stringSchema("Dreamina models only: aspect ratio, such as 16:9 or 1:1."),
				"n":               map[string]any{"type": "integer", "minimum": 1, "description": "How many images to make."},
				"negative_prompt": stringSchema("What to keep out of the image, where the model takes it."),
				"upstream_fields": map[string]any{"type": "object", "description": upstreamFieldsDescription},
				"output_dir":      stringSchema(outputDirDescription),
			}),
			"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "openWorldHint": true},
		})
	}
	if len(videoModels) > 0 {
		tools = append(tools, map[string]any{
			"name":  generateVideoTool,
			"title": "Generate a video",
			"description": "Submits a video task and returns its task_id at once; the video takes minutes. " +
				"Call " + getVideoTaskTool + " with the task_id until it has succeeded or failed.",
			"inputSchema": objectSchema([]string{"model"}, map[string]any{
				"model":  modelSchema(videoModels),
				"prompt": stringSchema("What happens in the video."),
				"images": map[string]any{"type": "array", "description": "Images to start from, end on or take as reference.",
					"items": objectSchema([]string{"source"}, map[string]any{
						"source": stringSchema(sourceDescription),
						"role":   map[string]any{"type": "string", "enum": []string{"first_frame", "last_frame", "reference_image"}, "description": "One image without a role is the first frame."},
					})},
				"videos":     map[string]any{"type": "array", "items": stringSchema(sourceDescription), "description": "Reference videos."},
				"audios":     map[string]any{"type": "array", "items": stringSchema(sourceDescription), "description": "Reference audio."},
				"resolution": stringSchema("480p, 720p, 1080p … as the model takes."),
				"ratio":      stringSchema("Aspect ratio, such as 16:9; adaptive follows the first frame."),
				"duration":   map[string]any{"type": "integer", "minimum": 1, "description": "Length in seconds."},
				"mode":       stringSchema("Dreamina models only: the generation mode, such as multiframe2video for a story through several images."),
				"transitions": map[string]any{"type": "array", "description": "Dreamina's multiframe2video: one segment per pair of neighbouring images.",
					"items": objectSchema([]string{"prompt"}, map[string]any{
						"prompt":   stringSchema("What happens between the two images."),
						"duration": map[string]any{"type": "number", "description": "Seconds."},
					})},
				"upstream_fields": map[string]any{"type": "object", "description": upstreamFieldsDescription},
			}),
			"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "openWorldHint": true},
		}, map[string]any{
			"name":        getVideoTaskTool,
			"title":       "Check a video task",
			"description": "Tells how a video task is going. Once it has succeeded, the video is saved as a file and its path returned.",
			"inputSchema": objectSchema([]string{"task_id"}, map[string]any{
				"task_id":    stringSchema("What " + generateVideoTool + " returned."),
				"output_dir": stringSchema(outputDirDescription),
			}),
			"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": true, "openWorldHint": true},
		})
	}
	return tools
}

func (s *Server) mediaModels() (imageModels, videoModels []string) {
	catalog := s.Catalog()
	for _, entry := range append(catalog.Entries(), catalog.AliasEntries()...) {
		switch entry.Model.Kind {
		case provider.KindImage:
			imageModels = append(imageModels, entry.Name)
		case provider.KindVideo:
			videoModels = append(videoModels, entry.Name)
		}
	}
	return imageModels, videoModels
}

func objectSchema(required []string, properties map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func stringSchema(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func modelSchema(models []string) map[string]any {
	return map[string]any{"type": "string", "enum": models, "description": "provider/model, as configured in Loom."}
}

// What a tool starts is paid for, so it runs on, and is saved, when the agent that called it has given up waiting.
func (s *Server) callTool(requestContext context.Context, from caller, name string, arguments json.RawMessage) (any, error) {
	ctx := context.WithoutCancel(requestContext)
	var outcome any
	var err error
	switch name {
	case generateImageTool:
		outcome, err = s.generateImage(ctx, from, arguments)
	case generateVideoTool:
		outcome, err = s.generateVideo(ctx, from, arguments)
	case getVideoTaskTool:
		outcome, err = s.getVideoTask(ctx, from, arguments)
	default:
		return nil, &rpcError{Code: invalidParamsCode, Message: fmt.Sprintf("no tool %q; tools: %s, %s, %s", name, generateImageTool, generateVideoTool, getVideoTaskTool)}
	}
	if err != nil {
		return toolFailure(err), nil
	}
	return toolSuccess(outcome), nil
}

func toolSuccess(outcome any) map[string]any {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false) // a link's & must reach the agent as it is
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(outcome)
	return map[string]any{"content": []map[string]any{{"type": "text", "text": strings.TrimSpace(text.String())}}, "structuredContent": outcome}
}

func toolFailure(err error) map[string]any {
	message := err.Error()
	if media.MayHaveCharged(err) {
		message += " (Do not send this again: the upstream may already have taken, and charged for, it.)"
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": message}}, "isError": true}
}

func decodeArgumentsRefusingUnknown(arguments json.RawMessage, into any) error {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

// An upstream field that one of the tool's own arguments writes is refused, so that each is said in one place.
func requestFields(upstreamFields map[string]json.RawMessage, ownFields map[string]any) (map[string]json.RawMessage, error) {
	fields := maps.Clone(upstreamFields)
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	for name, value := range ownFields {
		if _, isTaken := fields[name]; isTaken {
			return nil, fmt.Errorf("upstream_fields.%s: give it as the tool's own argument, or leave it to Loom", name)
		}
		if isEmpty(value) {
			continue
		}
		fields[name], _ = json.Marshal(value)
	}
	return fields, nil
}

func isEmpty(value any) bool {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed) == ""
	case int:
		return typed == 0
	case []media.Transition:
		return len(typed) == 0
	case []arkContentItem:
		return len(typed) == 0
	}
	return value == nil
}
