package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCoD4Zip(t *testing.T, zipPath, prefix string, extra map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"iw3mp.exe":                        "fake-cod4",
		"iw3sp.exe":                        "fake-sp",
		"main/iw_00.iwd":                   "fake-iwd",
		"zone/english/code_post_gfx_mp.ff": "fake-ff",
		"miles/mss32.dll":                  "fake-miles",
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
}

func cod4TestGame(dir string) *Game {
	for _, g := range defaultConfig().Games {
		if g.ID == "cod4" {
			g.Dir = dir
			return &g
		}
	}
	panic("no cod4")
}

func assertCoD4Extracted(t *testing.T, dir string) {
	t.Helper()
	for _, rel := range []string{"iw3mp.exe", filepath.Join("main", "iw_00.iwd"), filepath.Join("zone", "english", "code_post_gfx_mp.ff"), filepath.Join("miles", "mss32.dll")} {
		if !tfcIsFile(filepath.Join(dir, rel)) {
			t.Errorf("missing extracted %s in %s", rel, dir)
		}
	}
}

func TestCoD4ZipFlatExtraction(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	z := filepath.Join(dir, "COD_4.zip")
	writeCoD4Zip(t, z, "", nil)
	before := fileSum(t, z)
	if !cod4NeedsPrepare(dir) {
		t.Fatal("zip-only folder should need preparing")
	}
	if err := PrepareCoD4(dir); err != nil {
		t.Fatal(err)
	}
	assertCoD4Extracted(t, dir)
	if fileSum(t, z) != before {
		t.Error("COD_4.zip was modified")
	}
	if cod4NeedsPrepare(dir) {
		t.Error("still needs preparing after extraction")
	}
	noHiddenLeft(t, dir)
}

func TestCoD4ZipNestedWrapperExtraction(t *testing.T) {
	for _, prefix := range []string{"Call of Duty 4", "COD4", "COD_4", "Games/Call of Duty 4 - Modern Warfare"} {
		t.Run(prefix, func(t *testing.T) {
			rescanGames()
			dir := t.TempDir()
			writeCoD4Zip(t, filepath.Join(dir, "COD_4.zip"), prefix, map[string]string{"readme-outside.txt": "x"})
			root, ok := cod4ZipRoot(filepath.Join(dir, "COD_4.zip"))
			if !ok || root != prefix+"/" {
				t.Fatalf("root = %q, %v; want %q", root, ok, prefix+"/")
			}
			if err := PrepareCoD4(dir); err != nil {
				t.Fatal(err)
			}
			assertCoD4Extracted(t, dir)
			top := strings.Split(prefix, "/")[0]
			if _, err := os.Stat(filepath.Join(dir, top)); err == nil {
				t.Errorf("wrapper folder %s was extracted instead of stripped", top)
			}
			noHiddenLeft(t, dir)
		})
	}
}

func TestCoD4ZipCaseInsensitiveAndOtherNames(t *testing.T) {
	for _, name := range []string{"COD_4.zip", "cod_4.zip", "COD_4.ZIP", "Cod_4.Zip"} {
		rescanGames()
		dir := t.TempDir()
		writeCoD4Zip(t, filepath.Join(dir, name), "", nil)
		if z := findCoD4Zip(dir); filepath.Base(z) != name {
			t.Fatalf("findCoD4Zip = %q, want %s", z, name)
		}
		g := cod4TestGame(dir)
		if m := g.MissingFiles(true); len(m) != 0 {
			t.Fatalf("MissingFiles with %s = %v, want none", name, m)
		}
		if err := PrepareCoD4(dir); err != nil {
			t.Fatal(err)
		}
		assertCoD4Extracted(t, dir)
	}

	// COD_4.zip wins over another zip that also holds CoD 4.
	dir := t.TempDir()
	writeCoD4Zip(t, filepath.Join(dir, "aaa-backup.zip"), "", nil)
	writeCoD4Zip(t, filepath.Join(dir, "COD_4.zip"), "", nil)
	if z := findCoD4Zip(dir); filepath.Base(z) != "COD_4.zip" {
		t.Errorf("findCoD4Zip preferred %q over COD_4.zip", z)
	}

	// A differently named zip that holds iw3mp.exe is found too.
	dir2 := t.TempDir()
	writeCoD4Zip(t, filepath.Join(dir2, "call-of-duty-4.zip"), "Call of Duty 4", nil)
	writeTestFile(t, filepath.Join(dir2, "other.zip"), "not a zip")
	if z := findCoD4Zip(dir2); filepath.Base(z) != "call-of-duty-4.zip" {
		t.Fatalf("findCoD4Zip other name = %q", z)
	}

	// COD_4.zip inside a dropped subfolder.
	dir3 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir3, "download"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCoD4Zip(t, filepath.Join(dir3, "download", "COD_4.zip"), "", nil)
	if m := cod4TestGame(dir3).MissingFiles(false); len(m) != 0 {
		t.Fatalf("MissingFiles with subfolder zip = %v", m)
	}
	if err := PrepareCoD4(dir3); err != nil {
		t.Fatal(err)
	}
	assertCoD4Extracted(t, dir3)
}

