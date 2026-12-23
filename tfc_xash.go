package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Official Xash3D FWGS win32-i386 continuous build (0.21, build 4279), debug symbols removed.
// Source: https://github.com/FWGS/xash3d-fwgs/releases/tag/continuous
//
//go:embed engine/xash3d-fwgs-win32-i386.zip
var xashRuntimeZip []byte

const (
	xashExeName          = "xash3d.exe"
	tfcExtractFolderName = "Half-Life-TFC"
	tfcDefaultZipName    = "Half-Life.zip"
	xashEngineManifest   = "xash3d-fwgs-installed.json"
	xashBackupFolder     = "steam-engine-dlls-backup"
	tfcDefaultPort       = 27015
)

var (
	defaultTFCHostArgs = []string{
		"-game", "tfc", "-ref", "gl", "-borderless",
		"+name", "{name}", "+hostname", "{name}",
		"+maxplayers", "16", "+sv_lan", "0", "+port", "27015",
		"+map", "2fort",
	}
	defaultTFCJoinArgs = []string{
		"-game", "tfc", "-ref", "gl", "-borderless",
		"+name", "{name}", "+connect", "{host}:27015",
	}
)

type xashManifestData struct {
	Engine string            `json:"engine"`
	Files  map[string]string `json:"files"`  // relative path -> sha256 of installed engine file
	Backup map[string]string `json:"backup"` // original file name -> backup location (relative)
}

var xashEngineMu sync.Mutex

func (g *Game) isTFC() bool {
	return g != nil && strings.EqualFold(g.ID, "tfc")
}

// sanitizeTFCName strips characters that could break out of a GoldSrc/Xash3D
// console command or cvar value.
func sanitizeTFCName(n string) string {
	n = strings.Map(func(r rune) rune {
		switch r {
		case '"', ';', '\n', '\r', '\\', '+':
			return -1
		}
		if r < 32 {
			return -1
		}
		return r
	}, n)
	n = strings.TrimSpace(n)
	if r := []rune(n); len(r) > 31 {
		n = strings.TrimSpace(string(r[:31]))
	}
	if n == "" {
		n = "Player"
	}
	return n
}

func tfcIsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func tfcIsFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// findChildCI returns the path of a child entry matching name case-insensitively.
func findChildCI(dir, name string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func hasTFCFolder(dir string) bool {
	tfc := findChildCI(dir, "tfc")
	return tfc != "" && tfcIsDir(tfc)
}

func tfcBinaryInDir(dir string) string {
	if x := findChildCI(dir, xashExeName); x != "" && tfcIsFile(x) {
		return x
	}
	if hl := findChildCI(dir, "hl.exe"); hl != "" && tfcIsFile(hl) {
		return hl
	}
	return ""
}

func isTFCRoot(dir string) bool {
	return dir != "" && tfcIsDir(dir) && hasTFCFolder(dir) && tfcBinaryInDir(dir) != ""
}

// locateTFCRoot finds the Half-Life/TFC root directory under dir (containing
// xash3d.exe or hl.exe alongside a tfc/ folder). Prefers Half-Life-TFC and
// roots that already have xash3d.exe installed.
func locateTFCRoot(dir string) string {
	if dir == "" || !tfcIsDir(dir) {
		return ""
	}
	if isTFCRoot(dir) {
		return dir
	}
	// User pointed at the tfc mod folder itself.
	if strings.EqualFold(filepath.Base(dir), "tfc") {
		if parent := filepath.Dir(dir); isTFCRoot(parent) {
			return parent
		}
	}
	// Prefer the dedicated Half-Life-TFC extraction folder (direct or single wrapper).
	if ext := findChildCI(dir, tfcExtractFolderName); ext != "" && tfcIsDir(ext) {
		if isTFCRoot(ext) {
			return ext
		}
		if entries, err := os.ReadDir(ext); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					c := filepath.Join(ext, e.Name())
					if isTFCRoot(c) {
						return c
					}
				}
			}
		}
	}
	// Common Half-Life subfolder names.
	for _, sub := range []string{"Half-Life", "HalfLife", "Half Life", "TFC", "HL"} {
		if c := findChildCI(dir, sub); c != "" && isTFCRoot(c) {
			return c
		}
	}
	// General walk up to scanDepth levels deep, preferring xash3d.exe over hl.exe.
	bestXash := ""
	bestHL := ""
	var walk func(cur string, depth int)
	walk = func(cur string, depth int) {
		if depth > scanDepth {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, ".") || strings.EqualFold(name, xashBackupFolder) {
				continue
			}
			c := filepath.Join(cur, name)
			if isTFCRoot(c) {
				if x := findChildCI(c, xashExeName); x != "" && tfcIsFile(x) {
					if bestXash == "" {
						bestXash = c
					}
				} else if bestHL == "" {
					bestHL = c
				}
				continue
			}
			walk(c, depth+1)
		}
	}
	walk(dir, 1)
	if bestXash != "" {
		return bestXash
	}
	return bestHL
}

