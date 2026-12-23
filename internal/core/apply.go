package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Progress struct {
	Path              string
	FileDone, FileAll int64
	Done, All         int64
	Index, Count      int
	Status            string // non-empty while retrying or verifying
}

// RetryWait is the pause between attempts when the source is unreachable.
var RetryWait = 3 * time.Second

var errMismatch = errors.New("downloaded data does not match the source manifest")

// Apply carries out the plan one file at a time. It is safe to cancel or kill
// at any point: run Scan and Apply again to finish.
func Apply(ctx context.Context, p *Plan, report func(Progress)) error {
	if err := p.Source.Unchanged(); err != nil {
		return err
	}
	stage := filepath.Join(p.Target, StageDir)
	for _, d := range []string{stage, filepath.Join(p.Target, StateDir)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	local := Manifest{}
	for k, v := range p.Local {
		local[k] = v
	}
	save := func() error {
		b, err := json.Marshal(local)
		if err != nil {
			return err
		}
		return writeAtomic(statePath(p.Target, "hashes.json"), b)
	}

	all, _ := p.Totals()
	var done int64
	for i, c := range p.Changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		dst := full(p.Target, c.Path)
		pr := Progress{Path: c.Path, FileAll: c.Entry.Size, Done: done, All: all, Index: i + 1, Count: len(p.Changes)}
		if c.Kind == Delete {
			pr.FileAll, pr.Status = 0, "deleting"
			report(pr)
			_ = os.Chmod(dst, 0o666) // clear read-only on Windows
			if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			delete(local, c.Path)
		} else {
			part := filepath.Join(stage, strings.ToLower(c.Entry.SHA256)+".part")
			err := download(ctx, full(p.Source.Root, c.Path), part, c.Entry, pr, report)
			if errors.Is(err, errMismatch) { // one clean retry
				err = download(ctx, full(p.Source.Root, c.Path), part, c.Entry, pr, report)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", c.Path, err)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			_ = os.Chmod(dst, 0o666)
			if err := os.Rename(part, dst); err != nil {
				return fmt.Errorf("cannot replace %s (is the game running?): %w", c.Path, err)
			}
			if err := os.Chtimes(dst, time.Now(), c.Entry.ModTime()); err != nil {
				return err
			}
			for k := range local {
				if strings.EqualFold(k, c.Path) {
					delete(local, k)
				}
			}
			local[c.Path] = c.Entry
			done += c.Entry.Size
		}
		if err := save(); err != nil {
			return err
		}
	}

	// Commit: only now claim the source's version.
	if err := p.Source.Unchanged(); err != nil {
		return err
	}
	if err := writeAtomic(statePath(p.Target, "installed.json"), p.Source.Installed); err != nil {
		return err
	}
	if err := writeAtomic(statePath(p.Target, "hashes.json"), p.Source.Raw); err != nil {
		return err
	}
	return os.RemoveAll(stage)
}

// download fills part from src, resuming what is already there, and returns
// nil only when its size and SHA-256 match e. Lost connections are retried
// until ctx is cancelled.
func download(ctx context.Context, src, part string, e Entry, pr Progress, report func(Progress)) error {
	f, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	pr.Status = "checking partial file"
	report(pr)
	have, err := io.CopyBuffer(h, ctxReader{ctx, f}, make([]byte, 1<<20))
	if err != nil {
		return err
	}
	if have > e.Size {
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		h.Reset()
		have = 0
	}
	base := pr.Done
	for have < e.Size {
		n, readErr, writeErr := pull(ctx, src, f, h, have, e.Size, func(now int64) {
			pr.FileDone, pr.Done, pr.Status = now, base+now, ""
			report(pr)
		})
		have = n
		if writeErr != nil {
			return writeErr // local disk problem: retrying will not help
		}
		if have >= e.Size {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		pr.FileDone, pr.Done = have, base+have
		pr.Status = fmt.Sprintf("waiting for source (%v)", readErr)
		report(pr)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(RetryWait):
		}
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), e.SHA256) {
		f.Close()
		_ = os.Remove(part)
		return errMismatch
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func pull(ctx context.Context, src string, dst io.Writer, h hash.Hash, have, size int64, tick func(int64)) (int64, error, error) {
	in, err := os.Open(src)
	if err != nil {
		return have, err, nil
	}
	defer in.Close()
	if _, err := in.Seek(have, io.SeekStart); err != nil {
		return have, err, nil
	}
	buf := make([]byte, 1<<20)
	for have < size {
		if err := ctx.Err(); err != nil {
			return have, err, nil
		}
		n, err := in.Read(buf[:min(int64(len(buf)), size-have)])
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return have, nil, werr
			}
			h.Write(buf[:n])
			have += int64(n)
			tick(have)
		}
		if err != nil {
			if err == io.EOF && have < size {
				err = errors.New("source file is shorter than expected")
			}
			return have, err, nil
		}
	}
	return have, nil, nil
}
