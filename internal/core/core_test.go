package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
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

type dirRemote struct{ root string }

func (d dirRemote) State(context.Context) ([]byte, []byte, error) {
	s, err := LoadSource(d.root)
	if err != nil {
		return nil, nil, err
	}
	return s.Raw, s.Installed, nil
}

func (d dirRemote) Open(_ context.Context, p string, from, n int64) (io.ReadCloser, error) {
	f, err := os.Open(full(d.root, p))
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(f, from, n), f}, nil
}

func (d dirRemote) Chunks(ctx context.Context, p string) ([]Chunk, error) {
	s, err := LoadSource(d.root)
	if err != nil {
		return nil, err
	}
	return Index(ctx, d.root, p, s.Files[p], nil)
}

func scan(t *testing.T, src, dst string, repair bool) *Plan {
	s, err := Fetch(context.Background(), dirRemote{src})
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

func TestDelta(t *testing.T) {
	defer func(n int64) { DeltaMin = n }(DeltaMin)
	DeltaMin = 1 << 20
	r := rand.New(rand.NewSource(1))
	block := func(n int) string { b := make([]byte, n); r.Read(b); return string(b) }
	old := block(8 << 20)
	new := old[:1<<20] + block(100<<10) + old[1<<20:6<<20] + old[7<<20:] + block(300<<10)
	src, dst := t.TempDir(), t.TempDir()
	install(t, dst, map[string]string{"big": old})
	install(t, src, map[string]string{"big": new})
	// Resume in the middle of a delta.
	put(t, filepath.Join(dst, StageDir, "staging", fmt.Sprintf("%x.part", sha256.Sum256([]byte(new)))), new[:3<<20])

	var fetched int64
	if err := Apply(context.Background(), scan(t, src, dst, false), func(p Progress) { fetched = p.Fetched }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(full(dst, "big")); string(got) != new {
		t.Fatal("wrong content")
	}
	if fetched == 0 || fetched > 2<<20 {
		t.Fatalf("fetched %d bytes", fetched)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(new)))
	if _, ok := ReadCache(dst, sum, int64(len(new))); !ok {
		t.Fatal("chunk list not kept")
	}

	// A wrong cached list for the old file must fall back to a full download.
	third := new + block(10)
	install(t, src, map[string]string{"big": third})
	list, _ := ReadCache(dst, sum, int64(len(new)))
	list[0], list[1] = list[1], list[0]
	list[0].N, list[1].N = list[1].N, list[0].N
	WriteCache(dst, sum, list)
	apply(t, scan(t, src, dst, false))
	if got, _ := os.ReadFile(full(dst, "big")); string(got) != third {
		t.Fatal("fallback failed")
	}
}
