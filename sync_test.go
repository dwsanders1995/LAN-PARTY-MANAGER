package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newTestLobby(name string) *Lobby {
	return newTestLobbyWithRole(name, RoleHost)
}

func newTestLobbyWithRole(name, r string) *Lobby {
	return &Lobby{
		ID:    newID(),
		role:  normalizeRole(r),
		port:  28999,
		name:  name,
		peers: map[string]*Peer{},
		seen:  map[string]time.Time{},
		links: map[string]time.Time{},
	}
}

func newTestApp(t *testing.T, games []Game) *App {
	return newTestAppWithRole(t, games, RoleHost)
}

func newTestAppWithRole(t *testing.T, games []Game, r string) *App {
	t.Helper()
	cfg := Config{
		LobbyPort: 28999,
		WebPort:   28080,
		Games:     games,
	}
	lobby := newTestLobbyWithRole("Tester", r)
	app := NewAppWithRole(cfg, lobby, cfg.WebPort, r)
	app.saveCfg = func(Config) error { return nil }
	return app
}

func writeTestFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func TestManifestGenerationAndPathValidation(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "quake2")
	outsideFile := filepath.Join(tmp, "secret.txt")
	writeTestFile(t, outsideFile, "do-not-leak")

	exeHash := writeTestFile(t, filepath.Join(gameDir, "yquake2.exe"), "fake-exe-binary")
	pakHash := writeTestFile(t, filepath.Join(gameDir, "baseq2", "pak0.pak"), "fake-pak-payload-12345")
	// Hidden and temp files should be skipped from manifest and rejected on download.
	writeTestFile(t, filepath.Join(gameDir, ".hidden"), "secret")
	writeTestFile(t, filepath.Join(gameDir, "baseq2", "partial.pak.part"), "partial")
	// Symlink pointing outside gameDir must be skipped and rejected.
	if err := os.Symlink(outsideFile, filepath.Join(gameDir, "escape.txt")); err != nil {
		t.Fatalf("symlink failed: %v", err)
	}

	missingDir := filepath.Join(tmp, "tf")
	games := []Game{
		{ID: "quake2", Name: "Quake II", Dir: gameDir, ClientExe: "yquake2.exe", DataFiles: []string{"baseq2/pak0.pak"}},
		{ID: "tf", Name: "Team Fortress", Dir: missingDir, ClientExe: "ezquake.exe"},
	}
	app := newTestApp(t, games)
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	// 1. Manifest endpoint
	resp, err := http.Get(srv.URL + "/api/games/manifest")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest status = %d, want 200", resp.StatusCode)
	}
	var mf ManifestResponse
	if err := json.NewDecoder(resp.Body).Decode(&mf); err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 2 {
		t.Fatalf("got %d games in manifest, want 2", len(mf.Games))
	}
	q2 := mf.Games[0]
	if !q2.Ready {
		t.Fatalf("expected quake2 ready")
	}
	if len(q2.Files) != 2 {
		t.Fatalf("got %d files in quake2 manifest (%+v), want 2", len(q2.Files), q2.Files)
	}
	wantHashes := map[string]string{
		"yquake2.exe":     exeHash,
		"baseq2/pak0.pak": pakHash,
	}
	for _, f := range q2.Files {
		if wantHashes[f.Path] != f.SHA256 {
			t.Errorf("file %q hash = %q, want %q", f.Path, f.SHA256, wantHashes[f.Path])
		}
	}
	if mf.Games[1].Ready || len(mf.Games[1].Files) != 0 {
		t.Errorf("expected tf not ready and empty files, got %+v", mf.Games[1])
	}

	// 2. Valid file download succeeds
	okResp, err := http.Get(srv.URL + "/api/games/file?game=quake2&path=" + url.QueryEscape("baseq2/pak0.pak"))
	if err != nil {
		t.Fatal(err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("valid file status = %d, want 200", okResp.StatusCode)
	}

	// 3. Path traversal, symlink, hidden, temp, and drive-prefix requests must be rejected.
	badPaths := []string{
		"",
		"../secret.txt",
		"..\\secret.txt",
		"baseq2/../../secret.txt",
		"/etc/passwd",
		"C:secret.txt",
		"baseq2\\pak0.pak",
		".hidden",
		"baseq2/partial.pak.part",
		"escape.txt",
	}
	for _, bad := range badPaths {
		r, err := http.Get(srv.URL + "/api/games/file?game=quake2&path=" + url.QueryEscape(bad))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode == http.StatusOK {
			t.Errorf("expected path %q to be rejected, got 200", bad)
		}
	}
}

