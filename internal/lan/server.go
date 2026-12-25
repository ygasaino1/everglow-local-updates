// Package lan serves a game folder read-only over HTTP and talks to such a
// server. Traffic is not encrypted; use it only on a network you trust.
package lan

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

// Port is used for HTTP (TCP) and discovery (UDP).
var Port = 47800

const (
	codeHeader = "X-Everglow-Code"
	hello      = "everglow-sync?"
	reply      = "everglow-sync! "
)

type state struct {
	Hashes    []byte `json:"hashes"`
	Installed []byte `json:"installed"`
}

// Server shares one game folder.
type Server struct {
	Root string
	Code string
	Log  func(string)
	Fail func(string) // optional: also receives errors

	index sync.Mutex // one file is chunked at a time
	guess sync.Mutex // slows down code guessing
	track tracker
}

// LoadCode returns the folder's pairing code, creating it on first use.
func LoadCode(root string) (string, error) {
	p := filepath.Join(root, core.StageDir, "code")
	if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) == 6 {
		return strings.TrimSpace(string(b)), nil
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	code := fmt.Sprintf("%06d", n)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return code, os.WriteFile(p, []byte(code), 0o600)
}

// Status reports the server's threshold and indexing progress.
func (s *Server) Status() Status {
	st := s.track.status()
	st.DeltaMin = core.DeltaMin
	return st
}

func (s *Server) chunks(ctx context.Context, path string, e core.Entry) ([]core.Chunk, error) {
	// A cached list never waits behind a file that is being indexed.
	if list, ok := core.ReadCache(s.Root, e.SHA256, e.Size); ok {
		s.track.finish(path)
		return list, nil
	}
	s.index.Lock()
	defer s.index.Unlock()
	if list, ok := core.ReadCache(s.Root, e.SHA256, e.Size); ok {
		s.track.finish(path)
		return list, nil
	}
	s.Log("indexing " + path)
	s.track.begin(path, e.Size)
	defer s.track.end()
	list, err := core.Index(ctx, s.Root, path, e, s.track.progress)
	if err == nil {
		s.track.finish(path)
	}
	return list, err
}

// Prepare prunes the cache and indexes every large file that is not cached.
func (s *Server) Prepare(ctx context.Context) {
	src, err := core.LoadSource(s.Root)
	if err != nil {
		s.Log("not ready: " + err.Error())
		return
	}
	core.PruneCache(s.Root, src.Files)
	pending := map[string]int64{}
	var paths []string
	for p, e := range src.Files {
		if e.Size < core.DeltaMin {
			continue
		}
		if _, ok := core.ReadCache(s.Root, e.SHA256, e.Size); !ok {
			pending[p] = e.Size
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	s.track.queue(pending)
	for _, p := range paths {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.chunks(ctx, p, src.Files[p]); err != nil && ctx.Err() == nil {
			s.Log(err.Error())
			if s.Fail != nil {
				s.Fail(err.Error())
			}
			s.track.finish(p) // it cannot be indexed; do not count it as left
		}
	}
	s.Log("background indexing finished")
}

// Handler serves only files listed in the current manifest, and only reads.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(codeHeader)), []byte(s.Code)) != 1 {
			s.guess.Lock()
			time.Sleep(time.Second)
			s.guess.Unlock()
			http.Error(w, "wrong pairing code", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "read only", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/v1/status" {
			json.NewEncoder(w).Encode(s.Status())
			return
		}
		// Reread on every request: the launcher may have updated the folder.
		src, err := core.LoadSource(s.Root)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/v1/state" {
			s.Log("state requested by " + r.RemoteAddr)
			json.NewEncoder(w).Encode(state{src.Raw, src.Installed})
			return
		}
		path := r.URL.Query().Get("path")
		e, ok := src.Files[path] // the map lookup also rules out path traversal
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/v1/chunks":
			list, err := s.chunks(r.Context(), path, e)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			json.NewEncoder(w).Encode(list)
		case "/v1/file":
			f, err := os.Open(filepath.Join(s.Root, filepath.FromSlash(path)))
			if err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			defer f.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, "", time.Time{}, io.ReadSeeker(f))
		default:
			http.NotFound(w, r)
		}
	})
}

// Answer replies to discovery broadcasts until ctx ends.
func Answer(ctx context.Context) error {
	c, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", Port))
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); c.Close() }()
	name, _ := os.Hostname()
	buf := make([]byte, 64)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return err
		}
		if string(buf[:n]) == hello {
			c.WriteTo([]byte(reply+name), from)
		}
	}
}
