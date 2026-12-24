package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOverchargeIsBuiltInAndReady(t *testing.T) {
	cfg := defaultConfig()
	g := cfg.game("overcharge")
	if g == nil || !g.Browser() {
		t.Fatal("Overcharge should be a built-in browser game")
	}
	if missing := g.MissingFiles(true); len(missing) != 0 {
		t.Fatalf("a browser game needs no files, got %v", missing)
	}
}

func TestOldConfigGetsOvercharge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	old := `{"playerName":"Dalton","games":[{"id":"quake3","name":"Quake III Arena: Free-for-all","dir":"games\\quake3","clientExe":"ioquake3.x86_64.exe"}]}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.game("overcharge") == nil || cfg.game("quake3") == nil {
		t.Fatalf("want Overcharge added next to the player's own games, got %+v", cfg.Games)
	}
}

func TestBrowserGameIsNotShared(t *testing.T) {
	sm := NewSyncManager([]Game{overchargeGame()}, nil)
	for _, g := range sm.BuildManifest().Games {
		if g.ID == "overcharge" && (g.Ready || len(g.Files) > 0) {
			t.Fatal("the browser game has no folder, so the manifest must not list files for it")
		}
	}
	if _, _, err := sm.ResolveGameFile("overcharge", "launcher.json"); err == nil {
		t.Fatal("files next to the launcher must not be served as the browser game's files")
	}
}

func TestGameURL(t *testing.T) {
	if got := gameURL("192.168.1.20", 27970, "Big Al"); got != "http://192.168.1.20:27970/?name=Big+Al" {
		t.Fatalf("got %s", got)
	}
}

func TestClientOpensHostsGame(t *testing.T) {
	opened := make(chan string, 1)
	openGame = func(url string) *exec.Cmd { opened <- url; return nil }
	defer func() { openGame = openGameWindow }()
	reachCheck = func(string, int, time.Duration) bool { return true }
	defer func() { reachCheck = canReach }()

	app := newTestAppWithRole(t, []Game{overchargeGame()}, RoleClient)
	app.cfg.ArenaPort = 27970
	app.lobby.peers["host1"] = &Peer{ID: "host1", Name: "Dalton", IP: "192.168.1.20", Role: RoleHost,
		WebPort: 28080, Hosting: "overcharge", LastSeen: time.Now()}
	app.sessions["tok"] = &session{token: "tok", name: "Brody", native: true, lastSeen: time.Now()}
	app.lobby.name = "Brody"

	app.onLaunch(Packet{Kind: "launch", From: "host1", Name: "Dalton", Game: "overcharge"}, "192.168.1.20")
	select {
	case url := <-opened:
		if url != "http://192.168.1.20:27970/?name=Brody" {
			t.Fatalf("opened %s", url)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the client never opened the host's game")
	}
}

func TestClientShowsUnreachableHost(t *testing.T) {
	opened := make(chan string, 1)
	openGame = func(url string) *exec.Cmd { opened <- url; return nil }
	defer func() { openGame = openGameWindow }()
	reachCheck = func(string, int, time.Duration) bool { return false }
	defer func() { reachCheck = canReach }()

	app := newTestAppWithRole(t, []Game{overchargeGame()}, RoleClient)
	app.cfg.ArenaPort = 27970
	app.lobby.peers["host1"] = &Peer{ID: "host1", Name: "Dalton", IP: "192.168.1.20", Role: RoleHost,
		WebPort: 28080, Hosting: "overcharge", LastSeen: time.Now()}
	app.sessions["tok"] = &session{token: "tok", name: "Brody", native: true, lastSeen: time.Now()}
	app.lobby.name = "Brody"
	app.onLaunch(Packet{Kind: "launch", From: "host1", Name: "Dalton", Game: "overcharge"}, "192.168.1.20")
	select {
	case url := <-opened:
		if !strings.Contains(url, "/unreachable.html?host=192.168.1.20&port=27970") {
			t.Fatalf("opened %s", url)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing opened")
	}
}

func TestClientPassesLocalPlayersToGame(t *testing.T) {
	app := newTestAppWithRole(t, []Game{overchargeGame()}, RoleClient)
	app.locals = []localPlayer{{Name: "Brody", Dev: "kbm", Pad: -1}, {Name: "Sam", Dev: "pad", Pad: 1, PadID: "Xbox"}}
	got := app.gameURLWithLocals("192.168.1.20", 27970, "Brody")
	if !strings.Contains(got, "&locals=") || !strings.Contains(got, "Sam") {
		t.Fatalf("got %s", got)
	}
	app.locals = app.locals[:1]
	if got := app.gameURLWithLocals("192.168.1.20", 27970, "Brody"); strings.Contains(got, "locals") {
		t.Fatalf("one keyboard player needs no locals: %s", got)
	}
}

func TestOverchargeModeFromLobby(t *testing.T) {
	app := newTestApp(t, nil)
	var saved Config
	app.saveCfg = func(c Config) error { saved = c; return nil }
	h := app.Handler()
	tok := joinNative(t, h, "Dalton")
	if rec := postJSON(t, h, "/api/overchargemode", tok, `{"Mode":"zombies"}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatalf("mode = %d %s", rec.Code, rec.Body.String())
	}
	if app.arena.Rules().Mode != "zombies" || saved.OverchargeRules == nil || saved.OverchargeRules.Mode != "zombies" {
		t.Fatal("mode not applied and saved")
	}
	if rec := postJSON(t, h, "/api/overchargemode", tok, `{"Mode":"chess"}`, "127.0.0.1:5000"); rec.Code == 200 {
		t.Fatal("unknown mode accepted")
	}
}

func TestOverchargeSizeFromLobby(t *testing.T) {
	app := newTestApp(t, nil)
	var saved Config
	app.saveCfg = func(c Config) error { saved = c; return nil }
	h := app.Handler()
	tok := joinNative(t, h, "Dalton")
	if rec := postJSON(t, h, "/api/overchargesize", tok, `{"Size":"medium"}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatalf("size = %d %s", rec.Code, rec.Body.String())
	}
	if app.arena.Rules().MapSize != "medium" || saved.OverchargeRules == nil || saved.OverchargeRules.MapSize != "medium" {
		t.Fatal("size not applied and saved")
	}
	if rec := postJSON(t, h, "/api/overchargesize", tok, `{"Size":"huge"}`, "127.0.0.1:5000"); rec.Code == 200 {
		t.Fatal("unknown size accepted")
	}
}
