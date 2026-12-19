package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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

func TestGameFilesStayOnTheLAN(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:5000": true, "192.168.1.30:5000": true, "10.0.0.8:5000": true,
		"[fe80::1]:5000": true, "203.0.113.9:5000": false, "8.8.8.8:5000": false,
	} {
		r := httptest.NewRequest("GET", "/api/games/manifest", nil)
		r.RemoteAddr = addr
		if got := fromLAN(r); got != want {
			t.Errorf("fromLAN(%s) = %v, want %v", addr, got, want)
		}
	}
}
