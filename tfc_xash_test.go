package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func makeTestHalfLifeZip(t *testing.T, zipPath string, wrapper string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"hl.exe":               "steam-hl-exe",
		"SDL2.dll":             "steam-sdl2-dll",
		"vgui.dll":             "steam-vgui-dll",
		"filesystem_stdio.dll": "steam-fs-dll",
		"tfc/liblist.gam":      "game \"Team Fortress\"\n",
		"tfc/maps/2fort.bsp":   "fake-2fort-bsp",
		"valve/pak0.pak":       "fake-valve-pak",
	}
	for rel, content := range files {
		name := rel
		if wrapper != "" {
			name = wrapper + "/" + rel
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
	data := buf.Bytes()
	if err := os.WriteFile(zipPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTFCDetectionZipAndFolder(t *testing.T) {
	rescanGames()
	dir := t.TempDir()

	// Unrelated exe without tfc/ should NOT be detected as TFC.
	if err := os.WriteFile(filepath.Join(dir, "RandomTool.exe"), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Game{ID: "tfc", Name: "Team Fortress Classic", Dir: dir, ClientExe: xashExeName}
	if got := detectGame(g).exe; got != "" {
		t.Fatalf("unrelated exe detected as TFC: %q", got)
	}
	if missing := g.MissingFiles(true); len(missing) == 0 {
		t.Fatal("expected MissingFiles to report missing TFC when empty")
	}

	// Dropping Half-Life.zip makes TFC detected and ready.
	rescanGames()
	zipPath := filepath.Join(dir, "Half-Life.zip")
	makeTestHalfLifeZip(t, zipPath, "Half-Life")
	if got := detectGame(g).exe; !strings.EqualFold(got, "Half-Life.zip") {
		t.Fatalf("detectGame with Half-Life.zip = %q, want Half-Life.zip", got)
	}
	if missing := g.MissingFiles(true); len(missing) != 0 {
		t.Fatalf("MissingFiles(true) with Half-Life.zip = %v, want empty", missing)
	}
	if missing := g.MissingFiles(false); len(missing) != 0 {
		t.Fatalf("MissingFiles(false) with Half-Life.zip = %v, want empty", missing)
	}

	// Extracted Half-Life-TFC folder is preferred over Half-Life.zip, and xash3d.exe over hl.exe.
	rescanGames()
	extRoot := filepath.Join(dir, tfcExtractFolderName, "Half-Life")
	if err := os.MkdirAll(filepath.Join(extRoot, "tfc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extRoot, "hl.exe"), []byte("hl"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantHL := filepath.Join(tfcExtractFolderName, "Half-Life", "hl.exe")
	if got := detectGame(g).exe; got != wantHL {
		t.Fatalf("detectGame with Half-Life-TFC = %q, want %q", got, wantHL)
	}

	rescanGames()
	if err := os.WriteFile(filepath.Join(extRoot, xashExeName), []byte("xash"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantXash := filepath.Join(tfcExtractFolderName, "Half-Life", xashExeName)
	if got := detectGame(g).exe; got != wantXash {
		t.Fatalf("detectGame with xash3d.exe = %q, want %q", got, wantXash)
	}
}

func TestPrepareTFCExtractsZipBacksUpSteamDLLsAndIsIdempotent(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "Half-Life.zip")
	origZip := makeTestHalfLifeZip(t, zipPath, "Half-Life")
	origSHA := xashSHA256Hex(origZip)

	root, xashExe, err := PrepareTFC(dir)
	if err != nil {
		t.Fatalf("PrepareTFC failed: %v", err)
	}
	wantRoot := filepath.Join(dir, tfcExtractFolderName, "Half-Life")
	if root != wantRoot {
		t.Fatalf("root = %q, want %q", root, wantRoot)
	}
	if filepath.Base(xashExe) != xashExeName || !tfcIsFile(xashExe) {
		t.Fatalf("xashExe = %q not installed", xashExe)
	}

	// Half-Life.zip must remain completely untouched.
	if gotSHA := xashFileSHA(zipPath); gotSHA != origSHA {
		t.Fatalf("Half-Life.zip was modified: sha %s != %s", gotSHA, origSHA)
	}

	// Steam engine DLLs must be backed up into steam-engine-dlls-backup/.
	for name, wantContent := range map[string]string{
		"SDL2.dll":             "steam-sdl2-dll",
		"vgui.dll":             "steam-vgui-dll",
		"filesystem_stdio.dll": "steam-fs-dll",
	} {
		bpath := filepath.Join(root, xashBackupFolder, name)
		got, err := os.ReadFile(bpath)
		if err != nil {
			t.Fatalf("missing backup %s: %v", bpath, err)
		}
		if string(got) != wantContent {
			t.Fatalf("backup %s = %q, want %q", name, string(got), wantContent)
		}
	}

	// Key Xash3D runtime files and manifest must be present.
	for _, rel := range []string{"xash3d.exe", "xash.dll", "ref_gl.dll", "valve/extras.pk3", xashEngineManifest} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if !tfcIsFile(p) {
			t.Fatalf("expected Xash3D runtime file %s", rel)
		}
	}
	if !xashEngineInstalled(root) {
		t.Fatal("xashEngineInstalled returned false after install")
	}

	// Second PrepareTFC call is idempotent and does not create extra backup files.
	root2, xashExe2, err := PrepareTFC(dir)
	if err != nil {
		t.Fatalf("second PrepareTFC failed: %v", err)
	}
	if root2 != root || xashExe2 != xashExe {
		t.Fatalf("second PrepareTFC returned (%q, %q), want (%q, %q)", root2, xashExe2, root, xashExe)
	}
	if _, err := os.Stat(filepath.Join(root, xashBackupFolder, "SDL2.dll.1")); err == nil {
		t.Fatal("second PrepareTFC unexpectedly created duplicate backup SDL2.dll.1")
	}
}

func TestExtractTFCZipRejectsZipSlip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "Half-Life.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("evil"))
	_ = zw.Close()
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := extractTFCZip(zipPath, filepath.Join(dir, tfcExtractFolderName)); err == nil {
		t.Fatal("expected zip-slip archive to be rejected")
	}
}

func TestTFCHostAndJoinCommands(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	makeTestHalfLifeZip(t, filepath.Join(dir, "Half-Life.zip"), "")

	cfg := defaultConfig()
	g := cfg.game("tfc")
	if g == nil {
		t.Fatal("defaultConfig missing tfc")
	}
	g.Dir = dir

	hostCmd, err := tfcHostCommand(g, `Brody";+quit`, "")
	if err != nil {
		t.Fatalf("tfcHostCommand failed: %v", err)
	}
	wantRoot := filepath.Join(dir, tfcExtractFolderName)
	if hostCmd.Dir != wantRoot {
		t.Fatalf("hostCmd.Dir = %q, want %q", hostCmd.Dir, wantRoot)
	}
	if filepath.Base(hostCmd.Path) != xashExeName {
		t.Fatalf("hostCmd.Path = %q, want %s", hostCmd.Path, xashExeName)
	}
	wantHostArgs := []string{
		"-game", "tfc", "-ref", "gl", "-borderless",
		"+name", "Brodyquit", "+hostname", "Brodyquit",
		"+maxplayers", "16", "+sv_lan", "0", "+port", "27015",
		"+map", "2fort",
	}
	if !reflect.DeepEqual(hostCmd.Args[1:], wantHostArgs) {
		t.Fatalf("host args = %v\nwant      = %v", hostCmd.Args[1:], wantHostArgs)
	}

	joinCmd, err := tfcJoinCommand(g, "Dalton", "192.168.1.42", 0)
	if err != nil {
		t.Fatalf("tfcJoinCommand failed: %v", err)
	}
	if joinCmd.Dir != wantRoot {
		t.Fatalf("joinCmd.Dir = %q, want %q", joinCmd.Dir, wantRoot)
	}
	if filepath.Base(joinCmd.Path) != xashExeName {
		t.Fatalf("joinCmd.Path = %q, want %s", joinCmd.Path, xashExeName)
	}
	wantJoinArgs := []string{
		"-game", "tfc", "-ref", "gl", "-borderless",
		"+name", "Dalton", "+connect", "192.168.1.42:27015",
	}
	if !reflect.DeepEqual(joinCmd.Args[1:], wantJoinArgs) {
		t.Fatalf("join args = %v\nwant      = %v", joinCmd.Args[1:], wantJoinArgs)
	}

	// Host string that already includes a port should not produce host:27015:27015.
	joinCmd2, err := tfcJoinCommand(g, "Dalton", "192.168.1.42:27015", 0)
	if err != nil {
		t.Fatalf("tfcJoinCommand with port failed: %v", err)
	}
	if !reflect.DeepEqual(joinCmd2.Args[1:], wantJoinArgs) {
		t.Fatalf("join args (with port input) = %v\nwant = %v", joinCmd2.Args[1:], wantJoinArgs)
	}
}

func TestMergeGamesUpgradesLegacyTFCConfig(t *testing.T) {
	legacy := []Game{{
		ID:        "tfc",
		Name:      "Team Fortress Classic",
		Dir:       `D:\Games\OLD LAN GAMES RUN FROM FOLDER`,
		ClientExe: "hl.exe",
		HostArgs:  []string{"-game", "tfc", "+map", "2fort"},
		JoinArgs:  []string{"-game", "tfc", "+connect", "{host}:27015"},
	}}
	merged := mergeGames(legacy)
	var got *Game
	for i := range merged {
		if merged[i].ID == "tfc" {
			got = &merged[i]
			break
		}
	}
	if got == nil {
		t.Fatal("tfc missing after mergeGames")
	}
	if got.Dir != legacy[0].Dir {
		t.Fatalf("custom Dir lost: got %q, want %q", got.Dir, legacy[0].Dir)
	}
	if got.ClientExe != xashExeName {
		t.Fatalf("ClientExe = %q, want %q", got.ClientExe, xashExeName)
	}
	if !reflect.DeepEqual(got.HostArgs, defaultTFCHostArgs) {
		t.Fatalf("HostArgs = %v, want %v", got.HostArgs, defaultTFCHostArgs)
	}
	if !reflect.DeepEqual(got.JoinArgs, defaultTFCJoinArgs) {
		t.Fatalf("JoinArgs = %v, want %v", got.JoinArgs, defaultTFCJoinArgs)
	}
}
