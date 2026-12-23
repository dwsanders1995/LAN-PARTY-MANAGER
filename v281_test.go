package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func manifestPaths(files []GameManifestFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func hasPath(files []GameManifestFile, p string) bool {
	for _, f := range files {
		if strings.EqualFold(f.Path, p) {
			return true
		}
	}
	return false
}

func TestTFCManifestSkipsZipWhenExtractedAndLocalEngineFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "TEAM_FORTRESS_CLASSIC")
	writeTestFile(t, filepath.Join(dir, "Half-Life.zip"), "zip-bytes")
	root := filepath.Join(dir, tfcExtractFolderName, "Half-Life")
	writeTestFile(t, filepath.Join(root, "hl.exe"), "hl")
	writeTestFile(t, filepath.Join(root, xashExeName), "xash")
	writeTestFile(t, filepath.Join(root, "tfc", "maps", "2fort.bsp"), "bsp")
	writeTestFile(t, filepath.Join(root, xashBackupFolder, "SDL2.dll"), "steam-sdl")
	writeTestFile(t, filepath.Join(root, xashBackupFolder, "sub", "vgui.dll"), "steam-vgui")
	writeTestFile(t, filepath.Join(root, xashEngineManifest), "{}")

	app := newTestApp(t, []Game{{ID: "tfc", Name: "Team Fortress Classic", Dir: dir, ClientExe: xashExeName}})
	mf := app.sync.BuildManifest()
	if len(mf.Games) != 1 || !mf.Games[0].Ready {
		t.Fatalf("manifest = %+v, want tfc ready", mf.Games)
	}
	files := mf.Games[0].Files
	if hasPath(files, "Half-Life.zip") {
		t.Errorf("manifest includes Half-Life.zip although TFC is extracted: %v", manifestPaths(files))
	}
	for _, p := range manifestPaths(files) {
		if strings.Contains(strings.ToLower(p), xashBackupFolder) || strings.EqualFold(filepath.Base(p), xashEngineManifest) {
			t.Errorf("manifest includes local-only file %q", p)
		}
	}
	if !hasPath(files, tfcExtractFolderName+"/Half-Life/tfc/maps/2fort.bsp") {
		t.Errorf("manifest missing extracted map: %v", manifestPaths(files))
	}

	// Only the zip: it must still be synced so the client can extract it.
	zipOnly := filepath.Join(t.TempDir(), "TEAM_FORTRESS_CLASSIC")
	writeTestFile(t, filepath.Join(zipOnly, "Half-Life.zip"), "zip-bytes")
	app2 := newTestApp(t, []Game{{ID: "tfc", Name: "Team Fortress Classic", Dir: zipOnly, ClientExe: xashExeName}})
	mf2 := app2.sync.BuildManifest()
	if len(mf2.Games) != 1 || !hasPath(mf2.Games[0].Files, "Half-Life.zip") {
		t.Errorf("zip-only TFC manifest should include Half-Life.zip: %+v", mf2.Games)
	}
}

func TestSyncRefusesRunningGame(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "game.exe"), "x")
	g := Game{ID: "quake3", Name: "Quake III", Dir: dir, ClientExe: "game.exe"}
	sm := NewSyncManagerWithRole([]Game{g}, RoleClient, nil)
	sm.gameRunning = func(id string) bool { return id == "quake3" }
	host := []Peer{{ID: "h", Name: "Host", Role: RoleHost, IP: "127.0.0.1", WebPort: 1, ReadyGames: []string{"quake3"}}}

	if _, err := sm.TriggerSync("quake3", host); err == nil || err.Error() != "Close Quake III before syncing its files." {
		t.Fatalf("TriggerSync(running) err = %v", err)
	}
	if _, err := sm.TriggerSync("", host); err == nil || !strings.Contains(err.Error(), "Close Quake III before syncing") {
		t.Fatalf("TriggerSync(all, running) err = %v", err)
	}
	sm.autoSync(host)
	if sm.active["quake3"] {
		t.Fatal("auto-sync started for a running game")
	}
	if err := sm.SyncGameFromURL(g, "http://127.0.0.1:1", "Host"); err == nil || err.Error() != "Close Quake III before syncing its files." {
		t.Fatalf("SyncGameFromURL(running) err = %v", err)
	}
}

