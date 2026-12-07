package main

import (
	"bytes"
	"context"
	"time"

	"github.com/Zynoo71/loom/internal/client"
)

const limitsUsage = `usage:
  loom limits [--wait | --fresh] [--json]
  loom limits push claude-code`

func (x *cli) runLimitsCommand(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(limitsUsage)
	}
	if len(args) > 0 && args[0] == "push" {
		return x.pushLimits(ctx, args[1:])
	}
	mode := client.LimitsCached
	for _, arg := range args {
		switch arg {
		case "--wait":
			if mode == client.LimitsFresh {
				return x.usageErr("choose either --wait or --fresh")
			}
			mode = client.LimitsWait
		case "--fresh":
			if mode == client.LimitsWait {
				return x.usageErr("choose either --wait or --fresh")
			}
			mode = client.LimitsFresh
		default:
			return x.usageErr("%s", limitsUsage)
		}
	}
	reply, raw, err := x.loom.Limits(ctx, mode)
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSON(raw)
	}
	x.print(client.LimitsView(reply, time.Now()))
	return exitOK
}

func (x *cli) pushLimits(ctx context.Context, args []string) int {
	if len(args) != 1 || args[0] != "claude-code" {
		return x.usageErr("usage: loom limits push claude-code")
	}
	payload, err := x.readNonTerminalStdin()
	if err != nil {
		return x.fail(err)
	}
	trimmed := bytes.TrimSpace([]byte(payload))
	if len(trimmed) == 0 {
		return x.usageErr("provide Claude Code statusline JSON on stdin")
	}
	if err := x.loom.PushClaudeLimits(ctx, trimmed); err != nil {
		return x.fail(err)
	}
	return exitOK
}
