package online

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

type Change struct {
	Kind    core.Kind
	Path    string
	File    File
	Delta   *Delta // nil: download the whole file
	OldSize int64
}

// Blob is what has to be downloaded for this change.
func (c Change) Blob() Blob {
	if c.Delta != nil {
		return c.Delta.Blob
	}
	return c.File.Blob
}

type Plan struct {
	Server  Server
	Game    string
	Release *Release
	Changes []Change // deletes first
	Hashes  core.Manifest
	// Bytes of earlier downloads that this plan does not need.
	Stale int64
}

func full(game, rel string) string { return filepath.Join(game, filepath.FromSlash(rel)) }

// ticks converts a time to .NET UTC ticks, as the launcher records them.
func ticks(t time.Time) int64 { return t.Unix()*1e7 + int64(t.Nanosecond())/100 + 621355968000000000 }

// Scan compares the game folder with a release. hashes.json is trusted for a
// file whose size and time still match it, unless repair is set.
func Scan(ctx context.Context, s Server, r *Release, game string, repair bool,
	progress func(done, total int, path string)) (*Plan, error) {
	// hashes.json and installed.json will be rewritten: understand them first.
	if err := core.CheckLauncherState(game); err != nil {
		return nil, err
	}
	p := &Plan{Server: s, Game: game, Release: r, Hashes: core.ReadHashes(game)}
	current := map[string]bool{}

	// hashOf returns "" for a missing file.
	hashOf := func(rel string, trust bool) (string, int64, error) {
		st, err := os.Stat(full(game, rel))
		if errors.Is(err, fs.ErrNotExist) {
			return "", 0, nil
		}
		if err != nil {
			return "", 0, err
		}
		if e, ok := p.Hashes[rel]; ok && trust && e.Size == st.Size() && e.Ticks == ticks(st.ModTime()) {
			return strings.ToLower(e.SHA256), st.Size(), nil
		}
		sum, err := core.HashFile(ctx, full(game, rel))
		if err == nil {
			p.Hashes[rel] = core.Entry{Size: st.Size(), Ticks: ticks(st.ModTime()), SHA256: sum}
		}
		return sum, st.Size(), err
	}

	// Diffs that failed before are not offered again.
	failed, _ := os.ReadFile(full(game, badDiffs))

	for i, f := range r.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		progress(i+1, len(r.Files), f.Path)
		current[strings.ToLower(f.Path)] = true
		sum, size, err := hashOf(f.Path, !repair)
		if err != nil {
			return nil, err
		}
		if sum == f.SHA256 {
			continue
		}
		c := Change{Kind: core.Replace, Path: f.Path, File: f, OldSize: size}
		if sum == "" {
			c.Kind = core.Add
		}
		for j, d := range f.Deltas {
			if d.FromSHA256 == sum && d.Size < f.Size && !strings.Contains(string(failed), d.SHA256) {
				c.Delta = &f.Deltas[j]
			}
		}
		p.Changes = append(p.Changes, c)
	}

	// Delete only files that are provably old game files: unchanged since they
	// were installed, or matching a version the release calls retired.
	old := map[string][]string{}
	for rel, e := range core.ReadHashes(game) {
		old[rel] = []string{strings.ToLower(e.SHA256)}
	}
	for _, x := range append(append([]retired{}, r.RetiredArchives...), r.RetiredDocumentation...) {
		for _, v := range x.Versions {
			old[x.Path] = append(old[x.Path], v.SHA256)
		}
	}
	var deletes []Change
	for rel, hashes := range old {
		if current[strings.ToLower(rel)] || core.SafePath(rel) != nil {
			continue
		}
		sum, size, err := hashOf(rel, false)
		if err != nil {
			return nil, err
		}
		for _, h := range hashes {
			if sum != "" && sum == h {
				deletes = append(deletes, Change{Kind: core.Delete, Path: rel, OldSize: size})
				break
			}
		}
	}
	sort.Slice(deletes, func(i, j int) bool { return deletes[i].Path < deletes[j].Path })
	p.Changes = append(deletes, p.Changes...)

	wanted := map[string]bool{}
	for _, c := range p.Changes {
		if c.Kind != core.Delete {
			wanted[c.Blob().SHA256] = true
		}
	}
	list, _ := os.ReadDir(full(game, Dir+"/downloads"))
	for _, f := range list {
		if info, err := f.Info(); err == nil && !wanted[strings.TrimSuffix(strings.TrimSuffix(f.Name(), ".part"), ".pos")] {
			p.Stale += info.Size()
		}
	}
	return p, nil
}

// Totals returns the full size of the files that change, the bytes still to
// download, and the extra disk space needed.
func (p *Plan) Totals() (fullSize, download, space int64) {
	var rebuildMax int64
	seen := map[string]bool{}
	for _, c := range p.Changes {
		if c.Kind == core.Delete {
			continue
		}
		fullSize += c.File.Size
		b := c.Blob()
		if !seen[b.SHA256] {
			seen[b.SHA256] = true
			n := b.Size - saved(p.Game, b)
			download += n
			space += n
		}
		if c.Delta != nil {
			rebuildMax = max(rebuildMax, c.File.Size)
		}
	}
	return fullSize, download, space + rebuildMax
}

type Progress struct {
	Phase             string // "Downloading" or "Installing"
	Path              string
	FileDone, FileAll int64
	Done, All         int64
	Index, Count      int
	Status            string
	Fetched           int64 // bytes received in this run
}

// ResumeError reports a download that can only be restarted from zero.
type ResumeError struct {
	Path string
	Blob Blob
}

