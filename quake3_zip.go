package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Quake III Arena: players can drop quake3.zip (any capitalization) into the
// Quake III folder. The launcher unpacks it into that folder the first time
// the game starts or is joined, so the program and baseq3\pak0.pk3 end up
// side by side, and never modifies the zip itself.

const quake3DefaultZipName = "quake3.zip"

// quake3ExeNames are the programs that run Quake III, most preferred first.
var quake3ExeNames = []string{"ioquake3.x86_64.exe", "ioquake3.x86.exe", "ioquake3.exe", "quake3.exe"}

func (g *Game) isQuake3() bool {
	return g != nil && strings.EqualFold(g.ID, "quake3")
}

func quake3ExeRank(name string) int {
	for i, n := range quake3ExeNames {
		if strings.EqualFold(name, n) {
			return i
		}
	}
	return -1
}

// quake3InstalledIn reports whether dir holds a Quake III program and
// baseq3\pak0.pk3 side by side.
func quake3InstalledIn(dir string) bool {
	if dir == "" || !tfcIsDir(dir) {
		return false
	}
	base := findChildCI(dir, "baseq3")
	if base == "" || !tfcIsDir(base) {
		return false
	}
	pak := findChildCI(base, "pak0.pk3")
	if pak == "" || !tfcIsFile(pak) {
		return false
	}
	for _, n := range quake3ExeNames {
		if e := findChildCI(dir, n); e != "" && tfcIsFile(e) {
			return true
		}
	}
	return false
}

// quake3Installed reports whether Quake III is extracted under dir: in dir
// itself or in a folder a few levels down (players often drop the whole
// install folder in).
func quake3Installed(dir string) bool {
	if dir == "" || !tfcIsDir(dir) {
		return false
	}
	if quake3InstalledIn(dir) {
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
			if quake3InstalledIn(c) {
				found = true
				return
			}
			walk(c, depth+1)
		}
	}
	walk(dir, 1)
	return found
}

type quake3ZipCacheEntry struct {
	size    int64
	mod     time.Time
	prefix  string
	isQuake bool
}

var (
	quake3ZipMu    sync.Mutex
	quake3ZipCache = map[string]quake3ZipCacheEntry{}
	quake3PrepMu   sync.Mutex // one extraction at a time
)

// quake3ZipRoot inspects a zip and returns the folder inside it that holds
// the Quake III program and baseq3/pak0.pk3 ("" for the zip root). Results
// are cached by size and modification time.
func quake3ZipRoot(zipPath string) (string, bool) {
	st, err := os.Stat(zipPath)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	quake3ZipMu.Lock()
	if c, ok := quake3ZipCache[zipPath]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		quake3ZipMu.Unlock()
		return c.prefix, c.isQuake
	}
	quake3ZipMu.Unlock()

	prefix, ok := inspectQuake3Zip(zipPath)
	quake3ZipMu.Lock()
	quake3ZipCache[zipPath] = quake3ZipCacheEntry{size: st.Size(), mod: st.ModTime(), prefix: prefix, isQuake: ok}
	quake3ZipMu.Unlock()
	return prefix, ok
}

