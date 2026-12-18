package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var vdfPath = regexp.MustCompile(`"path"\s+"([^"]+)"`)

// steamLibraries lists every Steam library folder on this PC.
func steamLibraries() []string {
	var libs []string
	seen := map[string]bool{}
	add := func(dir string) {
		dir = filepath.Clean(dir)
		key := strings.ToLower(dir)
		if seen[key] {
			return
		}
		if _, err := os.Stat(filepath.Join(dir, "steamapps")); err == nil {
			seen[key] = true
			libs = append(libs, dir)
		}
	}
	for _, root := range steamRoots() {
		add(root)
		data, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
		if err != nil {
			continue
		}
		for _, m := range vdfPath.FindAllStringSubmatch(string(data), -1) {
			add(strings.ReplaceAll(m[1], `\\`, `\`))
		}
	}
	return libs
}

// ImportFromSteam copies this game's data from the player's Steam library
// when it is missing from the game folder. It returns the library folder
// it copied from, or "" when there was nothing to do or nothing found.
func (g *Game) ImportFromSteam() (string, error) {
	if g.Steam == nil || !g.missingData() {
		return "", nil
	}
	for _, lib := range steamLibraries() {
		src := filepath.Join(lib, "steamapps", "common", g.Steam.Folder)
		if len(g.DataFiles) > 0 {
			if _, err := os.Stat(filepath.Join(src, g.DataFiles[0])); err != nil {
				continue
			}
		}
		for _, item := range g.Steam.Copy {
			if err := copyTree(filepath.Join(src, item), filepath.Join(g.dir(), item)); err != nil {
				return "", fmt.Errorf("copying %s from Steam: %w", item, err)
			}
		}
		return src, nil
	}
	return "", nil
}

func (g *Game) missingData() bool {
	for _, f := range g.DataFiles {
		if _, err := os.Stat(filepath.Join(g.dir(), f)); err != nil {
			return true
		}
	}
	return false
}

// copyTree copies a file or folder, skipping anything already in place.
// A missing source is not an error, since not every copy of a game has every file.
func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return nil
	}
	if !info.IsDir() {
		return copyFile(src, dst)
	}
	return filepath.Walk(src, func(path string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		return copyFile(path, filepath.Join(dst, rel))
	})
}

func copyFile(src, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".part" // so a half-finished copy never looks installed
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
