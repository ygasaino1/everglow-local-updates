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
	Fetched           int64  // bytes received from the source so far
}

// RetryWait is the pause between attempts when the source is unreachable.
var RetryWait = 3 * time.Second

var errMismatch = errors.New("downloaded data does not match the source manifest")

// Apply carries out the plan one file at a time. It is safe to cancel or kill
// at any point: run Scan and Apply again to finish.
func Apply(ctx context.Context, p *Plan, report func(Progress)) error {
	if err := p.Source.Unchanged(ctx); err != nil {
		return err
	}
	stage := filepath.Join(p.Target, StageDir, "staging")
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
	var done, fetched int64
	inner := report
	report = func(pr Progress) {
		pr.Fetched = fetched
		inner(pr)
	}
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
			count := func(n int) { fetched += int64(n) }
			plain := func(ctx context.Context, from int64) (io.ReadCloser, error) {
				r, err := p.Source.Remote.Open(ctx, c.Path, from, c.Entry.Size-from)
				if err != nil {
					return nil, err
				}
				return counted{r, count}, nil
			}
			open, list := delta(ctx, p, c, local, pr, report, count)
			if open == nil {
				open = plain
			}
			err := download(ctx, open, part, c.Entry, pr, report)
			if errors.Is(err, errMismatch) { // one clean retry, without reusing old data
				list = nil
				err = download(ctx, plain, part, c.Entry, pr, report)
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
			if list != nil { // saves chunking this file next time
				_ = WriteCache(p.Target, c.Entry.SHA256, list)
			}
			done += c.Entry.Size
		}
		if err := save(); err != nil {
			return err
		}
	}

	// Commit: only now claim the source's version.
	if err := p.Source.Unchanged(ctx); err != nil {
		return err
	}
	if err := writeAtomic(statePath(p.Target, "installed.json"), p.Source.Installed); err != nil {
		return err
	}
	if err := writeAtomic(statePath(p.Target, "hashes.json"), p.Source.Raw); err != nil {
		return err
	}
	PruneCache(p.Target, p.Source.Files)
	_ = os.Remove(full(p.Target, Incomplete))
	// Also removes partial files left by earlier versions.
	old, _ := filepath.Glob(filepath.Join(p.Target, StageDir, "*.part"))
	for _, f := range old {
		_ = os.Remove(f)
	}
	return os.RemoveAll(stage)
}

type counted struct {
	io.ReadCloser
	add func(int)
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.add(n)
	return n, err
}

// chunkList asks for a file's chunk list, showing what the source is doing
// while it waits.
func chunkList(ctx context.Context, r Remote, path string, pr Progress, report func(Progress)) ([]Chunk, error) {
	var list []Chunk
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		list, err = r.Chunks(ctx, path)
	}()
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	for {
		select {
		case <-done:
			return list, err
		case <-clock.C:
			if b, ok := r.(Reporter); ok {
				if text := b.Busy(ctx); text != "" {
					pr.Status = "source is " + text
					report(pr)
				}
			}
		}
	}
}

// delta returns an opener that reuses the target's old copy of the file, and the
// new file's chunk list. Both are nil if a plain download should be used.
func delta(ctx context.Context, p *Plan, c Change, local Manifest, pr Progress,
	report func(Progress), count func(int)) (opener, []Chunk) {
	if c.Kind != Replace || c.Entry.Size < DeltaMin || c.OldSize < DeltaMin {
		return nil, nil
	}
	pr.Status = "waiting for the source's chunk list"
	report(pr)
	list, err := chunkList(ctx, p.Source.Remote, c.Path, pr, report)
	if err != nil || !ValidChunks(list, c.Entry.Size) {
		return nil, nil
	}
	dst := full(p.Target, c.Path)
	var old []Chunk
	ok := false
	if e, known := local[c.Path]; known {
		old, ok = ReadCache(p.Target, e.SHA256, c.OldSize)
	}
	if !ok {
		pr.Status = "indexing the old file"
		report(pr)
		percent := int64(-1)
		progress := func(n int64) {
			if now := n * 100 / max(c.OldSize, 1); now != percent {
				percent = now
				pr.Status = fmt.Sprintf("indexing the old file %d%%", now)
				report(pr)
			}
		}
		if old, _, err = ChunkFile(ctx, dst, progress); err != nil {
			return nil, list
		}
	}
	segs := segments(old, list)
	return func(ctx context.Context, from int64) (io.ReadCloser, error) {
		return &deltaReader{ctx: ctx, segs: segs, pos: from, old: dst, fetched: count,
			fetch: func(ctx context.Context, from, n int64) (io.ReadCloser, error) {
				return p.Source.Remote.Open(ctx, c.Path, from, n)
			}}, nil
	}, list
}

// download fills part from src, resuming what is already there, and returns
// nil only when its size and SHA-256 match e. Lost connections are retried
// until ctx is cancelled.
func download(ctx context.Context, open opener, part string, e Entry, pr Progress, report func(Progress)) error {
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
		n, readErr, writeErr := pull(ctx, open, f, h, have, e.Size, func(now int64) {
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

func pull(ctx context.Context, open opener, dst io.Writer, h hash.Hash, have, size int64, tick func(int64)) (int64, error, error) {
	in, err := open(ctx, have)
	if err != nil {
		return have, err, nil
	}
	defer in.Close()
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