func TestEndToEndHTTPSyncAndVerification(t *testing.T) {
	hostDir := filepath.Join(t.TempDir(), "host-q2")
	clientDir := filepath.Join(t.TempDir(), "client-q2")

	writeTestFile(t, filepath.Join(hostDir, "yquake2.exe"), "yamagi-binary-contents")
	writeTestFile(t, filepath.Join(hostDir, "baseq2", "pak0.pak"), strings.Repeat("Q2DATA", 4096))
	writeTestFile(t, filepath.Join(hostDir, "baseq2", "players", "male", "tris.md2"), "model-bytes")

	hostApp := newTestApp(t, []Game{
		{ID: "quake2", Name: "Quake II", Dir: hostDir, ClientExe: "yquake2.exe", DataFiles: []string{"baseq2/pak0.pak"}},
	})
	hostSrv := httptest.NewServer(hostApp.Handler())
	defer hostSrv.Close()

	clientGame := Game{ID: "quake2", Name: "Quake II", Dir: clientDir, ClientExe: "yquake2.exe", DataFiles: []string{"baseq2/pak0.pak"}}
	var updatedReady bool
	sm := NewSyncManagerWithRole([]Game{clientGame}, RoleClient, func(gameID string, finishedReady bool, sourcePeer string) {
		if gameID == "quake2" && finishedReady {
			updatedReady = true
		}
	})

	if st := sm.Status("quake2"); st.State != "missing" {
		t.Fatalf("initial state = %q, want missing", st.State)
	}

	if err := sm.SyncGameFromURL(clientGame, hostSrv.URL, "HostPC"); err != nil {
		t.Fatalf("SyncGameFromURL failed: %v", err)
	}
	if !updatedReady {
		t.Errorf("expected onUpdate(finishedReady=true) callback")
	}
	if st := sm.Status("quake2"); st.State != "ready" || st.FilesDone != 3 || st.FilesTotal != 3 {
		t.Fatalf("post-sync status = %+v, want ready 3/3", st)
	}

	// Verify synced files match host bytes and no .part files remain.
	got, err := os.ReadFile(filepath.Join(clientDir, "baseq2", "pak0.pak"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != strings.Repeat("Q2DATA", 4096) {
		t.Errorf("synced pak0.pak content mismatch")
	}
	if _, err := os.Stat(filepath.Join(clientDir, "baseq2", "pak0.pak.part")); !os.IsNotExist(err) {
		t.Errorf("leftover .part file found")
	}

	// Verify SHA-256 mismatch is caught and does not leave a corrupt file behind.
	badClientDir := filepath.Join(t.TempDir(), "bad-client-q2")
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/games/manifest":
			writeJSON(w, ManifestResponse{Games: []GameManifest{{
				ID: "quake2", Name: "Quake II", Ready: true, TotalSize: 5,
				Files: []GameManifestFile{{Path: "yquake2.exe", Size: 5, SHA256: strings.Repeat("0", 64)}},
			}}})
		case "/api/games/file":
			w.Write([]byte("hello"))
		}
	}))
	defer badSrv.Close()

	badGame := Game{ID: "quake2", Name: "Quake II", Dir: badClientDir, ClientExe: "yquake2.exe"}
	badSM := NewSyncManagerWithRole([]Game{badGame}, RoleClient, nil)
	if err := badSM.SyncGameFromURL(badGame, badSrv.URL, "BadPeer"); err == nil {
		t.Fatalf("expected SHA-256 mismatch error, got nil")
	}
	if _, err := os.Stat(filepath.Join(badClientDir, "yquake2.exe")); !os.IsNotExist(err) {
		t.Errorf("corrupt file should not have been renamed into place")
	}
	if _, err := os.Stat(filepath.Join(badClientDir, "yquake2.exe.part")); !os.IsNotExist(err) {
		t.Errorf("failed .part file should have been removed")
	}
}

func TestLauncherDownloadEndpoint(t *testing.T) {
	fakeClient := filepath.Join(t.TempDir(), "LANPartyClient.exe")
	writeTestFile(t, fakeClient, "MZ-fake-client-exe-payload")

	app := newTestAppWithRole(t, nil, RoleHost)
	app.clientExePath = fakeClient
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	for _, path := range []string{"/download/client.exe", "/download/launcher.exe"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		_, readErr := buf.ReadFrom(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", path, resp.StatusCode)
		}
		cd := resp.Header.Get("Content-Disposition")
		if !strings.Contains(cd, "LANPartyClient.exe") {
			t.Errorf("%s Content-Disposition = %q, want LANPartyClient.exe", path, cd)
		}
		if buf.String() != "MZ-fake-client-exe-payload" {
			t.Errorf("%s body = %q, want fake client payload", path, buf.String())
		}
	}
}

