package dreamina

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

// jimengCLI is jimeng-novel, Jimeng's canvas CLI, by its command. Its one-off commands (generate-image,
// generate-video, query-result) do what the Dreamina CLI's generators do, on a canvas: Loom keeps one, named
// Loom, for all it generates. With -j each command prints one JSON envelope on stdout (a line about the space
// in use goes to stderr) and exits non-zero when it failed (tried 2026-11-18, jimeng-novel 1.0.7).
type jimengCLI string

func (c jimengCLI) name() string { return string(c) }

func (jimengCLI) ownsTask(taskID string) bool { return strings.HasPrefix(taskID, jimengTaskPrefix) }

const jimengCanvasName = "Loom"

// A task submitted through jimeng-novel is jn.<thread_id>.<run_id>. A canvas has one thread; the run is the
// task.
const jimengTaskPrefix = "jn."

// jimeng-novel's error codes and task statuses, as it prints them.
const (
	jimengInvalidArgument = "INVALID_ARGUMENT"
	jimengTargetNotFound  = "TARGET_NOT_FOUND"

	jimengQueued    = "queued"
	jimengSucceeded = "succeeded"
	jimengFailed    = "failed"
)

// jimengModelByDreaminaVersion are the models both CLIs have: a provider's models keep the Dreamina CLI's
// names, so its providers.json works with either. A name not here is passed on as it is (jimeng-novel's own key
// for a model the Dreamina CLI lacks). Matched by the models' titles; the CLIs do not say they are the same.
var jimengModelByDreaminaVersion = map[string]string{
	"seedance2.0_vip":     "seedance2.0_vision",
	"seedance2.0fast_vip": "seedance2.0_fast_vision",
	"seedance2.5":         "Seedance_2.5",
	"5.0":                 "seedream_5.0",
	"5.0Pro":              "seedream_5.0_pro",
}

func jimengModelFor(upstreamModel string) string {
	if jimengModel, ok := jimengModelByDreaminaVersion[upstreamModel]; ok {
		return jimengModel
	}
	return upstreamModel
}

// jimengEnvelope is what jimeng-novel prints with -j.
type jimengEnvelope struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  *struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Hint      string `json:"hint"`
		Submitted *bool  `json:"submitted"` // false: nothing was submitted, so nothing was charged
	} `json:"error"`
}

type jimengError struct {
	Code, Message  string
	MayBeSubmitted bool // only a plain false from the CLI says the task does not exist
}

func (e *jimengError) Error() string { return e.Code + ": " + e.Message }

func hasJimengCode(err error, code string) bool {
	var jimengErr *jimengError
	return errors.As(err, &jimengErr) && jimengErr.Code == code
}

// run runs one command with -j and decodes its envelope's data into dataInto, which is nil to drop the data.
func (c jimengCLI) run(ctx context.Context, timeout time.Duration, dataInto any, args ...string) error {
	command := string(c)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	subcommand := args[0]
	stdout, err := exec.CommandContext(ctx, command, append(args, "-j", "--full")...).Output()
	var envelope jimengEnvelope
	if json.Unmarshal(stdout, &envelope) != nil || envelope.Status == "" {
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("%s %s timed out after %s", command, subcommand, timeout)
		case errors.Is(err, exec.ErrNotFound):
			return fmt.Errorf("%q is not found on this process's PATH; set the provider's cli to its full path, which `which %s` prints in a terminal", command, command)
		case err != nil:
			var exitError *exec.ExitError
			if errors.As(err, &exitError) && len(exitError.Stderr) > 0 {
				return fmt.Errorf("%s %s: %s", command, subcommand, firstLine(string(exitError.Stderr)))
			}
			return fmt.Errorf("run %s %s: %w", command, subcommand, err)
		}
		return fmt.Errorf("%s %s: unexpected output: %s", command, subcommand, firstLine(string(stdout)))
	}
	if failure := envelope.Error; failure != nil {
		return &jimengError{Code: failure.Code, Message: failure.Message, MayBeSubmitted: failure.Submitted == nil || *failure.Submitted}
	}
	if dataInto == nil {
		return nil
	}
	return json.Unmarshal(envelope.Data, dataInto)
}