// findTFCZip returns the path to Half-Life.zip inside dir, if present.
func findTFCZip(dir string) string {
	if dir == "" || !tfcIsDir(dir) {
		return ""
	}
	if z := findChildCI(dir, tfcDefaultZipName); z != "" && tfcIsFile(z) {
		return z
	}
	return ""
}

// detectTFC checks whether dir holds an extracted Half-Life/TFC install or
// Half-Life.zip ready to be extracted on launch.
func detectTFC(dir string) detection {
	if root := locateTFCRoot(dir); root != "" {
		bin := tfcBinaryInDir(root)
		if rel, err := filepath.Rel(dir, bin); err == nil {
			return detection{exe: rel}
		}
		return detection{exe: filepath.Base(bin)}
	}
	if z := findTFCZip(dir); z != "" {
		return detection{exe: filepath.Base(z)}
	}
	return detection{}
}

func normZipName(n string) string {
	return strings.ReplaceAll(n, "\\", "/")
}

// unsafeZipName reports whether a zip entry name could escape the destination (zip-slip).
func unsafeZipName(n string) bool {
	n = normZipName(n)
	if n == "" {
		return true
	}
	if strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") {
		return true
	}
	if len(n) >= 2 && n[1] == ':' { // drive letter, e.g. C:/x
		return true
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".." {
			return true
		}
	}
	clean := path.Clean(n)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return true
	}
	return false
}

