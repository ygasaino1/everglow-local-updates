package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
	"github.com/ygasaino1/everglow-local-updates/internal/lan"
)

const configName = "everglow-sync.config"

const configDefault = `# everglow-sync settings. Lines starting with # are ignored.
# Delete this file to restore the defaults. Restart the app after editing.

# Changed files at least this big fetch only the differing parts (MB).
delta_min_mb = 64

# Give up on a stalled transfer and retry after (seconds).
stall_timeout_s = 30

# Network port. Must be the same on both PCs.
port = 47800
`

// loadConfig applies the file beside the app, creating it on first run.
// It returns a warning for each line that was ignored.
func loadConfig(path string) []string {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// Windows line endings, so that Notepad shows it properly everywhere.
		_ = os.WriteFile(path, []byte(strings.ReplaceAll(configDefault, "\n", "\r\n")), 0o644)
		b = []byte(configDefault)
	} else if err != nil {
		return []string{"cannot read the config: " + err.Error()}
	}
	settings := map[string]struct {
		min, max int
		set      func(int)
	}{
		"delta_min_mb":    {1, 1 << 20, func(v int) { core.DeltaMin = int64(v) << 20 }},
		"stall_timeout_s": {5, 3600, func(v int) { lan.Idle = time.Duration(v) * time.Second }},
		"port":            {1, 65535, func(v int) { lan.Port = v }},
	}
	var warnings []string
	text := strings.TrimPrefix(string(b), "\ufeff") // Notepad may add a BOM
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		s, known := settings[strings.TrimSpace(key)]
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if !known || err != nil || n < s.min || n > s.max {
			warnings = append(warnings, fmt.Sprintf("line %d ignored: %s", i+1, line))
			continue
		}
		s.set(n)
	}
	return warnings
}

func configPath() string { return filepath.Join(exeDir(), configName) }
