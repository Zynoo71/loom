package dreamina

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/vendors"
)

// JimengCommand is the Jimeng canvas CLI's command: the same account's models through another CLI, which Loom
// uses in the Dreamina CLI's place when that is what this machine has.
const JimengCommand = "jimeng-novel"

// cli is one of Jimeng's two CLIs, by its command: all that differs between them. Supporting another is
// implementing this, and a line in pickCLI.
type cli interface {
	name() string // its command, for messages
	ownsTask(taskID string) bool

	submitVideo(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request) (media.Submitted, error)
	queryVideo(ctx context.Context, backend *Backend, p *provider.Provider, taskID string) (media.Task, error)
	generateImages(ctx context.Context, backend *Backend, p *provider.Provider, model string, request *media.Request) (media.Images, error)

	models(ctx context.Context) ([]vendors.Model, error)
	balance(ctx context.Context) (float64, error)
	isLoggedIn(ctx context.Context) bool
	status(ctx context.Context) Status
}

var _, _ cli = dreaminaCLI(""), jimengCLI("")

// pickCLI settles the CLI a provider's command means. A command of its user's own is used as written, as
// jimeng-novel when it is named so. The preset's (dreamina) stands for whichever of the two this machine has:
// the one installed; of two, the one logged in, the one used last first.
func pickCLI(ctx context.Context, command string) cli {
	if strings.HasPrefix(filepath.Base(command), "jimeng") {
		return jimengCLI(command)
	}
	if command != provider.DreaminaCommand {
		return dreaminaCLI(command)
	}
	return presetCLI.current(ctx)
}

// cliThatSubmitted is the CLI to ask after a task: the one that gave its id, which is not the one in use now
// when that has changed since the task was submitted.
func cliThatSubmitted(ctx context.Context, command, taskID string) cli {
	inUse := pickCLI(ctx, command)
	if inUse.ownsTask(taskID) {
		return inUse
	}
	for _, other := range []cli{dreaminaCLI(provider.DreaminaCommand), jimengCLI(JimengCommand)} {
		if other.ownsTask(taskID) {
			return other
		}
	}
	return pickCLI(ctx, command)
}

// detection keeps what pickCLI found for the preset's command, for a while: looking costs a run of each CLI.
type detection struct {
	mu         sync.Mutex
	cli        cli
	detectedAt time.Time
}

// One per process, as the machine is.
var presetCLI detection

const detectionLifetime = 5 * time.Minute

func (d *detection) current(ctx context.Context) cli {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cli != nil && time.Since(d.detectedAt) < detectionLifetime && isInstalled(d.cli.name()) {
		return d.cli
	}
	d.cli, d.detectedAt = detect(ctx, d.cli), time.Now()
	return d.cli
}

// expire makes the next request look again: the CLI in use said it is logged out, or Test was pressed. What
// was in use is still tried first.
func (d *detection) expire() {
	d.mu.Lock()
	d.detectedAt = time.Time{}
	d.mu.Unlock()
}

func isInstalled(command string) bool {
	_, err := exec.LookPath(command)
	return err == nil
}

// detect chooses between the two CLIs; lastUsed is tried first when both are there.
func detect(ctx context.Context, lastUsed cli) cli {
	dreamina, jimeng := cli(dreaminaCLI(provider.DreaminaCommand)), cli(jimengCLI(JimengCommand))
	switch hasDreamina, hasJimeng := isInstalled(dreamina.name()), isInstalled(jimeng.name()); {
	case !hasJimeng: // the Dreamina CLI, there or not: its error says neither is found
		return dreamina
	case !hasDreamina:
		return jimeng
	}
	candidates := []cli{dreamina, jimeng}
	if lastUsed == jimeng {
		candidates = []cli{jimeng, dreamina}
	}
	for _, candidate := range candidates {
		if candidate.isLoggedIn(ctx) {
			return candidate
		}
	}
	return candidates[0]
}
