package dreamina

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
)

// dreaminaCLI is the Dreamina CLI, by its command: one subcommand a generation mode, tasks kept by the CLI in
// ~/.dreamina_cli and asked after by submit_id.
type dreaminaCLI string

func (c dreaminaCLI) name() string { return string(c) }

// A submit_id is any id jimeng-novel did not give.
func (dreaminaCLI) ownsTask(taskID string) bool { return !strings.HasPrefix(taskID, jimengTaskPrefix) }

// Video modes, one per CLI subcommand.
const (
	text2video       = "text2video"
	image2video      = "image2video"
	frames2video     = "frames2video"
	multimodal2video = "multimodal2video"
	multiframe2video = "multiframe2video"
)

var videoModes = []string{text2video, image2video, frames2video, multimodal2video, multiframe2video}

const (
	roleFirstFrame = "first_frame"
	roleLastFrame  = "last_frame"

	// Ark's "follow the first frame", which is what both CLIs do when given no ratio.
	adaptiveRatio = "adaptive"
)

func asksForFixedRatio(request *media.Request) bool {
	return request.Ratio != "" && request.Ratio != adaptiveRatio
}

// pickVideoMode picks the subcommand from the request's shape, unless mode names one.
func pickVideoMode(request *media.Request) (string, error) {
	if request.Mode != "" {
		for _, mode := range videoModes {
			if request.Mode == mode {
				return mode, nil
			}
		}
		return "", &media.BadRequestError{Param: "mode", Message: fmt.Sprintf("unknown mode %q; choose one of: %s", request.Mode, strings.Join(videoModes, ", "))}
	}
	var firstFrames, lastFrames, imagesWithoutFrameRole int
	for _, image := range request.Images {
		switch image.Role {
		case roleFirstFrame:
			firstFrames++
		case roleLastFrame:
			lastFrames++
		default:
			imagesWithoutFrameRole++
		}
	}
	switch {
	case len(request.Transitions) > 0:
		return multiframe2video, nil
	case len(request.Videos) > 0 || len(request.Audios) > 0:
		return multimodal2video, nil
	case firstFrames == 1 && lastFrames == 1 && imagesWithoutFrameRole == 0:
		return frames2video, nil
	case len(request.Images) == 1 && lastFrames == 0:
		return image2video, nil
	case len(request.Images) > 1:
		return multimodal2video, nil
	}
	return text2video, nil
}

func (c dreaminaCLI) videoArgs(ctx context.Context, backend *Backend, model string, request *media.Request, inputDir string) ([]string, error) {
	if request.Resolution == "" {
		return nil, &media.BadRequestError{Param: "resolution", Message: "resolution is required by the Dreamina CLI, e.g. 720p"}
	}
	mode, err := pickVideoMode(request)
	if err != nil {
		return nil, err
	}
	args := []string{mode, "--poll=0", "--video_resolution=" + request.Resolution}
	if mode == multiframe2video {
		return c.multiframeArgs(ctx, backend, args, request, inputDir)
	}
	args = append(args, "--model_version="+model)
	if request.Prompt != "" {
		args = append(args, "--prompt="+request.Prompt)
	}
	if request.DurationSeconds > 0 {
		args = append(args, "--duration="+strconv.Itoa(request.DurationSeconds))
	}
	if asksForFixedRatio(request) {
		args = append(args, "--ratio="+request.Ratio)
	}
	inputFile := func(ref media.Reference, baseName, param string) (string, error) {
		return backend.writeInputFile(ctx, ref, inputDir, baseName, param)
	}

	switch mode {
	case text2video:
		if len(request.Images)+len(request.Videos)+len(request.Audios) > 0 {
			return nil, &media.BadRequestError{Param: "content", Message: "text2video takes no images, videos or audio"}
		}
	case image2video:
		if len(request.Images) != 1 {
			return nil, &media.BadRequestError{Param: "content", Message: "image2video takes exactly one image"}
		}
		path, err := inputFile(request.Images[0], "image", "content.image_url")
		if err != nil {
			return nil, err
		}
		args = append(args, "--image="+path)
	case frames2video:
		var firstFrame, lastFrame *media.Reference
		for i := range request.Images {
			switch request.Images[i].Role {
			case roleFirstFrame:
				firstFrame = &request.Images[i]
			case roleLastFrame:
				lastFrame = &request.Images[i]
			}
		}
		if firstFrame == nil || lastFrame == nil || len(request.Images) != 2 {
			return nil, &media.BadRequestError{Param: "content", Message: "frames2video takes one image with role first_frame and one with role last_frame"}
		}
		firstPath, err := inputFile(*firstFrame, "first", "content.first_frame")
		if err != nil {
			return nil, err
		}
		lastPath, err := inputFile(*lastFrame, "last", "content.last_frame")
		if err != nil {
			return nil, err
		}
		args = append(args, "--first="+firstPath, "--last="+lastPath)
	case multimodal2video:
		for _, inputs := range []struct {
			refs []media.Reference
			flag string
		}{{request.Images, "image"}, {request.Videos, "video"}, {request.Audios, "audio"}} {
			for i, ref := range inputs.refs {
				path, err := inputFile(ref, fmt.Sprintf("%s%d", inputs.flag, i), "content."+inputs.flag+"_url")
				if err != nil {
					return nil, err
				}
				args = append(args, "--"+inputs.flag+"="+path)
			}
		}
	}
	return args, nil
}

