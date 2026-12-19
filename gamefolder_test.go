package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangeGameFolder(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "MyGames", "UnrealTournament")
	touch(t, filepath.Join(other, "Maps", "DM-Deck16][.unr"))
	touch(t, filepath.Join(other, "System", "UnrealTournament.exe"))
	app := newTestApp(t, []Game{*testUT(filepath.Join(root, "launcher", "games", "ut"))})
	saved := 0
	app.saveCfg = func(Config) error { saved++; return nil }
	h := app.Handler()
	rec := postJSON(t, h, "/api/join", "", `{"Name":"Host"}`, "127.0.0.1:5000")
	var out struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	saved = 0 // joining saves the player's name

	if rec := postJSON(t, h, "/api/gamefolder", out.Token, `{"Game":"ut","Path":"`+jsonPath(root)+`\\nothing"}`, "127.0.0.1:5000"); rec.Code == http.StatusOK {
		t.Fatal("accepted a folder without the game")
	}
	// Picking a folder inside the install finds the install itself.
	rec = postJSON(t, h, "/api/gamefolder", out.Token, `{"Game":"ut","Path":"`+jsonPath(filepath.Join(other, "Maps"))+`"}`, "127.0.0.1:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("change folder = %d %s", rec.Code, rec.Body.String())
	}
	g := app.cfg.game("ut")
	if !sameFolder(g.dir(), other) || saved != 1 {
		t.Fatalf("dir = %s, saved %d times", g.dir(), saved)
	}
	if sg := app.sync.gameByID("ut"); !sameFolder(sg.dir(), other) {
		t.Fatalf("sync still uses %s", sg.dir())
	}
	if m := g.MissingFiles(false); len(m) != 0 {
		t.Fatalf("missing %v", m)
	}
	// Reset goes back to the default folder.
	rec = postJSON(t, h, "/api/gamefolder", out.Token, `{"Game":"ut","Reset":true}`, "127.0.0.1:5000")
	if rec.Code != http.StatusOK || !strings.EqualFold(normPath(g.Dir), normPath(defaultGameDir("ut"))) {
		t.Fatalf("reset = %d %s, dir %s", rec.Code, rec.Body.String(), g.Dir)
	}
}
