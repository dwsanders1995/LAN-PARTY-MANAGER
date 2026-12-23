package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Halo: Combat Evolved: players can drop Halo.zip (any capitalization) into
// the Halo folder. The launcher unpacks it into that folder the first time
// the game starts or is joined, so haloce.exe (or halo.exe) ends up in the
// folder, and never modifies the zip itself.

const haloDefaultZipName = "Halo.zip"

func (g *Game) isHalo() bool {
	return g != nil && strings.EqualFold(g.ID, "halo")
}

// haloExeNames are the programs that run Halo, most preferred first.
func haloExeNames() []string {
	return []string{"haloce.exe", "halo.exe"}
}

func haloExeRank(name string) int {
	for i, n := range haloExeNames() {
		if strings.EqualFold(name, n) {
			return i
		}
	}
	return -1
}

// haloInstalledIn reports whether dir directly holds haloce.exe or halo.exe.
func haloInstalledIn(dir string) bool {
	if dir == "" || !tfcIsDir(dir) {
		return false
	}
	for _, n := range haloExeNames() {
		if e := findChildCI(dir, n); e != "" && tfcIsFile(e) {
			return true
		}
	}
	return false
}

// haloInstalled reports whether Halo is extracted under dir: in dir itself or
// in a folder a few levels down (players often drop the whole install folder
// in). Hidden folders (such as an extraction in progress) don't count.
func haloInstalled(dir string) bool {
	if dir == "" || !tfcIsDir(dir) {
		return false
	}
	if haloInstalledIn(dir) {
		return true
	}
	found := false
	var walk func(cur string, depth int)
	walk = func(cur string, depth int) {
		if found || depth > scanDepth {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return
		}
		for _, e := range entries {
			if found || !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			c := filepath.Join(cur, e.Name())
			if haloInstalledIn(c) {
				found = true
				return
			}
			walk(c, depth+1)
		}
	}
	walk(dir, 1)
	return found
}

type haloZipCacheEntry struct {
	size   int64
	mod    time.Time
	prefix string
	isHalo bool
}

var (
	haloZipMu    sync.Mutex
	haloZipCache = map[string]haloZipCacheEntry{}
	haloPrepMu   sync.Mutex // one extraction at a time
)

// haloZipRoot inspects a zip and returns the folder inside it that holds
// haloce.exe or halo.exe ("" for the zip root). Results are cached by size
// and modification time.
func haloZipRoot(zipPath string) (string, bool) {
	st, err := os.Stat(zipPath)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	haloZipMu.Lock()
	if c, ok := haloZipCache[zipPath]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		haloZipMu.Unlock()
		return c.prefix, c.isHalo
	}
	haloZipMu.Unlock()

	prefix, ok := inspectHaloZip(zipPath)
	haloZipMu.Lock()
	haloZipCache[zipPath] = haloZipCacheEntry{size: st.Size(), mod: st.ModTime(), prefix: prefix, isHalo: ok}
	haloZipMu.Unlock()
	return prefix, ok
}

func inspectHaloZip(zipPath string) (string, bool) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", false
	}
	defer zr.Close()
	exeDirs := map[string]int{}     // folder (lower-case, with trailing slash or "") -> best exe rank
	origCase := map[string]string{} // lower-case folder -> folder as written in the zip
	for _, f := range zr.File {
		name := normZipName(f.Name)
		if unsafeZipName(name) || f.FileInfo().IsDir() || strings.HasSuffix(name, "/") || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		dir, base := path.Split(name)
		r := haloExeRank(base)
		if r < 0 {
			continue
		}
		key := strings.ToLower(dir)
		if cur, ok := exeDirs[key]; !ok || r < cur {
			exeDirs[key] = r
		}
		origCase[key] = dir
	}
	best, bestRank, bestDepth, found := "", len(haloExeNames()), 1<<30, false
	for dir, rank := range exeDirs {
		depth := strings.Count(dir, "/")
		if !found || depth < bestDepth || (depth == bestDepth && rank < bestRank) ||
			(depth == bestDepth && rank == bestRank && dir < best) {
			best, bestRank, bestDepth, found = dir, rank, depth, true
		}
	}
	if !found {
		return "", false
	}
	return origCase[best], true
}