// submitFailure turns a failed submit into what the caller is told: the CLI refusing an argument is the
// caller's to fix; anything else may have left a task behind, unless the CLI says nothing was submitted.
func submitFailure(p *provider.Provider, err error) error {
	var jimengErr *jimengError
	if !errors.As(err, &jimengErr) {
		return &media.UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": " + err.Error(), NoRetry: true}
	}
	if jimengErr.Code == jimengInvalidArgument {
		return &media.BadRequestError{Message: p.ID + " rejected the request: " + jimengErr.Message}
	}
	message := p.ID + ": " + jimengErr.Error()
	if isLoginCode(jimengErr.Code) {
		message += " (run `" + JimengCommand + " login` on this machine)"
		presetCLI.expire()
	}
	return &media.UpstreamError{Status: http.StatusBadGateway, Code: jimengErr.Code, Message: message, NoRetry: jimengErr.MayBeSubmitted}
}

func isLoginCode(code string) bool {
	upper := strings.ToUpper(code)
	return strings.Contains(upper, "AUTH") || strings.Contains(upper, "LOGIN")
}

// jimengCanvases are the canvases found: kept for the process, as looking one up lists them all.
var jimengCanvases = struct {
	sync.Mutex
	idByCLI map[jimengCLI]string
}{idByCLI: map[jimengCLI]string{}}

const canvasListLimit = "100"

// canvasID is the id of the account's canvas named Loom, made when there is none.
func (c jimengCLI) canvasID(ctx context.Context) (string, error) {
	jimengCanvases.Lock()
	defer jimengCanvases.Unlock()
	if id := jimengCanvases.idByCLI[c]; id != "" {
		return id, nil
	}
	id, err := c.findCanvas(ctx)
	if err == nil && id == "" {
		id, err = c.createCanvas(ctx)
	}
	if err != nil {
		return "", err
	}
	jimengCanvases.idByCLI[c] = id
	return id, nil
}

func (c jimengCLI) findCanvas(ctx context.Context) (string, error) {
	var canvases struct {
		Items []struct {
			Name      string `json:"name"`
			ProjectID string `json:"projectId"`
		} `json:"items"`
	}
	if err := c.run(ctx, queryTimeout, &canvases, "canvas", "list", "--limit", canvasListLimit); err != nil {
		return "", err
	}
	for _, canvas := range canvases.Items {
		if canvas.Name == jimengCanvasName {
			return canvas.ProjectID, nil
		}
	}
	return "", nil
}

func (c jimengCLI) createCanvas(ctx context.Context) (string, error) {
	var created struct {
		ProjectID string `json:"projectId"`
	}
	if err := c.run(ctx, queryTimeout, &created, "canvas", "create", "--name", jimengCanvasName); err != nil {
		return "", err
	}
	if created.ProjectID == "" {
		return "", fmt.Errorf("%s canvas create gave no projectId", c)
	}
	return created.ProjectID, nil
}

func (c jimengCLI) forgetCanvas() {
	jimengCanvases.Lock()
	delete(jimengCanvases.idByCLI, c)
	jimengCanvases.Unlock()
}

// submit runs generate-image or generate-video on Loom's canvas and returns the task's id. A canvas deleted
// since it was found is looked for, or made, again.
func (c jimengCLI) submit(ctx context.Context, backend *Backend, p *provider.Provider, args []string) (string, error) {
	var submitted struct {
		ThreadID string `json:"thread_id"`
		RunID    string `json:"run_id"`
	}
	subcommand, flags := args[0], args[1:]
	for attempt := 0; ; attempt++ {
		canvasID, err := c.canvasID(ctx)
		if err != nil {
			return "", submitFailure(p, err)
		}
		err = c.run(ctx, submitTimeout, &submitted, append([]string{subcommand, "--project-id", canvasID}, flags...)...)
		if isFirstAttempt := attempt == 0; isFirstAttempt && hasJimengCode(err, jimengTargetNotFound) {
			c.forgetCanvas()
			continue
		}
		if err != nil {
			return "", submitFailure(p, err)
		}
		break
	}
	if submitted.ThreadID == "" || submitted.RunID == "" {
		return "", &media.UpstreamError{Status: http.StatusBadGateway, NoRetry: true, Message: fmt.Sprintf("%s: %s %s gave no task id", p.ID, c, subcommand)}
	}
	backend.Log.Info("jimeng task submitted", "subcommand", subcommand, "thread_id", submitted.ThreadID, "run_id", submitted.RunID)
	return jimengTaskPrefix + submitted.ThreadID + "." + submitted.RunID, nil
}

func splitJimengTaskID(taskID string) (threadID, runID string, ok bool) {
	threadID, runID, ok = strings.Cut(strings.TrimPrefix(taskID, jimengTaskPrefix), ".")
	return threadID, runID, ok && threadID != "" && runID != ""
}

