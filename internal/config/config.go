// Package config loads ~/.config/macsweep/config.json, falling back to defaults.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type Config struct {
	// Folders searched for node_modules / build artifacts.
	ProjectRoots []string `json:"projectRoots"`
	// A project counts as stale after this many days without changes.
	StaleDays int `json:"staleDays"`
	// Downloads older than this (and bigger than DownloadsMinMB) are listed.
	DownloadsDays  int `json:"downloadsDays"`
	DownloadsMinMB int `json:"downloadsMinMB"`
	// Files at least this big are listed by the large-files rule.
	LargeFileMB int `json:"largeFileMB"`
	// Rules the scheduled job is allowed to run without asking.
	AutoRules []string `json:"autoRules"`
	// The scheduled job warns when free space drops below this.
	LowDiskGB int `json:"lowDiskGB"`
	// Extra paths that must never be deleted (absolute or relative to home).
	ExtraProtected []string `json:"extraProtected"`
	Port           int      `json:"port"`
}

func Defaults() Config {
	return Config{
		ProjectRoots:   []string{"Documents", "Desktop", "Developer", "code", "projects", "dev", "src"},
		StaleDays:      30,
		DownloadsDays:  90,
		DownloadsMinMB: 50,
		LargeFileMB:    1024,
		AutoRules: []string{
			"pnpm-store", "pnpm-cache", "npm-cache", "homebrew", "go-build-cache",
			"playwright-old", "xcode-derived-data", "simulators-unavailable",
			"docker-build-cache", "user-logs",
		},
		LowDiskGB: 15,
		Port:      7777,
	}
}

func Path() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "macsweep", "config.json")
}

// Load reads the config file; missing fields keep their defaults.
func Load() (Config, error) {
	cfg := Defaults()
	data, err := os.ReadFile(Path())
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Defaults(), err
	}
	return cfg, nil
}

// WriteDefaults creates the config file if it does not exist yet.
func WriteDefaults() (string, error) {
	p := Path()
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, err
	}
	data, _ := json.MarshalIndent(Defaults(), "", "  ")
	return p, os.WriteFile(p, append(data, '\n'), 0o644)
}
