// Command loom is a local, single-user AI gateway.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/Zynoo71/loom/internal/api"
	"github.com/Zynoo71/loom/internal/config"
	"github.com/Zynoo71/loom/internal/direct"
	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/loginpath"
	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/media/dreamina"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/upstream"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

const usageText = `Usage:
  loom serve               run the gateway (configuration: README.md); loom alone does the same.
                           The macOS app, Loom.app, runs it for you, with its menu bar panel and main window
  loom autostart [on|off]  whether Loom opens when you log in (the app, when this is the loom inside Loom.app;
                           else the gateway alone); on keeps this shell's LOOM_* settings and PATH
  loom open                open Loom's main window, starting the app if it isn't running: the way back when it is
                           hidden from the menu bar (macOS)

Inspect a running Loom at LOOM_ADDR (global flags: --addr <host:port>, --json, --no-color):
  loom status              base URL, today's spend, active requests, provider health and warnings
  loom health              24h success rate, TTFB, throughput and error details for each provider
  loom limits              official agent plan windows, coding plan limits and account balances
  loom usage [period]      tokens and cost, direct and through Loom: today, 7d or 30d (--hours, --cache, --direct|--loom, --provider, --agent)
  loom calls [-n 20] [-f]  recent calls (--before, --provider, --model, --client, --errors); <id> for full detail
  loom models [kind]       available models and aliases (text, image, video, decision; --provider)
  loom presets             vendors Loom knows, grouped by official, relays and local

Configure Loom:
  loom providers           every provider: protocols, key, models, health
  loom provider <id>       inspect, add, set, rename, move, key, models, rm or test a provider
  loom aliases             short names and fallback chains; manage with loom alias set|rm
  loom prices              per-model pricing overrides; manage with loom price set|rm
  loom agents              coding agents on this machine; switch, list, restore, hide or show
  loom recording           whether request and response bodies are recorded, and for how many days
  loom api-key             Loom's own API key; loom api-key new | set <key> | off
  loom test [<id>|--all]   send a minimal request through Loom (or check Dreamina CLI status)

Connect, run and maintain:
  loom connect [model]     base URL, endpoints and code snippets for a model or alias
  loom env [model]         shell exports for OpenAI, Anthropic or TypeSafe SDKs
  loom run <model> -- cmd  run a command with Loom environment variables injected
  loom ask <model> prompt  send a chat prompt (or read stdin) and stream the answer in your terminal
  loom config              show, validate, edit or print paths of Loom's configuration files
  loom doctor              check gateway, configuration, keys, permissions, database and agents
  loom watch               live terminal dashboard of activity, limits and recent calls (--interval, --no-clear)
  loom completion <shell>  generate shell completions for zsh, bash or fish
  loom version             print the version`

const (
	defaultCommand     = "serve"
	parentPollInterval = time.Second
	shutdownGrace      = 10 * time.Second
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	return runWithIO(context.Background(), args, os.Stdin, stdout, stderr)
}