func TestSingleNativeSessionAndContentTypeEnforcement(t *testing.T) {
	app := newTestApp(t, nil)
	h := app.Handler()

	// Reject text/plain POST to /api/join with 415.
	req := httptest.NewRequest(http.MethodPost, "/api/join", strings.NewReader(`{"name":"Brody"}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain /api/join status = %d, want 415", rec.Code)
	}

	join := func(name string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/join", bytes.NewBufferString(`{"name":"`+name+`"}`))
		req.RemoteAddr = "127.0.0.1:50001"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("join %q status = %d, want 200: %s", name, rec.Code, rec.Body.String())
		}
		var out struct{ Token string }
		if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Token
	}

	tok1 := join("PlayerOne")
	tok2 := join("PlayerTwo")
	if tok1 == tok2 {
		t.Fatalf("expected distinct tokens")
	}

	app.mu.Lock()
	nativeCount := 0
	for _, s := range app.sessions {
		if s.native {
			nativeCount++
		}
	}
	_, oldStillPresent := app.sessions[tok1]
	app.mu.Unlock()

	if nativeCount != 1 {
		t.Fatalf("native session count = %d, want 1", nativeCount)
	}
	if oldStillPresent {
		t.Errorf("previous native session should have been replaced")
	}
}

func TestLoadConfigDefaultGamesFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	// Partial config omitting "games" must fall back to defaultConfig().Games.
	if err := os.WriteFile(path, []byte(`{"playerName":"Brody"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PlayerName != "Brody" {
		t.Errorf("PlayerName = %q, want Brody", cfg.PlayerName)
	}
	if len(cfg.Games) != len(defaultConfig().Games) {
		t.Fatalf("len(Games) = %d, want %d", len(cfg.Games), len(defaultConfig().Games))
	}
}

func TestInboundUDPValidation(t *testing.T) {
	lobby := newTestLobby("Host")
	var launches []Packet
	var chats []string
	lobby.OnLaunch = func(p Packet, hostIP string) { launches = append(launches, p) }
	lobby.OnChat = func(line string) { chats = append(chats, line) }

	send := func(p Packet, ip string) {
		p.Magic = magic
		raw, _ := json.Marshal(p)
		lobby.handlePacket(raw, &net.UDPAddr{IP: net.ParseIP(ip), Port: 28999})
	}

	// 1. Launch from unknown peer must be rejected.
	send(Packet{Kind: "launch", From: "stranger", Name: "Mallory", Game: "quake2", MsgID: "m1"}, "192.168.1.99")
	if len(launches) != 0 {
		t.Fatalf("expected unknown peer launch to be ignored, got %d", len(launches))
	}

	// 2. Register legitimate peer with hello (including dirty name to verify cleanName).
	send(Packet{
		Kind:       "hello",
		From:       "peer1",
		Name:       "Dave\";drop_all_long_name",
		Role:       RoleHost,
		WebPort:    28080,
		ReadyGames: []string{"quake2"},
		Players:    []PlayerInfo{{Name: "Dave\";bad", Status: "In lobby"}},
	}, "192.168.1.50")

	peers := lobby.Peers()
	if len(peers) != 1 {
		t.Fatalf("peers = %d, want 1", len(peers))
	}
	if peers[0].Name != "Davedrop_all_lo" {
		t.Errorf("sanitized peer name = %q, want %q", peers[0].Name, "Davedrop_all_lo")
	}
	if peers[0].WebPort != 28080 || !peers[0].HasReadyGame("quake2") {
		t.Errorf("peer sync info not recorded: %+v", peers[0])
	}

	// 3. Spoofed bye from another IP must not evict peer1.
	send(Packet{Kind: "bye", From: "peer1"}, "192.168.1.99")
	if len(lobby.Peers()) != 1 {
		t.Fatalf("spoofed bye should not evict peer1")
	}

	// 4. Spoofed launch claiming peer1's ID from another IP must be rejected.
	send(Packet{Kind: "launch", From: "peer1", Game: "quake2", MsgID: "m2"}, "192.168.1.99")
	if len(launches) != 0 {
		t.Fatalf("spoofed IP launch should be rejected")
	}

	// 5. Legitimate launch from peer1's IP is accepted.
	send(Packet{Kind: "launch", From: "peer1", Game: "quake2", MsgID: "m3"}, "192.168.1.50")
	if len(launches) != 1 || launches[0].Game != "quake2" {
		t.Fatalf("expected 1 valid launch, got %+v", launches)
	}

	// 6. Multi-byte UTF-8 chat truncation must remain valid UTF-8.
	longEmoji := strings.Repeat("🔥", 350)
	send(Packet{Kind: "chat", From: "peer1", Text: longEmoji, MsgID: "c1"}, "192.168.1.50")
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat, got %d", len(chats))
	}
	if len([]rune(chats[0])) != 320 {
		t.Errorf("chat rune len = %d, want 320", len([]rune(chats[0])))
	}
}

func TestManualVerifyRepairsSameSizeCorruption(t *testing.T) {
	hostDir := filepath.Join(t.TempDir(), "host-q2")
	clientDir := filepath.Join(t.TempDir(), "client-q2")
	original := strings.Repeat("Q2DATA", 4096)
	hostHash := writeTestFile(t, filepath.Join(hostDir, "baseq2", "pak0.pak"), original)
	writeTestFile(t, filepath.Join(hostDir, "yquake2.exe"), "yamagi-binary-contents")
	game := func(dir string) Game {
		return Game{ID: "quake2", Name: "Quake II", Dir: dir, ClientExe: "yquake2.exe", DataFiles: []string{"baseq2/pak0.pak"}}
	}

	hostApp := newTestApp(t, []Game{game(hostDir)})
	hostSrv := httptest.NewServer(hostApp.Handler())
	defer hostSrv.Close()

	clientApp := newTestAppWithRole(t, []Game{game(clientDir)}, RoleClient)
	if err := clientApp.sync.SyncGameFromURL(game(clientDir), hostSrv.URL, "HostPC"); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}

	// Register the host as a ready LAN peer.
	hostURL, _ := url.Parse(hostSrv.URL)
	hostIP, portStr, _ := net.SplitHostPort(hostURL.Host)
	port, _ := strconv.Atoi(portStr)
	clientApp.lobby.mu.Lock()
	clientApp.lobby.peers["hostpeer"] = &Peer{ID: "hostpeer", Name: "HostPC", Role: RoleHost, IP: hostIP, WebPort: port,
		ReadyGames: []string{"quake2"}, LastSeen: time.Now()}
	clientApp.lobby.mu.Unlock()

	// Prime the manifest cache, then corrupt pak0.pak in place with the same
	// byte length and restore its mtime so the mtime/size cache would be stale.
	pak := filepath.Join(clientDir, "baseq2", "pak0.pak")
	clientApp.sync.BuildManifest()
	before, err := os.Stat(pak)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := strings.Repeat("BADPAK", 4096)
	if len(corrupt) != len(original) {
		t.Fatalf("test setup: corrupt length %d != original %d", len(corrupt), len(original))
	}
	if err := os.WriteFile(pak, []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(pak, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if st := clientApp.sync.Status("quake2"); st.State != "ready" {
		t.Fatalf("corrupted game state = %q, want ready (existence-based readiness)", st.State)
	}

	// Join as the native player and trigger a manual verify through POST /api/sync.
	h := clientApp.Handler()
	joinReq := httptest.NewRequest(http.MethodPost, "/api/join", strings.NewReader(`{"name":"Client"}`))
	joinReq.RemoteAddr = "127.0.0.1:50010"
	joinReq.Header.Set("Content-Type", "application/json")
	joinRec := httptest.NewRecorder()
	h.ServeHTTP(joinRec, joinReq)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("join status = %d: %s", joinRec.Code, joinRec.Body.String())
	}
	var joined struct{ Token string }
	if err := json.NewDecoder(joinRec.Body).Decode(&joined); err != nil {
		t.Fatal(err)
	}

	syncReq := httptest.NewRequest(http.MethodPost, "/api/sync", strings.NewReader(`{"game":"quake2"}`))
	syncReq.RemoteAddr = "127.0.0.1:50010"
	syncReq.Header.Set("Content-Type", "application/json")
	syncReq.Header.Set("X-Token", joined.Token)
	syncRec := httptest.NewRecorder()
	h.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync on ready game status = %d, want 200: %s", syncRec.Code, syncRec.Body.String())
	}
	var started struct{ Started int }
	if err := json.NewDecoder(syncRec.Body).Decode(&started); err != nil {
		t.Fatal(err)
	}
	if started.Started != 1 {
		t.Fatalf("POST /api/sync started = %d, want 1 (verify should run on a ready game)", started.Started)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		st := clientApp.sync.Status("quake2")
		if st.State == "ready" && st.FilesTotal == 2 {
			break
		}
		if st.State == "error" {
			t.Fatalf("verify failed: %s", st.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("verify did not finish, status = %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}

	got, err := os.ReadFile(pak)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(got)
	if hex.EncodeToString(sum[:]) != hostHash {
		t.Fatalf("pak0.pak was not restored to the host SHA-256")
	}
	if _, err := os.Stat(pak + ".part"); !os.IsNotExist(err) {
		t.Errorf("leftover .part file found")
	}

	// The local manifest cache must report the repaired hash.
	for _, gm := range clientApp.sync.BuildManifest().Games {
		for _, f := range gm.Files {
			if f.Path == "baseq2/pak0.pak" && f.SHA256 != hostHash {
				t.Errorf("manifest cache still reports %s for repaired pak0.pak", f.SHA256)
			}
		}
	}
}
