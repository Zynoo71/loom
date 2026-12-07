package dreamina

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Backend is Jimeng's CLI on this machine as a media.Backend: the Dreamina CLI, or jimeng-novel in its place
// (pickCLI). What is theirs alone is each one's (dreaminaCLI, jimengCLI); what a request needs whichever runs it
// is here: its inputs as files (writeInputFile), the wait for its images (awaitImages).
type Backend struct {
	Log *slog.Logger

	fetchClient       *http.Client // reaches public addresses only
	imagePollInterval time.Duration
	imageTimeout      time.Duration
}

const (
	defaultImagePollInterval = 2 * time.Second
	defaultImageTimeout      = 280 * time.Second

	submitTimeout  = 3 * time.Minute // includes uploading local inputs
	queryTimeout   = 60 * time.Second
	accountTimeout = 30 * time.Second
)

const (
	imageKind = string(provider.KindImage)
	videoKind = string(provider.KindVideo)
)

func New(log *slog.Logger) *Backend {
	return &Backend{Log: log, fetchClient: upstream.PublicFetchClient, imagePollInterval: defaultImagePollInterval, imageTimeout: defaultImageTimeout}
}

func cliCommand(p *provider.Provider) string { return p.Bases[provider.Dreamina] }

// SubmitVideo returns as soon as the task is submitted; callers poll QueryVideo.
func (b *Backend) SubmitVideo(ctx context.Context, p *provider.Provider, model string, request *media.Request) (media.Submitted, error) {
	if request.NegativePrompt != "" {
		return media.Submitted{}, errNegativePromptUnsupported
	}
	return pickCLI(ctx, cliCommand(p)).submitVideo(ctx, b, p, model, request)
}

func (b *Backend) QueryVideo(ctx context.Context, p *provider.Provider, taskID string) (media.Task, error) {
	return cliThatSubmitted(ctx, cliCommand(p), taskID).queryVideo(ctx, b, p, taskID)
}

// GenerateImages waits until the images exist.
func (b *Backend) GenerateImages(ctx context.Context, p *provider.Provider, model string, request *media.Request) (media.Images, error) {
	switch {
	case request.NegativePrompt != "":
		return media.Images{}, errNegativePromptUnsupported
	case request.Prompt == "":
		return media.Images{}, &media.BadRequestError{Param: "prompt", Message: "prompt is required"}
	}
	return pickCLI(ctx, cliCommand(p)).generateImages(ctx, b, p, model, request)
}

var errNegativePromptUnsupported = &media.BadRequestError{Param: "negative_prompt", Message: "negative_prompt is not supported: Jimeng's CLIs have no such option"}

var _ media.Shaper = (*Backend)(nil)

// Given no ratio, the Dreamina CLI makes every edit 16:9 (media.Shaper).
func (*Backend) EditRatios() []string {
	return []string{"21:9", "16:9", "3:2", "4:3", "1:1", "3:4", "2:3", "9:16"}
}

// query_result now and then returns a transient server error (e.g. get_history_by_ids ret=1015) for a task
// that goes on to succeed.
const maxConsecutivePollFailures = 5

// withoutRetry marks an error that happened after the task was submitted: retrying would pay again.
func withoutRetry(err error) error {
	if upstreamError, ok := err.(*media.UpstreamError); ok {
		upstreamError.NoRetry = true
		return upstreamError
	}
	return &media.UpstreamError{Status: http.StatusBadGateway, Message: err.Error(), NoRetry: true}
}

// imageTask is an image task as one poll finds it.
type imageTask struct {
	isDone        bool
	urls          []string
	credits       *float64
	failureReason string
}

// awaitImages polls a submitted image task until it is done, and answers the request with its images.
// resumeCommand asks after the task by hand, for one that outlasts the wait. The task exists and may have been
// charged for, so no error from here invites a retry.
func (b *Backend) awaitImages(ctx context.Context, p *provider.Provider, request *media.Request, taskID, resumeCommand string,
	poll func(context.Context) (imageTask, error)) (media.Images, error) {
	ctx, cancel := context.WithTimeout(ctx, b.imageTimeout)
	defer cancel()
	errTimedOut := &media.UpstreamError{Status: http.StatusGatewayTimeout, NoRetry: true,
		Message: fmt.Sprintf("%s: images not ready after %s; task %s can still be checked with %s", p.ID, b.imageTimeout, taskID, resumeCommand)}
	consecutiveFailures := 0
	for {
		select {
		case <-ctx.Done():
			return media.Images{}, errTimedOut
		case <-time.After(b.imagePollInterval):
		}
		task, err := poll(ctx)
		switch {
		case err != nil && ctx.Err() != nil:
			return media.Images{}, errTimedOut
		case err != nil:
			if consecutiveFailures++; consecutiveFailures < maxConsecutivePollFailures {
				b.Log.Warn("image task poll failed; retrying", "task", taskID, "err", err)
				continue
			}
			return media.Images{}, withoutRetry(fmt.Errorf("%w (task %s)", err, taskID))
		case !task.isDone:
			consecutiveFailures = 0
			continue
		case task.failureReason != "" || len(task.urls) == 0:
			reason := task.failureReason
			if reason == "" {
				reason = "it finished without an image link"
			}
			return media.Images{}, &media.UpstreamError{Status: http.StatusBadGateway, NoRetry: true,
				Message: fmt.Sprintf("%s: image generation failed: %s", p.ID, reason)}
		}
		images := media.Images{ID: taskID, URLs: task.urls, Credits: task.credits}
		if request.ResponseFormat == media.ResponseFormatB64JSON {
			for _, link := range task.urls {
				b64, err := b.fetchAsBase64(ctx, p, link)
				if err != nil {
					return media.Images{}, withoutRetry(err)
				}
				images.B64 = append(images.B64, b64)
			}
		}
		return images, nil
	}
}

func (b *Backend) fetchAsBase64(ctx context.Context, p *provider.Provider, link string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	response, err := b.fetchClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("%s: fetching the image: %w", p.ID, err)
	}
	defer response.Body.Close()
	image, err := io.ReadAll(response.Body)
	if err == nil && response.StatusCode != http.StatusOK {
		err = fmt.Errorf("HTTP %d", response.StatusCode)
	}
	if err != nil {
		return "", fmt.Errorf("%s: fetching the image: %w", p.ID, err)
	}
	return base64.StdEncoding.EncodeToString(image), nil
}
