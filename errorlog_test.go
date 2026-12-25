package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), logName)
	appendLog(p, "Check", "first")
	appendLog(p, "Check", "second")
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "first") || !strings.Contains(string(b), "[Check] second") {
		t.Fatalf("%s", b)
	}
}

// The launcher document must point at real files and quote real messages.
func TestLauncherDocMatchesCode(t *testing.T) {
	raw, err := os.ReadFile("doc/launcher-dependency.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, m := range regexp.MustCompile("`((?:internal|tools)/[\\w/]+\\.(?:go|py))`").FindAllStringSubmatch(doc, -1) {
		if _, err := os.Stat(m[1]); err != nil {
			t.Error("missing file", m[1])
		}
	}
	var code strings.Builder
	for _, pattern := range []string{"internal/core/*.go", "internal/online/*.go"} {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			b, _ := os.ReadFile(f)
			code.Write(b)
		}
	}
	_, table, _ := strings.Cut(doc, "## When something breaks")
	quoted := regexp.MustCompile(`(?m)^\| "([^"]+)"`).FindAllStringSubmatch(table, -1)
	if len(quoted) < 5 {
		t.Fatal("symptom table not found")
	}
	for _, m := range quoted {
		if !strings.Contains(code.String(), m[1]) {
			t.Error("no such message:", m[1])
		}
	}
}
