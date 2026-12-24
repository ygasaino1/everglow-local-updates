package lan

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

func install(root string, body []byte) {
	os.MkdirAll(filepath.Join(root, core.StateDir), 0o755)
	os.MkdirAll(filepath.Join(root, "Data"), 0o755)
	os.WriteFile(filepath.Join(root, "Data", "a b.MPQ"), body, 0o644)
	b, _ := json.Marshal(core.Manifest{"Data/a b.MPQ": {Size: int64(len(body)), Ticks: 639327742620000000,
		SHA256: fmt.Sprintf("%x", sha256.Sum256(body))}})
	os.WriteFile(filepath.Join(root, core.StateDir, "hashes.json"), b, 0o644)
	os.WriteFile(filepath.Join(root, core.StateDir, "installed.json"), []byte("{}"), 0o644)
}

func TestSyncOverHTTP(t *testing.T) {
	defer func(n int64) { core.DeltaMin = n }(core.DeltaMin)
	core.DeltaMin = 1 << 20
	old := make([]byte, 6<<20)
	rand.New(rand.NewSource(2)).Read(old)
	next := append(append([]byte("inserted"), old...), "tail"...)
	src, dst := t.TempDir(), t.TempDir()
	install(src, next)
	install(dst, old)

	s := &Server{Root: src, Code: "123456", Log: func(string) {}}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	host := strings.TrimPrefix(ts.URL, "http://")

	if _, err := core.Fetch(ctx, &Client{host, "000000"}); err == nil {
		t.Fatal("wrong code accepted")
	}
	c := &Client{host, "123456"}
	if _, err := c.Open(ctx, core.StateDir+"/installed.json", 0, 2); err == nil {
		t.Fatal("served a file outside the manifest")
	}
	// Status carries the threshold, and background indexing drains its queue.
	s.Prepare(ctx)
	st, err := c.Status(ctx)
	if err != nil || st.DeltaMin != core.DeltaMin || st.Left != 0 || st.Total != 1 || st.File != "" {
		t.Fatal(st, err)
	}
	source, err := core.Fetch(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.Scan(ctx, source, dst, false, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	var fetched int64
	if err := core.Apply(ctx, p, func(pr core.Progress) { fetched = pr.Fetched }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "Data", "a b.MPQ"))
	if string(got) != string(next) || fetched > 2<<20 {
		t.Fatal("bad result, fetched", fetched)
	}
}
