// Package core plans and applies a LAN sync from a source game folder
// (HEAD) to a target folder. It only ever reads from the source.
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	StateDir = ".everglow-updates"
	StageDir = ".everglow-sync"
	// Incomplete marks a folder that an online update has only partly changed.
	Incomplete = StageDir + "/online/incomplete"
)

type Entry struct {
	Size   int64  `json:"size"`
	Ticks  int64  `json:"ticks"`
	SHA256 string `json:"sha256"`
}

type Manifest map[string]Entry

// ModTime converts .NET UTC ticks (100 ns since year 1) to a time.
func (e Entry) ModTime() time.Time {
	t := e.Ticks - 621355968000000000
	return time.Unix(t/1e7, (t%1e7)*100)
}

func statePath(root, name string) string { return filepath.Join(root, StateDir, name) }

func safePath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, `\:`) {
		return fmt.Errorf("unsafe path in manifest: %q", p)
	}
	for _, s := range strings.Split(p, "/") {
		low := strings.ToLower(strings.TrimRight(s, ". "))
		if low == "" || low == StateDir || low == StageDir {
			return fmt.Errorf("unsafe path in manifest: %q", p)
		}
	}
	return nil
}

func parseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &m); err != nil {
		return nil, fmt.Errorf("hashes.json: %w", err)
	}
	if len(m) == 0 {
		return nil, errors.New("hashes.json is empty")
	}
	for p, e := range m {
		if err := safePath(p); err != nil {
			return nil, err
		}
		if len(e.SHA256) != 64 || strings.Trim(strings.ToLower(e.SHA256), "0123456789abcdef") != "" || e.Size < 0 {
			return nil, fmt.Errorf("hashes.json: bad entry for %q", p)
		}
	}
	return m, nil
}

// Source is a validated snapshot of the source's state.
type Source struct {
	Remote    Remote // nil for a local snapshot
	Raw       []byte // hashes.json, verbatim
	Installed []byte // installed.json, verbatim
	Files     Manifest
}

// LoadSource succeeds only if the folder is safe to sync from.
func LoadSource(root string) (*Source, error) {
	if _, err := os.Stat(full(root, Incomplete)); err == nil {
		return nil, errors.New("an online update is unfinished")
	}
	if _, err := os.Stat(statePath(root, "transaction.json")); err == nil {
		return nil, errors.New("a launcher update is unfinished")
	}
	raw, err := os.ReadFile(statePath(root, "hashes.json"))
	if err != nil {
		return nil, errors.New("no readable " + StateDir + "/hashes.json")
	}
	files, err := parseManifest(raw)
	if err != nil {
		return nil, err
	}
	inst, err := os.ReadFile(statePath(root, "installed.json"))
	if err != nil || !json.Valid(bytes.TrimPrefix(inst, []byte("\xef\xbb\xbf"))) {
		return nil, errors.New("installed.json is missing or invalid")
	}
	parts, err := os.ReadDir(statePath(root, "downloads"))
	if err == nil {
		for _, f := range parts {
			if strings.HasSuffix(strings.ToLower(f.Name()), ".part") {
				return nil, errors.New("an update download is unfinished (.part file)")
			}
		}
	}
	return &Source{Raw: raw, Installed: inst, Files: files}, nil
}

// Unchanged reports an error if the source moved since it was fetched.
func (s *Source) Unchanged(ctx context.Context) error {
	n, err := Fetch(ctx, s.Remote)
	if err != nil {
		return fmt.Errorf("source is not ready: %w", err)
	}
	if !bytes.Equal(n.Raw, s.Raw) || !bytes.Equal(n.Installed, s.Installed) {
		return errors.New("source was updated meanwhile, scan again")
	}
	return nil
}

// writeAtomic replaces path through a synced temporary file.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SafePath rejects manifest paths that could leave the game folder.
func SafePath(p string) error { return safePath(p) }

// WriteAtomic replaces a file through a synced temporary file.
func WriteAtomic(path string, data []byte) error { return writeAtomic(path, data) }

// LauncherDoc ends errors that a changed launcher or release can cause.
const LauncherDoc = " (see doc/launcher-dependency.md)"

// CheckLauncherState fails if the launcher's state files exist in a form this
// build does not fully understand, since rewriting them would lose data.
func CheckLauncherState(root string) error {
	strict := func(name string, v any) error {
		raw, err := os.ReadFile(statePath(root, name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil {
			d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
			d.DisallowUnknownFields()
			err = d.Decode(v)
		}
		if err != nil {
			return fmt.Errorf("%s is not in the expected format, so nothing was changed: %w%s",
				statePath(root, name), err, LauncherDoc)
		}
		return nil
	}
	if err := strict("hashes.json", &Manifest{}); err != nil {
		return err
	}
	return strict("installed.json", &struct {
		Version     string `json:"version"`
		CompletedAt string `json:"completedAt"`
	}{})
}

// ReadHashes returns a folder's hashes.json, or an empty manifest.
func ReadHashes(root string) Manifest {
	if raw, err := os.ReadFile(statePath(root, "hashes.json")); err == nil {
		if m, err := parseManifest(raw); err == nil {
			return m
		}
	}
	return Manifest{}
}
