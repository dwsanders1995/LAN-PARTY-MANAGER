package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sendPacket(l *Lobby, p Packet, ip string) {
	p.Magic = magic
	raw, _ := json.Marshal(p)
	l.handlePacket(raw, &net.UDPAddr{IP: net.ParseIP(ip), Port: 28999})
}

func TestKickFromHostRemovesThisPC(t *testing.T) {
	l := newTestLobby("Guest")
	var kickedBy, kickedPlayer string
	calls := 0
	l.OnKicked = func(player, by string) { calls++; kickedPlayer, kickedBy = player, by }

	// A launcher that joined by address is not a host: its kick is ignored.
	sendPacket(l, Packet{Kind: "hello", From: "remote", Name: "Remote", Linked: true}, "10.0.0.5")
	sendPacket(l, Packet{Kind: "kick", From: "remote", Target: l.ID, MsgID: "k0"}, "10.0.0.5")
	if calls != 0 {
		t.Fatalf("kick from a linked launcher was honored")
	}
	// An unknown launcher can't kick either.
	sendPacket(l, Packet{Kind: "kick", From: "stranger", Target: l.ID, MsgID: "k1"}, "192.168.0.9")
	if calls != 0 {
		t.Fatalf("kick from an unknown launcher was honored")
	}

	sendPacket(l, Packet{Kind: "hello", From: "host", Name: "Dalton", Role: RoleHost}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "kick", From: "host", Target: l.ID, MsgID: "k2"}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "kick", From: "host", Target: l.ID, MsgID: "k2"}, "192.168.0.33") // repeat
	if calls != 1 || kickedBy != "Dalton" || kickedPlayer != "" {
		t.Fatalf("OnKicked calls=%d by=%q player=%q, want 1 Dalton \"\"", calls, kickedBy, kickedPlayer)
	}
}

func TestLinkedLauncherCantStartGames(t *testing.T) {
	l := newTestLobby("Host")
	launches := 0
	l.OnLaunch = func(Packet, string) { launches++ }
	sendPacket(l, Packet{Kind: "hello", From: "remote", Name: "Friend", Linked: true}, "107.214.11.45")
	sendPacket(l, Packet{Kind: "launch", From: "remote", Game: "quake3", MsgID: "l1"}, "107.214.11.45")
	if launches != 0 {
		t.Fatal("followed a launch order from a launcher that joined by address")
	}
	sendPacket(l, Packet{Kind: "hello", From: "lan", Name: "Kole", Role: RoleHost}, "192.168.0.40")
	sendPacket(l, Packet{Kind: "launch", From: "lan", Game: "quake3", MsgID: "l2"}, "192.168.0.40")
	if launches != 1 {
		t.Fatal("ignored a launch order from the host's side")
	}

	app := newTestApp(t, []Game{{ID: "quake3", Name: "Quake III", Dir: t.TempDir()}})
	h := app.Handler()
	rec := postJSON(t, h, "/api/join", "", `{"Name":"Friend"}`, "127.0.0.1:5000")
	var out struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	app.lobby.mu.Lock()
	app.lobby.remote = &net.UDPAddr{IP: net.ParseIP("99.27.90.49"), Port: 28999}
	app.lobby.mu.Unlock()
	if rec := postJSON(t, h, "/api/start", out.Token, `{"Game":"quake3"}`, "127.0.0.1:5000"); !strings.Contains(rec.Body.String(), "host starts the games") {
		t.Fatalf("start from a linked launcher = %d %s", rec.Code, rec.Body.String())
	}
}