// jimengResult is query-result's data.
type jimengResult struct {
	Status    string `json:"status"` // running | succeeded | anything else once completed: failed
	Completed bool   `json:"completed"`
	Error     string `json:"error_message"`
	Credits   *struct {
		Deducted    float64 `json:"deducted"`
		PreDeducted float64 `json:"preDeducted"`
	} `json:"credits"`
	Images []jimengAsset `json:"images"`
	Videos []jimengAsset `json:"videos"`
}

type jimengAsset struct {
	URL string `json:"download_url"`
}

// credits is what the task costs: what was taken once it is settled, what is held for it before.
func (r jimengResult) credits() *float64 {
	if r.Credits == nil {
		return nil
	}
	credits := r.Credits.Deducted
	if credits == 0 {
		credits = r.Credits.PreDeducted
	}
	if credits == 0 {
		return nil
	}
	return &credits
}

// urls are the task's links of one kind, which need no login.
func (r jimengResult) urls(kind string) []string {
	assets := r.Images
	if kind == videoKind {
		assets = r.Videos
	}
	var urls []string
	for _, asset := range assets {
		if asset.URL != "" {
			urls = append(urls, asset.URL)
		}
	}
	return urls
}

func (c jimengCLI) queryResult(ctx context.Context, p *provider.Provider, taskID string) (jimengResult, error) {
	errNoSuchTask := &media.UpstreamError{Status: http.StatusNotFound, Message: fmt.Sprintf("%s: no task %s", p.ID, taskID)}
	threadID, runID, ok := splitJimengTaskID(taskID)
	if !ok {
		return jimengResult{}, errNoSuchTask
	}
	var result jimengResult
	err := c.run(ctx, queryTimeout, &result, "query-result", "--thread-id", threadID, "--run-id", runID)
	switch {
	case hasJimengCode(err, jimengTargetNotFound):
		return jimengResult{}, errNoSuchTask
	case err != nil:
		return jimengResult{}, &media.UpstreamError{Status: http.StatusBadGateway, Message: p.ID + ": " + err.Error()}
	}
	return result, nil
}

// failureReason reports whether the task is over without having succeeded, and why.
func (r jimengResult) failureReason() (reason string, hasFailed bool) {
	if r.Status == jimengSucceeded || !r.Completed && r.Status != jimengFailed {
		return "", false
	}
	if r.Error != "" {
		return r.Error, true
	}
	return "Jimeng gave no reason (" + r.Status + ")", true
}

// unavailable is a 400 for what the Dreamina CLI does and jimeng-novel's one-off commands cannot: it names what
// was asked for, says why this machine cannot do it, and what to do instead.
func (c jimengCLI) unavailable(p *provider.Provider, param, what, instead string) error {
	message := fmt.Sprintf("%s cannot make %s here: on this machine it runs through %s, whose generate commands have no option for it. %s",
		p.ID, what, filepath.Base(string(c)), instead)
	return &media.BadRequestError{Param: param, Message: message}
}

const orUseDreaminaCLI = "Or install and log in to the Dreamina CLI (`" + UpdateCommand + "`, then `dreamina login`), which Loom then uses instead."

// videoArgs maps a request to generate-video. Its images, videos and audio are references; a first or last
// frame is set on a canvas node, not by this command, so those are refused rather than sent as references.
func (c jimengCLI) videoArgs(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request, inputDir string) ([]string, error) {
	switch {
	case len(request.Transitions) > 0:
		return nil, c.unavailable(p, "transitions", "a multi-image story (transitions)", orUseDreaminaCLI)
	case request.Mode != "" && request.Mode != text2video && request.Mode != multimodal2video:
		return nil, c.unavailable(p, "mode", "a video in mode "+request.Mode,
			fmt.Sprintf("Leave mode out, or use %s or %s. %s", text2video, multimodal2video, orUseDreaminaCLI))
	case request.Mode == text2video && len(request.Images)+len(request.Videos)+len(request.Audios) > 0:
		return nil, &media.BadRequestError{Param: "content", Message: "text2video takes no images, videos or audio"}
	}
	const asReference = "To use the image as a reference instead, give it \"role\": \"reference_image\". "
	isOnlyInput := len(request.Images) == 1 && len(request.Videos)+len(request.Audios) == 0
	for i, image := range request.Images {
		switch {
		case image.Role == roleFirstFrame || image.Role == roleLastFrame:
			return nil, c.unavailable(p, "content", fmt.Sprintf("a video from a %s (content[%d].role is %q)", strings.ReplaceAll(image.Role, "_", " "), i, image.Role),
				asReference+orUseDreaminaCLI)
		// One image without a role is the first frame, as the Dreamina CLI and Ark take it.
		case image.Role == "" && isOnlyInput && request.Mode != multimodal2video:
			return nil, c.unavailable(p, "content", "a video from a first frame (a single image with no role is the first frame)",
				asReference+orUseDreaminaCLI)
		}
	}
	args := []string{"generate-video", "--model", jimengModelFor(model)}
	if request.Prompt != "" {
		args = append(args, "--prompt", request.Prompt)
	}
	if request.DurationSeconds > 0 {
		args = append(args, "--duration", strconv.Itoa(request.DurationSeconds))
	}
	if asksForFixedRatio(request) {
		args = append(args, "--ratio", request.Ratio)
	}
	if request.Resolution != "" {
		args = append(args, "--resolution", request.Resolution)
	}
	for _, inputs := range []struct {
		refs        []media.Reference
		flag, param string
	}{{request.Images, "image", "content.image_url"}, {request.Videos, "video", "content.video_url"}, {request.Audios, "audio", "content.audio_url"}} {
		for i, ref := range inputs.refs {
			path, err := backend.writeInputFile(ctx, ref, inputDir, fmt.Sprintf("%s%d", inputs.flag, i), inputs.param)
			if err != nil {
				return nil, err
			}
			args = append(args, "--"+inputs.flag, path)
		}
	}
	return args, nil
}

