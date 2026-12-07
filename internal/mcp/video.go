package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Zynoo71/loom/internal/media"
)

type videoArguments struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Images []struct {
		Source string `json:"source"`
		Role   string `json:"role"`
	} `json:"images"`
	Videos          []string                   `json:"videos"`
	Audios          []string                   `json:"audios"`
	Resolution      string                     `json:"resolution"`
	Ratio           string                     `json:"ratio"`
	DurationSeconds int                        `json:"duration"`
	Mode            string                     `json:"mode"`
	Transitions     []media.Transition         `json:"transitions"`
	UpstreamFields  map[string]json.RawMessage `json:"upstream_fields"`
}

type arkContentItem struct {
	Type     string     `json:"type"`
	Text     string     `json:"text,omitempty"`
	ImageURL *urlObject `json:"image_url,omitempty"`
	VideoURL *urlObject `json:"video_url,omitempty"`
	AudioURL *urlObject `json:"audio_url,omitempty"`
	Role     string     `json:"role,omitempty"`
}

type urlObject struct {
	URL string `json:"url"`
}

type videoTaskOutcome struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	URL       string `json:"url,omitempty"`
	File      string `json:"file,omitempty"`
	Error     string `json:"error,omitempty"`
	SaveError string `json:"save_error,omitempty"`
}

func (s *Server) generateVideo(ctx context.Context, from caller, rawArguments json.RawMessage) (any, error) {
	var arguments videoArguments
	if err := decodeArgumentsRefusingUnknown(rawArguments, &arguments); err != nil {
		return nil, err
	}
	content, err := arkVideoContent(from, arguments)
	if err != nil {
		return nil, err
	}
	fields, err := requestFields(arguments.UpstreamFields, map[string]any{
		"model": arguments.Model, "content": content, "resolution": arguments.Resolution, "ratio": arguments.Ratio,
		"duration": arguments.DurationSeconds, "mode": arguments.Mode,
		"transitions": arguments.Transitions,
	})
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(fields)
	submissionContext, cancel := context.WithTimeout(ctx, upstreamTimeout)
	defer cancel()
	taskID, err := s.Media.SubmitVideo(submissionContext, from.userAgent, body)
	if err != nil {
		return nil, err
	}
	return videoTaskOutcome{TaskID: taskID, Status: media.TaskQueued}, nil
}

func arkVideoContent(from caller, arguments videoArguments) ([]arkContentItem, error) {
	var content []arkContentItem
	if prompt := strings.TrimSpace(arguments.Prompt); prompt != "" {
		content = append(content, arkContentItem{Type: "text", Text: prompt})
	}
	for i, image := range arguments.Images {
		link, err := sourceAsLinkOrDataURI(from, image.Source)
		if err != nil {
			return nil, fmt.Errorf("images[%d]: %w", i, err)
		}
		content = append(content, arkContentItem{Type: "image_url", ImageURL: &urlObject{URL: link}, Role: image.Role})
	}
	for i, video := range arguments.Videos {
		link, err := sourceAsLinkOrDataURI(from, video)
		if err != nil {
			return nil, fmt.Errorf("videos[%d]: %w", i, err)
		}
		content = append(content, arkContentItem{Type: "video_url", VideoURL: &urlObject{URL: link}})
	}
	for i, audio := range arguments.Audios {
		link, err := sourceAsLinkOrDataURI(from, audio)
		if err != nil {
			return nil, fmt.Errorf("audios[%d]: %w", i, err)
		}
		content = append(content, arkContentItem{Type: "audio_url", AudioURL: &urlObject{URL: link}})
	}
	return content, nil
}

func (s *Server) getVideoTask(ctx context.Context, from caller, rawArguments json.RawMessage) (any, error) {
	var arguments struct {
		TaskID    string `json:"task_id"`
		OutputDir string `json:"output_dir"`
	}
	if err := decodeArgumentsRefusingUnknown(rawArguments, &arguments); err != nil {
		return nil, err
	}
	outputDirs, err := s.outputDirs(from, arguments.OutputDir)
	if err != nil {
		return nil, err
	}
	queryContext, cancel := context.WithTimeout(ctx, upstreamTimeout)
	defer cancel()
	task, err := s.Media.QueryVideo(queryContext, arguments.TaskID)
	if err != nil {
		return nil, err
	}
	outcome := videoTaskOutcome{TaskID: arguments.TaskID, Status: task.Status, Error: task.Error}
	if task.Status != media.TaskSucceeded || len(task.URLs) == 0 {
		return outcome, nil
	}
	outcome.URL = task.URLs[0]
	baseName := taskFileBaseName(arguments.TaskID)
	if savedPath, isSaved := savedOutput(outputDirs, baseName); isSaved {
		outcome.File = savedPath
		return outcome, nil
	}
	outcome.File, err = saveIntoFirst(outputDirs, func(dir string) (string, error) { return downloadInto(ctx, outcome.URL, dir, baseName) })
	if err != nil {
		s.Log.Warn("a video was made but not saved", "task", arguments.TaskID, "err", err)
		outcome.SaveError = err.Error()
	}
	return outcome, nil
}
