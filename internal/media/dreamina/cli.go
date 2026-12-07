// Package dreamina runs the local Dreamina CLI as a media backend.
//
// Everything here follows `dreamina <subcommand> -h`. The CLI and its server validate values strictly
// (they reject rather than adjust), so Loom only maps fields to flags, checks request structure, and turns
// the CLI's rejections into 400s. It does not keep its own copy of the capability table.
package dreamina

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/vendors"
)

// taskOutput is what the CLI prints for submit, query_result and list_task entries.
type taskOutput struct {
	SubmitID   string `json:"submit_id"`
	GenStatus  string `json:"gen_status"` // genSuccess | genFail | anything else while in progress
	FailReason string `json:"fail_reason"`
	QueueInfo  *struct {
		QueueStatus string `json:"queue_status"`
		QueueIdx    int    `json:"queue_idx"`
	} `json:"queue_info"`
	ResultJSON *struct {
		Images []resultFile `json:"images"`
		Videos []resultFile `json:"videos"`
	} `json:"result_json"`
	CommerceInfo *struct {
		CreditCount *float64 `json:"credit_count"`
	} `json:"commerce_info"`
}

const (
	genSuccess = "success"
	genFail    = "fail"
)

func (o taskOutput) isQueued() bool {
	return o.QueueInfo != nil && o.QueueInfo.QueueIdx > 0
}

type resultFile struct {
	ImageURL string `json:"image_url"`
	VideoURL string `json:"video_url"`
}

// errNoJSON: the CLI printed only text, e.g. a missing flag or an expired login.
var errNoJSON = errors.New("no JSON in CLI output")

// runCommand returns the combined output: the CLI exits 0 even on usage errors and writes JSON on success and
// on most failures, so the output, not the exit code, is what counts.
func runCommand(ctx context.Context, command string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	combinedOutput, err := exec.CommandContext(ctx, command, args...).CombinedOutput()
	output := strings.TrimSpace(string(combinedOutput))
	if err != nil && output == "" {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s %s timed out after %s", command, args[0], timeout)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("the Dreamina CLI %q is not found on this process's PATH, nor is %s, which Loom uses in its place (an app opened from the Finder has only the system PATH); set the provider's cli to the full path of either, which `which %s` prints in a terminal", command, JimengCommand, command)
		}
		return "", fmt.Errorf("run %s %s: %w", command, args[0], err)
	}
	return output, nil
}

// decodeFirstJSON reads the first JSON object or array in output, which may have text around it.
func decodeFirstJSON(output string, into any) error {
	for i := 0; i < len(output); i++ {
		if output[i] != '{' && output[i] != '[' {
			continue
		}
		if json.NewDecoder(strings.NewReader(output[i:])).Decode(into) == nil {
			return nil
		}
	}
	return errNoJSON
}

// taskCredits is nil when list_task does not tell the task's cost.
func (c dreaminaCLI) taskCredits(ctx context.Context, submitID string) *float64 {
	output, err := runCommand(ctx, string(c), accountTimeout, "list_task", "--submit_id="+submitID, "--limit=1")
	if err != nil {
		return nil
	}
	var tasks []taskOutput
	if decodeFirstJSON(output, &tasks) != nil || len(tasks) == 0 || tasks[0].CommerceInfo == nil {
		return nil
	}
	return tasks[0].CommerceInfo.CreditCount
}

// How the CLI and its server word a missing or invalid parameter. Other failures at submit time (login, credit,
// compliance confirmation) are not the caller's doing.
var callerMistakePhrases = []string{"required flag", "invalid param", "must be", "should be", "not accepted",
	"mutually exclusive", "unknown flag", "invalid argument"}

func isCallerMistake(failReason string) bool {
	lowered := strings.ToLower(failReason)
	for _, phrase := range callerMistakePhrases {
		if strings.Contains(lowered, phrase) {
			return true
		}
	}
	return false
}

const maxErrorLineBytes = 300

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if len(line) > maxErrorLineBytes {
		line = line[:maxErrorLineBytes] + "…"
	}
	return line
}

func init() { vendors.CLIModels, vendors.CLICredits = Models, Credits }

func Models(ctx context.Context, command string) ([]vendors.Model, error) {
	return pickCLI(ctx, command).models(ctx)
}

var modelVersionsInHelp = regexp.MustCompile(`--model_version string\s+supported values: ([^;\n]+)`)

// models reads the image and video models from the CLI's own help, so a CLI upgrade needs no change in
// Loom: the name Loom gives each, the CLI's --model_version value, and its kind. Each generator lists its
// own (seedance1.5pro is in image2video but not text2video), so it reads them all, in parallel, as each
// help takes the CLI about half a second; multiframe2video's model is fixed and lists none.
func (c dreaminaCLI) models(ctx context.Context) ([]vendors.Model, error) {
	command := string(c)
	type generatorOfKind struct{ subcommand, kind string }
	generators := []generatorOfKind{{"text2image", imageKind}, {"image2image", imageKind}}
	for _, mode := range videoModes {
		generators = append(generators, generatorOfKind{mode, videoKind})
	}
	helps, errs := make([]string, len(generators)), make([]error, len(generators))
	var running sync.WaitGroup
	for i, generator := range generators {
		running.Go(func() { helps[i], errs[i] = runCommand(ctx, command, queryTimeout, generator.subcommand, "-h") })
	}
	running.Wait()
	var models []vendors.Model
	isListedByVersion := map[string]bool{}
	for i, generator := range generators {
		if errs[i] != nil {
			return nil, errs[i]
		}
		supportedValues := modelVersionsInHelp.FindStringSubmatch(helps[i])
		if supportedValues == nil {
			continue
		}
		for _, version := range strings.Split(supportedValues[1], ",") {
			if version = strings.TrimSpace(version); version != "" && !isListedByVersion[version] {
				isListedByVersion[version] = true
				models = append(models, vendors.Model{ID: modelName(generator.kind, version), Upstream: version, Kind: generator.kind})
			}
		}
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("`%s text2image -h` and the other generators list no --model_version values", command)
	}
	return models, nil
}

// modelName writes a --model_version value out in full, the way Ark names its models. Image versions are
// bare numbers, so they get the family name: 5.0Pro → seedream-5.0-pro, seedance2.0fast_vip →
// seedance-2.0-fast-vip.
func modelName(kind, version string) string {
	if kind == imageKind {
		version = "seedream" + version
	}
	isNumeric := func(char byte) bool { return char >= '0' && char <= '9' || char == '.' }
	var name strings.Builder
	for i := 0; i < len(version); i++ {
		switch {
		case version[i] == '_':
			name.WriteByte('-')
			continue
		case i > 0 && version[i-1] != '_' && isNumeric(version[i]) != isNumeric(version[i-1]):
			name.WriteByte('-')
		}
		name.WriteByte(version[i])
	}
	return strings.ToLower(name.String())
}
