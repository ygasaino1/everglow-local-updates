// Package selfupdate replaces the running app with a newer GitHub release.
//
// The download is checked against the release's SHA256SUMS.txt. That catches
// damage, not a malicious release: whoever can publish to the repository can
// publish both files.
package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// API is the releases list of the project.
var API = "https://api.github.com/repos/ygasaino1/everglow-local-updates/releases?per_page=30"

const (
	asset = "everglow-sync.exe"
	sums  = "SHA256SUMS.txt"
)

type Release struct {
	Version string
	// Experimental is the pre-release label on GitHub.
	Experimental bool
	Notes        string
	Size         int64
	url          string
	sumsURL      string
	Received     int64 // bytes the check itself used
}

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-(.+))?$`)

// parse returns a comparable form; a suffixed version sorts before the plain one.
func parse(v string) (n [4]int, suffix string, ok bool) {
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return n, "", false
	}
	for i := 0; i < 3; i++ {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	if m[4] == "" {
		n[3] = 1
	}
	return n, m[4], true
}

// Newer reports whether a is a later version than b. A development build,
// which has no version number, is older than any release.
func Newer(a, b string) bool {
	x, xs, ok := parse(a)
	if !ok {
		return false
	}
	y, ys, ok := parse(b)
	if !ok {
		return true
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return xs > ys
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "everglow-sync")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests {
			return nil, errors.New("GitHub is limiting requests; try again in an hour")
		}
		return nil, errors.New("GitHub: " + res.Status)
	}
	return res, nil
}

// Available holds the highest usable release of each kind; either may be nil.
type Available struct{ Stable, Experimental *Release }

// Latest returns the highest published releases that have the needed files.
func Latest(ctx context.Context) (found Available, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := get(ctx, API)
	if err != nil {
		return found, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return found, err
	}
	var list []struct {
		Tag        string `json:"tag_name"`
		Body       string
		Draft      bool
		Prerelease bool
		Assets     []struct {
			Name string
			Size int64
			URL  string `json:"browser_download_url"`
		}
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return found, fmt.Errorf("GitHub: %w", err)
	}
	for _, r := range list {
		c := &Release{Version: r.Tag, Notes: r.Body, Experimental: r.Prerelease, Received: int64(len(raw))}
		for _, a := range r.Assets {
			switch a.Name {
			case asset:
				c.url, c.Size = a.URL, a.Size
			case sums:
				c.sumsURL = a.URL
			}
		}
		if _, _, ok := parse(r.Tag); !ok || r.Draft || c.url == "" || c.sumsURL == "" {
			continue
		}
		best := &found.Stable
		if r.Prerelease {
			best = &found.Experimental
		}
		if *best == nil || Newer(c.Version, (*best).Version) {
			*best = c
		}
	}
	if found.Stable == nil && found.Experimental == nil {
		return found, errors.New("no usable release found")
	}
	return found, nil
}

// Choose decides what to do with the newest stable and experimental versions
// ("" if none). offer is the one to install, or "". other is a newer
// experimental version that the stable channel only mentions, or "".
func Choose(stable, experimental, current string, takeExperimental bool) (offer, other string) {
	if Newer(stable, current) {
		offer = stable
	}
	if Newer(experimental, current) && (offer == "" || Newer(experimental, offer)) {
		if takeExperimental {
			offer = experimental
		} else {
			other = experimental
		}
	}
	return offer, other
}

func checksum(ctx context.Context, url string) (string, error) {
	res, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", errors.New("the release has no checksum for " + asset)
}

// NewPath is where the download is kept until it replaces exe.
func NewPath(exe string) string { return strings.TrimSuffix(exe, ".exe") + ".new.exe" }

// Download fetches the release beside exe and verifies it.
func (r *Release) Download(ctx context.Context, exe string, progress func(int64)) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	want, err := checksum(ctx, r.sumsURL)
	if err != nil {
		return err
	}
	res, err := get(ctx, r.url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	path := NewPath(exe)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("cannot write beside the app: %w", err)
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(path)
		}
	}()
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var n int64
	for {
		m, rerr := res.Body.Read(buf)
		if m > 0 {
			if _, err = f.Write(buf[:m]); err != nil {
				return err
			}
			h.Write(buf[:m])
			n += int64(m)
			progress(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != want {
		return errors.New("the download does not match its checksum; nothing was changed")
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

// Install checks that the downloaded app starts, then puts it where exe is.
// Windows allows renaming a running program but not overwriting it.
func (r *Release) Install(ctx context.Context, exe string) error {
	next, old := NewPath(exe), exe+".old"
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, next, "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != r.Version {
		os.Remove(next)
		return fmt.Errorf("the new version did not start correctly; nothing was changed (%v)", err)
	}
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(old, exe) // put the working app back
		return err
	}
	return nil
}

// Cleanup removes what an earlier update left behind.
func Cleanup(exe string) {
	_ = os.Remove(exe + ".old")
	_ = os.Remove(NewPath(exe))
}
