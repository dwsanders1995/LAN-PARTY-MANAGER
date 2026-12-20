package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func joinNative(t *testing.T, h http.Handler, name string) string {
	t.Helper()
	rec := postJSON(t, h, "/api/join", "", `{"Name":"`+name+`"}`, "127.0.0.1:5000")
	var out struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Token == "" {
		t.Fatalf("join failed: %s", rec.Body.String())
	}
	return out.Token
}

func getState(t *testing.T, h http.Handler, token string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("X-Token", token)
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("state: %v %s", err, rec.Body.String())
	}
	return st
}

func TestLocalPlayersJoinWithTheirDevice(t *testing.T) {
	app := newTestApp(t, nil)
	h := app.Handler()
	tok := joinNative(t, h, "Dalton")
	if rec := postJSON(t, h, "/api/locals", tok, `{"Action":"add","Name":"Sam","Dev":"pad","Pad":0,"PadID":"Xbox Controller"}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body.String())
	}
	// the same controller can't join twice, nor a second keyboard player
	if rec := postJSON(t, h, "/api/locals", tok, `{"Action":"add","Name":"Max","Dev":"pad","Pad":0}`, "127.0.0.1:5000"); rec.Code == 200 {
		t.Fatal("one controller joined as two players")
	}
	if rec := postJSON(t, h, "/api/locals", tok, `{"Action":"add","Name":"Max","Dev":"kbm"}`, "127.0.0.1:5000"); rec.Code == 200 {
		t.Fatal("a second keyboard player joined")
	}
	for i, n := range []string{"Max", "Lee"} {
		body := `{"Action":"add","Name":"` + n + `","Dev":"pad","Pad":` + string(rune('1'+i)) + `}`
		if rec := postJSON(t, h, "/api/locals", tok, body, "127.0.0.1:5000"); rec.Code != 200 {
			t.Fatalf("add %s = %s", n, rec.Body.String())
		}
	}
	if rec := postJSON(t, h, "/api/locals", tok, `{"Action":"add","Name":"Five","Dev":"pad","Pad":3}`, "127.0.0.1:5000"); rec.Code == 200 {
		t.Fatal("a fifth player joined")
	}
	players := getState(t, h, tok)["players"].([]any)
	if len(players) != 4 || players[1].(map[string]any)["name"] != "Sam" || players[1].(map[string]any)["dev"] != "pad" {
		t.Fatalf("players = %v", players)
	}
	if rec := postJSON(t, h, "/api/locals", tok, `{"Action":"remove","Slot":1}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if n := len(app.localPlayers()); n != 3 {
		t.Fatalf("%d players after removing one", n)
	}
	// they're in the hello packet, with how long they've been connected
	for _, p := range app.localPlayers() {
		if p.Dev == "" {
			t.Fatalf("no device for %+v", p)
		}
	}
}

func TestScoreboard(t *testing.T) {
	app := newTestApp(t, []Game{overchargeGame()})
	app.boardFile = filepath.Join(t.TempDir(), "scoreboard.json")
	h := app.Handler()
	tok := joinNative(t, h, "Dalton")
	for i := 0; i < 2; i++ {
		if rec := postJSON(t, h, "/api/score", tok, `{"Name":"Brody","Game":"overcharge"}`, "127.0.0.1:5000"); rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
	}
	app.recordMatchWin("Dalton#2")
	board := app.boardRows(nil)
	if len(board) != 2 || board[0].Name != "Brody" || board[0].Wins != 2 || board[1].Name != "Dalton" {
		t.Fatalf("board = %+v", board)
	}
	postJSON(t, h, "/api/score", tok, `{"Name":"Brody","Delta":-1}`, "127.0.0.1:5000")
	if got := loadBoard(app.boardFile); len(got) != 2 || got[0].Wins != 1 {
		t.Fatalf("saved = %+v", got)
	}
	// browser players can't change it
	rec := postJSON(t, h, "/api/join", "", `{"Name":"Guest"}`, "10.0.0.9:5000")
	var out struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec := postJSON(t, h, "/api/score", out.Token, `{"Name":"Guest"}`, "10.0.0.9:5000"); rec.Code == 200 {
		t.Fatal("a browser player changed the scoreboard")
	}
	postJSON(t, h, "/api/score", tok, `{"Reset":true}`, "127.0.0.1:5000")
	if len(app.boardRows(nil)) != 0 {
		t.Fatal("reset left rows")
	}
}

func TestHelloCarriesScoreboardAndUptime(t *testing.T) {
	p := Packet{Kind: "hello", Role: RoleHost, Players: []PlayerInfo{{Name: "Dalton", Up: 75, Dev: "pad"}},
		Board: []BoardRow{{Name: "Dalton", Wins: 3, Games: map[string]int{"overcharge": 3}}}}
	sanitizePacket(&p)
	if p.Players[0].Up != 75 || p.Players[0].Dev != "pad" || p.Board[0].Wins != 3 {
		t.Fatalf("%+v", p)
	}
	a := []PlayerInfo{{Name: "A", Up: 1}}
	b := []PlayerInfo{{Name: "A", Up: 2}}
	if !jsonEqual(withoutUptime(a), withoutUptime(b)) {
		t.Fatal("uptime counted as a lobby change")
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestScanFindsGameAnywhereInItsFolder(t *testing.T) {
	root := t.TempDir()
	g := &Game{ID: "cod4", Name: "CoD4", Dir: root, ClientExe: "iw3mp.exe", FindAnyExe: true}
	if len(g.MissingFiles(false)) == 0 {
		t.Fatal("empty folder counted as present")
	}
	writeTestFile(t, filepath.Join(root, "Call of Duty 4", "unins000.exe"), "x")
	rescanGames()
	if len(g.MissingFiles(false)) == 0 {
		t.Fatal("an uninstaller counted as the game")
	}
	writeTestFile(t, filepath.Join(root, "Call of Duty 4", "iw3sp.exe"), "x")
	writeTestFile(t, filepath.Join(root, "Call of Duty 4", "iw3mp.exe"), "x")
	rescanGames()
	if exe := g.clientExe(); exe != filepath.Join("Call of Duty 4", "iw3mp.exe") {
		t.Fatalf("exe = %q", exe)
	}
	cmd := g.command(g.clientExe(), nil)
	if !sameFolder(cmd.Dir, filepath.Join(root, "Call of Duty 4")) {
		t.Fatalf("runs from %s", cmd.Dir)
	}
}

func TestEmulatorGamePassesDiscImage(t *testing.T) {
	root := t.TempDir()
	g := ps2Game("twistedmetal", "Twisted Metal: Black", "TMB")
	g.Dir = root
	if args := g.expandFor(g.HostArgs, "D", "1.2.3.4"); len(args) != 0 {
		t.Fatalf("args without a disc = %v", args)
	}
	writeTestFile(t, filepath.Join(root, "PCSX2", "pcsx2-qt.exe"), "x")
	writeTestFile(t, filepath.Join(root, "Twisted Metal Black.iso"), "x")
	rescanGames()
	if len(g.MissingFiles(false)) != 0 {
		t.Fatal("emulator not found")
	}
	args := g.expandFor(g.HostArgs, "D", "1.2.3.4")
	if len(args) != 1 || !strings.HasSuffix(args[0], "Twisted Metal Black.iso") {
		t.Fatalf("args = %v", args)
	}
}

func TestOldLauncherJSONGetsNewGames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	old := `{"playerName":"Dalton","games":[{"id":"overcharge","name":"Overcharge","kind":"browser"},` +
		`{"id":"quake3","name":"Quake III","dir":"games\\quake3","clientExe":"ioquake3.x86_64.exe"},` +
		`{"id":"ut","name":"UT","dir":"games\\ut","clientExe":"System\\UnrealTournament.exe"},` +
		`{"id":"mine","name":"My Game","dir":"D:\\Mine","clientExe":"mine.exe"}]}`
	os.WriteFile(path, []byte(old), 0o644)
	cfg, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, g := range cfg.Games {
		ids = append(ids, g.ID)
	}
	want := "overcharge,quake3,cod2,cod4,diablo2,halo,nfsu2,golf,tfc,burnout3,twistedmetal,mine"
	if strings.Join(ids, ",") != want {
		t.Fatalf("games = %s", strings.Join(ids, ","))
	}
	if q := cfg.game("quake3"); !strings.HasSuffix(q.Dir, `GAMES\QUAKE_3`) {
		t.Fatalf("quake3 dir = %s", q.Dir)
	}
}
