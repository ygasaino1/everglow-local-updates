package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Kind int

const (
	Add Kind = iota
	Replace
	Delete
)

type Change struct {
	Kind    Kind
	Path    string
	Entry   Entry // HEAD entry; for Delete only Size is set
	OldSize int64
}

type Plan struct {
	Source  *Source
	Target  string
	Local   Manifest // target's manifest, nil if unusable
	Repair  bool
	Changes []Change // deletes first
}

// HasManifest reports whether Sync mode is possible for target.
func HasManifest(target string) bool {
	raw, err := os.ReadFile(statePath(target, "hashes.json"))
	if err != nil {
		return false
	}
	_, err = parseManifest(raw)
	return err == nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func hashFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, ctxReader{ctx, f}, make([]byte, 1<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func full(root, rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }

func sortedKeys(m Manifest) []string {
	k := make([]string, 0, len(m))
	for p := range m {
		k = append(k, p)
	}
	sort.Strings(k)
	return k
}

// Scan compares the target with HEAD. progress is called once per HEAD file.
func Scan(ctx context.Context, src *Source, target string, repair bool, progress func(done, total int, path string)) (*Plan, error) {
	p := &Plan{Source: src, Target: target, Repair: repair}
	if raw, err := os.ReadFile(statePath(target, "hashes.json")); err == nil {
		if m, err := parseManifest(raw); err == nil {
			p.Local = m
		}
	}
	if p.Local == nil {
		p.Repair = true
	}

	// Windows paths are case-insensitive: a case-only rename is not a delete.
	head := map[string]bool{}
	for k := range src.Files {
		head[strings.ToLower(k)] = true
	}
	local := map[string]Entry{}
	for k, e := range p.Local {
		local[strings.ToLower(k)] = e
	}
	for _, k := range sortedKeys(p.Local) {
		if head[strings.ToLower(k)] {
			continue
		}
		st, err := os.Stat(full(target, k))
		if err == nil && st.Mode().IsRegular() {
			p.Changes = append(p.Changes, Change{Kind: Delete, Path: k, Entry: Entry{Size: st.Size()}, OldSize: st.Size()})
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}

	keys := sortedKeys(src.Files)
	for i, k := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		progress(i+1, len(keys), k)
		e := src.Files[k]
		st, err := os.Stat(full(target, k))
		if errors.Is(err, fs.ErrNotExist) {
			p.Changes = append(p.Changes, Change{Kind: Add, Path: k, Entry: e})
			continue
		}
		if err != nil {
			return nil, err
		}
		if st.IsDir() {
			return nil, errors.New("a folder is where a file should be: " + k)
		}
		if st.Size() == e.Size {
			old, ok := local[strings.ToLower(k)]
			// Sync trusts the target's manifest. Anything doubtful is hashed,
			// which also recognizes files finished by an interrupted run.
			if !p.Repair && ok && strings.EqualFold(old.SHA256, e.SHA256) && st.ModTime().Equal(e.ModTime()) {
				continue
			}
			sum, err := hashFile(ctx, full(target, k))
			if err != nil {
				return nil, err
			}
			if strings.EqualFold(sum, e.SHA256) {
				continue
			}
		}
		p.Changes = append(p.Changes, Change{Kind: Replace, Path: k, Entry: e, OldSize: st.Size()})
	}
	return p, nil
}

// Totals returns the bytes to download and the peak extra disk space needed
// when deleting first and then replacing one file at a time.
func (p *Plan) Totals() (download, peak int64) {
	var used int64
	for _, c := range p.Changes {
		if c.Kind == Delete {
			used -= c.OldSize
			continue
		}
		download += c.Entry.Size
		if used+c.Entry.Size > peak {
			peak = used + c.Entry.Size
		}
		used += c.Entry.Size - c.OldSize
	}
	return
}

// HashFile returns a file's SHA-256 in hex.
func HashFile(ctx context.Context, path string) (string, error) { return hashFile(ctx, path) }
