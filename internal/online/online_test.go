package online

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

func sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func blob(b []byte) Blob  { return Blob{sum(b), int64(len(b))} }

type fake struct {
	blobs    map[string][]byte
	envelope []byte
	ranges   []string
	noRange  bool
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/manifest.json" {
		if r.Header.Get("If-None-Match") == "e" {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", "e")
		w.Write(f.envelope)
		return
	}
	h := strings.TrimPrefix(r.URL.Path, "/files/")
	f.ranges = append(f.ranges, h[:6]+" "+r.Header.Get("Range"))
	if f.noRange {
		r.Header.Del("Range")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.blobs[h]))
}

func write(t *testing.T, root, rel string, b []byte) {
	t.Helper()
	p := full(root, rel)
	os.MkdirAll(p[:strings.LastIndexByte(p, os.PathSeparator)], 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (Server, *fake, string, map[string][]byte) {
	r := mrand.New(mrand.NewSource(3))
	random := func(n int) []byte { b := make([]byte, n); r.Read(b); return b }
	old := random(3 << 20)
	lit := []byte("patched!")
	next := append(append(append([]byte{}, old[:1<<20]...), lit...), old[1<<20+len(lit):]...)
	// EGD1: copy, literal, copy.
	diff := new(bytes.Buffer)
	diff.WriteString("EGD1")
	le := func(v int) { binary.Write(diff, binary.LittleEndian, int64(v)) }
	le(len(next))
	span := func(op byte, n int) { diff.WriteByte(op); le(n) }
	span(0, 1<<20)
	le(0)
	span(1, len(lit))
	diff.Write(lit)
	span(0, len(next)-1<<20-len(lit))
	le(1<<20 + len(lit))

	big, gone, retiredFile := random(2<<20), []byte("removed addon"), []byte("retired archive")
	want := map[string][]byte{"Data/patch.MPQ": next, "Data/new.MPQ": big, "copy.dll": big}
	game := t.TempDir()
	write(t, game, "Data/patch.MPQ", old)
	write(t, game, "gone.lua", gone)
	write(t, game, "Data/patch-A.MPQ", retiredFile)
	write(t, game, "mine.lua", []byte("keep"))
	hashes, _ := json.Marshal(core.Manifest{"gone.lua": {Size: int64(len(gone)), SHA256: sum(gone)}})
	write(t, game, core.StateDir+"/hashes.json", hashes)

	rel := Release{Schema: 1, Version: "v2", ClientBuild: 12340, Realm: "Everglow",
		Files: []File{
			{Path: "Data/patch.MPQ", Blob: blob(next), Deltas: []Delta{{blob(diff.Bytes()), sum(old), int64(len(old))}}},
			{Path: "Data/new.MPQ", Blob: blob(big)},
			{Path: "copy.dll", Blob: blob(big)},
		},
		RetiredArchives: []retired{{"Data/patch-A.MPQ", []Blob{blob(retiredFile)}}},
	}
	payload, _ := json.Marshal(rel)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	digest := sha256.Sum256(payload)
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	env, _ := json.Marshal(map[string][]byte{"payload": payload, "signature": sig})
	f := &fake{envelope: env, blobs: map[string][]byte{sum(next): next, sum(big): big, sum(diff.Bytes()): diff.Bytes()}}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	return Server{ts.URL, &key.PublicKey}, f, game, want
}

func plan(t *testing.T, s Server, game string) *Plan {
	t.Helper()
	r, _, err := s.Manifest(context.Background(), game)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Scan(context.Background(), s, r, game, false, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUpdate(t *testing.T) {
	s, f, game, want := setup(t)
	p := plan(t, s, game)
	_, download, _ := p.Totals()
	if len(p.Changes) != 5 || download > 2<<20+1000 {
		t.Fatal(len(p.Changes), download, p.Changes)
	}
	// Half of the large file is already there, with its flush record.
	big := want["Data/new.MPQ"]
	write(t, game, Dir+"/downloads/"+sum(big)+".part", big[:1<<20])
	write(t, game, Dir+"/downloads/"+sum(big)+".pos", []byte(strconv.Itoa(1<<20)))
	if err := Apply(context.Background(), p, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	for rel, b := range want {
		if got, _ := os.ReadFile(full(game, rel)); !bytes.Equal(got, b) {
			t.Fatal("wrong", rel)
		}
	}
	for _, rel := range []string{"gone.lua", "Data/patch-A.MPQ", core.Incomplete, Dir + "/downloads"} {
		if _, err := os.Stat(full(game, rel)); err == nil {
			t.Fatal("still there", rel)
		}
	}
	if _, err := os.Stat(full(game, "mine.lua")); err != nil {
		t.Fatal("deleted a user file")
	}
	if !strings.Contains(strings.Join(f.ranges, ","), sum(big)[:6]+" bytes=1048576-") {
		t.Fatal("did not resume", f.ranges)
	}
	// The result is a valid source for LAN sync, and nothing is left to do.
	if _, err := core.LoadSource(game); err != nil {
		t.Fatal(err)
	}
	if n := len(plan(t, s, game).Changes); n != 0 {
		t.Fatal("not converged", n)
	}
}

func TestFinishedDownloadIsNotFetchedAgain(t *testing.T) {
	s, f, game, want := setup(t)
	big := want["Data/new.MPQ"]
	b := blob(big)
	write(t, game, Dir+"/downloads/"+b.SHA256+".part", big)
	if err := s.download(context.Background(), game, b, func(int64, string) {}); err != nil {
		t.Fatal(err)
	}
	if err := s.download(context.Background(), game, b, func(int64, string) {}); err != nil {
		t.Fatal(err)
	}
	if len(f.ranges) != 0 {
		t.Fatal("requested", f.ranges)
	}
}

func TestIgnoredRangeStops(t *testing.T) {
	s, f, game, want := setup(t)
	f.noRange = true
	big := want["Data/new.MPQ"]
	b := blob(big)
	write(t, game, Dir+"/downloads/"+b.SHA256+".part", big[:1000])
	if err := s.download(context.Background(), game, b, func(int64, string) {}); !errors.Is(err, ErrNoResume) {
		t.Fatal(err)
	}
	if st, _ := os.Stat(blobPath(game, b) + ".part"); st.Size() != 1000 {
		t.Fatal("partial data was discarded")
	}
}

func TestBadSignatureAndUnfinishedUpdate(t *testing.T) {
	s, _, game, _ := setup(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, _, err := (Server{s.URL, &other.PublicKey}).Manifest(context.Background(), game); err == nil {
		t.Fatal("accepted a bad signature")
	}
	write(t, game, core.Incomplete, nil)
	if _, err := core.LoadSource(game); err == nil {
		t.Fatal("an unfinished update must not be shared")
	}
	if Official().Key.N.BitLen() != 3072 {
		t.Fatal("embedded key")
	}
}

func TestBrokenDiffFallsBackToFullFile(t *testing.T) {
	s, f, game, want := setup(t)
	p := plan(t, s, game)
	var diff string
	for _, c := range p.Changes {
		if c.Delta != nil {
			diff = c.Delta.SHA256
		}
	}
	// A diff in a format this build does not understand, with a valid hash.
	odd := []byte("EGD2 something new")
	for i := range p.Changes {
		if p.Changes[i].Delta != nil {
			p.Changes[i].Delta = &Delta{Blob: blob(odd), FromSHA256: p.Changes[i].Delta.FromSHA256}
		}
	}
	f.blobs[sum(odd)] = odd
	if Apply(context.Background(), p, func(Progress) {}) == nil {
		t.Fatal("expected failure")
	}
	raw, _ := os.ReadFile(full(game, badDiffs))
	if !strings.Contains(string(raw), sum(odd)) || diff == "" {
		t.Fatal("failure not remembered")
	}
	// Once the server's diff is known to be bad, the full file is planned.
	remember(game, diff)
	p = plan(t, s, game)
	for _, c := range p.Changes {
		if c.Delta != nil {
			t.Fatal("bad diff offered again")
		}
	}
	if err := Apply(context.Background(), p, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(full(game, "Data/patch.MPQ")); !bytes.Equal(got, want["Data/patch.MPQ"]) {
		t.Fatal("wrong content")
	}
}

func TestUnknownLauncherStateStops(t *testing.T) {
	for name, body := range map[string]string{
		"hashes.json":    `{"a":{"size":1,"ticks":1,"sha256":"x","added":true}}`,
		"installed.json": `{"version":"1","channel":"new"}`,
	} {
		s, _, game, _ := setup(t)
		write(t, game, core.StateDir+"/"+name, []byte(body))
		r, _, err := s.Manifest(context.Background(), game)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Scan(context.Background(), s, r, game, false, func(int, int, string) {})
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatal(name, err)
		}
		if got, _ := os.ReadFile(full(game, core.StateDir+"/"+name)); string(got) != body {
			t.Fatal("changed")
		}
	}
}
