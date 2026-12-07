package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	_ "github.com/Zynoo71/loom/internal/vendors" // registers the presets providers.json names
)

const ReloadInterval = 3 * time.Second

// Loom's own API key lives in .env only: the process environment is not consulted.
const APIKeyVar = "LOOM_API_KEY"

const (
	RecordBodiesVar = "LOOM_RECORD_BODIES"
	BodyDaysVar     = "LOOM_BODY_DAYS"
	DefaultBodyDays = 7
)

const recordBodiesOn = "1"

// HiddenVar names, comma separated and as package known spells them, the coding agents left out of Loom: the app
// does not show them, and Loom reads neither their limits nor their logs.
const HiddenVar = "LOOM_HIDDEN_AGENTS"

type Recording struct {
	On   bool `json:"on"`
	Days int  `json:"days"`
}

// Store hot-reloads the configuration when either file's mtime or size changes. Upstream keys are looked up in
// the process environment first, then in the .env next to providers.json.
type Store struct {
	providersPath string
	envPath       string
	lookupEnv     func(string) (string, bool)
	log           *slog.Logger

	catalog      atomic.Pointer[provider.Catalog]
	apiKey       atomic.Pointer[string]
	recording    atomic.Pointer[Recording]
	hiddenAgents atomic.Pointer[[]string]

	reloadMu         sync.Mutex
	loadedFilesStamp string
	writeMu          sync.Mutex

	onReload func()
}

// OnReload has callback run each time a new configuration takes effect after the first. It runs in its own
// goroutine, so a reload does not wait for it. Set it before Watch: the field is not guarded.
func (s *Store) OnReload(callback func()) { s.onReload = callback }

func NewStore(providersPath string, lookupEnv func(string) (string, bool), log *slog.Logger) *Store {
	s := &Store{
		providersPath: providersPath,
		envPath:       filepath.Join(filepath.Dir(providersPath), ".env"),
		lookupEnv:     lookupEnv,
		log:           log,
	}
	s.catalog.Store(provider.Empty())
	s.apiKey.Store(new(string))
	s.recording.Store(&Recording{Days: DefaultBodyDays})
	s.hiddenAgents.Store(&[]string{})
	return s
}

// APIKey is the key callers must present; empty means no authentication.
func (s *Store) APIKey() string { return *s.apiKey.Load() }

func (s *Store) Recording() Recording { return *s.recording.Load() }

func (s *Store) HiddenAgents() []string { return *s.hiddenAgents.Load() }

func (s *Store) IsAgentHidden(agentName string) bool {
	return slices.Contains(s.HiddenAgents(), agentName)
}

func (s *Store) DotenvPath() string { return s.envPath }

// loadDotenvSettings reads Loom's own settings apart from the catalog, so they apply even while providers.json is
// missing or broken. A .env that does not parse keeps the old ones; the configuration reload reports the error.
func (s *Store) loadDotenvSettings() {
	content, err := os.ReadFile(s.envPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	dotenv, err := ParseDotenv(content)
	if err != nil {
		return
	}
	apiKey := dotenv[APIKeyVar]
	s.apiKey.Store(&apiKey)
	recording := Recording{On: dotenv[RecordBodiesVar] == recordBodiesOn, Days: DefaultBodyDays}
	if days, err := strconv.Atoi(dotenv[BodyDaysVar]); err == nil && days > 0 {
		recording.Days = days
	}
	s.recording.Store(&recording)
	hiddenAgents := []string{}
	for name := range strings.SplitSeq(dotenv[HiddenVar], ",") {
		if name = strings.TrimSpace(name); name != "" {
			hiddenAgents = append(hiddenAgents, name)
		}
	}
	s.hiddenAgents.Store(&hiddenAgents)
}

func (s *Store) Catalog() *provider.Catalog { return s.catalog.Load() }

func (s *Store) ProvidersPath() string { return s.providersPath }

// Load does the first load. A missing providers.json is not an error: Loom starts empty.
func (s *Store) Load() error {
	s.reloadMu.Lock()
	s.loadedFilesStamp = s.currentFilesStamp()
	s.reloadMu.Unlock()
	s.loadDotenvSettings()
	catalog, err := s.readCatalog()
	if errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("no providers.json yet; starting empty, it takes effect once written", "path", s.providersPath)
		return nil
	}
	if err != nil {
		return err
	}
	s.apply(catalog)
	return nil
}

func (s *Store) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Reload()
		}
	}
}

func (s *Store) Reload() (appliedNewConfiguration bool) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	filesStamp := s.currentFilesStamp()
	if filesStamp == s.loadedFilesStamp {
		return false
	}
	// Record the stamp even on failure: a bad file is reported once and retried only after it changes.
	s.loadedFilesStamp = filesStamp
	s.loadDotenvSettings()
	catalog, err := s.readCatalog()
	if err != nil {
		s.log.Error("configuration not applied; keeping the old one", "path", s.providersPath, "err", err)
		return false
	}
	s.apply(catalog)
	s.log.Info("configuration reloaded", "providers", len(catalog.Providers), "models", len(catalog.Entries()))
	if s.onReload != nil {
		go s.onReload()
	}
	return true
}

func (s *Store) apply(catalog *provider.Catalog) {
	for _, warning := range catalog.Warnings {
		s.log.Warn(warning)
	}
	s.catalog.Store(catalog)
}

func (s *Store) readCatalog() (*provider.Catalog, error) {
	providersJSON, err := os.ReadFile(s.providersPath)
	if err != nil {
		return nil, err
	}
	dotenv := map[string]string{}
	if dotenvContent, err := os.ReadFile(s.envPath); err == nil {
		if dotenv, err = ParseDotenv(dotenvContent); err != nil {
			return nil, fmt.Errorf("%s: %w", s.envPath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	lookupKey := func(name string) (string, bool) {
		if value, isSet := s.lookupEnv(name); isSet && value != "" {
			return value, true
		}
		value, isSet := dotenv[name]
		return value, isSet
	}
	return provider.Parse(providersJSON, lookupKey)
}

func (s *Store) currentFilesStamp() string {
	return mtimeAndSize(s.providersPath) + "|" + mtimeAndSize(s.envPath)
}

func mtimeAndSize(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", info.ModTime().UnixNano(), info.Size())
}
