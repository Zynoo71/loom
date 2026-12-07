// Package loginpath gives Loom the PATH of the user's shell when macOS started it outside a terminal. Apps
// opened from the Finder or at login get only the system directories, so a CLI a provider names by command,
// such as dreamina in ~/.local/bin, would not be found there although it is in a terminal.
package loginpath

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// pathMark brackets PATH in the shell's output, which may carry other text.
const pathMark = "__LOOM_PATH__"

const (
	defaultMacOSShell = "/bin/zsh"
	shellTimeout      = 5 * time.Second
)

// When the shell fails, PATH stays as it was.
func UseShellPATH() error {
	if !wasStartedByMacOSOutsideTerminal() {
		return nil
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = defaultMacOSShell
	}
	path, err := readLoginShellPath(shell, shellTimeout)
	if err != nil {
		return err
	}
	return os.Setenv("PATH", path)
}

func wasStartedByMacOSOutsideTerminal() bool {
	return runtime.GOOS == "darwin" && os.Getenv("TERM") == ""
}

// The shell is interactive as well as a login shell, since PATH is often set in .zshrc.
func readLoginShellPath(shell string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, shell, "-ilc", `printf '`+pathMark+`%s`+pathMark+`' "$PATH"`).Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", shell, err)
	}
	_, afterOpeningMark, hasOpeningMark := strings.Cut(string(output), pathMark)
	path, _, hasClosingMark := strings.Cut(afterOpeningMark, pathMark)
	if !hasOpeningMark || !hasClosingMark || path == "" {
		return "", fmt.Errorf("%s printed no PATH", shell)
	}
	return path, nil
}
