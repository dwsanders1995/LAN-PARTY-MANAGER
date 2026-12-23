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

// Call of Duty 4: Modern Warfare: players can drop COD_4.zip (any
// capitalization) into the Call of Duty 4 folder. The launcher unpacks it into
// that folder the first time the game starts or is joined, so iw3mp.exe (and
// main\, zone\, miles\, ...) ends up in the folder, and never modifies the zip
// itself.

const cod4DefaultZipName = "COD_4.zip"

// cod4InstalledIn reports whether dir directly holds iw3mp.exe.
func cod4InstalledIn(dir string) bool {
	if dir == "" || !tfcIsDir(dir) {
		return false
	}
	e := findChildCI(dir, cod4Exe)
	return e != "" && tfcIsFile(e)
}

// cod4Installed reports whether Call of Duty 4 is extracted under dir: in dir itself or
// in a folder a few levels down (players often drop the whole install folder
// in). Hidden folders (such as an extraction in progress) don't count.
func cod4Installed(dir string) bool {
	if dir == "" || !tfcIsDir(dir) {
		return false
	}
	if cod4InstalledIn(dir) {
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
			if cod4InstalledIn(c) {
				found = true
				return
			}
			walk(c, depth+1)
		}
	}
	walk(dir, 1)
	return found
}

type cod4ZipCacheEntry struct {
	size   int64
	mod    time.Time
	prefix string
	isCoD4 bool
}

var (
	cod4ZipMu    sync.Mutex
	cod4ZipCache = map[string]cod4ZipCacheEntry{}
	cod4PrepMu   sync.Mutex // one extraction at a time
)

// cod4ZipRoot inspects a zip and returns the folder inside it that holds
// iw3mp.exe ("" for the zip root). Results are cached by size
// and modification time.
func cod4ZipRoot(zipPath string) (string, bool) {
	st, err := os.Stat(zipPath)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	cod4ZipMu.Lock()
	if c, ok := cod4ZipCache[zipPath]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		cod4ZipMu.Unlock()
		return c.prefix, c.isCoD4
	}
	cod4ZipMu.Unlock()

	prefix, ok := inspectCoD4Zip(zipPath)
	cod4ZipMu.Lock()
	cod4ZipCache[zipPath] = cod4ZipCacheEntry{size: st.Size(), mod: st.ModTime(), prefix: prefix, isCoD4: ok}
	cod4ZipMu.Unlock()
	return prefix, ok
}

func inspectCoD4Zip(zipPath string) (string, bool) {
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
		if !strings.EqualFold(base, cod4Exe) {
			continue
		}
		r := 0
		key := strings.ToLower(dir)
		if cur, ok := exeDirs[key]; !ok || r < cur {
			exeDirs[key] = r
		}
		origCase[key] = dir
	}
	best, bestRank, bestDepth, found := "", 1, 1<<30, false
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

// findCoD4Zip finds a zip holding CoD4 in dir (or one folder down). A file
// named COD_4.zip (any capitalization) wins over other names.
func findCoD4Zip(dir string) string {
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
			if strings.EqualFold(e.Name(), cod4DefaultZipName) {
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
		if _, ok := cod4ZipRoot(p); ok {
			return p
		}
	}
	return ""
}

// PrepareCoD4 extracts the CoD4 zip in dir into dir when the game isn't
// extracted yet. The zip is left untouched. Idempotent.
func PrepareCoD4(dir string) error {
	cod4PrepMu.Lock()
	defer cod4PrepMu.Unlock()
	if dir == "" || !tfcIsDir(dir) {
		return fmt.Errorf("CoD4 folder not found: %s", dir)
	}
	if cod4Installed(dir) {
		return nil
	}
	zipPath := findCoD4Zip(dir)
	if zipPath == "" {
		return nil // nothing to extract; launching reports missing files as before
	}
	prefix, _ := cod4ZipRoot(zipPath)
	if err := extractCoD4Zip(zipPath, prefix, dir); err != nil {
		return fmt.Errorf("extracting %s: %w", filepath.Base(zipPath), err)
	}
	rescanGames()
	if !cod4InstalledIn(dir) {
		return fmt.Errorf("extracting %s: iw3mp.exe was not found in %s afterwards", filepath.Base(zipPath), dir)
	}
	return nil
}

// cod4NeedsPrepare reports whether starting CoD4 would extract a zip.
func cod4NeedsPrepare(dir string) bool {
	return dir != "" && !cod4Installed(dir) && findCoD4Zip(dir) != ""
}

// extractCoD4Zip unpacks the entries under prefix in zipPath into target,
// through a temporary folder so a failed extraction leaves nothing behind.
// Existing files in target are replaced by the zip's copies; other files
// (including the zip) are left alone.
func extractCoD4Zip(zipPath, prefix, target string) error {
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

	tmp, err := os.MkdirTemp(target, ".cod4-extract-*")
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

// isCoD4Archive reports whether p is a zip that holds Call of Duty 4 (used to skip it
// in sync once the game is extracted).
func isCoD4Archive(p string) bool {
	if !strings.HasSuffix(strings.ToLower(p), ".zip") {
		return false
	}
	_, ok := cod4ZipRoot(p)
	return ok
}
