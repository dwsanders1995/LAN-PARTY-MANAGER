//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// steamRoots finds where Steam is installed (STEAM_PATH overrides, for testing).
func steamRoots() []string {
	if p := os.Getenv("STEAM_PATH"); p != "" {
		return []string{p}
	}
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".local", "share", "Steam"),
		filepath.Join(home, "Library", "Application Support", "Steam"),
	}
}
