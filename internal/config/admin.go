package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Zynoo71/loom/internal/provider"
)

var ErrConflict = errors.New("providers.json changed since it was loaded; reload and apply the edit again")

type InvalidError struct{ Problems []string }

func (e *InvalidError) Error() string { return strings.Join(e.Problems, "\n") }

type KeySource string

const (
	KeyUnset   KeySource = "unset"
	KeyDotenv  KeySource = "dotenv"
	KeyProcess KeySource = "env" // the process environment; wins over .env and cannot be changed from the UI
)

type KeyFromProcessError struct{ Name string }

func (e *KeyFromProcessError) Error() string {
	return fmt.Sprintf("%s is set in Loom's process environment, which wins over .env; change it where Loom is started", e.Name)
}

const (
	emptyProvidersJSON   = `{"providers": []}`
	versionOfMissingFile = "none"
)

// A missing file reads as an empty configuration.
func (s *Store) ProvidersJSON() (content []byte, version string, err error) {
	content, err = os.ReadFile(s.providersPath)
	if errors.Is(err, fs.ErrNotExist) {
		content, err = []byte(emptyProvidersJSON), nil
	}
	if err != nil {
		return nil, "", err
	}
	return content, s.versionOf(content), nil
}

func (s *Store) versionOf(content []byte) string {
	if _, err := os.Stat(s.providersPath); errors.Is(err, fs.ErrNotExist) {
		return versionOfMissingFile
	}
	return shortContentHash(content)
}

func shortContentHash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

// Write replaces providers.json only if it is still at expectedVersion and providersJSON is valid.
func (s *Store) Write(expectedVersion string, providersJSON []byte) (*provider.Catalog, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, currentVersion, err := s.ProvidersJSON()
	if err != nil {
		return nil, err
	}
	if expectedVersion != currentVersion {
		return nil, ErrConflict
	}
	catalog, err := provider.Parse(providersJSON, s.LookupEnv)
	if err != nil {
		return nil, &InvalidError{Problems: strings.Split(err.Error(), "\n")}
	}
	if err := WriteAtomic(s.providersPath, providersJSON, 0o644); err != nil {
		return nil, err
	}
	s.reloadNow()
	return catalog, nil
}

// LookupEnv resolves a key variable the way the configuration does: process environment first, then .env.
func (s *Store) LookupEnv(name string) (string, bool) {
	value, _ := s.keyValueAndSource(name)
	return value, value != ""
}

type KeyInfo struct {
	Source KeySource `json:"source"`
	Hint   string    `json:"hint,omitempty"` // e.g. "sk-…a1b2": never enough to use the key
}

func (s *Store) KeyInfo(name string) KeyInfo {
	value, source := s.keyValueAndSource(name)
	return KeyInfo{Source: source, Hint: keyHint(value)}
}

const (
	shortestHintedKey = 16
	hintPrefixLength  = 3
	hintSuffixLength  = 4
)

// keyHint shows a long key the way vendors' consoles do; short values get no hint, since those few characters
// would be a large share of the secret.
func keyHint(keyValue string) string {
	characters := []rune(keyValue)
	if len(characters) < shortestHintedKey {
		return ""
	}
	return string(characters[:hintPrefixLength]) + "…" + string(characters[len(characters)-hintSuffixLength:])
}

func (s *Store) keyValueAndSource(name string) (string, KeySource) {
	if value, isSet := s.lookupEnv(name); isSet && value != "" {
		return value, KeyProcess
	}
	if content, err := os.ReadFile(s.envPath); err == nil {
		if dotenv, err := ParseDotenv(content); err == nil && dotenv[name] != "" {
			return dotenv[name], KeyDotenv
		}
	}
	return "", KeyUnset
}

// SetKey writes NAME=value into .env; an empty value removes the variable.
func (s *Store) SetKey(name, value string) error {
	if !provider.IsEnvVarName(name) {
		return fmt.Errorf("%q is not an environment variable name", name)
	}
	if strings.ContainsAny(value, "\r\n") {
		return errors.New("the key must be a single line")
	}
	if hasBothQuoteCharacters(value) {
		return errors.New(".env cannot hold a value with both quote characters")
	}
	if processValue, isSet := s.lookupEnv(name); isSet && processValue != "" {
		return &KeyFromProcessError{Name: name}
	}
	return s.setDotenvVariable(name, value)
}

