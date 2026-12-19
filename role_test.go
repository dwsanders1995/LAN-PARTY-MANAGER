package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func joinLocal(t *testing.T, h http.Handler, name string) string {
	t.Helper()
	rec := postJSON(t, h, "/api/join", "", `{"Name":"`+name+`"}`, "127.0.0.1:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("join %s = %d %s", name, rec.Code, rec.Body.String())
	}
	var out struct{ Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Token
}

func TestClientNeverSyncsFromAnotherClient(t *testing.T) {
	peers := []Peer{
		{ID: "c1", Name: "Friend1", IP: "127.0.0.10", Role: RoleClient, WebPort: 28080, ReadyGames: []string{"quake3"}},
		{ID: "c2", Name: "Friend2", IP: "127.0.0.11", Role: "", WebPort: 28080, ReadyGames: []string{"quake3"}},
	}
	if HasReadyHost(peers, "quake3") {
		t.Fatal("client peer was treated as a ready host")
	}
	if p := findReadyHost(peers, "quake3"); p != nil {
		t.Fatalf("findReadyHost returned client peer: %+v", p)
	}
	if p := findHostPeer(peers); p != nil {
		t.Fatalf("findHostPeer returned client peer: %+v", p)
	}

	// Deterministic lowest-IP host selection when two hosts exist.
	peers = append(peers,
		Peer{ID: "h2", Name: "HostB", IP: "127.0.0.30", Role: RoleHost, WebPort: 28080, ReadyGames: []string{"quake3"}},
		Peer{ID: "h1", Name: "HostA", IP: "127.0.0.20", Role: RoleHost, WebPort: 28080, ReadyGames: []string{"quake3"}},
	)
	if p := findReadyHost(peers, "quake3"); p == nil || p.ID != "h1" {
		t.Fatalf("findReadyHost = %+v, want lowest-IP host h1", p)
	}
}

func TestClientEndpointsAndRoleBoundaries(t *testing.T) {
	gameDir := t.TempDir()
	writeTestFile(t, filepath.Join(gameDir, "ioquake3.x86_64.exe"), "exe")
	writeTestFile(t, filepath.Join(gameDir, "baseq3", "pak0.pk3"), "pak")
	g := Game{ID: "quake3", Name: "Quake III", Dir: gameDir, ClientExe: "ioquake3.x86_64.exe", DataFiles: []string{"baseq3/pak0.pk3"}}

	clientApp := newTestAppWithRole(t, []Game{g}, RoleClient)
	srv := httptest.NewServer(clientApp.Handler())
	defer srv.Close()

	// Client must return 404 on manifest, file, and download endpoints.
	for _, path := range []string{
		"/api/games/manifest",
		"/api/games/file?game=quake3&path=ioquake3.x86_64.exe",
		"/download/client.exe",
		"/download/launcher.exe",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s on client = %d, want 404", path, resp.StatusCode)
		}
	}

	// Client refuses host-only POST actions.
	h := clientApp.Handler()
	tok := joinLocal(t, h, "ClientUser")
	for _, tc := range []struct{ path, body string }{
		{"/api/start", `{"Game":"quake3"}`},
		{"/api/kick", `{"Key":"local\u0000Guest"}`},
		{"/api/clearchat", `{}`},
		{"/api/locate", `{"Game":"quake3","Path":"/tmp"}`},
		{"/api/gamefolder", `{"Game":"quake3","Path":"/tmp"}`},
	} {
		rec := postJSON(t, h, tc.path, tok, tc.body, "127.0.0.1:5000")
		if rec.Code == http.StatusOK {
			t.Errorf("POST %s on client succeeded unexpectedly: %s", tc.path, rec.Body.String())
		}
	}

	// Client /api/state omits host-only folder/locate fields and reports role & host status.
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("X-Token", tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/state = %d %s", rec.Code, rec.Body.String())
	}
	var st struct {
		Role string `json:"role"`
		Host struct {
			Connected bool   `json:"connected"`
			Name      string `json:"name"`
			IP        string `json:"ip"`
		} `json:"host"`
		Me struct {
			CanHost bool `json:"canHost"`
			CanKick bool `json:"canKick"`
		} `json:"me"`
		Games []gameView `json:"games"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Role != RoleClient || st.Me.CanHost || st.Me.CanKick || st.Host.Connected {
		t.Fatalf("unexpected client state: %+v", st)
	}
	if len(st.Games) != 1 || st.Games[0].Folder != "" || st.Games[0].CanLocate || st.Games[0].SetupHelp != "" {
		t.Fatalf("client gameView leaked host-only fields: %+v", st.Games)
	}
}

func TestHostNeverSyncsAndWarnsOnSecondHost(t *testing.T) {
	hostApp := newTestAppWithRole(t, []Game{{ID: "quake3", Name: "Quake III", Dir: t.TempDir(), ClientExe: "ioquake3.x86_64.exe"}}, RoleHost)
	if _, err := hostApp.sync.TriggerSync("quake3", nil); err == nil {
		t.Fatal("host TriggerSync should fail")
	}

	// Simulate another Host peer appearing on the LAN.
	sendPacket(hostApp.lobby, Packet{Kind: "hello", From: "otherhost", Name: "OtherHost", Role: RoleHost}, "192.168.1.99")
	hostApp.mu.Lock()
	var foundWarning bool
	for _, c := range hostApp.chat {
		if strings.Contains(c.Text, "another Host launcher") && strings.Contains(c.Text, "OtherHost") {
			foundWarning = true
		}
	}
	hostApp.mu.Unlock()
	if !foundWarning {
		t.Fatal("expected chat warning when second Host appeared on LAN")
	}
}

func TestRuntimeAndConfigFilesExcludedAndPreserved(t *testing.T) {
	hostDir := filepath.Join(t.TempDir(), "host-ut")
	clientDir := filepath.Join(t.TempDir(), "client-ut")

	writeTestFile(t, filepath.Join(hostDir, "System", "UnrealTournament.exe"), "ut-exe")
	writeTestFile(t, filepath.Join(hostDir, "Maps", "DM-Deck16][.unr"), "deck16-map")
	// Runtime / user config files on the Host must NOT appear in manifest or overwrite Client copies.
	writeTestFile(t, filepath.Join(hostDir, "System", "UnrealTournament.ini"), "host-ini")
	writeTestFile(t, filepath.Join(hostDir, "System", "User.ini"), "host-user-ini")
	writeTestFile(t, filepath.Join(hostDir, "System", "UnrealTournament.log"), "host-log")
	writeTestFile(t, filepath.Join(hostDir, "baseq3", "q3config.cfg"), "host-cfg")
	writeTestFile(t, filepath.Join(hostDir, "PUT_UT_FILES_HERE.txt"), "placeholder")

	// Pre-existing local user config on the Client.
	writeTestFile(t, filepath.Join(clientDir, "System", "User.ini"), "my-personal-keybinds")

	game := func(dir string) Game {
		return Game{ID: "ut", Name: "UT", Dir: dir, ClientExe: "System/UnrealTournament.exe", DataFiles: []string{"Maps/DM-Deck16][.unr"}}
	}

	hostApp := newTestAppWithRole(t, []Game{game(hostDir)}, RoleHost)
	hostSrv := httptest.NewServer(hostApp.Handler())
	defer hostSrv.Close()

	// 1. Host manifest excludes runtime/config files.
	mf := hostApp.sync.BuildManifest()
	if len(mf.Games) != 1 || len(mf.Games[0].Files) != 2 {
		t.Fatalf("manifest files = %+v, want only exe + map", mf.Games[0].Files)
	}

	// 2. Direct HTTP download of skipped config file is rejected.
	resp, err := http.Get(hostSrv.URL + "/api/games/file?game=ut&path=" + url.QueryEscape("System/User.ini"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("GET skipped config file returned 200, want 400/404")
	}

	// 3. Client sync downloads game files and preserves its local User.ini.
	sm := NewSyncManagerWithRole([]Game{game(clientDir)}, RoleClient, nil)
	if err := sm.SyncGameFromURL(game(clientDir), hostSrv.URL, "HostPC"); err != nil {
		t.Fatalf("client sync failed: %v", err)
	}
	gotIni, err := os.ReadFile(filepath.Join(clientDir, "System", "User.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotIni) != "my-personal-keybinds" {
		t.Fatalf("client User.ini was overwritten: got %q", string(gotIni))
	}
}

func TestCappedBackoffAndManualRetry(t *testing.T) {
	clientDir := filepath.Join(t.TempDir(), "client-q3")
	g := Game{ID: "quake3", Name: "Quake III", Dir: clientDir, ClientExe: "ioquake3.x86_64.exe"}
	sm := NewSyncManagerWithRole([]Game{g}, RoleClient, nil)

	// Server that always fails manifest with 500.
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer badSrv.Close()

	for i := 1; i <= maxAutoRetries; i++ {
		if err := sm.SyncGameFromURL(g, badSrv.URL, "HostPC"); err == nil {
			t.Fatalf("attempt %d unexpectedly succeeded", i)
		}
		st := sm.Status("quake3")
		if st.State != "error" {
			t.Fatalf("attempt %d state = %q, want error", i, st.State)
		}
		if i < maxAutoRetries && st.RetriesExhausted {
			t.Fatalf("attempt %d prematurely exhausted retries", i)
		}
	}
	st := sm.Status("quake3")
	if !st.RetriesExhausted {
		t.Fatalf("after %d failures, RetriesExhausted = false, want true", maxAutoRetries)
	}

	// Auto-sync loop must skip once retries are exhausted, even if retryAfter has elapsed.
	sm.mu.Lock()
	sm.cooldown["quake3"] = time.Now().Add(-time.Minute)
	sm.mu.Unlock()
	badHostURL, _ := url.Parse(badSrv.URL)
	hostIP := badHostURL.Hostname()
	port := 0
	for _, ch := range badHostURL.Port() {
		port = port*10 + int(ch-'0')
	}
	sm.autoSync([]Peer{{ID: "h1", Name: "HostPC", Role: RoleHost, IP: hostIP, WebPort: port, ReadyGames: []string{"quake3"}}})
	sm.mu.Lock()
	countAfter := sm.failures["quake3"]
	sm.mu.Unlock()
	if countAfter != maxAutoRetries {
		t.Fatalf("auto-sync ran despite exhausted retries: retryCount=%d, want %d", countAfter, maxAutoRetries)
	}
}
