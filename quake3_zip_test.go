package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

func writeQuake3Zip(t *testing.T, zipPath, prefix string, extra map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"ioquake3.x86_64.exe": "fake-ioquake3",
		"SDL2.dll":            "fake-sdl2",
		"baseq3/pak0.pk3":     "fake-pak0",
		"baseq3/pak8.pk3":     "fake-pak8",
	}
	for k, v := range extra {
		files[k] = v
	}
	for rel, content := range files {
		name := rel
		if prefix != "" {
			name = prefix + "/" + rel
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func quake3TestGame(dir string) *Game {
	g := quake3Game()
	g.Dir = dir
	return &g
}

func fileSum(t *testing.T, p string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func assertQuake3Extracted(t *testing.T, dir string) {
	t.Helper()
	for _, rel := range []string{"ioquake3.x86_64.exe", filepath.Join("baseq3", "pak0.pk3"), filepath.Join("baseq3", "pak8.pk3")} {
		if !tfcIsFile(filepath.Join(dir, rel)) {
			t.Errorf("missing extracted %s in %s", rel, dir)
		}
	}
	if !quake3InstalledIn(dir) {
		t.Errorf("quake3 not installed in %s", dir)
	}
}

func TestQuake3ZipFlatExtraction(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	z := filepath.Join(dir, "quake3.zip")
	writeQuake3Zip(t, z, "", nil)
	before := fileSum(t, z)
	if !quake3NeedsPrepare(dir) {
		t.Fatal("zip-only folder should need preparing")
	}
	if err := PrepareQuake3(dir); err != nil {
		t.Fatal(err)
	}
	assertQuake3Extracted(t, dir)
	if fileSum(t, z) != before {
		t.Error("quake3.zip was modified")
	}
	if quake3NeedsPrepare(dir) {
		t.Error("still needs preparing after extraction")
	}
}

func TestQuake3ZipNestedExtraction(t *testing.T) {
	for _, prefix := range []string{"Quake III Arena", "Quake3/Quake3", "ioquake3"} {
		t.Run(prefix, func(t *testing.T) {
			rescanGames()
			dir := t.TempDir()
			writeQuake3Zip(t, filepath.Join(dir, "quake3.zip"), prefix, map[string]string{"readme-outside.txt": "x"})
			root, ok := quake3ZipRoot(filepath.Join(dir, "quake3.zip"))
			if !ok || root != prefix+"/" {
				t.Fatalf("root = %q, %v; want %q", root, ok, prefix+"/")
			}
			if err := PrepareQuake3(dir); err != nil {
				t.Fatal(err)
			}
			assertQuake3Extracted(t, dir)
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(prefix))); err == nil {
				t.Errorf("wrapper folder %s was extracted instead of stripped", prefix)
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if len(e.Name()) > 0 && e.Name()[0] == '.' {
					t.Errorf("temporary folder left behind: %s", e.Name())
				}
			}
		})
	}
}

func TestQuake3ZipCaseInsensitiveAndOtherNames(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	writeQuake3Zip(t, filepath.Join(dir, "Quake3.ZIP"), "", nil)
	if z := findQuake3Zip(dir); filepath.Base(z) != "Quake3.ZIP" {
		t.Fatalf("findQuake3Zip = %q", z)
	}
	g := quake3TestGame(dir)
	if m := g.MissingFiles(true); len(m) != 0 {
		t.Fatalf("MissingFiles with Quake3.ZIP = %v, want none", m)
	}
	if got := detectGame(g).exe; got != "Quake3.ZIP" {
		t.Errorf("detectGame exe = %q, want Quake3.ZIP", got)
	}
	if err := PrepareQuake3(dir); err != nil {
		t.Fatal(err)
	}
	assertQuake3Extracted(t, dir)
	rescanGames()
	if got := detectGame(g).exe; got != "ioquake3.x86_64.exe" {
		t.Errorf("detectGame exe after extraction = %q", got)
	}

	// A differently named zip that holds Quake III is found too.
	dir2 := t.TempDir()
	writeQuake3Zip(t, filepath.Join(dir2, "q3-install.zip"), "Quake 3", nil)
	if err := os.WriteFile(filepath.Join(dir2, "other.zip"), []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if z := findQuake3Zip(dir2); filepath.Base(z) != "q3-install.zip" {
		t.Fatalf("findQuake3Zip other name = %q", z)
	}

	// quake3.zip inside a dropped subfolder.
	dir3 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir3, "download"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeQuake3Zip(t, filepath.Join(dir3, "download", "quake3.zip"), "", nil)
	if m := quake3TestGame(dir3).MissingFiles(false); len(m) != 0 {
		t.Fatalf("MissingFiles with subfolder zip = %v", m)
	}
	if err := PrepareQuake3(dir3); err != nil {
		t.Fatal(err)
	}
	assertQuake3Extracted(t, dir3)
}

func TestQuake3ZipSlipProtection(t *testing.T) {
	for _, bad := range []string{"../evil.txt", "baseq3/../../evil.txt", "/abs/evil.txt", "C:/evil.txt"} {
		dir := t.TempDir()
		game := filepath.Join(dir, "QUAKE_3")
		if err := os.MkdirAll(game, 0o755); err != nil {
			t.Fatal(err)
		}
		writeQuake3Zip(t, filepath.Join(game, "quake3.zip"), "", map[string]string{bad: "evil"})
		if err := PrepareQuake3(game); err == nil {
			t.Errorf("%s: extraction succeeded, want refusal", bad)
		}
		if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
			t.Errorf("%s: file escaped the game folder", bad)
		}
		if quake3InstalledIn(game) {
			t.Errorf("%s: partial extraction left behind", bad)
		}
	}

	// Symlink entry.
	dir := t.TempDir()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range []string{"ioquake3.x86_64.exe", "baseq3/pak0.pk3"} {
		w, _ := zw.Create(n)
		w.Write([]byte("x"))
	}
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ := zw.CreateHeader(h)
	w.Write([]byte("../../outside"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "quake3.zip"), buf.Bytes(), 0o644)
	if err := PrepareQuake3(dir); err == nil {
		t.Error("symlink entry: extraction succeeded, want refusal")
	}
}

func TestQuake3ZipIdempotentWhenInstalled(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	z := filepath.Join(dir, "quake3.zip")
	writeQuake3Zip(t, z, "", nil)
	writeTestFile(t, filepath.Join(dir, "quake3.exe"), "players-own-exe")
	writeTestFile(t, filepath.Join(dir, "baseq3", "pak0.pk3"), "players-own-pak")
	before := fileSum(t, z)
	if quake3NeedsPrepare(dir) {
		t.Fatal("installed game should not need preparing")
	}
	if err := PrepareQuake3(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "quake3.exe")); string(b) != "players-own-exe" {
		t.Error("existing quake3.exe was overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "baseq3", "pak0.pk3")); string(b) != "players-own-pak" {
		t.Error("existing pak0.pk3 was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "ioquake3.x86_64.exe")); err == nil {
		t.Error("zip was extracted although the game was already installed")
	}
	if fileSum(t, z) != before {
		t.Error("quake3.zip was modified")
	}

	// Extract once, then again: second run is a no-op and keeps the zip.
	dir2 := t.TempDir()
	z2 := filepath.Join(dir2, "quake3.zip")
	writeQuake3Zip(t, z2, "Quake3", nil)
	if err := PrepareQuake3(dir2); err != nil {
		t.Fatal(err)
	}
	sum2 := fileSum(t, z2)
	writeTestFile(t, filepath.Join(dir2, "baseq3", "pak0.pk3"), "changed-after-extract")
	if err := PrepareQuake3(dir2); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir2, "baseq3", "pak0.pk3")); string(b) != "changed-after-extract" {
		t.Error("second PrepareQuake3 re-extracted over existing files")
	}
	if fileSum(t, z2) != sum2 {
		t.Error("quake3.zip was modified")
	}
}