// SetAPIKey sets Loom's own key in .env; an empty value turns authentication off.
func (s *Store) SetAPIKey(value string) error {
	if strings.ContainsFunc(value, unicode.IsSpace) {
		return errors.New("the key cannot contain spaces or line breaks")
	}
	if hasBothQuoteCharacters(value) {
		return errors.New(".env cannot hold a value with both quote characters")
	}
	return s.setDotenvVariable(APIKeyVar, value)
}

func hasBothQuoteCharacters(value string) bool {
	return strings.Contains(value, `"`) && strings.Contains(value, "'")
}

// SetRecording leaves a value at its default out of .env.
func (s *Store) SetRecording(recording Recording) error {
	if recording.Days < 1 {
		return errors.New("bodies are kept for at least a day")
	}
	recordValue, bodyDaysValue := "", ""
	if recording.On {
		recordValue = recordBodiesOn
	}
	if recording.Days != DefaultBodyDays {
		bodyDaysValue = strconv.Itoa(recording.Days)
	}
	if err := s.setDotenvVariable(RecordBodiesVar, recordValue); err != nil {
		return err
	}
	return s.setDotenvVariable(BodyDaysVar, bodyDaysValue)
}

func (s *Store) SetHiddenAgents(names []string) error {
	for _, name := range names {
		if name == "" || strings.ContainsAny(name, ", \t\n\"'") {
			return fmt.Errorf("%q is not an agent's name", name)
		}
	}
	names = slices.Clone(names)
	slices.Sort(names)
	return s.setDotenvVariable(HiddenVar, strings.Join(slices.Compact(names), ","))
}

// setDotenvVariable rewrites the NAME line of .env, keeping every other line and comment as it was, and applies
// the file at once. An empty value removes the line.
func (s *Store) setDotenvVariable(name, value string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	oldContent, err := os.ReadFile(s.envPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	oldLines := strings.Split(strings.TrimSuffix(string(oldContent), "\n"), "\n")
	if len(oldContent) == 0 {
		oldLines = nil
	}
	newLines, isReplaced := make([]string, 0, len(oldLines)+1), false
	for _, line := range oldLines {
		lineName, _, isAssignment := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if !isAssignment || strings.TrimSpace(lineName) != name {
			newLines = append(newLines, line)
			continue
		}
		if value != "" && !isReplaced {
			newLines = append(newLines, name+"="+quoteDotenv(value))
		}
		isReplaced = true
	}
	if !isReplaced && value != "" {
		newLines = append(newLines, name+"="+quoteDotenv(value))
	}
	newContent := strings.Join(newLines, "\n")
	if newContent != "" {
		newContent += "\n"
	}
	if _, err := ParseDotenv([]byte(newContent)); err != nil {
		return fmt.Errorf("the edited .env would not parse: %w", err)
	}
	if err := WriteAtomic(s.envPath, []byte(newContent), 0o600); err != nil {
		return err
	}
	s.reloadNow()
	return nil
}

// quoteDotenv quotes a value when ParseDotenv would otherwise read it differently.
func quoteDotenv(value string) string {
	if !strings.ContainsAny(value, " #\t\"'") {
		return value
	}
	if strings.Contains(value, `"`) {
		return "'" + value + "'"
	}
	return `"` + value + `"`
}

func (s *Store) reloadNow() {
	s.reloadMu.Lock()
	s.loadedFilesStamp = ""
	s.reloadMu.Unlock()
	s.Reload()
}

// WriteAtomic writes via a temporary file in the same directory, fsyncs it and renames it over path, so
// a failure halfway leaves the original intact. It makes the directory first: on a new machine the first
// save from the admin UI is what creates ~/.config/loom (private, as .env holds keys). An existing file keeps
// its mode.
func WriteAtomic(path string, data []byte, modeIfNew os.FileMode) error {
	mode := modeIfNew
	if existing, err := os.Stat(path); err == nil {
		mode = existing.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tempFile, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath) // no-op after a successful rename
	if _, err := tempFile.Write(data); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Chmod(mode); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Sync(); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}
