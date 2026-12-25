package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/selfupdate"
)

// appStatus is the menu's line about the app. It only reports what the last
// check found: the menu never uses the network by itself.
func appStatus(cfg settings) string {
	offer, other := selfupdate.Choose(cfg.Stable, cfg.Experimental, version, takeExperimental)
	switch {
	case offer != "" && offer == cfg.Experimental && offer != cfg.Stable:
		return version + " · " + yellow + offer + " (experimental) is available, press U"
	case offer != "":
		return version + " · " + yellow + offer + " is available, press U"
	case other != "":
		return version + " · " + other + " exists (experimental)"
	case cfg.Checked != "":
		return version + " · checked " + cfg.Checked
	}
	return version
}

// updateApp checks for a newer release and installs it if the user agrees. The
// second result is true when the app should close because it was replaced.
func updateApp() (string, bool) {
	section = "App update"
	show([]string{" Asking GitHub for releases …"}, "please wait")
	found, err := selfupdate.Latest(context.Background())
	if err != nil {
		notice(red+"Check failed", err.Error())
		return "", false
	}
	versionOf := func(r *selfupdate.Release) string {
		if r == nil {
			return ""
		}
		return r.Version
	}
	cfg := loadSettings()
	cfg.Stable, cfg.Experimental = versionOf(found.Stable), versionOf(found.Experimental)
	cfg.Checked = time.Now().Format("2006-01-02")
	saveSettings(cfg)

	channel := "stable"
	if takeExperimental {
		channel = "experimental"
	}
	offer, other := selfupdate.Choose(cfg.Stable, cfg.Experimental, version, takeExperimental)
	if offer == "" {
		lines := []string{"Installed " + version + ". Nothing newer on the " + channel + " channel."}
		if other != "" {
			lines = append(lines, other+" is available but experimental: its author has not marked it as a stable release yet.",
				"To get it, set update_channel = experimental in "+configName+" and start the app again.")
		}
		notice(green+"No update", lines...)
		return "", false
	}
	release := found.Stable
	if release == nil || release.Version != offer {
		release = found.Experimental
	}
	kind := green + "stable"
	if release.Experimental {
		kind = yellow + "experimental, not yet marked as a stable release"
	}
	info := []string{field("Installed", version), field("Offered", release.Version),
		field("Release type", kind), field("Channel", channel)}
	if other != "" {
		info = append(info, field("Also exists", other+" (experimental)"))
	}
	info = append(info, field("To download", bold+size(release.Size)))
	label := "What changed"
	for _, line := range strings.Split(release.Notes, "\n") {
		for _, l := range wrap(line, frameWidth()-17) {
			if len(info) < 14 {
				info = append(info, field(label, l))
				label = ""
			}
		}
	}
	rows := []row{item("i", "Install", "download, verify and replace this app"), item("n", "Not now", "go back")}
	i, k := choose(info, rows, "Enter select · Backspace back", 0, "back")
	if k != "enter" || i != 0 {
		return "", false
	}

	exe, err := os.Executable()
	if err == nil {
		err = install(release, exe)
	}
	if err != nil {
		notice(red+"Not updated", err.Error())
		return "", false
	}
	section = "App update · Done"
	drainKeys()
	rows = []row{item("r", "Restart", "open "+release.Version+" now"), item("q", "Close", "start it yourself later")}
	i, k = choose([]string{" " + green + "✓ Updated to " + release.Version}, rows, "Enter select", 0)
	if k == "enter" && i == 0 {
		if err := relaunch(exe); err != nil {
			return "Updated to " + release.Version + ". Start it again to use it.", true
		}
	}
	return "Updated to " + release.Version + ".", true
}

func install(release *selfupdate.Release, exe string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var done int64
	result := make(chan error, 1)
	go func() {
		result <- release.Download(ctx, exe, func(n int64) {
			mu.Lock()
			done = n
			mu.Unlock()
		})
	}()
	clock := time.NewTicker(150 * time.Millisecond)
	defer clock.Stop()
	for {
		select {
		case err := <-result:
			if errors.Is(err, context.Canceled) {
				return errors.New("cancelled; nothing was changed")
			}
			if err != nil {
				return err
			}
			show([]string{field("Step", "Checking that the new version starts")}, "please wait")
			return release.Install(ctx, exe)
		case k := <-keys:
			if k == "esc" || k == "quit" {
				cancel()
			}
		case <-clock.C:
			mu.Lock()
			n := done
			mu.Unlock()
			show([]string{field("Step", "Downloading "+release.Version),
				field("", bar(n, release.Size, 40)+" "+size(n)+" / "+size(release.Size))}, "Esc cancel")
		}
	}
}