const (
	minStoryImages = 2
	maxStoryImages = 20
)

func formatSeconds(seconds float64) string {
	return strconv.FormatFloat(seconds, 'f', -1, 64)
}

// multiframeArgs builds a multi-image story. The CLI fixes the model, infers the ratio from the first image
// and takes durations per transition, so an overall duration or ratio is rejected rather than dropped.
func (dreaminaCLI) multiframeArgs(ctx context.Context, backend *Backend, args []string, request *media.Request, inputDir string) ([]string, error) {
	switch {
	case request.DurationSeconds > 0:
		return nil, &media.BadRequestError{Param: "duration", Message: "multiframe2video takes durations per transition (transitions[].duration), not an overall duration"}
	case asksForFixedRatio(request):
		return nil, &media.BadRequestError{Param: "ratio", Message: "multiframe2video infers the ratio from the first image and takes no ratio"}
	case len(request.Images) < minStoryImages || len(request.Images) > maxStoryImages:
		return nil, &media.BadRequestError{Param: "content", Message: fmt.Sprintf("multiframe2video takes %d-%d images, got %d", minStoryImages, maxStoryImages, len(request.Images))}
	case len(request.Videos)+len(request.Audios) > 0:
		return nil, &media.BadRequestError{Param: "content", Message: "multiframe2video takes images only"}
	}
	transitionsNeeded := len(request.Images) - 1
	isTwoImageStory := transitionsNeeded == 1
	mayOmitTransitions := isTwoImageStory && len(request.Transitions) == 0
	if len(request.Transitions) != transitionsNeeded && !mayOmitTransitions {
		return nil, &media.BadRequestError{Param: "transitions", Message: fmt.Sprintf("%d images need %d transitions, got %d", len(request.Images), transitionsNeeded, len(request.Transitions))}
	}
	var framePaths []string
	for i, ref := range request.Images {
		path, err := backend.writeInputFile(ctx, ref, inputDir, fmt.Sprintf("frame%02d", i), "content.image_url")
		if err != nil {
			return nil, err
		}
		framePaths = append(framePaths, path)
	}
	args = append(args, "--images="+strings.Join(framePaths, ","))

	if isTwoImageStory {
		return append(args, twoImageStoryArgs(request)...), nil
	}
	transitionsWithDuration := 0
	for _, transition := range request.Transitions {
		if transition.DurationSeconds > 0 {
			transitionsWithDuration++
		}
	}
	if transitionsWithDuration != 0 && transitionsWithDuration != transitionsNeeded {
		return nil, &media.BadRequestError{Param: "transitions", Message: "give every transition a duration, or none (the CLI then uses 3 seconds each)"}
	}
	for _, transition := range request.Transitions {
		args = append(args, "--transition-prompt="+transition.Prompt)
		if transition.DurationSeconds > 0 {
			args = append(args, "--transition-duration="+formatSeconds(transition.DurationSeconds))
		}
	}
	return args, nil
}

// twoImageStoryArgs are the CLI's shorthand for two images: --prompt and --duration in place of the
// per-transition flags.
func twoImageStoryArgs(request *media.Request) []string {
	prompt, durationSeconds := request.Prompt, 0.0
	if len(request.Transitions) == 1 {
		if request.Transitions[0].Prompt != "" {
			prompt = request.Transitions[0].Prompt
		}
		durationSeconds = request.Transitions[0].DurationSeconds
	}
	var args []string
	if prompt != "" {
		args = append(args, "--prompt="+prompt)
	}
	if durationSeconds > 0 {
		args = append(args, "--duration="+formatSeconds(durationSeconds))
	}
	return args
}

func (c dreaminaCLI) submitVideo(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request) (media.Submitted, error) {
	inputDir, err := os.MkdirTemp("", "loom-dreamina-")
	if err != nil {
		return media.Submitted{}, err
	}
	defer os.RemoveAll(inputDir)
	args, err := c.videoArgs(ctx, backend, model, request, inputDir)
	if err != nil {
		return media.Submitted{}, err
	}
	submitID, err := c.submit(ctx, backend, p, args)
	if err != nil {
		return media.Submitted{}, err
	}
	return media.Submitted{ID: submitID, Credits: c.taskCredits(ctx, submitID)}, nil
}

