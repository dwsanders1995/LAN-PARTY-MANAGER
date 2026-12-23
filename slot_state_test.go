package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Player 1 is local slot 0, which must still reach the page as "slot": 0 so it
// gets the input-device and split-screen monitor dropdowns. Players on other
// PCs must not carry a slot at all.
func TestStateSlotZeroForFirstLocalPlayer(t *testing.T) {
	cfg := defaultConfig()
	lobby := &Lobby{
		ID:    "client-1",
		role:  RoleClient,
		peers: map[string]*Peer{},
		seen:  map[string]time.Time{},
		links: map[string]time.Time{},
	}
	lobby.peers["host-1"] = &Peer{
		ID:       "host-1",
		Name:     "Brody",
		Role:     RoleHost,
		IP:       "192.168.1.5",
		Players:  []PlayerInfo{{Name: "Brody", Status: "In lobby"}, {Name: "Brody 2", Status: "In lobby"}},
		LastSeen: time.Now(),
	}
	app := NewAppWithRole(cfg, lobby, 28080, RoleClient)
	app.mu.Lock()
	app.sessions["tok1"] = &session{token: "tok1", name: "Dalton", native: true, lastSeen: time.Now(), joined: time.Now()}
	app.locals = []localPlayer{
		{Name: "Dalton", Dev: "kbm", Pad: -1, joined: time.Now()},
		{Name: "Dalton 2", Dev: "pad", Pad: 0, joined: time.Now()},
	}
	app.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("X-Token", "tok1")
	rec := httptest.NewRecorder()
	app.handleState(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got struct {
		Players []map[string]any `json:"players"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	byName := map[string]map[string]any{}
	for _, p := range got.Players {
		byName[p["name"].(string)] = p
	}
	for name, want := range map[string]float64{"Dalton": 0, "Dalton 2": 1} {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("player %q missing from state: %v", name, got.Players)
		}
		slot, has := p["slot"]
		if !has || slot != want {
			t.Errorf("%s: slot = %v (present %v), want %v", name, slot, has, want)
		}
		if p["local"] != true {
			t.Errorf("%s: local = %v, want true", name, p["local"])
		}
	}
	for _, name := range []string{"Brody", "Brody 2"} {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("remote player %q missing from state: %v", name, got.Players)
		}
		if slot, has := p["slot"]; has {
			t.Errorf("remote %s: unexpected slot %v", name, slot)
		}
	}
}

func TestPlayerViewSlotMarshaling(t *testing.T) {
	zero := 0
	b, _ := json.Marshal(playerView{Name: "P1", Slot: &zero})
	var m map[string]any
	json.Unmarshal(b, &m)
	if v, ok := m["slot"]; !ok || v != float64(0) {
		t.Errorf("slot 0 marshaled as %s", b)
	}
	b, _ = json.Marshal(playerView{Name: "Remote"})
	m = nil
	json.Unmarshal(b, &m)
	if _, ok := m["slot"]; ok {
		t.Errorf("nil slot marshaled as %s", b)
	}
}
