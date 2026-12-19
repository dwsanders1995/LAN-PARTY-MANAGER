package main

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

// The open-source ioquake3 engine (GPLv2, see engines/NOTICE.txt) ships inside
// the launcher, so a player only needs Quake III's own pak files. Steam's
// quake3.exe won't run outside Steam ("Failed to find Steam"), so a player who
// points the launcher at a Steam install still gets an engine that works.
//
//go:embed engines/quake3
var engineFiles embed.FS

// ensureEngine writes the bundled engine into the game's folder. Files that
// are already there are left alone.
func (g *Game) ensureEngine() error {
	root := "engines/" + g.ID
	if _, err := fs.Stat(engineFiles, root); err != nil {
		return nil // no bundled engine for this game
	}
	dir := g.dir()
	return fs.WalkDir(engineFiles, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.FromSlash(root), filepath.FromSlash(path))
		dst := filepath.Join(dir, rel)
		if _, err := os.Stat(dst); err == nil {
			return nil
		}
		data, err := engineFiles.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".part"
		if err := os.WriteFile(tmp, data, 0o755); err != nil {
			return err
		}
		return os.Rename(tmp, dst)
	})
}
