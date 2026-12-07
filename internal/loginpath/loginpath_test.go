package loginpath

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadLoginShellPathTakesPathFromBetweenTheMarks(t *testing.T) {
	dir := t.TempDir()
	fakeShell := func(name, script string) string {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755)
		return path
	}
	got, err := readLoginShellPath(fakeShell("chatty", `echo "welcome back"; printf '`+pathMark+`/opt/bin:/usr/bin`+pathMark+`'; echo bye`), time.Second)
	if err != nil || got != "/opt/bin:/usr/bin" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := readLoginShellPath(fakeShell("slow", "sleep 5"), 100*time.Millisecond); err == nil {
		t.Error("a shell that hangs should be given up on")
	}
	if _, err := readLoginShellPath(fakeShell("mute", "echo nothing"), time.Second); err == nil {
		t.Error("a shell that prints no PATH is an error")
	}
}
