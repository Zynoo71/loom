package autostart

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestEnableWritesLoginFileWithoutAPIKeyAndDisableRemovesIt(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip(ErrUnsupported)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("LOOM_PROVIDERS", "/work/my loom/providers.json")
	t.Setenv("LOOM_API_KEY", "sk-secret")

	if on, err := IsEnabled(); on || err != nil {
		t.Fatalf("off to begin with: %v %v", on, err)
	}
	if err := Enable("/opt/loom & co/loom", []string{"tray"}, Env()); err != nil {
		t.Fatal(err)
	}
	loginFilePath, _ := Path()
	content, _ := os.ReadFile(loginFilePath)
	loginFile := string(content)
	if on, _ := IsEnabled(); !on || strings.Contains(loginFile, "sk-secret") {
		t.Errorf("on, without the API key:\n%s", loginFile)
	}
	switch runtime.GOOS {
	case "darwin":
		if !strings.Contains(loginFile, "<string>/opt/loom &amp; co/loom</string>\n    <string>tray</string>") ||
			!strings.Contains(loginFile, "<key>LOOM_PROVIDERS</key>\n    <string>/work/my loom/providers.json</string>") {
			t.Errorf("LaunchAgent:\n%s", loginFile)
		}
		if plutil, err := exec.LookPath("plutil"); err == nil {
			if out, err := exec.Command(plutil, "-lint", loginFilePath).CombinedOutput(); err != nil {
				t.Errorf("not a valid plist: %s", out)
			}
		}
	case "linux":
		if !strings.Contains(loginFile, `Exec=env "LOOM_PROVIDERS=/work/my loom/providers.json"`) || !strings.Contains(loginFile, `"/opt/loom & co/loom" "tray"`) {
			t.Errorf("autostart entry:\n%s", loginFile)
		}
	}

	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := IsEnabled(); on {
		t.Error("off removes the file")
	}
	if err := Disable(); err != nil {
		t.Errorf("off twice is fine: %v", err)
	}
}
