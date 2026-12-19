package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func touch(t *testing.T, path string) {
	t.Helper()
	writeTestFile(t, path, "x")
}

func testUT(dest string) *Game {
	return &Game{ID: "ut", Name: "Unreal Tournament", Dir: dest, ClientExe: `System\UnrealTournament.exe`,
		DataFiles: []string{`Maps\DM-Deck16][.unr`},
		Steam: &SteamSource{Folder: "Unreal Tournament", Names: []string{"UnrealTournament"},
			Copy: []string{"Maps", "Textures"}, Program: []string{"System"}}}
}

func TestLocateFindsGameFromNearbyFolders(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "GOG Games", "UT GOTY")
	touch(t, filepath.Join(install, "Maps", "DM-Deck16][.unr"))
	g := testUT(filepath.Join(root, "dest"))
	for _, pick := range []string{install, filepath.Join(install, "Maps"), filepath.Join(root, "GOG Games"), root} {
		got, err := g.findGameRoot(pick)
		if err != nil || !sameFolder(got, install) {
			t.Errorf("findGameRoot(%s) = %q, %v; want %s", pick, got, err, install)
		}
	}
	if _, err := g.findGameRoot(filepath.Join(root, "dest")); err == nil {
		t.Error("found the game in an empty folder")
	}
}

func TestImportFromFolderCopiesDataAndProgram(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "UnrealTournament")
	touch(t, filepath.Join(install, "Maps", "DM-Deck16][.unr"))
	touch(t, filepath.Join(install, "Textures", "GenFX.utx"))
	touch(t, filepath.Join(install, "System", "UnrealTournament.exe"))
	dest := filepath.Join(root, "launcher", "games", "ut")
	g := testUT(dest)
	if _, err := g.ImportFromFolder(install); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{`Maps\DM-Deck16][.unr`, `Textures\GenFX.utx`, `System\UnrealTournament.exe`} {
		if _, err := os.Stat(filepath.Join(dest, normPath(f))); err != nil {
			t.Errorf("%s not copied", f)
		}
	}
	if m := g.MissingFiles(false); len(m) != 0 {
		t.Errorf("still missing %v", m)
	}
	if _, err := g.ImportFromFolder(filepath.Join(root, "launcher")); err == nil {
		t.Error("expected an error for a folder without the game")
	}
}

func TestQuake3UsesOwnQuake3Exe(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "Quake 3 Arena")
	touch(t, filepath.Join(install, "baseq3", "pak0.pk3"))
	touch(t, filepath.Join(install, "quake3.exe"))
	dest := filepath.Join(root, "games", "quake3")
	g := &Game{ID: "quake3", Name: "Quake III", Dir: dest, ClientExe: "ioquake3.x86_64.exe",
		AltClientExes: []string{"quake3.exe"}, DataFiles: []string{`baseq3\pak0.pk3`},
		Steam: &SteamSource{Folder: "Quake 3 Arena", Copy: []string{`baseq3\pak0.pk3`}, Program: []string{"quake3.exe"}}}
	if _, err := g.ImportFromFolder(install); err != nil {
		t.Fatal(err)
	}
	if m := g.MissingFiles(false); len(m) != 0 {
		t.Fatalf("still missing %v", m)
	}
	if exe := g.clientExe(); exe != "quake3.exe" {
		t.Fatalf("clientExe = %q, want quake3.exe", exe)
	}
	// ioquake3 wins once it's there.
	touch(t, filepath.Join(dest, "ioquake3.x86_64.exe"))
	if exe := g.clientExe(); exe != "ioquake3.x86_64.exe" {
		t.Fatalf("clientExe = %q, want ioquake3", exe)
	}
}

