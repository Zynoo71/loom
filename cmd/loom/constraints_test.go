package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Code constraint: non-test code must not use the default HTTP client (no timeouts) nor build its own Transport
// or Client; everything goes through upstream.Client.
func TestNoDefaultHTTPClient(t *testing.T) {
	bannedCalls := []string{"http.DefaultClient", "http.Get(", "http.Post(", "http.PostForm(", "http.Head("}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == "doc") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		source := string(content)
		for _, bannedCall := range bannedCalls {
			if strings.Contains(source, bannedCall) {
				t.Errorf("%s uses %s: use upstream.Client instead", path, bannedCall)
			}
		}
		// The connection pool lives in the Transport: the only one is built in internal/upstream/client.go.
		if filepath.ToSlash(path) != "../../internal/upstream/client.go" {
			for _, literal := range []string{"&http.Transport{", "&http.Client{", "http.Transport{", "http.Client{"} {
				if strings.Contains(source, literal) {
					t.Errorf("%s builds its own %s: upstream requests must use upstream.Client", path, strings.TrimPrefix(literal, "&"))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Code constraint: names carry the meaning, so the comment lines of non-test code may only go down.
// After removing comments, lower the budget to the count this test reports.
const (
	goCommentLineBudget    = 1218
	swiftCommentLineBudget = 304
)

func TestCommentLinesStayWithinBudget(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	budgets := []struct {
		language   string
		sourceDirs []string
		suffix     string
		budget     int
	}{
		{"Go", []string{"cmd", "internal"}, ".go", goCommentLineBudget},
		{"Swift", []string{filepath.Join("macos", "Sources")}, ".swift", swiftCommentLineBudget},
	}
	for _, sources := range budgets {
		commentLines := 0
		for _, sourceDir := range sources.sourceDirs {
			count, err := countCommentLines(filepath.Join(repoRoot, sourceDir), sources.suffix)
			if err != nil {
				t.Fatal(err)
			}
			commentLines += count
		}
		if commentLines > sources.budget {
			t.Errorf("%s has %d comment lines, want at most %d: say it with a name instead, "+
				"or raise the budget in the same change and justify the comment in review",
				sources.language, commentLines, sources.budget)
		}
	}
}

func countCommentLines(sourceDir, suffix string) (int, error) {
	commentLines := 0
	err := filepath.WalkDir(sourceDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, suffix) || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for line := range strings.SplitSeq(string(content), "\n") {
			if isCommentLine(line) {
				commentLines++
			}
		}
		return nil
	})
	return commentLines, err
}

func isCommentLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	isCompilerDirective := strings.HasPrefix(trimmed, "//go:")
	return strings.HasPrefix(trimmed, "//") && !isCompilerDirective
}