// submit runs a generator subcommand and returns the submit_id. Unless the CLI plainly rejected the request, a
// failure here may come after it submitted, and charged for, the task: the caller is told not to retry, or it
// could pay twice.
func (c dreaminaCLI) submit(ctx context.Context, backend *Backend, p *provider.Provider, args []string) (string, error) {
	output, err := runCommand(ctx, string(c), submitTimeout, args...)
	if err != nil {
		return "", &media.UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": " + err.Error(), NoRetry: true}
	}
	var submitted taskOutput
	if decodeFirstJSON(output, &submitted) != nil {
		err := errorFromTextOutput(p, output)
		if upstreamError, ok := err.(*media.UpstreamError); ok {
			upstreamError.NoRetry = true
		}
		return "", err
	}
	if submitted.GenStatus == genFail || submitted.SubmitID == "" {
		reason := submitted.FailReason
		if reason == "" {
			reason = firstLine(output)
		}
		if isCallerMistake(reason) || submitted.SubmitID == "" {
			return "", &media.BadRequestError{Message: p.ID + " rejected the request: " + reason}
		}
		return "", &media.UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": " + reason, NoRetry: true} // the task exists
	}
	backend.Log.Info("dreamina task submitted", "subcommand", args[0], "submit_id", submitted.SubmitID)
	return submitted.SubmitID, nil
}

// errorFromTextOutput explains CLI output that has no JSON: a usage error, a transient server error, or an
// expired login.
func errorFromTextOutput(p *provider.Provider, output string) error {
	if isCallerMistake(output) {
		return &media.BadRequestError{Message: p.ID + " rejected the request: " + firstLine(output)}
	}
	message := fmt.Sprintf("%s: unexpected CLI output: %s", p.ID, firstLine(output))
	if mentionsLogin(output) {
		message += " (the Dreamina login may have expired; run `dreamina login` on this machine)"
	}
	return &media.UpstreamError{Status: http.StatusBadGateway, Message: message}
}

func mentionsLogin(output string) bool {
	lowered := strings.ToLower(output)
	return strings.Contains(lowered, "login") || strings.Contains(lowered, "token") || strings.Contains(lowered, "auth")
}

func (c dreaminaCLI) queryVideo(ctx context.Context, _ *Backend, p *provider.Provider, submitID string) (media.Task, error) {
	result, err := c.queryResult(ctx, p, submitID)
	if err != nil {
		return media.Task{}, err
	}
	switch result.GenStatus {
	case genSuccess:
		urls, err := outputURLs(p, submitID, result, videoKind)
		if err != nil {
			return media.Task{}, err
		}
		return media.Task{Status: media.TaskSucceeded, URLs: urls}, nil
	case genFail:
		reason := result.FailReason
		if reason == "" {
			reason = "Dreamina gave no reason"
		}
		return media.Task{Status: media.TaskFailed, Error: reason}, nil
	}
	if result.isQueued() {
		return media.Task{Status: media.TaskQueued}, nil
	}
	return media.Task{Status: media.TaskRunning}, nil
}

func (c dreaminaCLI) queryResult(ctx context.Context, p *provider.Provider, submitID string) (taskOutput, error) {
	output, err := runCommand(ctx, string(c), queryTimeout, "query_result", "--submit_id="+submitID)
	if err != nil {
		return taskOutput{}, &media.UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": " + err.Error()}
	}
	var result taskOutput
	if decodeFirstJSON(output, &result) != nil {
		if strings.Contains(strings.ToLower(output), "not found") {
			return taskOutput{}, &media.UpstreamError{Status: http.StatusNotFound, Message: fmt.Sprintf("%s: no task %s", p.ID, submitID)}
		}
		return taskOutput{}, errorFromTextOutput(p, output)
	}
	return result, nil
}

// outputURLs returns a finished task's links of one kind, on Dreamina's CDNs. They need no login and expire
// (image links after about an hour and a half); each query_result gives fresh ones.
func outputURLs(p *provider.Provider, submitID string, result taskOutput, kind string) ([]string, error) {
	var urls []string
	if result.ResultJSON != nil {
		for _, file := range result.ResultJSON.Images {
			if kind == imageKind && file.ImageURL != "" {
				urls = append(urls, file.ImageURL)
			}
		}
		for _, file := range result.ResultJSON.Videos {
			if kind == videoKind && file.VideoURL != "" {
				urls = append(urls, file.VideoURL)
			}
		}
	}
	if len(urls) == 0 {
		return nil, &media.UpstreamError{Status: http.StatusBadGateway, Message: fmt.Sprintf("%s: task %s succeeded but gave no %s link", p.ID, submitID, kind)}
	}
	return urls, nil
}

