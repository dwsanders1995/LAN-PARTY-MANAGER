package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// errNotFound means a folder holds no copy of the game.
var errNotFound = errors.New("game files not found")

// installCandidates lists folders where a copy of this game may be
// installed: the player's Steam libraries, GOG installs, and the usual
// install folders.
func (g *Game) installCandidates() []string {
	if g.Steam == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(p))
		if !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
	}
	names := append([]string{g.Steam.Folder}, g.Steam.Names...)
	for _, lib := range steamLibraries() {
		for _, n := range names {
			add(filepath.Join(lib, "steamapps", "common", n))
		}
	}
	for _, p := range gogInstallPaths() {
		add(p)
	}
	for _, base := range commonInstallRoots() {
		for _, n := range names {
			add(filepath.Join(base, n))
		}
	}
	return out
}

// findGameRoot looks for this game's files in dir. The player may pick the
// install folder itself, a folder inside it (such as baseq3 or Maps), or the
// folder holding it, so the parent and two levels of subfolders are checked.
func (g *Game) findGameRoot(dir string) (string, error) {
	if len(g.DataFiles) == 0 {
		return "", errNotFound
	}
	marker := normPath(g.DataFiles[0])
	has := func(root string) bool {
		_, err := os.Stat(filepath.Join(root, marker))
		return err == nil
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", errNotFound
	}
	if has(dir) {
		return dir, nil
	}
	if parent := filepath.Dir(dir); parent != dir && has(parent) {
		return parent, nil
	}
	level := []string{dir}
	for depth := 0; depth < 2; depth++ {
		var next []string
		for _, d := range level {
			entries, err := os.ReadDir(d)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				sub := filepath.Join(d, e.Name())
				if has(sub) {
					return sub, nil
				}
				next = append(next, sub)
			}
		}
		level = next
	}
	return "", errNotFound
}

// sameFolder reports whether a and b are the same folder.
func sameFolder(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ia, ib)
}

// importFrom copies this game's files from the copy installed at root into
// the game folder. Data files always come over; the game program comes too
// when this launcher doesn't have it and root does.
func (g *Game) importFrom(root string) error {
	if sameFolder(root, g.dir()) {
		return nil
	}
	items := append([]string(nil), g.Steam.Copy...)
	if exe := normPath(g.ClientExe); exe != "" {
		_, haveExe := os.Stat(filepath.Join(g.dir(), exe))
		_, srcExe := os.Stat(filepath.Join(root, exe))
		if haveExe != nil && srcExe == nil {
			items = append(items, g.Steam.Program...)
		}
	}
	for _, item := range items {
		item = normPath(item)
		if err := copyTree(filepath.Join(root, item), filepath.Join(g.dir(), item)); err != nil {
			return fmt.Errorf("copying %s: %w", item, err)
		}
	}
	return nil
}

// ImportInstalled copies this game's files from a copy the player already
// has installed (Steam, GOG or a usual install folder) when files are
// missing here. It returns the folder it copied from, or "" when there was
// nothing to do or no copy was found.
func (g *Game) ImportInstalled() (string, error) {
	before := len(g.MissingFiles(false))
	if g.Steam == nil || before == 0 {
		return "", nil
	}
	for _, dir := range g.installCandidates() {
		root, err := g.findGameRoot(dir)
		if err != nil || sameFolder(root, g.dir()) {
			continue
		}
		if err := g.importFrom(root); err != nil {
			return "", err
		}
		if len(g.MissingFiles(false)) == before {
			return "", nil // that copy had nothing this launcher was missing
		}
		return root, nil
	}
	return "", nil
}

// ImportFromFolder copies this game's files from a folder the player picked.
// It returns the folder the game was found in.
func (g *Game) ImportFromFolder(dir string) (string, error) {
	if g.Steam == nil {
		return "", fmt.Errorf("the launcher doesn't know which files to copy for %s", g.Name)
	}
	root, err := g.findGameRoot(dir)
	if err != nil || sameFolder(root, g.dir()) {
		return "", fmt.Errorf("couldn't find %s in %s. Pick the folder you installed it to (it holds %s)",
			g.Name, dir, normPath(g.DataFiles[0]))
	}
	return root, g.importFrom(root)
}
