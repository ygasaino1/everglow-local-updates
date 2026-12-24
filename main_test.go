package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilter(t *testing.T) {
	rows := []row{{text: "Windows"}, {text: "wow temp"}, {text: "World of Warcraft"}, {text: "Users"}}
	if got := filter(rows, "wt"); len(got) == 0 || got[0] != 1 {
		t.Fatal(got)
	}
	if got := filter(rows, "zz"); len(got) != 0 {
		t.Fatal(got)
	}
	if got := filter(rows, ""); len(got) != 4 || got[0] != 0 {
		t.Fatal(got)
	}
}

func TestCheckTarget(t *testing.T) {
	dir := t.TempDir()
	if err := checkTarget(dir); err != nil {
		t.Fatal("empty folder:", err)
	}
	os.WriteFile(filepath.Join(dir, "other"), nil, 0o644)
	if checkTarget(dir) == nil {
		t.Fatal("non-empty folder shown as ready")
	}
}

func TestWrap(t *testing.T) {
	got := wrap("one two\x1b three\nabcdefghijklmnopqrstuvwxyz", 20)
	want := []string{"one two three", "abcdefghijklmnopqrst", "uvwxyz"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
}

func TestMenuStatus(t *testing.T) {
	game := t.TempDir()
	if menuGame("", game) != "" || installedRelease("") != "not set" || installedRelease(game) != "unknown" {
		t.Fatal("empty folder")
	}
	os.MkdirAll(filepath.Join(game, ".everglow-updates"), 0o755)
	os.WriteFile(filepath.Join(game, ".everglow-updates", "installed.json"), []byte(`{"version":"v9"}`), 0o644)
	if menuGame("", game) != game || installedRelease(game) != "v9" {
		t.Fatal("game folder")
	}
}
