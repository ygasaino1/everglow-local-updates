package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

type menuItem struct{ key, name, about string }

var menuItems = []menuItem{
	{"o", "Online update", "from the Everglow server"},
	{"l", "LAN update", "from another PC"},
	{"s", "Serve", "share this PC"},
}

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
	release := installedRelease(game)
	orUnset := func(s string) string {
		if s == "" {
			return "not set"
		}
		return s
	}
	sel := 0
	for {
		w, _ := termSize()
		width := max(min(w-1, 60), 30)
		rule := dim + strings.Repeat("─", width)
		title := "EVERGLOW SYNC"
		lines := []string{bold + title + reset + dim + strings.Repeat(" ", max(width-len(title)-len(version), 1)) + version, rule,
			" Game folder   " + fit(orUnset(game), width-15),
			" Release       " + release,
			" Last LAN PC   " + fit(orUnset(cfg.Host), width-15),
			rule}
		for i, m := range menuItems {
			mark, style := "  ", ""
			if i == sel {
				mark, style = "> ", invert
			}
			lines = append(lines, mark+style+fit("["+strings.ToUpper(m.key)+"]  "+padRight(m.name, 17)+m.about, width-2))
		}
		draw(append(lines, rule, dim+"O / L / S or ↑↓ · Enter select · q quit")...)
		switch k := strings.ToLower(<-keys); k {
		case "up":
			sel = max(sel-1, 0)
		case "down":
			sel = min(sel+1, len(menuItems)-1)
		case "enter":
			return menuItems[sel].key
		case "q", "quit":
			return ""
		default:
			for _, m := range menuItems {
				if k == m.key {
					return k
				}
			}
		}
	}
}

func padRight(s string, n int) string { return s + strings.Repeat(" ", max(n-len(s), 0)) }
