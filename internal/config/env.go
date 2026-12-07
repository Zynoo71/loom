package config

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
)

const DefaultListenAddr = "127.0.0.1:8488"

type Env struct {
	ListenAddr    string
	ProvidersPath string
	DBPath        string
	MediaDir      string // where the media tools save images and videos
	Debug         bool
}

func LoadEnv(getenv func(string) string) (Env, error) {
	home := getenv("HOME")
	configHome := getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	dataHome := getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}

	env := Env{
		ListenAddr:    orDefault(getenv("LOOM_ADDR"), DefaultListenAddr),
		ProvidersPath: expandHome(orDefault(getenv("LOOM_PROVIDERS"), filepath.Join(configHome, "loom", "providers.json")), home),
		DBPath:        expandHome(orDefault(getenv("LOOM_DB"), filepath.Join(dataHome, "loom", "loom.db")), home),
		MediaDir:      expandHome(orDefault(getenv("LOOM_MEDIA_DIR"), filepath.Join(dataHome, "loom", "media")), home),
		Debug:         getenv("LOOM_DEBUG") != "",
	}
	if _, _, err := net.SplitHostPort(env.ListenAddr); err != nil {
		return Env{}, fmt.Errorf("LOOM_ADDR=%q should be host:port, e.g. %s", env.ListenAddr, DefaultListenAddr)
	}
	return env, nil
}

// Listening beyond this machine, Loom must not run without an API key.
func (e Env) IsExposed() bool { return !IsLoopbackHost(hostOf(e.ListenAddr)) }

func (e Env) CheckExposure(apiKey, dotenvPath string) error {
	if apiKey != "" || !e.IsExposed() {
		return nil
	}
	return fmt.Errorf("LOOM_ADDR=%s is not a loopback address and Loom has no API key: anyone who can reach this "+
		"machine could spend your upstream credit. Start on %s and set a key on the Connect page of the admin UI, "+
		"or write %s=<key> into %s", e.ListenAddr, DefaultListenAddr, APIKeyVar, dotenvPath)
}

// An empty host (as in ":8488") means every interface and does not count as loopback.
func IsLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hostOf(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// Nothing else expands a leading ~/ when Loom is started without a shell, e.g. by systemd.
func expandHome(path, home string) string {
	if belowHome, hasTilde := strings.CutPrefix(path, "~/"); hasTilde && home != "" {
		return filepath.Join(home, belowHome)
	}
	return path
}
