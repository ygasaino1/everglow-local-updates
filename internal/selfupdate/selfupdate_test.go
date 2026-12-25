package selfupdate

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v0.7.0", "v0.6.0", true}, {"v0.10.0", "v0.9.9", true}, {"v0.6.0", "v0.6.0", false},
		{"v0.7.0", "v0.7.0-preview", true}, {"v0.6.0", "v0.7.0-preview", false},
		{"v0.6.0", "dev", true}, {"nightly", "v0.1.0", false},
	} {
		if Newer(c.a, c.b) != c.want {
			t.Error(c.a, c.b)
		}
	}
}

func TestUpdate(t *testing.T) {
	// A real stand-in "app" that answers --version, so this also runs on Windows.
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	os.WriteFile(src, []byte("package main\nimport \"os\"\nfunc main() { os.Stdout.WriteString(\"v0.9.0\\n\") }\n"), 0o644)
	built := filepath.Join(dir, "stand-in.exe")
	if out, err := exec.Command("go", "build", "-o", built, src).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	app, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(app))
	var base string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list":
			asset := func(tag string, pre bool) string {
				return fmt.Sprintf(`{"tag_name":%q,"prerelease":%t,"body":"- change","assets":[{"name":"everglow-sync.exe","size":%d,"browser_download_url":"%s/exe"},{"name":"SHA256SUMS.txt","browser_download_url":"%s/sums"}]}`, tag, pre, len(app), base, base)
			}
			fmt.Fprintf(w, `[%s,%s,{"tag_name":"v2.0.0","draft":true}]`, asset("v0.8.0", false), asset("v0.9.0", true))
		case "/exe":
			w.Write(app)
		case "/sums":
			fmt.Fprintf(w, "%s  everglow-sync.exe\n", sum)
		}
	}))
	defer ts.Close()
	base = ts.URL
	defer func(a string) { API = a }(API)
	API = base + "/list"

	ctx := context.Background()
	found, err := Latest(ctx)
	if err != nil || found.Stable.Version != "v0.8.0" || found.Experimental.Version != "v0.9.0" || !found.Experimental.Experimental {
		t.Fatal(found, err)
	}
	r := found.Experimental
	exe := filepath.Join(t.TempDir(), "everglow-sync.exe")
	os.WriteFile(exe, []byte("old"), 0o755)

	good := sum
	sum = fmt.Sprintf("%064d", 0)
	if r.Download(ctx, exe, func(int64) {}) == nil {
		t.Fatal("bad checksum accepted")
	}
	if _, err := os.Stat(NewPath(exe)); err == nil {
		t.Fatal("bad download kept")
	}
	sum = good
	if err := r.Download(ctx, exe, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if err := r.Install(ctx, exe); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(app) {
		t.Fatal("not replaced")
	}
	Cleanup(exe)
}

func TestChoose(t *testing.T) {
	for _, c := range []struct {
		stable, experimental, current string
		take                          bool
		offer, other                  string
	}{
		{"v2.0.0", "", "v1.0.0", false, "v2.0.0", ""},
		{"v1.0.0", "v1.1.0", "v1.0.0", false, "", "v1.1.0"},
		{"v1.0.0", "v1.1.0", "v1.0.0", true, "v1.1.0", ""},
		{"v1.1.0", "v1.2.0", "v1.0.0", false, "v1.1.0", "v1.2.0"},
		{"v1.1.0", "v1.2.0", "v1.0.0", true, "v1.2.0", ""},
		{"v1.2.0", "v1.1.0", "v1.0.0", true, "v1.2.0", ""},
		{"v1.0.0", "v1.0.0", "v1.3.0", true, "", ""},
		{"", "v0.8.0", "v0.7.1", false, "", "v0.8.0"},
	} {
		offer, other := Choose(c.stable, c.experimental, c.current, c.take)
		if offer != c.offer || other != c.other {
			t.Error(c, offer, other)
		}
	}
}
