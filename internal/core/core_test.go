package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const ticks = 639327742620000000

func put(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func install(t *testing.T, root string, files map[string]string) {
	m := Manifest{}
	for p, body := range files {
		put(t, full(root, p), body)
		m[p] = Entry{int64(len(body)), ticks, fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
		os.Chtimes(full(root, p), m[p].ModTime(), m[p].ModTime())
	}
	b, _ := json.Marshal(m)
	put(t, statePath(root, "hashes.json"), string(b))
	put(t, statePath(root, "installed.json"), `{"version":"1"}`)
}

func scan(t *testing.T, src, dst string, repair bool) *Plan {
	s, err := LoadSource(src)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Scan(context.Background(), s, dst, repair, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func apply(t *testing.T, p *Plan) {
	if err := Apply(context.Background(), p, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
}

func TestSyncResumeAndRepair(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	install(t, dst, map[string]string{"a": "old", "gone": "x", "same": "same"})
	install(t, src, map[string]string{"a": "new content", "d/b": "added", "same": "same"})
	put(t, full(dst, "mine.txt"), "keep")
	// Leftover partial download from an interrupted run.
	put(t, filepath.Join(dst, StageDir, fmt.Sprintf("%x.part", sha256.Sum256([]byte("new content")))), "new ")

	p := scan(t, src, dst, false)
	if len(p.Changes) != 3 {
		t.Fatalf("changes: %+v", p.Changes)
	}
	apply(t, p)
	for f, want := range map[string]string{"a": "new content", "d/b": "added", "mine.txt": "keep"} {
		if got, _ := os.ReadFile(full(dst, f)); string(got) != want {
			t.Fatalf("%s = %q", f, got)
		}
	}
	if _, err := os.Stat(full(dst, "gone")); err == nil {
		t.Fatal("gone was not deleted")
	}
	if n := len(scan(t, src, dst, false).Changes); n != 0 {
		t.Fatal("not converged", n)
	}

	// Same size and time, different content: only Repair sees it.
	put(t, full(dst, "same"), "SAME")
	os.Chtimes(full(dst, "same"), Entry{Ticks: ticks}.ModTime(), Entry{Ticks: ticks}.ModTime())
	if len(scan(t, src, dst, false).Changes) != 0 || len(scan(t, src, dst, true).Changes) != 1 {
		t.Fatal("repair detection")
	}
}

func TestCorruptSourceDoesNotCommit(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	install(t, src, map[string]string{"a": "good"})
	put(t, full(src, "a"), "evil")
	if Apply(context.Background(), scan(t, src, dst, false), func(Progress) {}) == nil {
		t.Fatal("expected failure")
	}
	if HasManifest(dst) {
		t.Fatal("manifest must not be committed")
	}
}

func TestRejectsEscapingPaths(t *testing.T) {
	for _, p := range []string{"../x", "a/../../x", `a\b`, "C:/x", "/x", ".everglow-updates/hashes.json"} {
		if safePath(p) == nil {
			t.Errorf("accepted %q", p)
		}
	}
}