func TestQuake3MissingFilesWithoutZipOrGame(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	if m := quake3TestGame(dir).MissingFiles(false); len(m) == 0 {
		t.Fatal("empty folder should be missing files")
	}
	// A zip that isn't Quake III doesn't count.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("notes.txt")
	w.Write([]byte("hi"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "quake3.zip"), buf.Bytes(), 0o644)
	if m := quake3TestGame(dir).MissingFiles(false); len(m) == 0 {
		t.Fatal("non-Quake zip should not make Quake III ready")
	}
	if err := PrepareQuake3(dir); err != nil {
		t.Fatal(err)
	}
}

func TestQuake3ManifestSkipsZipWhenExtracted(t *testing.T) {
	rescanGames()
	dir := filepath.Join(t.TempDir(), "QUAKE_3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeQuake3Zip(t, filepath.Join(dir, "quake3.zip"), "Quake III Arena", nil)
	g := quake3TestGame(dir)
	app := newTestApp(t, []Game{*g})
	mf := app.sync.BuildManifest()
	if len(mf.Games) != 1 || !mf.Games[0].Ready || !hasPath(mf.Games[0].Files, "quake3.zip") {
		t.Fatalf("zip-only manifest should be ready and include quake3.zip: %+v", mf.Games)
	}

	if err := PrepareQuake3(dir); err != nil {
		t.Fatal(err)
	}
	app2 := newTestApp(t, []Game{*g})
	mf2 := app2.sync.BuildManifest()
	if len(mf2.Games) != 1 || !mf2.Games[0].Ready {
		t.Fatalf("extracted manifest = %+v, want ready", mf2.Games)
	}
	files := mf2.Games[0].Files
	if hasPath(files, "quake3.zip") {
		t.Errorf("manifest includes quake3.zip although Quake III is extracted: %v", manifestPaths(files))
	}
	if !hasPath(files, "baseq3/pak0.pk3") || !hasPath(files, "ioquake3.x86_64.exe") {
		t.Errorf("manifest missing extracted files: %v", manifestPaths(files))
	}
}
