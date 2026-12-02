// Package repodocs keeps the root CLAUDE.md, which AI agents read before
// touching the repo, from drifting away from the code it describes.
package repodocs

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

func readClaudeMD(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestClaudeMDMapsEveryInternalPackage(t *testing.T) {
	content := readClaudeMD(t)
	entries, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		row := "| `internal/" + entry.Name() + "` |"
		if !strings.Contains(content, row) {
			t.Errorf("CLAUDE.md package map has no row %q", row)
		}
	}
}

// A backticked token containing "/" is a repo path unless it holds a
// placeholder ("<...>") or is a command line (contains a space).
var backticked = regexp.MustCompile("`([^`]+)`")

func TestClaudeMDPathsExist(t *testing.T) {
	for _, match := range backticked.FindAllStringSubmatch(readClaudeMD(t), -1) {
		path := match[1]
		if !strings.Contains(path, "/") || strings.ContainsAny(path, "<> ") {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Errorf("CLAUDE.md names %q, which does not exist", path)
		}
	}
}
