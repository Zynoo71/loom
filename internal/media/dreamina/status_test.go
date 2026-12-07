package dreamina

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.Mkdir(filepath.Join(home, ".dreamina_cli"), 0o755)
	os.WriteFile(filepath.Join(home, ".dreamina_cli", "version.json"), []byte(`{"version": "1.4.9", "release_notes": "old"}`), 0o644)
	latest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version": "1.4.10", "release_date": "2026-10-01", "release_notes": "new"}`))
	}))
	defer latest.Close()
	defer func(u string) { latestReleaseURL = u }(latestReleaseURL)
	latestReleaseURL = latest.URL

	fake := newRig(t, map[string]string{"user_credit": `{"total_credit": 13007, "user_id": 1, "vip_level": "maestro"}`})
	s := CheckStatus(context.Background(), filepath.Join(fake.dir, "dreamina"))
	if !s.LoggedIn || s.Credits != 13007 || s.Error != "" || s.Version != "1.4.9" || s.Latest != "1.4.10" || s.Notes != "new" {
		t.Errorf("logged in, with an update out: %+v", s)
	}

	// Logged out, the CLI says so in words. That is a state, not an error.
	fake = newRig(t, map[string]string{"user_credit": "未检测到有效登录态，请先执行 dreamina login"})
	if s := CheckStatus(context.Background(), filepath.Join(fake.dir, "dreamina")); s.LoggedIn || s.Error != "" || s.Login != filepath.Join(fake.dir, "dreamina")+" login" {
		t.Errorf("logged out: %+v", s)
	}

	if s := CheckStatus(context.Background(), filepath.Join(home, "no-such-dreamina")); s.LoggedIn || s.Error == "" {
		t.Errorf("a missing CLI should be an error: %+v", s)
	}
}

func TestIsNewerVersionComparesDottedNumbers(t *testing.T) {
	for _, c := range []struct {
		candidate, installed string
		want                 bool
	}{{"1.4.10", "1.4.9", true}, {"1.5", "1.4.18", true}, {"1.4.18", "1.4.18", false}, {"1.4.9", "1.4.10", false}, {"", "1.4.18", false}} {
		if got := isNewerVersion(c.candidate, c.installed); got != c.want {
			t.Errorf("isNewerVersion(%q, %q) = %v", c.candidate, c.installed, got)
		}
	}
}
