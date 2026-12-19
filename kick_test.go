package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

	sendPacket(l, Packet{Kind: "hello", From: "host", Name: "Dalton"}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "kick", From: "host", Target: l.ID, MsgID: "k2"}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "kick", From: "host", Target: l.ID, MsgID: "k2"}, "192.168.0.33") // repeat
	if calls != 1 || kickedBy != "Dalton" || kickedPlayer != "" {
		t.Fatalf("OnKicked calls=%d by=%q player=%q, want 1 Dalton \"\"", calls, kickedBy, kickedPlayer)
	}
}

func TestKickBansOtherLauncher(t *testing.T) {
	l := newTestLobby("Bystander")
	sendPacket(l, Packet{Kind: "hello", From: "host", Name: "Dalton"}, "192.168.0.33")
	sendPacket(l, Packet{Kind: "hello", From: "pest", Name: "Pest"}, "203.0.113.7")
	if len(l.Peers()) != 2 {
		t.Fatalf("peers = %d, want 2", len(l.Peers()))
	}
	sendPacket(l, Packet{Kind: "kick", From: "host", Target: "pest", MsgID: "k3"}, "192.168.0.33")
	for _, p := range l.Peers() {
		if p.ID == "pest" {
			t.Fatalf("kicked launcher is still in the lobby")
		}
	}
	// Its packets are now ignored, even under a new id from the same address.
	sendPacket(l, Packet{Kind: "hello", From: "pest", Name: "Pest"}, "203.0.113.7")
	sendPacket(l, Packet{Kind: "hello", From: "pest2", Name: "Pest"}, "203.0.113.7")
	if len(l.Peers()) != 1 {
		t.Fatalf("peers = %d after ban, want 1", len(l.Peers()))
	}
	// The ban runs out.
	l.mu.Lock()
	for k := range l.bans {
		l.bans[k] = time.Now().Add(-time.Second)
	}
	l.mu.Unlock()
	sendPacket(l, Packet{Kind: "hello", From: "pest3", Name: "Pest"}, "203.0.113.7")
	if len(l.Peers()) != 2 {
		t.Fatalf("peers = %d after ban ended, want 2", len(l.Peers()))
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

	// They can't rejoin from the same address.
	if _, code := join("Pest2", "192.168.0.50:6001"); code != http.StatusForbidden {
		t.Fatalf("rejoin after kick = %d, want 403", code)
	}
}

func TestKickedPCCantRejoin(t *testing.T) {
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
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Dalton removed you") {
		t.Fatalf("rejoin = %d %q, want 403", rec.Code, rec.Body.String())
	}
}
