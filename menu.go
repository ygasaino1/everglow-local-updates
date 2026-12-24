package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

// installedRelease describes the release recorded in a game folder.
func installedRelease(game string) string {
	if game == "" {
		return "not set"
	}
	if _, err := os.Stat(filepath.Join(game, filepath.FromSlash(core.Incomplete))); err == nil {
		return red + "update unfinished, run it again before playing"
	}
	raw, err := os.ReadFile(filepath.Join(game, core.StateDir, "installed.json"))
	var v struct{ Version string }
	if err != nil || json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &v) != nil || v.Version == "" {
		return "unknown"
	}
	return strings.Join(wrap(v.Version, 40), " ")
}

// menuGame is the folder the status panel describes.
func menuGame(last, exeDir string) string {
	if last != "" {
		return last
	}
	for _, marker := range []string{core.StateDir, "Wow.exe"} {
		if _, err := os.Stat(filepath.Join(exeDir, marker)); exeDir != "" && err == nil {
			return exeDir
		}
	}
	return ""
}

// mainMenu returns the chosen item's key, or "" to quit.
func mainMenu() string {
	cfg := loadSettings()
	game := menuGame(cfg.Target, exeDir())
	orUnset := func(s string) string {
		if s == "" {
			return "not set"
		}
		return s
	}
	section = ""
	info := []string{
		field("Game folder", fit(orUnset(game), frameWidth()-16)),
		field("Release", installedRelease(game)),
		field("Last LAN PC", fit(orUnset(cfg.Host), frameWidth()-16)),
		field("App", appStatus(cfg)),
	}
	items := []row{
		item("o", "Online update", "from the Everglow server"),
		item("l", "LAN update", "from another PC"),
		item("s", "Serve", "share this PC"),
		item("u", "App update", "check GitHub (a few KB)"),
	}
	i, k := choose(info, items, "O / L / S / U or ↑↓ · Enter select · q quit", 0, "q")
	if k != "enter" {
		return ""
	}
	return items[i].key
}