func (c jimengCLI) submitVideo(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request) (media.Submitted, error) {
	inputDir, err := os.MkdirTemp("", "loom-jimeng-")
	if err != nil {
		return media.Submitted{}, err
	}
	defer os.RemoveAll(inputDir)
	args, err := c.videoArgs(ctx, backend, p, model, request, inputDir)
	if err != nil {
		return media.Submitted{}, err
	}
	taskID, err := c.submit(ctx, backend, p, args)
	if err != nil {
		return media.Submitted{}, err
	}
	submitted := media.Submitted{ID: taskID}
	if result, err := c.queryResult(ctx, p, taskID); err == nil { // what is held for it is what it costs
		submitted.Credits = result.credits()
	}
	return submitted, nil
}

func (c jimengCLI) queryVideo(ctx context.Context, _ *Backend, p *provider.Provider, taskID string) (media.Task, error) {
	result, err := c.queryResult(ctx, p, taskID)
	if err != nil {
		return media.Task{}, err
	}
	if reason, hasFailed := result.failureReason(); hasFailed {
		return media.Task{Status: media.TaskFailed, Error: reason}, nil
	}
	switch result.Status {
	case jimengSucceeded:
		urls := result.urls(videoKind)
		if len(urls) == 0 {
			return media.Task{}, &media.UpstreamError{Status: http.StatusBadGateway, Message: fmt.Sprintf("%s: task %s succeeded but gave no video link", p.ID, taskID)}
		}
		return media.Task{Status: media.TaskSucceeded, URLs: urls}, nil
	case jimengQueued:
		return media.Task{Status: media.TaskQueued}, nil
	}
	return media.Task{Status: media.TaskRunning}, nil
}

// imageArgs maps a request to generate-image, which takes a resolution tier and a ratio, not a width and height.
func (c jimengCLI) imageArgs(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request, inputDir string) ([]string, error) {
	args := []string{"generate-image", "--model", jimengModelFor(model), "--prompt", request.Prompt}
	switch size := strings.ToLower(strings.TrimSpace(request.Size)); {
	case size == "" || size == sizeAuto: // the model's own
	case widthByHeightPattern.MatchString(size):
		return nil, c.unavailable(p, "size", "an image of an exact width x height ("+size+")",
			"Give size as a tier (1k, 2k, 4k) and the shape as ratio (16:9), or leave size out. "+orUseDreaminaCLI)
	default:
		args = append(args, "--resolution", strings.ToUpper(size))
	}
	if request.Ratio != "" {
		args = append(args, "--ratio", request.Ratio)
	}
	if request.N > 0 {
		args = append(args, "--generate-image-count", strconv.Itoa(request.N))
	}
	for i, ref := range request.Images {
		path, err := backend.writeInputFile(ctx, ref, inputDir, fmt.Sprintf("ref%d", i), "image")
		if err != nil {
			return nil, err
		}
		args = append(args, "--image", path)
	}
	return args, nil
}