func TestAutoSyncUpdatesInstalledTFC(t *testing.T) {
	hostDir := filepath.Join(t.TempDir(), "tfc")
	root := filepath.Join(hostDir, "Half-Life")
	writeTestFile(t, filepath.Join(root, "hl.exe"), "hl")
	writeTestFile(t, filepath.Join(root, "tfc", "maps", "2fort.bsp"), "bsp")
	writeTestFile(t, filepath.Join(root, "tfc", "maps", "custom_host.bsp"), "custom")
	hostApp := newTestApp(t, []Game{{ID: "tfc", Name: "Team Fortress Classic", Dir: hostDir, ClientExe: xashExeName}})
	srv := httptest.NewServer(hostApp.Handler())
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	clientDir := filepath.Join(t.TempDir(), "tfc")
	croot := filepath.Join(clientDir, "Half-Life")
	writeTestFile(t, filepath.Join(croot, "hl.exe"), "hl")
	writeTestFile(t, filepath.Join(croot, "tfc", "maps", "2fort.bsp"), "bsp")
	cg := Game{ID: "tfc", Name: "Team Fortress Classic", Dir: clientDir, ClientExe: xashExeName}
	if m := cg.MissingFiles(false); len(m) != 0 {
		t.Fatalf("client TFC should count as installed, missing %v", m)
	}
	sm := NewSyncManagerWithRole([]Game{cg}, RoleClient, nil)
	hostPart, portStr, _ := strings.Cut(u.Host, ":")
	port, _ := strconv.Atoi(portStr)
	peers := []Peer{{ID: "h", Name: "Host", Role: RoleHost, IP: hostPart, WebPort: port, ReadyGames: []string{"tfc"}}}

	sm.autoSync(peers)
	custom := filepath.Join(croot, "tfc", "maps", "custom_host.bsp")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(custom); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("installed client TFC never pulled the host's custom map (status %+v)", sm.Status("tfc"))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestTFCMapScanIsCached(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Half-Life")
	writeMapTestFile(t, filepath.Join(root, "hl.exe"), "x")
	writeMapTestFile(t, filepath.Join(root, "tfc", "maps", "2fort.bsp"), "bsp")
	g := Game{ID: "tfc", Dir: dir, HostArgs: append([]string(nil), defaultTFCHostArgs...)}

	scans := func() int {
		tfcMapCacheMu.Lock()
		defer tfcMapCacheMu.Unlock()
		return tfcMapScans
	}
	g.Maps()
	before := scans()
	for i := 0; i < 5; i++ {
		g.Maps()
	}
	if scans() != before {
		t.Fatalf("Maps() rescanned within the cache TTL: %d -> %d", before, scans())
	}

	// After the TTL, an unchanged folder is not rescanned either.
	expire := func() {
		tfcMapCacheMu.Lock()
		c := tfcMapCache[dir]
		c.checked = time.Now().Add(-2 * tfcMapCacheTTL)
		tfcMapCache[dir] = c
		tfcMapCacheMu.Unlock()
	}
	expire()
	g.Maps()
	if scans() != before {
		t.Fatalf("unchanged maps folder rescanned after TTL")
	}

	// A new map changes the maps folder and shows up after the TTL.
	writeMapTestFile(t, filepath.Join(root, "tfc", "maps", "brand_new.bsp"), "bsp")
	future := time.Now().Add(3 * time.Second)
	_ = os.Chtimes(filepath.Join(root, "tfc", "maps"), future, future)
	expire()
	if got := g.Maps(); !strings.Contains(strings.Join(got, ","), "brand_new") {
		t.Fatalf("new map not picked up after change: %v", got)
	}
}

func TestSanitizeTFCNameTruncatesRunes(t *testing.T) {
	in := strings.Repeat("é", 40)
	got := sanitizeTFCName(in)
	if !utf8.ValidString(got) {
		t.Fatalf("sanitizeTFCName split a multi-byte character: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != 31 {
		t.Fatalf("sanitizeTFCName kept %d runes, want 31", n)
	}
	if got := sanitizeTFCName(strings.Repeat("a", 40)); len(got) != 31 {
		t.Fatalf("ASCII truncation = %d, want 31", len(got))
	}
}

func TestTFCPortFromHostArgs(t *testing.T) {
	cases := []struct {
		args []string
		want int
	}{
		{nil, 27015},
		{defaultTFCHostArgs, 27015},
		{[]string{"-game", "tfc", "+port", "27016", "+map", "2fort"}, 27016},
		{[]string{"-game", "tfc", "+PORT", "abc"}, 27015},
	}
	for _, c := range cases {
		g := Game{ID: "tfc", HostArgs: c.args}
		if got := g.tfcPort(); got != c.want {
			t.Errorf("tfcPort(%v) = %d, want %d", c.args, got, c.want)
		}
	}
}

func TestDoubleStartIsBlockedWhileStarting(t *testing.T) {
	var opened atomic.Int32
	openGame = func(string) *exec.Cmd { opened.Add(1); return nil }
	defer func() { openGame = openGameWindow }()

	games := defaultConfig().Games
	app := newTestApp(t, games)
	if !app.isHost() {
		t.Skip("host only")
	}
	h := app.Handler()
	tok := joinNative(t, h, "Brody")
	app.mu.Lock()
	app.starting = true
	app.mu.Unlock()
	rec := postJSON(t, h, "/api/start", tok, `{"game":"overcharge"}`, "127.0.0.1:5000")
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "already starting") {
		t.Fatalf("second Start while starting = %d %s", rec.Code, rec.Body.String())
	}
	if opened.Load() != 0 {
		t.Fatal("game opened while another start was in progress")
	}
	app.mu.Lock()
	app.starting = false
	app.mu.Unlock()
	rec = postJSON(t, h, "/api/start", tok, `{"game":"overcharge"}`, "127.0.0.1:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("Start after previous start finished = %d %s", rec.Code, rec.Body.String())
	}
	app.mu.Lock()
	starting := app.starting
	app.mu.Unlock()
	if starting {
		t.Fatal("starting flag not cleared after Start finished")
	}
}
