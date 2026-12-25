package online

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

// The launcher's signing key, as embedded in Everglow Launcher 2.11.
const keyModulus = "qWOjIAlowCIdmgWWSkPiaSGX1d8KQ6tukYeN/ZZMIVDTPW+Cc5iOIqEyEGLTF+CjpHmwa+x9RRzyR26WtTh9OmlxecHgoiT7X8o6k1RtGcluwEkRO0aF6IVzPHsfjCthKxwGsOkCXHo/H1VG1TqNG2g/oKg9oh3VUoInucc3oqqcxVj/7XyAjt977XfRWse2I/ZG4ijx49wY7CGjnhbv+T2cwaUwci1IF+PBtL4z8i+75LuY61XyixIcNo8mYtTmUa01vauJLqZiccy225ICcRNVq3bBzBTFnKn+p0skHIdHKPnOwGeSwVai6l7q9UL7S8/3XYyTNvcH0+DZFSoq/qgLbhN/8I/7sR6sZHmB8EjuxXQsCXrMXB2HpLspiJqn55VDIuEU1LqR0uVtuxsKkTrpMVCGcX0IfuzxJM14GNiVrZvnWAqCq3yNOa7fn9Vn5UtOR4r06gRkUhdW0ZJSWhGluww+7jUUA5T91sY8iPB57fTjPNWWy1lNGocIKaMr"

// DefaultURL is the official update server.
const DefaultURL = "https://updates.everglow-wow.com"

// Dir is where the online updater keeps its files, inside the game folder.
const Dir = core.StageDir + "/online"

type Blob struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Delta struct {
	Blob
	FromSHA256 string `json:"fromSha256"`
	FromSize   int64  `json:"fromSize"`
}

type File struct {
	Path string `json:"path"`
	Blob
	Kind   string  `json:"kind"`
	Deltas []Delta `json:"deltas"`
}

type retired struct {
	Path     string `json:"path"`
	Versions []Blob `json:"versions"`
}

type Release struct {
	Schema               int       `json:"schema"`
	Version              string    `json:"version"`
	ClientBuild          int       `json:"clientBuild"`
	Realm                string    `json:"realm"`
	Notes                string    `json:"notes"`
	Files                []File    `json:"files"`
	RetiredArchives      []retired `json:"retiredArchives"`
	RetiredDocumentation []retired `json:"retiredDocumentation"`

	Launcher    struct{ Version string } `json:"launcher"`
	Storefront  struct{ Version string } `json:"storefront"`
	Shadowlands struct {
		Version string
		Files   []struct{} `json:"files"`
	} `json:"shadowlands"`

	// Set after the signature check.
	PayloadSHA256 string `json:"-"`
	KeyBits       int    `json:"-"`
}

// Server is the update server and the key its manifests must be signed with.
type Server struct {
	URL string
	Key *rsa.PublicKey
}

// Official returns the Everglow server.
func Official() Server {
	m, err := base64.StdEncoding.DecodeString(keyModulus)
	if err != nil {
		panic(err)
	}
	return Server{DefaultURL, &rsa.PublicKey{N: new(big.Int).SetBytes(m), E: 65537}}
}

func isHash(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

// parse checks the signature before trusting anything in the envelope.
func (s Server) parse(envelope []byte) (*Release, error) {
	var env struct{ Payload, Signature []byte }
	if err := json.Unmarshal(envelope, &env); err != nil {
		return nil, fmt.Errorf("cannot read the release list: %w%s", err, core.LauncherDoc)
	}
	sum := sha256.Sum256(env.Payload)
	if rsa.VerifyPKCS1v15(s.Key, crypto.SHA256, sum[:], env.Signature) != nil {
		return nil, errors.New("the manifest signature is invalid; nothing was changed. The launcher's key may have changed" + core.LauncherDoc)
	}
	var r Release
	if err := json.Unmarshal(bytes.TrimPrefix(env.Payload, []byte("\xef\xbb\xbf")), &r); err != nil {
		return nil, fmt.Errorf("cannot read the release list: %w%s", err, core.LauncherDoc)
	}
	var wrong []string
	expect := func(name string, got, want any) {
		if got != want {
			wrong = append(wrong, fmt.Sprintf("%s is %v, expected %v", name, got, want))
		}
	}
	expect("schema", r.Schema, 1)
	expect("clientBuild", r.ClientBuild, 12340)
	expect("realm", r.Realm, "Everglow")
	expect("has a version", r.Version != "", true)
	expect("has files", len(r.Files) > 0, true)
	if len(wrong) > 0 {
		return nil, fmt.Errorf("unsupported release format: %s%s", strings.Join(wrong, "; "), core.LauncherDoc)
	}
	for _, f := range r.Files {
		if err := core.SafePath(f.Path); err != nil {
			return nil, err
		}
		if !isHash(f.SHA256) || f.Size < 0 {
			return nil, fmt.Errorf("bad manifest entry %s: size %d, sha256 %q%s", f.Path, f.Size, f.SHA256, core.LauncherDoc)
		}
		for _, d := range f.Deltas {
			if !isHash(d.SHA256) || d.Size <= 0 {
				return nil, fmt.Errorf("bad delta entry for %s: size %d, sha256 %q%s", f.Path, d.Size, d.SHA256, core.LauncherDoc)
			}
		}
	}
	for _, x := range append(append([]retired{}, r.RetiredArchives...), r.RetiredDocumentation...) {
		if err := core.SafePath(x.Path); err != nil {
			return nil, err
		}
	}
	r.PayloadSHA256, r.KeyBits = hex.EncodeToString(sum[:]), s.Key.N.BitLen()
	return &r, nil
}

// Manifest returns the current release and the bytes received for it. An
// unchanged release is read from the cache in the game folder.
func (s Server) Manifest(ctx context.Context, game string) (*Release, int64, error) {
	dir := filepath.Join(game, filepath.FromSlash(Dir))
	cache, tag := filepath.Join(dir, "manifest.json"), filepath.Join(dir, "manifest.etag")
	cached, _ := os.ReadFile(cache)
	etag, _ := os.ReadFile(tag)
	old, oldErr := s.parse(cached)
	if oldErr != nil {
		etag = nil
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/manifest.json", nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Encoding", "gzip")
	if len(etag) > 0 {
		req.Header.Set("If-None-Match", string(etag))
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && oldErr == nil {
		return old, 0, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("GET %s: %s%s", req.URL, res.Status, core.LauncherDoc)
	}
	wire, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, int64(len(wire)), err
	}
	body := wire
	if res.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(bytes.NewReader(wire))
		if err != nil {
			return nil, int64(len(wire)), err
		}
		if body, err = io.ReadAll(io.LimitReader(z, 64<<20)); err != nil {
			return nil, int64(len(wire)), err
		}
	}
	r, err := s.parse(body)
	if err != nil {
		return nil, int64(len(wire)), err
	}
	// Failing to cache only costs another download of the manifest.
	if os.MkdirAll(dir, 0o755) == nil && core.WriteAtomic(cache, body) == nil {
		_ = core.WriteAtomic(tag, []byte(res.Header.Get("ETag")))
	}
	return r, int64(len(wire)), nil
}
