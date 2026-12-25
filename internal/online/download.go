package online

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
	"github.com/ygasaino1/everglow-local-updates/internal/lan"
)

const userAgent = "everglow-sync"

var client = &http.Client{Transport: http.DefaultTransport}

// RetryWait is the pause between attempts after a lost connection.
var RetryWait = 3 * time.Second

// flushEvery is how much may be lost to a power cut.
var flushEvery int64 = 8 << 20

// ErrNoResume means the server would send the whole file again.
var ErrNoResume = errors.New("the server ignored the resume request; restarting would download the whole file again")

var errCorrupt = errors.New("downloaded data failed verification")

type permanent struct{ error }

func blobPath(game string, b Blob) string {
	return filepath.Join(game, filepath.FromSlash(Dir), "downloads", b.SHA256)
}

// saved returns how many bytes of a blob are already safely on disk.
func saved(game string, b Blob) int64 {
	p := blobPath(game, b)
	if st, err := os.Stat(p); err == nil && st.Size() == b.Size {
		return b.Size
	}
	st, err := os.Stat(p + ".part")
	if err != nil || st.Size() > b.Size {
		return 0
	}
	n := st.Size()
	// After a crash, bytes beyond the last flush may be garbage.
	if raw, err := os.ReadFile(p + ".pos"); err == nil && n < b.Size {
		if pos, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && pos >= 0 && pos < n {
			n = pos
		}
	}
	return n
}

// download makes blobPath hold the verified blob. A file that is already
// complete is checked and reused without any request.
func (s Server) download(ctx context.Context, game string, b Blob, tick func(done int64, status string)) error {
	final := blobPath(game, b)
	part, pos := final+".part", final+".pos"
	if st, err := os.Stat(final); err == nil && st.Size() == b.Size {
		tick(b.Size, "checking a finished download")
		sum, err := core.HashFile(ctx, final)
		if err != nil {
			return err
		}
		if sum == b.SHA256 {
			return nil
		}
		if err := os.Remove(final); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	have := saved(game, b)
	f, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(have); err != nil {
		return err
	}
	h := sha256.New()
	tick(have, "checking the partial download")
	if _, err := io.CopyN(h, f, have); err != nil {
		return err
	}
	flush := func() {
		if f.Sync() == nil {
			_ = core.WriteAtomic(pos, []byte(strconv.FormatInt(have, 10)))
		}
	}
	for have < b.Size {
		err := s.fetch(ctx, b, f, h, &have, flush, tick)
		flush()
		if have >= b.Size {
			break
		}
		var p permanent
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &p):
			return p.error
		}
		tick(have, fmt.Sprintf("connection lost, retrying (%v)", err))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(RetryWait):
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != b.SHA256 {
		_ = os.Remove(part)
		_ = os.Remove(pos)
		return errCorrupt
	}
	_ = os.Remove(pos)
	return os.Rename(part, final)
}

// fetch performs one request, appending to f from *have.
func (s Server) fetch(ctx context.Context, b Blob, f *os.File, h hash.Hash, have *int64,
	flush func(), tick func(int64, string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(lan.Idle, cancel)
	defer stall.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/files/"+b.SHA256, nil)
	if err != nil {
		return permanent{err}
	}
	req.Header.Set("User-Agent", userAgent)
	if *have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", *have))
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case *have > 0 && res.StatusCode == http.StatusPartialContent:
		if !strings.HasPrefix(res.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", *have)) {
			return permanent{ErrNoResume}
		}
	case *have > 0 && res.StatusCode == http.StatusOK:
		return permanent{ErrNoResume}
	case res.StatusCode == http.StatusOK:
	case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
		return errors.New(res.Status)
	default:
		return permanent{fmt.Errorf("GET %s: %s%s", req.URL, res.Status, core.LauncherDoc)}
	}
	buf := make([]byte, 256<<10)
	flushed := *have
	for *have < b.Size {
		n, err := res.Body.Read(buf[:min(int64(len(buf)), b.Size-*have)])
		stall.Stop()
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return permanent{werr}
			}
			h.Write(buf[:n])
			*have += int64(n)
			tick(*have, "")
			if *have-flushed >= flushEvery {
				flush()
				flushed = *have
			}
		}
		if err != nil {
			return err
		}
		stall.Reset(lan.Idle)
	}
	return nil
}