func TestSyncUsesRemoteHostOverTheInternet(t *testing.T) {
	// A Host linked over the internet (public IP) is a valid sync source.
	peers := []Peer{{ID: "far", IP: "99.27.90.49", Role: RoleHost, WebPort: 28080, ReadyGames: []string{"quake3"}}}
	if !HasReadyHost(peers, "quake3") {
		t.Fatal("a Host reached over the internet was not offered as a sync source")
	}
	if p := findReadyHost(peers, "quake3"); p == nil || p.ID != "far" {
		t.Fatalf("findReadyHost = %+v, want the remote host", p)
	}
	// Clients are never a sync source, on the LAN or over the internet.
	peers = []Peer{
		{ID: "lanclient", IP: "127.0.0.1", Role: RoleClient, WebPort: 28080, ReadyGames: []string{"quake3"}},
		{ID: "wanclient", IP: "99.27.90.50", Role: RoleClient, WebPort: 28080, ReadyGames: []string{"quake3"}},
		{ID: "linkedhost", IP: "99.27.90.51", Role: RoleHost, Linked: true, WebPort: 28080, ReadyGames: []string{"quake3"}},
	}
	if HasReadyHost(peers, "quake3") {
		t.Fatal("a client (or a linked, non-authoritative host) was offered as a sync source")
	}
}

func TestImportInstalledFindsUsualFolders(t *testing.T) {
	root := t.TempDir()
	t.Setenv("STEAM_PATH", filepath.Join(root, "nosteam"))
	t.Setenv("LAN_GAMES_ROOT", filepath.Join(root, "Games"))
	install := filepath.Join(root, "Games", "UnrealTournament")
	touch(t, filepath.Join(install, "Maps", "DM-Deck16][.unr"))
	touch(t, filepath.Join(install, "System", "UnrealTournament.exe"))
	g := testUT(filepath.Join(root, "dest"))
	got, err := g.ImportInstalled()
	if err != nil || !sameFolder(got, install) {
		t.Fatalf("ImportInstalled = %q, %v", got, err)
	}
	if again, _ := g.ImportInstalled(); again != "" {
		t.Error("imported again although nothing is missing")
	}
}

func TestLocateAPI(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "UnrealTournament")
	touch(t, filepath.Join(install, "Maps", "DM-Deck16][.unr"))
	app := newTestApp(t, []Game{*testUT(filepath.Join(root, "dest"))})
	h := app.Handler()
	rec := postJSON(t, h, "/api/join", "", `{"Name":"Host"}`, "127.0.0.1:5000")
	tok := strings.TrimSpace(rec.Body.String())
	tok = tok[strings.Index(tok, `"token":"`)+9:]
	tok = tok[:strings.Index(tok, `"`)]

	bad := postJSON(t, h, "/api/locate", tok, `{"Game":"ut","Path":"`+jsonPath(root+`\nothing`)+`"}`, "127.0.0.1:5000")
	if bad.Code == http.StatusOK {
		t.Fatalf("locate in empty folder succeeded")
	}
	ok := postJSON(t, h, "/api/locate", tok, `{"Game":"ut","Path":"`+jsonPath(install)+`"}`, "127.0.0.1:5000")
	if ok.Code != http.StatusOK {
		t.Fatalf("locate = %d %s", ok.Code, ok.Body.String())
	}
	for i := 0; i < 200 && !app.startLocating("ut"); i++ { // wait for the copy to finish
		time.Sleep(10 * time.Millisecond)
	}
	app.doneLocating("ut")
	if _, err := os.Stat(filepath.Join(root, "dest", "Maps", "DM-Deck16][.unr")); err != nil {
		t.Fatalf("map not copied: %v", err)
	}
	// Browser players can't locate folders on the launcher PC.
	g := postJSON(t, h, "/api/join", "", `{"Name":"Guest"}`, "192.168.0.50:6000")
	gt := g.Body.String()
	gt = gt[strings.Index(gt, `"token":"`)+9:]
	gt = gt[:strings.Index(gt, `"`)]
	if rec := postJSON(t, h, "/api/locate", gt, `{"Game":"ut","Path":"`+jsonPath(install)+`"}`, "192.168.0.50:6000"); rec.Code == http.StatusOK {
		t.Fatalf("browser player was allowed to locate")
	}
}

func jsonPath(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }
