package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// steamRoots finds where Steam is installed.
func steamRoots() []string {
	if p := os.Getenv("STEAM_PATH"); p != "" { // for testing
		return []string{p}
	}
	var roots []string
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		if p, _, err := k.GetStringValue("SteamPath"); err == nil {
			roots = append(roots, filepath.FromSlash(p))
		}
		k.Close()
	}
	for _, key := range []string{`SOFTWARE\WOW6432Node\Valve\Steam`, `SOFTWARE\Valve\Steam`} {
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE); err == nil {
			if p, _, err := k.GetStringValue("InstallPath"); err == nil {
				roots = append(roots, p)
			}
			k.Close()
		}
	}
	return append(roots, filepath.Join(os.Getenv("ProgramFiles(x86)"), "Steam"))
}
