package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
	"github.com/ygasaino1/everglow-local-updates/internal/lan"
)

func TestConfig(t *testing.T) {
	defer func(d int64, p int) { core.DeltaMin, lan.Port = d, p }(core.DeltaMin, lan.Port)
	path := filepath.Join(t.TempDir(), configName)
	if w := loadConfig(path); len(w) != 0 || core.DeltaMin != 64<<20 {
		t.Fatal(w, core.DeltaMin)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("not created")
	}
	os.WriteFile(path, []byte("\ufeffdelta_min_mb = 100\r\nport=abc\r\nnope = 1\r\n"), 0o644)
	if w := loadConfig(path); len(w) != 2 || core.DeltaMin != 100<<20 || lan.Port != 47800 {
		t.Fatal(w, core.DeltaMin, lan.Port)
	}
}

func TestUpdateChannel(t *testing.T) {
	defer func(d int64, v bool) { core.DeltaMin, takeExperimental = d, v }(core.DeltaMin, takeExperimental)
	path := filepath.Join(t.TempDir(), configName)
	os.WriteFile(path, []byte("delta_min_mb = 64\r\n"), 0o644)
	if w := loadConfig(path); len(w) != 0 || takeExperimental {
		t.Fatal("default", w)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "update_channel = stable") {
		t.Fatal("not added to an older config")
	}
	os.WriteFile(path, []byte(strings.Replace(string(b), "= stable", "= experimental", 1)), 0o644)
	if w := loadConfig(path); len(w) != 0 || !takeExperimental {
		t.Fatal("experimental", w)
	}
}
