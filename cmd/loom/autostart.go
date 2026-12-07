package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zynoo71/loom/internal/autostart"
	"github.com/Zynoo71/loom/internal/config"
)

// On keeps this process's settings (LOOM_*), so it is to be run the way Loom is run.
func runAutostartCommand(args []string, stdout, stderr io.Writer, isColorDisabled bool) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "loom:", err)
		return exitFailure
	}
	switch {
	case len(args) == 0:
		isOn, err := autostart.IsEnabled()
		if err != nil {
			return fail(err)
		}
		if !isOn {
			fprintlnStyled(stdout, isColorDisabled, "off", muted("· loom autostart on to open Loom when you log in"))
			return exitOK
		}
		loginFilePath, _ := autostart.Path()
		fprintlnStyled(stdout, isColorDisabled, "on", muted("· "+loginFilePath))
		return exitOK
	case len(args) == 1 && args[0] == "on":
		thisLoom, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		if thisLoom, err = filepath.EvalSymlinks(thisLoom); err != nil {
			return fail(err)
		}
		executable, executableArgs := loginItem(thisLoom)
		if err := autostart.Enable(executable, executableArgs, autostart.Env()); err != nil {
			return fail(err)
		}
		env, err := config.LoadEnv(os.Getenv)
		if err != nil {
			return fail(err)
		}
		fprintlnStyled(stdout, isColorDisabled, ok("✓"), "at login Loom runs", strings.Join(append([]string{executable}, executableArgs...), " "), muted("· providers.json: "+env.ProvidersPath))
		return exitOK
	case len(args) == 1 && args[0] == "off":
		if err := autostart.Disable(); err != nil {
			return fail(err)
		}
		fprintlnStyled(stdout, isColorDisabled, ok("✓"), "Loom no longer opens at login", muted("(one already running keeps running)"))
		return exitOK
	}
	fmt.Fprintln(stderr, "usage: loom autostart [on|off]")
	return exitUsage
}

// loginItem is what opens at login for the loom at loomPath: the app, when that is the loom inside Loom.app
// (Contents/Helpers/loom; the app starts the gateway itself); else the gateway alone.
func loginItem(loomPath string) (executable string, args []string) {
	parentDirectory := filepath.Dir(loomPath)
	appContents := filepath.Dir(parentDirectory)
	isInsideApp := filepath.Base(parentDirectory) == "Helpers" && strings.HasSuffix(appContents, ".app/Contents")
	if isInsideApp {
		return filepath.Join(appContents, "MacOS", "Loom"), nil
	}
	return loomPath, []string{"serve"}
}