func TestClearChat(t *testing.T) {
	l := newTestLobby("Bystander")
	cleared := ""
	l.OnClearChat = func(by string) { cleared = by }
	sendPacket(l, Packet{Kind: "hello", From: "remote", Name: "Friend", Linked: true}, "107.214.11.45")
	sendPacket(l, Packet{Kind: "clearchat", From: "remote", MsgID: "c1"}, "107.214.11.45")
	if cleared != "" {
		t.Fatal("a launcher that joined by address cleared the chat")
	}
	sendPacket(l, Packet{Kind: "hello", From: "host", Name: "Dalton", Role: RoleHost}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "clearchat", From: "host", MsgID: "c2"}, "192.168.0.33")
	if cleared != "Dalton" {
		t.Fatalf("host's clear ignored, got %q", cleared)
	}

	app := newTestApp(t, nil)
	h := app.Handler()
	app.addChat("Kole: hi")
	rec := postJSON(t, h, "/api/join", "", `{"Name":"Host"}`, "127.0.0.1:5000")
	var out struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec := postJSON(t, h, "/api/clearchat", out.Token, `{}`, "127.0.0.1:5000"); rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body.String())
	}
	app.mu.Lock()
	lines, mark := app.chat, app.chatCleared
	app.mu.Unlock()
	if len(lines) != 1 || !strings.Contains(lines[0].Text, "Host cleared the chat") || mark == 0 {
		t.Fatalf("chat after clear = %+v, cleared at %d", lines, mark)
	}
}

func TestKickDoesNotBlockOtherLauncher(t *testing.T) {
	l := newTestLobby("Bystander")
	sendPacket(l, Packet{Kind: "hello", From: "host", Name: "Dalton"}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "hello", From: "pest", Name: "Pest"}, "203.0.113.7")
	sendPacket(l, Packet{Kind: "kick", From: "host", Target: "pest", MsgID: "k3"}, "192.168.0.33")
	// The removed launcher is still heard, so its player can rejoin at once.
	sendPacket(l, Packet{Kind: "hello", From: "pest", Name: "Pest", Players: []PlayerInfo{{Name: "Pest"}}}, "203.0.113.7")
	found := false
	for _, p := range l.Peers() {
		found = found || (p.ID == "pest" && len(p.Players) == 1)
	}
	if !found {
		t.Fatalf("removed launcher couldn't rejoin")
	}
}

func postJSON(t *testing.T, h http.Handler, path, token, body, remote string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Token", token)
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHostRemovesBrowserPlayer(t *testing.T) {
	app := newTestApp(t, nil)
	h := app.Handler()
	join := func(name, remote string) (string, int) {
		rec := postJSON(t, h, "/api/join", "", `{"Name":"`+name+`"}`, remote)
		var out struct{ Token string }
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Token, rec.Code
	}
	hostTok, _ := join("Dalton", "127.0.0.1:5000")
	guestTok, code := join("Pest", "192.168.0.50:6000")
	if code != 200 || guestTok == "" {
		t.Fatalf("guest join failed: %d", code)
	}

	// A browser player can't remove anyone.
	if rec := postJSON(t, h, "/api/kick", guestTok, `{"Key":"local\u0000Dalton"}`, "192.168.0.50:6000"); rec.Code == 200 {
		t.Fatalf("browser player was allowed to kick")
	}

	rec := postJSON(t, h, "/api/kick", hostTok, `{"Key":"local\u0000Pest"}`, "127.0.0.1:5000")
	if rec.Code != 200 {
		t.Fatalf("kick failed: %d %s", rec.Code, rec.Body.String())
	}

	// The removed page is told why.
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("X-Token", guestTok)
	st := httptest.NewRecorder()
	h.ServeHTTP(st, req)
	if st.Code != http.StatusUnauthorized || !strings.Contains(st.Body.String(), "Dalton removed you") {
		t.Fatalf("state after kick = %d %q", st.Code, st.Body.String())
	}

	// They can rejoin right away.
	if _, code := join("Pest", "192.168.0.50:6001"); code != 200 {
		t.Fatalf("rejoin after kick = %d, want 200", code)
	}
}

func TestKickedPCCanRejoin(t *testing.T) {
	app := newTestApp(t, nil)
	h := app.Handler()
	rec := postJSON(t, h, "/api/join", "", `{"Name":"Guest"}`, "127.0.0.1:5000")
	if rec.Code != 200 {
		t.Fatalf("join = %d", rec.Code)
	}
	app.onKicked("", "Dalton")
	if app.hasNativePlayer() {
		t.Fatalf("PC player still in the lobby after being removed")
	}
	rec = postJSON(t, h, "/api/join", "", `{"Name":"Guest"}`, "127.0.0.1:5000")
	if rec.Code != 200 || !app.hasNativePlayer() {
		t.Fatalf("rejoin = %d %q, want 200", rec.Code, rec.Body.String())
	}
}
