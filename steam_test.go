package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportFromSteam(t *testing.T) {
	root := t.TempDir()
	lib := filepath.Join(root, "lib2")
	src := filepath.Join(lib, "steamapps", "common", "Quake 2", "baseq2")
	os.MkdirAll(filepath.Join(root, "steam", "steamapps"), 0o755)
	os.MkdirAll(filepath.Join(src, "players", "male"), 0o755)
	os.WriteFile(filepath.Join(root, "steam", "steamapps", "libraryfolders.vdf"),
		[]byte("\"libraryfolders\"\n{\n \"1\"\n {\n  \"path\"  \""+lib+"\"\n }\n}\n"), 0o644)
	os.WriteFile(filepath.Join(src, "pak0.pak"), []byte("pak0"), 0o644)
	os.WriteFile(filepath.Join(src, "players", "male", "tris.md2"), []byte("m"), 0o644)
	t.Setenv("STEAM_PATH", filepath.Join(root, "steam"))

	dest := filepath.Join(root, "games", "quake2")
	g := &Game{Dir: dest, DataFiles: []string{"baseq2/pak0.pak"},
		Steam: &SteamSource{Folder: "Quake 2", Copy: []string{"baseq2/pak0.pak", "baseq2/pak1.pak", "baseq2/players"}}}
	t.Setenv("LAN_GAMES_ROOT", filepath.Join(root, "none"))
	got, err := g.ImportInstalled()
	if err != nil || got == "" {
		t.Fatalf("ImportInstalled = %q, %v", got, err)
	}
	for _, f := range []string{"baseq2/pak0.pak", "baseq2/players/male/tris.md2"} {
		if _, err := os.Stat(filepath.Join(dest, f)); err != nil {
			t.Errorf("%s not copied", f)
		}
	}
	if g.missingData() {
		t.Error("data still reported missing")
	}
	if again, _ := g.ImportInstalled(); again != "" {
		t.Error("copied again although data is present")
	}
}