func (c jimengCLI) generateImages(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request) (media.Images, error) {
	inputDir, err := os.MkdirTemp("", "loom-jimeng-")
	if err != nil {
		return media.Images{}, err
	}
	defer os.RemoveAll(inputDir)
	args, err := c.imageArgs(ctx, backend, p, model, request, inputDir)
	if err != nil {
		return media.Images{}, err
	}
	taskID, err := c.submit(ctx, backend, p, args)
	if err != nil {
		return media.Images{}, err
	}
	os.RemoveAll(inputDir) // uploaded: no need to keep the references through the wait
	threadID, runID, _ := splitJimengTaskID(taskID)
	resumeCommand := fmt.Sprintf("`%s query-result --thread-id %s --run-id %s`", c, threadID, runID)
	return backend.awaitImages(ctx, p, request, taskID, resumeCommand, func(ctx context.Context) (imageTask, error) {
		result, err := c.queryResult(ctx, p, taskID)
		if err != nil {
			return imageTask{}, err
		}
		if reason, hasFailed := result.failureReason(); hasFailed {
			return imageTask{isDone: true, failureReason: reason}, nil
		}
		return imageTask{isDone: result.Status == jimengSucceeded, urls: result.urls(imageKind), credits: result.credits()}, nil
	})
}

// models lists jimeng-novel's image and video models. One the Dreamina CLI has too keeps the name and the
// upstream name it has there, so a provider's models stay as they are whichever CLI is in use; the others are
// named by their own keys, which only jimeng-novel takes.
func (c jimengCLI) models(ctx context.Context) ([]vendors.Model, error) {
	var listed struct {
		Models []struct {
			ID   string `json:"modelId"`
			Kind string `json:"kind"`
		} `json:"models"`
	}
	if err := c.run(ctx, queryTimeout, &listed, "model", "list"); err != nil {
		return nil, err
	}
	dreaminaVersionByJimengModel := map[string]string{}
	for dreaminaVersion, jimengModel := range jimengModelByDreaminaVersion {
		dreaminaVersionByJimengModel[jimengModel] = dreaminaVersion
	}
	var models []vendors.Model
	for _, model := range listed.Models {
		if model.Kind != imageKind && model.Kind != videoKind {
			continue
		}
		if dreaminaVersion, isShared := dreaminaVersionByJimengModel[model.ID]; isShared {
			models = append(models, vendors.Model{ID: modelName(model.Kind, dreaminaVersion), Upstream: dreaminaVersion, Kind: model.Kind})
			continue
		}
		models = append(models, vendors.Model{ID: strings.ToLower(strings.ReplaceAll(model.ID, "_", "-")), Upstream: model.ID, Kind: model.Kind})
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("`%s model list` lists no image or video models", c)
	}
	return models, nil
}

func (c jimengCLI) isLoggedIn(ctx context.Context) bool {
	isLoggedIn, _ := c.loginState(ctx)
	return isLoggedIn
}

// loginState runs `jimeng-novel status`, which prints {"logged_in": …} on its own, without an envelope.
func (c jimengCLI) loginState(ctx context.Context) (isLoggedIn bool, err error) {
	output, err := runCommand(ctx, string(c), accountTimeout, "status")
	if err != nil {
		return false, err
	}
	var state struct {
		LoggedIn *bool `json:"logged_in"`
	}
	if decodeFirstJSON(output, &state) != nil || state.LoggedIn == nil {
		return false, errors.New(firstLine(output))
	}
	return *state.LoggedIn, nil
}

func (c jimengCLI) balance(ctx context.Context) (float64, error) {
	var credit struct {
		Balance *float64 `json:"balance"`
	}
	if err := c.run(ctx, accountTimeout, &credit, "credit", "get"); err != nil {
		return 0, err
	}
	if credit.Balance == nil {
		return 0, fmt.Errorf("%s credit get gave no balance", c)
	}
	return *credit.Balance, nil
}

// status leaves Latest empty: jimeng-novel has no word on a newer version.
func (c jimengCLI) status(ctx context.Context) Status {
	status := Status{Tool: JimengCommand}
	isLoggedIn, err := c.loginState(ctx)
	switch {
	case err != nil:
		status.Error = err.Error()
	case !isLoggedIn:
		status.Login = string(c) + " login"
	default:
		status.LoggedIn = true
		if credits, err := c.balance(ctx); err != nil {
			status.Error = err.Error()
		} else {
			status.Credits = credits
		}
	}
	status.Version = c.version(ctx)
	return status
}

// version reads the word after the command's name in what `jimeng-novel version` prints:
// jimeng-novel 1.0.7 (commit).
func (c jimengCLI) version(ctx context.Context) string {
	output, err := runCommand(ctx, string(c), versionTimeout, "version")
	if err != nil {
		return ""
	}
	version := ""
	words := strings.Fields(output)
	for i := range words {
		if words[i] == JimengCommand && i+1 < len(words) {
			version = words[i+1]
		}
	}
	return version
}
