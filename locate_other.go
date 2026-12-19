//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
)

func gogInstallPaths() []string { return nil }

// commonInstallRoots lists folders games are usually installed under
// (LAN_GAMES_ROOT overrides, for testing).
func commonInstallRoots() []string {
	if p := os.Getenv("LAN_GAMES_ROOT"); p != "" {
		return []string{p}
	}
	home, _ := os.UserHomeDir()
	return []string{filepath.Join(home, "Games")}
}

func pickFolder(string) (string, error) {
	return "", errors.New("the folder picker only works on Windows. Type the folder instead")
}
