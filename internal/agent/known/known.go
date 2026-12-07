// Package known is the coding agents Loom knows of, one entry each, so the packages that meet them (agent, direct,
// limits, store) agree on them. An agent new to Loom is a line here, then whatever it does its own way in the package
// that needs it.
package known

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Agent struct {
	Name    string // its id in Loom's API: claude-code
	Title   string
	Command string // looked for on PATH
	// A User-Agent's product is its first word, less the version; one ending in * is a prefix (Codex's originators:
	// codex_exec, codex-tui …).
	UserAgentProducts []string
	// It resolves each to a model of its user's choosing, pinned to one when it goes through Loom (Claude Code's
	// ANTHROPIC_DEFAULT_<ALIAS>_MODEL).
	ModelAliases []string
	Logo         string // its name among Loom's logos (package logos)
	DirUnderHome string // its configuration and logs: .claude
	DirEnvVar    string // moves the directory, when it has one: CLAUDE_CONFIG_DIR
}

var (
	ClaudeCode = Agent{Name: "claude-code", Title: "Claude Code", Command: "claude", UserAgentProducts: []string{"claude-cli"},
		ModelAliases: []string{"opus", "sonnet", "haiku", "fable"}, Logo: "claudecode", DirUnderHome: ".claude", DirEnvVar: "CLAUDE_CONFIG_DIR"}
	Codex = Agent{Name: "codex", Title: "Codex", Command: "codex", UserAgentProducts: []string{"codex*"}, Logo: "codex", DirUnderHome: ".codex", DirEnvVar: "CODEX_HOME"}
	Grok  = Agent{Name: "grok", Title: "Grok", Command: "grok", UserAgentProducts: []string{"grok-*"}, Logo: "grok", // grok-shell, grok-pager (checked 2026-10-15)
		DirUnderHome: ".grok", DirEnvVar: "GROK_HOME"}
	Pi          = Agent{Name: "pi", Title: "Pi", Command: "pi", UserAgentProducts: []string{"pi"}, Logo: "pi", DirUnderHome: ".pi/agent", DirEnvVar: "PI_CODING_AGENT_DIR"}
	OMP         = Agent{Name: "omp", Title: "Oh My Pi", Command: "omp", Logo: "omp", DirUnderHome: ".omp/agent", DirEnvVar: "PI_CODING_AGENT_DIR"} // pi's fork reads pi's variable (checked 2026-10-28)
	Antigravity = Agent{Name: "antigravity", Title: "Antigravity", Command: "agy", Logo: "antigravity", DirUnderHome: ".gemini/antigravity-cli"}
)

var Agents = []Agent{ClaudeCode, Codex, Grok, Pi, OMP, Antigravity}

func (a Agent) Dir() string {
	if movedDir := os.Getenv(a.DirEnvVar); a.DirEnvVar != "" && movedDir != "" {
		return movedDir
	}
	userHome, _ := os.UserHomeDir()
	return filepath.Join(userHome, a.DirUnderHome)
}

func (a Agent) Installed() bool {
	if _, err := exec.LookPath(a.Command); a.Command != "" && err == nil {
		return true
	}
	dirInfo, err := os.Stat(a.Dir())
	return err == nil && dirInfo.IsDir()
}

func Named(name string) (Agent, bool) {
	for _, a := range Agents {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

func ByUserAgent(userAgentProduct string) (Agent, bool) {
	for _, a := range Agents {
		for _, pattern := range a.UserAgentProducts {
			if prefix, isPrefix := strings.CutSuffix(pattern, "*"); isPrefix && strings.HasPrefix(userAgentProduct, prefix) || userAgentProduct == pattern {
				return a, true
			}
		}
	}
	return Agent{}, false
}