func runWithIO(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	upstream.UserAgent = "loom/" + version
	if len(args) == 0 {
		return runServeCommand(nil, "", stdout, stderr)
	}
	if args[0] == "__complete" {
		return runCompleteCommand(ctx, args[1:], stdout, stderr)
	}
	options, remaining, err := extractGlobalFlags(args)
	if err != nil {
		fmt.Fprintln(stderr, "loom:", err)
		return exitUsage
	}
	if len(remaining) == 0 {
		fmt.Fprintln(stderr, usageText)
		return exitUsage
	}
	isColorDisabled := options.isColorDisabled || os.Getenv("NO_COLOR") != ""
	command, commandArgs := remaining[0], remaining[1:]
	switch command {
	case "serve":
		if hasHelpFlag(commandArgs) {
			fmt.Fprintln(stdout, "usage: loom serve")
			return exitOK
		}
		if options.asJSON {
			fmt.Fprintln(stderr, "loom: serve does not support --json")
			return exitUsage
		}
		return runServeCommand(commandArgs, options.addr, stdout, stderr)
	case "autostart":
		if hasHelpFlag(commandArgs) {
			fmt.Fprintln(stdout, "usage: loom autostart [on|off]")
			return exitOK
		}
		if options.asJSON || options.addr != "" {
			fmt.Fprintln(stderr, "loom: autostart does not support --json or --addr")
			return exitUsage
		}
		return runAutostartCommand(commandArgs, stdout, stderr, isColorDisabled)
	case "open":
		if hasHelpFlag(commandArgs) {
			fmt.Fprintln(stdout, "usage: loom open")
			return exitOK
		}
		if len(commandArgs) > 0 || options.asJSON || options.addr != "" {
			fmt.Fprintln(stderr, "usage: loom open")
			return exitUsage
		}
		return openApp(stderr)
	case "completion":
		if !hasHelpFlag(commandArgs) && (options.asJSON || options.addr != "") {
			fmt.Fprintln(stderr, "loom: completion does not support --json or --addr")
			return exitUsage
		}
		return runCompletionCommand(commandArgs, stdout, stderr)
	case "version", "-version", "--version":
		if options.asJSON || options.addr != "" {
			fmt.Fprintln(stderr, "loom: version does not support --json or --addr")
			return exitUsage
		}
		fmt.Fprintln(stdout, "loom", version)
		return exitOK
	case "help", "-h", "-help", "--help":
		fmt.Fprintln(stdout, usageText)
		return exitOK
	}
	env, err := loadCLIEnv(options.addr)
	if err != nil {
		if !hasHelpFlag(commandArgs) || (command != "config" && command != "doctor" && clientCommands[command] == nil) {
			fmt.Fprintln(stderr, "loom:", err)
			return exitUsage
		}
		env = config.Env{}
	}
	x := newCLI(env, options, stdin, stdout, stderr)
	switch command {
	case "config":
		return x.runConfigCommand(ctx, commandArgs)
	case "doctor":
		return x.runDoctor(ctx, options.addr != "", commandArgs)
	}
	if handler := clientCommands[command]; handler != nil {
		return handler(x, ctx, commandArgs)
	}
	fmt.Fprintf(stderr, "loom: unknown subcommand %q\n%s\n", command, usageText)
	return exitUsage
}

func runServeCommand(args []string, addrOverride string, stdout, stderr io.Writer) int {
	if hasHelpFlag(args) {
		fmt.Fprintln(stdout, "usage: loom serve")
		return exitOK
	}
	if len(args) > 0 {
		fmt.Fprintln(stderr, "usage: loom serve")
		return exitUsage
	}
	// A Loom started by the app, at login or from the Finder runs CLIs (dreamina) by name: give it the
	// shell's PATH.
	if err := loginpath.UseShellPATH(); err != nil {
		fmt.Fprintln(stderr, "loom: keeping the system PATH:", err)
	}
	return serve(addrOverride, stderr)
}

// Opening the app's URL starts the app if it isn't running.
func openApp(stderr io.Writer) int {
	if runtime.GOOS != "darwin" {
		fmt.Fprintln(stderr, "loom: the app is macOS only")
		return exitFailure
	}
	if output, err := exec.Command("open", "loom://open").CombinedOutput(); err != nil {
		fmt.Fprintf(stderr, "loom: %s\n", bytes.TrimSpace(output))
		return exitFailure
	}
	return exitOK
}

func loadEnvAndConfig(addrOverride string, stderr io.Writer) (config.Env, *config.Store, *slog.Logger, int) {
	env, err := loadCLIEnv(addrOverride)
	if err != nil {
		fmt.Fprintln(stderr, "loom:", err)
		return env, nil, nil, exitUsage
	}
	level := slog.LevelInfo
	if env.Debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))
	configStore := config.NewStore(env.ProvidersPath, os.LookupEnv, log)
	if err := configStore.Load(); err != nil {
		log.Error("invalid configuration", "path", env.ProvidersPath, "err", err)
		return env, nil, nil, exitFailure
	}
	return env, configStore, log, exitOK
}

