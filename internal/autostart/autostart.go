// Opening at login is a LaunchAgent on macOS and an XDG autostart entry on Linux. It takes effect at the next
// login, and whether it is on is whether that file exists.
package autostart

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var ErrUnsupported = errors.New("opening at login is supported on macOS and Linux only")

const launchAgentLabel = "io.github.zynoo71.loom"

func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist"), nil
	case "linux":
		configHome := os.Getenv("XDG_CONFIG_HOME")
		if configHome == "" {
			configHome = filepath.Join(home, ".config")
		}
		return filepath.Join(configHome, "autostart", "loom.desktop"), nil
	}
	return "", ErrUnsupported
}

func IsEnabled() (bool, error) {
	loginFilePath, err := Path()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(loginFilePath)
	return err == nil, nil
}

func Enable(executable string, args []string, env map[string]string) error {
	loginFilePath, err := Path()
	if err != nil {
		return err
	}
	loginFile := desktopEntry(executable, args, env)
	if runtime.GOOS == "darwin" {
		loginFile = launchAgent(executable, args, env)
	}
	if err := os.MkdirAll(filepath.Dir(loginFilePath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(loginFilePath, []byte(loginFile), 0o644)
}

// A Loom already running keeps running.
func Disable() error {
	loginFilePath, err := Path()
	if err != nil {
		return err
	}
	if err := os.Remove(loginFilePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Env is what a Loom started at login needs from this process: its LOOM_* settings, so it reads the same
// configuration. LOOM_API_KEY is left out: Loom ignores it, and it is a secret. PATH is not kept: Loom asks
// the login shell for it at start (package loginpath).
func Env() map[string]string {
	env := map[string]string{}
	for _, assignment := range os.Environ() {
		name, value, _ := strings.Cut(assignment, "=")
		if strings.HasPrefix(name, "LOOM_") && name != "LOOM_API_KEY" {
			env[name] = value
		}
	}
	return env
}

func escapeXML(text string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(text))
	return escaped.String()
}

func launchAgent(executable string, args []string, env map[string]string) string {
	var plist strings.Builder
	plist.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + launchAgentLabel + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, argument := range append([]string{executable}, args...) {
		plist.WriteString("    <string>" + escapeXML(argument) + "</string>\n")
	}
	plist.WriteString("  </array>\n  <key>EnvironmentVariables</key>\n  <dict>\n")
	for _, name := range sortedNames(env) {
		plist.WriteString("    <key>" + escapeXML(name) + "</key>\n    <string>" + escapeXML(env[name]) + "</string>\n")
	}
	plist.WriteString("  </dict>\n  <key>RunAtLoad</key>\n  <true/>\n</dict>\n</plist>\n")
	return plist.String()
}

// The Desktop Entry spec has no key for environment variables, so Exec runs the command through env.
func desktopEntry(executable string, args []string, env map[string]string) string {
	execFields := []string{"env"}
	for _, name := range sortedNames(env) {
		execFields = append(execFields, quoteExecArgument(name+"="+env[name]))
	}
	for _, argument := range append([]string{executable}, args...) {
		execFields = append(execFields, quoteExecArgument(argument))
	}
	return "[Desktop Entry]\nType=Application\nName=Loom\nComment=Local AI gateway\nExec=" + strings.Join(execFields, " ") +
		"\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
}

// The escapes are the ones the Desktop Entry spec asks for inside a quoted Exec argument.
var escapeExecArgument = strings.NewReplacer(`\`, `\\\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace

func quoteExecArgument(argument string) string {
	return `"` + escapeExecArgument(argument) + `"`
}

func sortedNames(env map[string]string) []string {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