var widthByHeightPattern = regexp.MustCompile(`^(\d+)\s*[xX]\s*(\d+)$`)

type resolutionTier struct {
	name                        string
	minSide, maxSide, maxPixels int
}

func (t resolutionTier) holds(width, height int) bool {
	return width >= t.minSide && width <= t.maxSide && height >= t.minSide && height <= t.maxSide && width*height <= t.maxPixels
}

// The custom width/height limits per resolution_type, from `dreamina text2image -h`.
var resolutionTiers = []resolutionTier{
	{"2k", 768, 3072, 4194304}, // first: every model supports 2k
	{"4k", 1536, 6240, 16777216},
	{"1k", 512, 2016, 1763584},
	{"1.5k", 972, 2268, 2359296},
}

const (
	defaultResolutionTier = "2k"
	sizeAuto              = "auto"
	maxReferenceImages    = 10
)

// sizeArgs maps size to --resolution_type (and --width/--height). A tier ("2k") is used as is; a width x
// height goes into the first tier whose limits hold it.
func sizeArgs(size, ratio string) ([]string, error) {
	size = strings.ToLower(strings.TrimSpace(size))
	if size == "" || size == sizeAuto {
		size = defaultResolutionTier
	}
	widthAndHeight := widthByHeightPattern.FindStringSubmatch(size)
	if widthAndHeight == nil {
		args := []string{"--resolution_type=" + size}
		if ratio != "" {
			args = append(args, "--ratio="+ratio)
		}
		return args, nil
	}
	if ratio != "" {
		return nil, &media.BadRequestError{Param: "ratio", Message: "ratio and a width x height size are mutually exclusive"}
	}
	width, _ := strconv.Atoi(widthAndHeight[1])
	height, _ := strconv.Atoi(widthAndHeight[2])
	for _, tier := range resolutionTiers {
		if tier.holds(width, height) {
			return []string{"--resolution_type=" + tier.name, "--width=" + widthAndHeight[1], "--height=" + widthAndHeight[2]}, nil
		}
	}
	return nil, &media.BadRequestError{Param: "size", Message: fmt.Sprintf("size %dx%d fits no resolution tier (each side 512-6240, at most 16777216 pixels)", width, height)}
}

func (c dreaminaCLI) generateImages(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request) (media.Images, error) {
	if len(request.Images) > maxReferenceImages {
		return media.Images{}, &media.BadRequestError{Param: "image", Message: fmt.Sprintf("at most %d reference images, got %d", maxReferenceImages, len(request.Images))}
	}
	sizeFlags, err := sizeArgs(request.Size, request.Ratio)
	if err != nil {
		return media.Images{}, err
	}
	inputDir, err := os.MkdirTemp("", "loom-dreamina-")
	if err != nil {
		return media.Images{}, err
	}
	defer os.RemoveAll(inputDir)

	args := []string{"text2image"}
	if len(request.Images) > 0 {
		args[0] = "image2image"
		var referencePaths []string
		for i, ref := range request.Images {
			path, err := backend.writeInputFile(ctx, ref, inputDir, fmt.Sprintf("ref%d", i), "image")
			if err != nil {
				return media.Images{}, err
			}
			referencePaths = append(referencePaths, path)
		}
		args = append(args, "--images="+strings.Join(referencePaths, ","))
	}
	args = append(args, "--poll=0", "--prompt="+request.Prompt, "--model_version="+model)
	args = append(args, sizeFlags...)
	if request.N > 0 {
		args = append(args, "--generate_num="+strconv.Itoa(request.N))
	}

	submitID, err := c.submit(ctx, backend, p, args)
	if err != nil {
		return media.Images{}, err
	}
	os.RemoveAll(inputDir) // the CLI has uploaded the references; no need to keep them through the wait
	credits := c.taskCredits(ctx, submitID)
	resumeCommand := fmt.Sprintf("`%s query_result --submit_id=%s`", c, submitID)
	return backend.awaitImages(ctx, p, request, submitID, resumeCommand, func(ctx context.Context) (imageTask, error) {
		result, err := c.queryResult(ctx, p, submitID)
		if err != nil {
			return imageTask{}, err
		}
		switch result.GenStatus {
		case genSuccess:
			urls, err := outputURLs(p, submitID, result, imageKind)
			return imageTask{isDone: true, urls: urls, credits: credits}, err
		case genFail:
			return imageTask{isDone: true, failureReason: result.FailReason}, nil
		}
		return imageTask{}, nil
	})
}