func serve(addrOverride string, stderr io.Writer) int {
	env, configStore, log, exitCode := loadEnvAndConfig(addrOverride, stderr)
	if exitCode != exitOK {
		return exitCode
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = cancelWhenParentExits(ctx, log)
	running, err := startGateway(ctx, env, configStore, log)
	if err != nil {
		fmt.Fprintln(stderr, "loom:", err)
		return exitFailure
	}
	select {
	case err := <-running.serveFailed:
		log.Error("server stopped", "err", err)
		running.close()
		return exitFailure
	case <-ctx.Done():
	}
	if err := running.shutdown(); err != nil {
		return exitFailure
	}
	return exitOK
}

// cancelWhenParentExits applies when LOOM_PARENT_PID names the process that started Loom. The app sets it to
// its own, so the gateway it starts never outlives it: an app that crashed, was killed or exited without stopping
// it would leave it serving, and the next app would take it on, old as it may be.
func cancelWhenParentExits(ctx context.Context, log *slog.Logger) context.Context {
	parentPID, err := strconv.Atoi(os.Getenv("LOOM_PARENT_PID"))
	if err != nil {
		return ctx
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		for os.Getppid() == parentPID {
			time.Sleep(parentPollInterval)
		}
		log.Info("the app that started loom is gone")
		cancel()
	}()
	return ctx
}

type gateway struct {
	server              *http.Server
	db                  *store.Store
	log                 *slog.Logger
	stopBackgroundLoops context.CancelFunc
	serveFailed         chan error
}

func startGateway(ctx context.Context, env config.Env, configStore *config.Store, log *slog.Logger) (*gateway, error) {
	if os.Getenv(config.APIKeyVar) != "" {
		log.Warn(config.APIKeyVar+" in the environment is ignored; set Loom's API key on the Connect page of the admin UI (it is kept in .env)",
			"env", configStore.DotenvPath())
	}
	if err := env.CheckExposure(configStore.APIKey(), configStore.DotenvPath()); err != nil {
		return nil, err
	}
	db, err := store.Open(env.DBPath, log)
	if err != nil {
		return nil, fmt.Errorf("cannot open database %s: %w", env.DBPath, err)
	}
	prices := listprice.Open(filepath.Dir(configStore.ProvidersPath()))
	handler := api.New(api.Options{
		APIKey:       configStore.APIKey,
		IsExposed:    env.IsExposed(),
		Catalog:      configStore.Catalog,
		ListPrices:   prices,
		Config:       configStore,
		Store:        db,
		Backends:     map[provider.Protocol]media.Backend{provider.Dreamina: dreamina.New(log)},
		MediaDir:     env.MediaDir,
		RecordBodies: func() bool { return configStore.Recording().On },
		Version:      version,
		Log:          log,
	})
	server := &http.Server{
		Handler: handler,
		// No WriteTimeout: streams can run long.
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	server.RegisterOnShutdown(handler.EndLongPolls)
	listener, err := net.Listen("tcp", env.ListenAddr)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("cannot listen on %s: %w", env.ListenAddr, err)
	}
	loopCtx, stopBackgroundLoops := context.WithCancel(ctx)
	configStore.OnReload(handler.SyncAgents) // Loom's models listed in pi and Grok follow providers.json
	go handler.SyncAgents()                  // and those it had when Loom last ran
	go configStore.Watch(loopCtx, config.ReloadInterval)
	go db.PruneLoop(loopCtx, func() int { return configStore.Recording().Days })
	go prices.Run(loopCtx, configStore.Catalog, db, log)
	go direct.Run(loopCtx, db, configStore.IsAgentHidden, log)

	log.Info("loom started", "version", version, "addr", listener.Addr().String(), "auth", configStore.APIKey() != "",
		"providers", env.ProvidersPath, "db", env.DBPath, "models", len(configStore.Catalog().Entries()))
	running := &gateway{server: server, db: db, log: log, stopBackgroundLoops: stopBackgroundLoops, serveFailed: make(chan error, 1)}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			running.serveFailed <- err
		}
	}()
	return running, nil
}

// Calls still running after shutdownGrace are cut off, which is not reported as a failure.
func (g *gateway) shutdown() error {
	g.log.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	err := g.server.Shutdown(ctx)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		g.log.Error("shutdown failed", "err", err)
	} else {
		err = nil
	}
	g.close()
	return err
}

func (g *gateway) close() {
	g.stopBackgroundLoops()
	g.db.Close() // waits for pending asynchronous writes
}