func TestCoD4ZipSlipAndSymlinkProtection(t *testing.T) {
	for _, bad := range []string{"../evil.txt", "main/../../evil.txt", "/abs/evil.txt", "C:/evil.txt"} {
		dir := t.TempDir()
		game := filepath.Join(dir, "COD_4")
		if err := os.MkdirAll(game, 0o755); err != nil {
			t.Fatal(err)
		}
		writeCoD4Zip(t, filepath.Join(game, "COD_4.zip"), "", map[string]string{bad: "evil"})
		if err := PrepareCoD4(game); err == nil {
			t.Errorf("%s: extraction succeeded, want refusal", bad)
		}
		if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
			t.Errorf("%s: file escaped the game folder", bad)
		}
		if cod4InstalledIn(game) {
			t.Errorf("%s: partial extraction left behind", bad)
		}
		noHiddenLeft(t, game)
	}

	dir := t.TempDir()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("iw3mp.exe")
	w.Write([]byte("x"))
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ = zw.CreateHeader(h)
	w.Write([]byte("../../outside"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "COD_4.zip"), buf.Bytes(), 0o644)
	if err := PrepareCoD4(dir); err == nil {
		t.Error("symlink entry: extraction succeeded, want refusal")
	}
	if cod4InstalledIn(dir) {
		t.Error("symlink zip: partial extraction left behind")
	}
}

func TestCoD4ZipIdempotentAndMissingFiles(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	if m := cod4TestGame(dir).MissingFiles(false); len(m) == 0 {
		t.Fatal("empty folder should be missing files")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("notes.txt")
	w.Write([]byte("hi"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "COD_4.zip"), buf.Bytes(), 0o644)
	if m := cod4TestGame(dir).MissingFiles(false); len(m) == 0 {
		t.Fatal("non-CoD4 zip should not make CoD 4 ready")
	}

	dir2 := t.TempDir()
	z2 := filepath.Join(dir2, "COD_4.zip")
	writeCoD4Zip(t, z2, "", nil)
	writeTestFile(t, filepath.Join(dir2, "iw3mp.exe"), "players-own-exe")
	if cod4NeedsPrepare(dir2) {
		t.Fatal("installed game should not need preparing")
	}
	if err := PrepareCoD4(dir2); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir2, "iw3mp.exe")); string(b) != "players-own-exe" {
		t.Error("existing iw3mp.exe was overwritten")
	}

	dir3 := t.TempDir()
	writeCoD4Zip(t, filepath.Join(dir3, "COD_4.zip"), "Call of Duty 4", nil)
	if err := PrepareCoD4(dir3); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir3, "miles", "mss32.dll"), "changed-after-extract")
	if err := PrepareCoD4(dir3); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir3, "miles", "mss32.dll")); string(b) != "changed-after-extract" {
		t.Error("second PrepareCoD4 re-extracted over existing files")
	}
}

func TestCoD4ManifestSkipsZipWhenExtracted(t *testing.T) {
	rescanGames()
	dir := filepath.Join(t.TempDir(), "COD_4")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeCoD4Zip(t, filepath.Join(dir, "COD_4.zip"), "Call of Duty 4", nil)
	g := cod4TestGame(dir)
	app := newTestApp(t, []Game{*g})
	mf := app.sync.BuildManifest()
	if len(mf.Games) != 1 || !mf.Games[0].Ready || !hasPath(mf.Games[0].Files, "COD_4.zip") {
		t.Fatalf("zip-only manifest should be ready and include COD_4.zip: %+v", mf.Games)
	}
	if err := PrepareCoD4(dir); err != nil {
		t.Fatal(err)
	}
	app2 := newTestApp(t, []Game{*g})
	mf2 := app2.sync.BuildManifest()
	if len(mf2.Games) != 1 || !mf2.Games[0].Ready {
		t.Fatalf("extracted manifest = %+v, want ready", mf2.Games)
	}
	files := mf2.Games[0].Files
	if hasPath(files, "COD_4.zip") {
		t.Errorf("manifest includes COD_4.zip although CoD 4 is extracted: %v", manifestPaths(files))
	}
	if !hasPath(files, "main/iw_00.iwd") || !hasPath(files, "iw3mp.exe") {
		t.Errorf("manifest missing extracted files: %v", manifestPaths(files))
	}
}

func TestCoD4PreparingStatus(t *testing.T) {
	dir := t.TempDir()
	writeCoD4Zip(t, filepath.Join(dir, "cod_4.zip"), "", nil)
	g := cod4TestGame(dir)
	app := newTestApp(t, []Game{*g})
	if got := app.preparingStatus(g); got != "Preparing Call of Duty 4..." {
		t.Errorf("preparingStatus = %q", got)
	}
}

func TestCoD4HostAndJoinExtractZip(t *testing.T) {
	for _, join := range []bool{false, true} {
		rescanGames()
		dir := t.TempDir()
		z := filepath.Join(dir, "COD_4.zip")
		writeCoD4Zip(t, z, "Call of Duty 4", nil)
		before := fileSum(t, z)
		g := cod4TestGame(dir)
		done := make(chan error, 1)
		var err error
		if join {
			_, err = g.JoinPortSession("Ann", "10.0.0.2", 0, func(e error) { done <- e })
		} else {
			_, err = g.HostMatchSession("Bob", "mp_crash", "dm", func(e error) { done <- e })
		}
		// On Linux the Windows exe can't start, which is fine: extraction happens first.
		if err == nil {
			select {
			case <-done:
			case <-time.After(15 * time.Second):
			}
		}
		if !cod4InstalledIn(dir) {
			t.Errorf("join=%v: COD_4.zip not extracted (start err %v)", join, err)
		}
		assertCoD4Extracted(t, dir)
		if fileSum(t, z) != before {
			t.Errorf("join=%v: COD_4.zip was modified", join)
		}
	}
}