func (e *ResumeError) Error() string { return e.Path + ": " + ErrNoResume.Error() }
func (e *ResumeError) Unwrap() error { return ErrNoResume }

// Discard drops a partial download, after the user agreed to fetch it again.
func Discard(game string, b Blob) {
	_ = os.Remove(blobPath(game, b) + ".part")
	_ = os.Remove(blobPath(game, b) + ".pos")
}

// Apply downloads everything first and only then changes the game. It can be
// stopped at any point and run again after a new Scan.
func Apply(ctx context.Context, p *Plan, report func(Progress)) error {
	if _, err := os.Stat(full(p.Game, core.StateDir+"/transaction.json")); err == nil {
		return errors.New("the launcher has an unfinished update; open the launcher once to let it recover" + core.LauncherDoc)
	}
	var downloads []Change
	var all int64
	seen := map[string]bool{}
	for _, c := range p.Changes {
		if c.Kind != core.Delete && !seen[c.Blob().SHA256] {
			seen[c.Blob().SHA256] = true
			downloads = append(downloads, c)
			all += c.Blob().Size
		}
	}
	var done, fetched int64
	for i, c := range downloads {
		b := c.Blob()
		var prev int64
		tick := func(n int64, status string) {
			if status == "" { // other ticks describe data already on disk
				fetched += n - prev
			}
			prev = n
			report(Progress{"Downloading", c.Path, n, b.Size, done + n, all, i + 1, len(downloads), status, fetched})
		}
		err := p.Server.download(ctx, p.Game, b, tick)
		if errors.Is(err, errCorrupt) { // once more from the start
			err = p.Server.download(ctx, p.Game, b, tick)
		}
		if errors.Is(err, ErrNoResume) {
			return &ResumeError{c.Path, b}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", c.Path, err)
		}
		done += b.Size
	}

	state := full(p.Game, core.StateDir)
	for _, d := range []string{state, full(p.Game, Dir+"/rebuild")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	save := func() error {
		b, err := json.Marshal(p.Hashes)
		if err != nil {
			return err
		}
		return core.WriteAtomic(filepath.Join(state, "hashes.json"), b)
	}
	if len(p.Changes) > 0 {
		if err := core.WriteAtomic(full(p.Game, core.Incomplete), []byte(p.Release.Version)); err != nil {
			return err
		}
	}
	uses := map[string]int{}
	for _, c := range p.Changes {
		if c.Kind != core.Delete {
			uses[c.Blob().SHA256]++
		}
	}
	for i, c := range p.Changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		dst := full(p.Game, c.Path)
		step := func(n int64, status string) {
			report(Progress{"Installing", c.Path, n, c.File.Size, int64(i), int64(len(p.Changes)), i + 1, len(p.Changes), status, fetched})
		}
		if c.Kind == core.Delete {
			step(0, "removing")
			_ = os.Chmod(dst, 0o666)
			if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			delete(p.Hashes, c.Path)
			if err := save(); err != nil {
				return err
			}
			continue
		}
		b := c.Blob()
		from := blobPath(p.Game, b)
		if c.Delta != nil {
			tmp := full(p.Game, Dir+"/rebuild/"+c.File.SHA256+".tmp")
			sum, err := rebuild(ctx, dst, from, tmp, c.File.Size, func(n int64) { step(n, "rebuilding") })
			if err == nil && sum != c.File.SHA256 {
				err = fmt.Errorf("%w: the result has SHA-256 %.16s, expected %.16s; the old file may differ from what was recorded",
					errBadDelta, sum, c.File.SHA256)
			}
			if err != nil {
				_ = os.Remove(tmp)
				if errors.Is(err, errBadDelta) {
					// The old file is not what hashes.json said. Forget the
					// entry so the next check hashes it and offers the full file.
					delete(p.Hashes, c.Path)
					_ = save()
					remember(p.Game, c.Delta.SHA256)
					return fmt.Errorf("%s: rebuilding failed: %w. Check again to get the full file%s", c.Path, err, core.LauncherDoc)
				}
				return err
			}
			from = tmp
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		_ = os.Chmod(dst, 0o666)
		uses[b.SHA256]--
		if c.Delta == nil && uses[b.SHA256] > 0 { // another file has the same content
			if err := copyFile(from, dst+".everglow-new"); err != nil {
				return err
			}
			from = dst + ".everglow-new"
		}
		if err := os.Rename(from, dst); err != nil {
			return fmt.Errorf("cannot replace %s (is the game running?): %w", c.Path, err)
		}
		st, err := os.Stat(dst)
		if err != nil {
			return err
		}
		p.Hashes[c.Path] = core.Entry{Size: st.Size(), Ticks: ticks(st.ModTime()), SHA256: c.File.SHA256}
		if err := save(); err != nil {
			return err
		}
	}

	if err := save(); err != nil {
		return err
	}
	installed, err := json.Marshal(map[string]string{"version": p.Release.Version,
		"completedAt": time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	if err := core.WriteAtomic(filepath.Join(state, "installed.json"), installed); err != nil {
		return err
	}
	_ = os.Remove(full(p.Game, core.Incomplete))
	_ = os.RemoveAll(full(p.Game, Dir+"/rebuild"))
	return os.RemoveAll(full(p.Game, Dir+"/downloads"))
}

const badDiffs = Dir + "/bad-diffs"

// remember records a diff that did not work, so the full file is offered.
func remember(game, sha string) {
	old, _ := os.ReadFile(full(game, badDiffs))
	_ = core.WriteAtomic(full(game, badDiffs), append(old, []byte(sha+"\n")...))
}

func copyFile(from, to string) error {
	b, err := os.Open(from)
	if err != nil {
		return err
	}
	defer b.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(b); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
