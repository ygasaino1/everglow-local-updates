package main

import (
	"os"
	"path/filepath"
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
	src, dst := t.TempDir(), t.TempDir()
	if err := checkTarget(src, dst); err != nil {
		t.Fatal("empty folder:", err)
	}
	if checkTarget(src, src) != errSameFolder {
		t.Fatal("source accepted")
	}
	os.WriteFile(filepath.Join(dst, "other"), nil, 0o644)
	if checkTarget(src, dst) == nil {
		t.Fatal("non-empty folder shown as ready")
	}
}