// findHaloZip finds a zip holding Halo in dir (or one folder down). A file
// named Halo.zip (any capitalization) wins over other names.
func findHaloZip(dir string) string {
	if dir == "" || !tfcIsDir(dir) {
		return ""
	}
	var named, other []string
	collect := func(d string) {
		entries, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".zip") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(d, e.Name())
			if !tfcIsFile(p) {
				continue
			}
			if strings.EqualFold(e.Name(), haloDefaultZipName) {
				named = append(named, p)
			} else {
				other = append(other, p)
			}
		}
	}
	collect(dir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			collect(filepath.Join(dir, e.Name()))
		}
	}
	for _, p := range append(named, other...) {
		if _, ok := haloZipRoot(p); ok {
			return p
		}
	}
	return ""
}

// PrepareHalo extracts the Halo zip in dir into dir when the game isn't
// extracted yet. The zip is left untouched. Idempotent.
func PrepareHalo(dir string) error {
	haloPrepMu.Lock()
	defer haloPrepMu.Unlock()
	if dir == "" || !tfcIsDir(dir) {
		return fmt.Errorf("Halo folder not found: %s", dir)
	}
	if haloInstalled(dir) {
		return nil
	}
	zipPath := findHaloZip(dir)
	if zipPath == "" {
		return nil // nothing to extract; launching reports missing files as before
	}
	prefix, _ := haloZipRoot(zipPath)
	if err := extractHaloZip(zipPath, prefix, dir); err != nil {
		return fmt.Errorf("extracting %s: %w", filepath.Base(zipPath), err)
	}
	rescanGames()
	if !haloInstalledIn(dir) {
		return fmt.Errorf("extracting %s: haloce.exe or halo.exe was not found in %s afterwards", filepath.Base(zipPath), dir)
	}
	return nil
}

// haloNeedsPrepare reports whether starting Halo would extract a zip.
func haloNeedsPrepare(dir string) bool {
	return dir != "" && !haloInstalled(dir) && findHaloZip(dir) != ""
}

// extractHaloZip unpacks the entries under prefix in zipPath into target,
// through a temporary folder so a failed extraction leaves nothing behind.
// Existing files in target are replaced by the zip's copies; other files
// (including the zip) are left alone.
func extractHaloZip(zipPath, prefix, target string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	prefixLower := strings.ToLower(normZipName(prefix))
	var files []*zip.File
	var need int64
	for _, f := range zr.File {
		if unsafeZipName(f.Name) {
			return fmt.Errorf("zip contains an unsafe path %q; refusing to extract", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("zip entry %q is a symlink; refusing to extract", f.Name)
		}
		name := normZipName(f.Name)
		if prefixLower != "" && !strings.HasPrefix(strings.ToLower(name), prefixLower) {
			continue
		}
		rel := name[len(prefixLower):]
		if rel == "" {
			continue
		}
		files = append(files, f)
		if !f.FileInfo().IsDir() {
			need += int64(f.UncompressedSize64)
		}
	}
	if free, err := freeSpaceFn(target); err == nil && free < uint64(need)+uint64(diskSpaceSafetyMargin) {
		return fmt.Errorf("not enough disk space to extract %s (needs about %d MiB)", filepath.Base(zipPath), (need>>20)+1)
	}

	tmp, err := os.MkdirTemp(target, ".halo-extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tmpAbs, err := filepath.Abs(tmp)
	if err != nil {
		return err
	}
	for _, f := range files {
		name := normZipName(f.Name)
		rel := name[len(prefixLower):]
		dest := filepath.Join(tmpAbs, filepath.FromSlash(rel))
		r, err := filepath.Rel(tmpAbs, dest)
		if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) || filepath.IsAbs(r) {
			return fmt.Errorf("zip entry %q would escape the target folder", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(rel, "/") {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := extractTFCZipFile(f, dest); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return moveTreeInto(tmpAbs, target)
}

// isHaloArchive reports whether p is a zip that holds Halo (used to skip it
// in sync once the game is extracted).
func isHaloArchive(p string) bool {
	if !strings.HasSuffix(strings.ToLower(p), ".zip") {
		return false
	}
	_, ok := haloZipRoot(p)
	return ok
}