func inspectQuake3Zip(zipPath string) (string, bool) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", false
	}
	defer zr.Close()
	// folder (lower-case, with trailing slash or "") -> best exe rank in it
	exeDirs := map[string]int{}
	pakDirs := map[string]bool{}
	origCase := map[string]string{}
	for _, f := range zr.File {
		name := normZipName(f.Name)
		if unsafeZipName(name) || f.FileInfo().IsDir() || strings.HasSuffix(name, "/") || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		dir, base := path.Split(name)
		if r := quake3ExeRank(base); r >= 0 {
			key := strings.ToLower(dir)
			if cur, ok := exeDirs[key]; !ok || r < cur {
				exeDirs[key] = r
			}
			origCase[key] = dir
		}
		if strings.EqualFold(base, "pak0.pk3") {
			d := strings.TrimSuffix(dir, "/")
			i := strings.LastIndex(d, "/")
			if !strings.EqualFold(d[i+1:], "baseq3") {
				continue
			}
			root := ""
			if i >= 0 {
				root = d[:i+1]
			}
			key := strings.ToLower(root)
			pakDirs[key] = true
			if _, ok := origCase[key]; !ok {
				origCase[key] = root
			}
		}
	}
	best, bestRank, bestDepth, found := "", len(quake3ExeNames), 1<<30, false
	for dir, rank := range exeDirs {
		if !pakDirs[dir] {
			continue
		}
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

// findQuake3Zip finds a zip holding Quake III in dir (or one folder down).
// A file named quake3.zip (any capitalization) wins over other names.
func findQuake3Zip(dir string) string {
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
			if strings.EqualFold(e.Name(), quake3DefaultZipName) {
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
		if _, ok := quake3ZipRoot(p); ok {
			return p
		}
	}
	return ""
}

// quake3ZipAvailable reports whether Quake III can be played from dir: it is
// extracted already, or a Quake III zip is there to extract on launch.
func quake3ZipAvailable(dir string) bool {
	return quake3Installed(dir) || findQuake3Zip(dir) != ""
}

// PrepareQuake3 extracts the Quake III zip in dir into dir when the game
// isn't extracted yet. The zip is left untouched. Idempotent.
func PrepareQuake3(dir string) error {
	quake3PrepMu.Lock()
	defer quake3PrepMu.Unlock()
	if dir == "" || !tfcIsDir(dir) {
		return fmt.Errorf("Quake III Arena folder not found: %s", dir)
	}
	if quake3Installed(dir) {
		return nil
	}
	zipPath := findQuake3Zip(dir)
	if zipPath == "" {
		return nil // nothing to extract; launching reports missing files as before
	}
	prefix, _ := quake3ZipRoot(zipPath)
	if err := extractQuake3Zip(zipPath, prefix, dir); err != nil {
		return fmt.Errorf("extracting %s: %w", filepath.Base(zipPath), err)
	}
	rescanGames()
	if !quake3InstalledIn(dir) {
		return fmt.Errorf("extracting %s: the Quake III program and baseq3\\pak0.pk3 were not found in %s afterwards", filepath.Base(zipPath), dir)
	}
	return nil
}

// quake3NeedsPrepare reports whether starting Quake III would extract a zip.
func quake3NeedsPrepare(dir string) bool {
	return dir != "" && !quake3Installed(dir) && findQuake3Zip(dir) != ""
}

// extractQuake3Zip unpacks the entries under prefix in zipPath into target,
// through a temporary folder so a failed extraction leaves nothing behind.
// Existing files in target are replaced by the zip's copies; other files
// (including the zip) are left alone.
func extractQuake3Zip(zipPath, prefix, target string) error {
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

	tmp, err := os.MkdirTemp(target, ".quake3-extract-*")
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

// moveTreeInto moves the contents of src into dst, merging folders and
// replacing files of the same name (case-insensitively).
func moveTreeInto(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if c := findChildCI(dst, e.Name()); c != "" {
			d = c
		}
		if e.IsDir() {
			if st, err := os.Lstat(d); err == nil {
				if st.IsDir() {
					if err := moveTreeInto(s, d); err != nil {
						return err
					}
					continue
				}
				if err := os.Remove(d); err != nil {
					return err
				}
			}
			if err := os.Rename(s, d); err != nil {
				return err
			}
			continue
		}
		if st, err := os.Lstat(d); err == nil {
			if st.IsDir() {
				if err := os.RemoveAll(d); err != nil {
					return err
				}
			} else if err := os.Remove(d); err != nil {
				return err
			}
		}
		if err := os.Rename(s, d); err != nil {
			// Different filesystem: copy instead.
			if cerr := copyFilePlain(s, d); cerr != nil {
				return cerr
			}
			_ = os.Remove(s)
		}
	}
	return nil
}

func copyFilePlain(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// isQuake3ZipName reports whether name is a top-level archive that holds
// Quake III (used to skip it in sync once the game is extracted).
func isQuake3Archive(p string) bool {
	if !strings.HasSuffix(strings.ToLower(p), ".zip") {
		return false
	}
	_, ok := quake3ZipRoot(p)
	return ok
}