// extractTFCZip safely extracts zipPath into target without modifying zipPath.
// Extracts to a temporary sibling folder first and atomically renames into place.
func extractTFCZip(zipPath, target string) (string, error) {
	if st, err := os.Stat(target); err == nil {
		if !st.IsDir() {
			return "", fmt.Errorf("%s exists and is not a folder", target)
		}
		if root := locateTFCRoot(target); root != "" {
			return root, nil
		}
		ents, _ := os.ReadDir(target)
		if len(ents) > 0 {
			return "", fmt.Errorf("%s already exists and is not a Half-Life/TFC install; refusing to overwrite it", target)
		}
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	for _, f := range zr.File {
		if unsafeZipName(f.Name) {
			return "", fmt.Errorf("zip contains an unsafe path %q; refusing to extract", f.Name)
		}
	}

	parent := filepath.Dir(target)
	tmp, err := os.MkdirTemp(parent, ".tfc-extract-*")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(tmp)
		}
	}()

	tmpAbs, err := filepath.Abs(tmp)
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		name := normZipName(f.Name)
		dest := filepath.Join(tmpAbs, filepath.FromSlash(name))
		rel, err := filepath.Rel(tmpAbs, dest)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("zip entry %q would escape the target folder", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("zip entry %q is a symlink; refusing to extract", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		if err := extractTFCZipFile(f, dest); err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
	}

	if st, err := os.Stat(target); err == nil && st.IsDir() {
		if err := os.Remove(target); err != nil {
			return "", err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		return "", err
	}
	ok = true

	root := locateTFCRoot(target)
	if root == "" {
		return "", errors.New("extraction finished but hl.exe and tfc/ were not found in " + target)
	}
	return root, nil
}

func extractTFCZipFile(f *zip.File, dest string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, rc)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func xashSHA256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func xashFileSHA(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return xashSHA256Hex(b)
}

func readXashManifest(root string) *xashManifestData {
	b, err := os.ReadFile(filepath.Join(root, xashEngineManifest))
	if err != nil {
		return nil
	}
	var m xashManifestData
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

// xashEngineInstalled reports whether the embedded Xash3D FWGS runtime is
// already installed and verified in root.
func xashEngineInstalled(root string) bool {
	if root == "" || findChildCI(root, xashExeName) == "" {
		return false
	}
	m := readXashManifest(root)
	if m == nil || len(m.Files) == 0 {
		return false
	}
	for rel, sum := range m.Files {
		if xashFileSHA(filepath.Join(root, filepath.FromSlash(rel))) != sum {
			return false
		}
	}
	return true
}

// installXashEngine unpacks the embedded Xash3D FWGS runtime into root, next to
// valve/ and tfc/. Existing Steam engine DLLs with the same name (SDL2.dll,
// vgui.dll, filesystem_stdio.dll, etc.) are moved into steam-engine-dlls-backup/
// first, never deleted. Idempotent.
func installXashEngine(root string) error {
	xashEngineMu.Lock()
	defer xashEngineMu.Unlock()

	if root == "" || !tfcIsDir(root) {
		return errors.New("TFC game folder not found")
	}
	if xashEngineInstalled(root) {
		return nil
	}

	zr, err := zip.NewReader(bytes.NewReader(xashRuntimeZip), int64(len(xashRuntimeZip)))
	if err != nil {
		return fmt.Errorf("embedded Xash3D archive: %w", err)
	}
	m := readXashManifest(root)
	if m == nil {
		m = &xashManifestData{}
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	if m.Backup == nil {
		m.Backup = map[string]string{}
	}
	m.Engine = "Xash3D FWGS 0.21 win32-i386 (build 4279)"

	for _, f := range zr.File {
		name := normZipName(f.Name)
		if unsafeZipName(name) || f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		sum := xashSHA256Hex(data)

		dir := root
		parts := strings.Split(name, "/")
		for _, d := range parts[:len(parts)-1] {
			if c := findChildCI(dir, d); c != "" && tfcIsDir(c) {
				dir = c
			} else {
				dir = filepath.Join(dir, d)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return err
				}
			}
		}
		base := parts[len(parts)-1]
		dest := filepath.Join(dir, base)
		if c := findChildCI(dir, base); c != "" {
			dest = c
		}
		rel, _ := filepath.Rel(root, dest)
		rel = filepath.ToSlash(rel)

		if cur := xashFileSHA(dest); cur != "" {
			if cur == sum {
				m.Files[rel] = sum
				continue
			}
			// Preserve non-Xash files (such as Steam's SDL2.dll, vgui.dll,
			// filesystem_stdio.dll) in steam-engine-dlls-backup/.
			if prev, ok := m.Files[rel]; !ok || prev != cur {
				bdir := filepath.Join(root, xashBackupFolder)
				if len(parts) > 1 {
					bdir = filepath.Join(append([]string{bdir}, parts[:len(parts)-1]...)...)
				}
				if err := os.MkdirAll(bdir, 0o755); err != nil {
					return err
				}
				bdst := filepath.Join(bdir, filepath.Base(dest))
				if _, err := os.Stat(bdst); err == nil {
					for i := 1; ; i++ {
						cand := fmt.Sprintf("%s.%d", bdst, i)
						if _, err := os.Stat(cand); err != nil {
							bdst = cand
							break
						}
					}
				}
				if err := os.Rename(dest, bdst); err != nil {
					return fmt.Errorf("could not back up %s: %w", rel, err)
				}
				brel, _ := filepath.Rel(root, bdst)
				m.Backup[rel] = filepath.ToSlash(brel)
			}
		}

		tmp := dest + ".xash.tmp"
		if err := os.WriteFile(tmp, data, 0o755); err != nil {
			return err
		}
		_ = os.Remove(dest)
		if err := os.Rename(tmp, dest); err != nil {
			return err
		}
		m.Files[rel] = sum
	}

	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(filepath.Join(root, xashEngineManifest), append(b, '\n'), 0o644)
}

// PrepareTFC ensures Team Fortress Classic in dir is extracted (from
// Half-Life.zip into Half-Life-TFC if needed, never modifying Half-Life.zip)
// and has the embedded Steam-free Xash3D FWGS runtime installed.
func PrepareTFC(dir string) (root string, xashExe string, err error) {
	if dir == "" || !tfcIsDir(dir) {
		return "", "", fmt.Errorf("Team Fortress Classic folder not found: %s", dir)
	}
	root = locateTFCRoot(dir)
	if root == "" {
		zipPath := findTFCZip(dir)
		if zipPath == "" {
			return "", "", fmt.Errorf("Team Fortress Classic files not found in %s (expected Half-Life.zip or a Half-Life folder with hl.exe and tfc/)", dir)
		}
		target := filepath.Join(dir, tfcExtractFolderName)
		root, err = extractTFCZip(zipPath, target)
		if err != nil {
			return "", "", fmt.Errorf("extracting %s: %w", filepath.Base(zipPath), err)
		}
	}
	if !hasTFCFolder(root) {
		return "", "", fmt.Errorf("tfc folder not found in %s", root)
	}
	if err := installXashEngine(root); err != nil {
		return "", "", fmt.Errorf("installing Xash3D engine: %w", err)
	}
	xashExe = findChildCI(root, xashExeName)
	if xashExe == "" {
		return "", "", fmt.Errorf("%s not found after engine install in %s", xashExeName, root)
	}
	rescanGames()
	return root, xashExe, nil
}

func tfcHostCommand(g *Game, name, m string) (*exec.Cmd, error) {
	root, xashExe, err := PrepareTFC(g.dir())
	if err != nil {
		return nil, err
	}
	rawArgs := g.HostArgs
	if len(rawArgs) == 0 {
		rawArgs = defaultTFCHostArgs
	}
	if m != "" {
		rawArgs = hostArgsForMap(rawArgs, m)
	}
	args := g.expandFor(rawArgs, sanitizeTFCName(name), "127.0.0.1")
	cmd := exec.Command(xashExe, args...)
	cmd.Dir = root
	return cmd, nil
}

func tfcJoinCommand(g *Game, name, host string, port int) (*exec.Cmd, error) {
	root, xashExe, err := PrepareTFC(g.dir())
	if err != nil {
		return nil, err
	}
	host = strings.TrimSpace(host)
	if h, _, splitErr := net.SplitHostPort(host); splitErr == nil && h != "" {
		host = h
	}
	host = strings.Trim(host, "[]")
	rawArgs := g.JoinArgs
	if len(rawArgs) == 0 {
		rawArgs = defaultTFCJoinArgs
	}
	if port <= 0 || port > 65535 {
		port = g.tfcPort()
	}
	joinArgs := tfcJoinArgsForPort(rawArgs, port)
	args := g.expandFor(joinArgs, sanitizeTFCName(name), host)
	cmd := exec.Command(xashExe, args...)
	cmd.Dir = root
	return cmd, nil
}

// tfcJoinArgsForPort returns a copy of args with the +connect target's port
// updated to port so clients connect to the host's configured TFC +port.
func tfcJoinArgsForPort(args []string, port int) []string {
	out := append([]string(nil), args...)
	if port <= 0 || port > 65535 {
		return out
	}
	for i := 0; i+1 < len(out); i++ {
		if strings.EqualFold(out[i], "+connect") {
			if strings.Contains(out[i+1], "{host}") {
				out[i+1] = fmt.Sprintf("{host}:%d", port)
			}
			break
		}
	}
	return out
}

// tfcPort is the port the TFC listen server uses: the +port in the game's
// host arguments, or 27015.
func (g *Game) tfcPort() int {
	args := g.HostArgs
	if len(args) == 0 {
		args = defaultTFCHostArgs
	}
	for i := 0; i+1 < len(args); i++ {
		if strings.EqualFold(args[i], "+port") {
			if n, err := strconv.Atoi(strings.TrimSpace(args[i+1])); err == nil && n > 0 && n < 65536 {
				return n
			}
		}
	}
	return tfcDefaultPort
}
