package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

var errPickNotFolder = errors.New("that isn't a folder on this PC. Pick a folder on a drive")

// gogInstallPaths lists the folders of every game installed with GOG.
func gogInstallPaths() []string {
	if os.Getenv("LAN_GAMES_ROOT") != "" { // testing: only look there
		return nil
	}
	var out []string
	for _, key := range []string{`SOFTWARE\WOW6432Node\GOG.com\Games`, `SOFTWARE\GOG.com\Games`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		subs, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, s := range subs {
			gk, err := registry.OpenKey(registry.LOCAL_MACHINE, key+`\`+s, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			if p, _, err := gk.GetStringValue("path"); err == nil && p != "" {
				out = append(out, p)
			}
			gk.Close()
		}
	}
	return out
}

// commonInstallRoots lists folders games are usually installed under.
func commonInstallRoots() []string {
	if p := os.Getenv("LAN_GAMES_ROOT"); p != "" { // for testing
		return []string{p}
	}
	roots := []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")}
	for _, d := range []string{"C", "D", "E"} {
		roots = append(roots, d+`:\`, d+`:\Games`, d+`:\GOG Games`, d+`:\Program Files (x86)\GOG Galaxy\Games`)
	}
	var out []string
	for _, r := range roots {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}
