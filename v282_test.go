package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTFCDefaultsAndMergeGamesMigration(t *testing.T) {
	// Default args must have +sv_lan 0 and -borderless.
	hasPair := func(args []string, k, v string) bool {
		for i := 0; i+1 < len(args); i++ {
			if strings.EqualFold(args[i], k) && args[i+1] == v {
				return true
			}
		}
		return false
	}
	if !hasPair(defaultTFCHostArgs, "+sv_lan", "0") {
		t.Fatalf("defaultTFCHostArgs missing +sv_lan 0: %v", defaultTFCHostArgs)
	}
	if !slices.Contains(defaultTFCHostArgs, "-borderless") {
		t.Fatalf("defaultTFCHostArgs missing -borderless: %v", defaultTFCHostArgs)
	}
	if !slices.Contains(defaultTFCJoinArgs, "-borderless") {
		t.Fatalf("defaultTFCJoinArgs missing -borderless: %v", defaultTFCJoinArgs)
	}

	// Saved v2.8.1 config with +sv_lan 1 and no display mode flag gets upgraded.
	saved := []Game{{
		ID:        "tfc",
		Name:      "Team Fortress Classic",
		Dir:       `D:GamesTFC`,
		ClientExe: xashExeName,
		HostArgs:  []string{"-game", "tfc", "-ref", "gl", "+sv_lan", "1", "+port", "27020", "+map", "2fort"},
		JoinArgs:  []string{"-game", "tfc", "-ref", "gl", "+name", "{name}", "+connect", "{host}:27015"},
	}}
	merged := mergeGames(saved)
	var got *Game
	for i := range merged {
		if merged[i].ID == "tfc" {
			got = &merged[i]
			break
		}
	}
	if got == nil {
		t.Fatal("tfc missing after mergeGames")
	}
	if !hasPair(got.HostArgs, "+sv_lan", "0") {
		t.Fatalf("expected +sv_lan 1 migrated to +sv_lan 0, got %v", got.HostArgs)
	}
	if !hasPair(got.HostArgs, "+port", "27020") {
		t.Fatalf("expected custom +port 27020 preserved, got %v", got.HostArgs)
	}
	if !slices.Contains(got.HostArgs, "-borderless") {
		t.Fatalf("expected -borderless added to HostArgs, got %v", got.HostArgs)
	}
	if !slices.Contains(got.JoinArgs, "-borderless") {
		t.Fatalf("expected -borderless added to JoinArgs, got %v", got.JoinArgs)
	}

	// Explicit -windowed must be respected and not have -borderless added.
	windowed := []Game{{
		ID:        "tfc",
		Name:      "Team Fortress Classic",
		Dir:       `D:GamesTFC`,
		ClientExe: xashExeName,
		HostArgs:  []string{"-game", "tfc", "-ref", "gl", "-windowed", "+sv_lan", "1", "+map", "2fort"},
		JoinArgs:  []string{"-game", "tfc", "-ref", "gl", "-windowed", "+connect", "{host}:27015"},
	}}
	mergedWin := mergeGames(windowed)
	for i := range mergedWin {
		if mergedWin[i].ID != "tfc" {
			continue
		}
		if slices.Contains(mergedWin[i].HostArgs, "-borderless") {
			t.Fatalf("HostArgs should respect -windowed, got %v", mergedWin[i].HostArgs)
		}
		if slices.Contains(mergedWin[i].JoinArgs, "-borderless") {
			t.Fatalf("JoinArgs should respect -windowed, got %v", mergedWin[i].JoinArgs)
		}
		if !hasPair(mergedWin[i].HostArgs, "+sv_lan", "0") {
			t.Fatalf("expected +sv_lan 0 even when -windowed, got %v", mergedWin[i].HostArgs)
		}
	}

	// Explicit -fullscreen saved config is left as the user set it.
	full := mergeGames([]Game{{
		ID: "tfc", Name: "Team Fortress Classic", Dir: t.TempDir(), ClientExe: xashExeName,
		HostArgs: []string{"-game", "tfc", "-ref", "gl", "-fullscreen", "+sv_lan", "0", "+map", "2fort"},
		JoinArgs: []string{"-game", "tfc", "-ref", "gl", "-fullscreen", "+connect", "{host}:27015"},
	}})
	for i := range full {
		if full[i].ID != "tfc" {
			continue
		}
		if !slices.Contains(full[i].HostArgs, "-fullscreen") || slices.Contains(full[i].HostArgs, "-borderless") ||
			!slices.Contains(full[i].JoinArgs, "-fullscreen") || slices.Contains(full[i].JoinArgs, "-borderless") {
			t.Fatalf("explicit -fullscreen should be kept: host=%v join=%v", full[i].HostArgs, full[i].JoinArgs)
		}
	}
}

func TestTFCJoinCommandCustomPortPropagation(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, tfcExtractFolderName)
	if err := os.MkdirAll(filepath.Join(root, "tfc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hl.exe"), []byte("hl"), 0o644); err != nil {
		t.Fatal(err)
	}
	origJoinArgs := append([]string(nil), defaultTFCJoinArgs...)
	g := &Game{
		ID:        "tfc",
		Name:      "Team Fortress Classic",
		Dir:       dir,
		ClientExe: xashExeName,
		HostArgs:  append([]string(nil), defaultTFCHostArgs...),
		JoinArgs:  append([]string(nil), defaultTFCJoinArgs...),
	}

	cmd, err := tfcJoinCommand(g, "Dalton", "203.0.113.10", 27025)
	if err != nil {
		t.Fatalf("tfcJoinCommand: %v", err)
	}
	wantCustom := []string{"-game", "tfc", "-ref", "gl", "-borderless", "+name", "Dalton", "+connect", "203.0.113.10:27025"}
	if !reflect.DeepEqual(cmd.Args[1:], wantCustom) {
		t.Fatalf("custom port args = %v, want %v", cmd.Args[1:], wantCustom)
	}
	// Original JoinArgs slice must not be mutated.
	if !reflect.DeepEqual(g.JoinArgs, origJoinArgs) {
		t.Fatalf("g.JoinArgs mutated: %v", g.JoinArgs)
	}

	// Port 0 falls back to game's tfcPort (27015).
	cmdDefault, err := tfcJoinCommand(g, "Dalton", "203.0.113.10", 0)
	if err != nil {
		t.Fatalf("tfcJoinCommand default: %v", err)
	}
	wantDefault := []string{"-game", "tfc", "-ref", "gl", "-borderless", "+name", "Dalton", "+connect", "203.0.113.10:27015"}
	if !reflect.DeepEqual(cmdDefault.Args[1:], wantDefault) {
		t.Fatalf("default port args = %v, want %v", cmdDefault.Args[1:], wantDefault)
	}
}

func TestHandleStateExposesStartingAndHostMap(t *testing.T) {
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
		Hosting:  "tfc",
		HostPort: 27020,
		HostMap:  "well",
		Players:  []PlayerInfo{{Name: "Brody", Status: "Playing Team Fortress Classic"}},
		LastSeen: time.Now(),
	}
	app := NewAppWithRole(cfg, lobby, 28080, RoleClient)
	app.mu.Lock()
	app.sessions["tok1"] = &session{token: "tok1", name: "Dalton", native: true, lastSeen: time.Now(), joined: time.Now()}
	app.starting = true
	app.status = "Preparing Team Fortress Classic..."
	app.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("X-Token", "tok1")
	rec := httptest.NewRecorder()
	app.handleState(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var got struct {
		Starting bool         `json:"starting"`
		Status   string       `json:"status"`
		Players  []playerView `json:"players"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !got.Starting {
		t.Fatal("expected starting=true in /api/state")
	}
	if got.Status != "Preparing Team Fortress Classic..." {
		t.Fatalf("status = %q, want Preparing Team Fortress Classic...", got.Status)
	}
	foundHostMap := false
	for _, p := range got.Players {
		if p.HostID == "host-1" && p.HostMap == "well" {
			foundHostMap = true
		}
	}
	if !foundHostMap {
		t.Fatalf("expected host playerView to carry hostMap=well, got %+v", got.Players)
	}
}

func TestAutoSyncNonTFCInstalledGameNewMap(t *testing.T) {
	hostDir := t.TempDir()
	clientDir := t.TempDir()

	// Both host and client have quake3 installed with base files.
	for _, d := range []string{hostDir, clientDir} {
		if err := os.MkdirAll(filepath.Join(d, "baseq3"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "quake3.exe"), []byte("q3-exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "baseq3", "pak0.pk3"), []byte("pak0-data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Host adds a new custom map .pk3.
	if err := os.WriteFile(filepath.Join(hostDir, "baseq3", "custom_map.pk3"), []byte("new-map-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	hostGame := Game{ID: "quake3", Name: "Quake III Arena", Dir: hostDir, ClientExe: "quake3.exe", DataFiles: []string{"baseq3/pak0.pk3"}}
	clientGame := Game{ID: "quake3", Name: "Quake III Arena", Dir: clientDir, ClientExe: "quake3.exe", DataFiles: []string{"baseq3/pak0.pk3"}}

	hostSM := NewSyncManagerWithRole([]Game{hostGame}, RoleHost, nil)
	var fileDownloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/games/manifest":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(hostSM.BuildManifest())
		case "/api/games/file":
			fileDownloads.Add(1)
			p, info, err := hostSM.ResolveGameFile(r.URL.Query().Get("game"), r.URL.Query().Get("path"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			f, err := os.Open(p)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			defer f.Close()
			http.ServeContent(w, r, info.Name(), info.ModTime(), f)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	uHost, uPort, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	var port int
	fmt.Sscan(uPort, &port)

	done := make(chan struct{}, 2)
	clientSM := NewSyncManagerWithRole([]Game{clientGame}, RoleClient, func(gameID string, ready bool, _ string) {
		if ready {
			select {
			case done <- struct{}{}:
			default:
			}
		}
	})
	peers := []Peer{{ID: "h1", Name: "Host", Role: RoleHost, IP: uHost, WebPort: port, ReadyGames: []string{"quake3"}}}
	clientSM.autoSync(peers)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for non-TFC autoSync")
	}

	gotMap, err := os.ReadFile(filepath.Join(clientDir, "baseq3", "custom_map.pk3"))
	if err != nil || string(gotMap) != "new-map-bytes" {
		t.Fatalf("custom_map.pk3 = %q, err=%v", string(gotMap), err)
	}
	if fileDownloads.Load() != 1 {
		t.Fatalf("expected only 1 file downloaded (custom_map.pk3), got %d", fileDownloads.Load())
	}

	// Second autoSync with unchanged manifest must download 0 files.
	clientSM.autoSync(peers)
	time.Sleep(150 * time.Millisecond)
	if fileDownloads.Load() != 1 {
		t.Fatalf("expected 0 extra downloads when fingerprint unchanged, got %d total", fileDownloads.Load())
	}
}

func TestDownloadAndVerifyResumeAndFallback(t *testing.T) {
	payload := []byte(strings.Repeat("LAN-PARTY-RESUME-PAYLOAD-", 1000))
	sumArr := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sumArr[:])
	mf := GameManifestFile{Path: "big.bin", Size: int64(len(payload)), SHA256: wantHash}

	// 1. Test 206 Partial Content resume after truncated first attempt.
	var rangeHeaderSeen string
	var attempt atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempt.Add(1)
		if n == 1 {
			// Send first 5000 bytes then hijack/close connection early.
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			w.WriteHeader(http.StatusOK)
			w.Write(payload[:5000])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}
		rangeHeaderSeen = r.Header.Get("Range")
		http.ServeContent(w, r, "big.bin", time.Now(), strings.NewReader(string(payload)))
	}))
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "big.bin")
	sm := NewSyncManagerWithRole(nil, RoleClient, nil)

	if err := sm.downloadAndVerify(srv.URL, "quake3", mf, dst, nil); err == nil {
		t.Fatal("expected first truncated attempt to return error")
	}
	// .part file must be kept on incomplete/network error.
	pinfo, err := os.Stat(dst + ".part")
	if err != nil || pinfo.Size() != 5000 {
		t.Fatalf("expected .part file of 5000 bytes, got err=%v size=%v", err, pinfo)
	}

	if err := sm.downloadAndVerify(srv.URL, "quake3", mf, dst, nil); err != nil {
		t.Fatalf("resume attempt failed: %v", err)
	}
	if rangeHeaderSeen != "bytes=5000-" {
		t.Fatalf("Range header = %q, want bytes=5000-", rangeHeaderSeen)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("resumed file mismatch: err=%v len=%d", err, len(got))
	}

	// 2. Test 200 OK fallback when server ignores Range header.
	dst2 := filepath.Join(dir, "fallback.bin")
	if err := os.WriteFile(dst2+".part", payload[:2048], 0o644); err != nil {
		t.Fatal(err)
	}
	var rangeSeen2 string
	srv200 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeSeen2 = r.Header.Get("Range")
		w.WriteHeader(http.StatusOK)
		w.Write(payload)
	}))
	defer srv200.Close()

	if err := sm.downloadAndVerify(srv200.URL, "quake3", mf, dst2, nil); err != nil {
		t.Fatalf("200 fallback failed: %v", err)
	}
	if rangeSeen2 != "bytes=2048-" {
		t.Fatalf("Range header = %q, want bytes=2048-", rangeSeen2)
	}
	got2, err := os.ReadFile(dst2)
	if err != nil || string(got2) != string(payload) {
		t.Fatalf("200 fallback file mismatch: err=%v len=%d", err, len(got2))
	}

	// 3. Test 416 deletes .part file.
	dst416 := filepath.Join(dir, "range416.bin")
	if err := os.WriteFile(dst416+".part", payload[:1024], 0o644); err != nil {
		t.Fatal(err)
	}
	srv416 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer srv416.Close()
	if err := sm.downloadAndVerify(srv416.URL, "quake3", mf, dst416, nil); err == nil {
		t.Fatal("expected 416 error")
	}
	if _, err := os.Stat(dst416 + ".part"); !os.IsNotExist(err) {
		t.Fatalf("expected .part deleted on 416, stat err=%v", err)
	}
}

func TestSyncRejectsInsufficientDiskSpace(t *testing.T) {
	hostDir := t.TempDir()
	clientDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostDir, "quake3.exe"), []byte("exe-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	hostGame := Game{ID: "quake3", Name: "Quake III Arena", Dir: hostDir, ClientExe: "quake3.exe"}
	clientGame := Game{ID: "quake3", Name: "Quake III Arena", Dir: clientDir, ClientExe: "quake3.exe"}
	hostSM := NewSyncManagerWithRole([]Game{hostGame}, RoleHost, nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/games/manifest" {
			json.NewEncoder(w).Encode(hostSM.BuildManifest())
			return
		}
		t.Errorf("unexpected file download when disk space is insufficient: %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	origFree := freeSpaceFn
	freeSpaceFn = func(string) (uint64, error) { return 1024, nil } // way below 64 MiB safety margin
	defer func() { freeSpaceFn = origFree }()

	clientSM := NewSyncManagerWithRole([]Game{clientGame}, RoleClient, nil)
	err := clientSM.syncGameFromURLAlreadyActive(clientGame, srv.URL, "Host", false)
	if err == nil || !strings.Contains(err.Error(), "Not enough disk space") {
		t.Fatalf("expected Not enough disk space error, got %v", err)
	}
	st := clientSM.Status("quake3")
	if !st.RetriesExhausted {
		t.Fatal("expected RetriesExhausted=true so auto-sync does not burn retries on full disk")
	}
}

func TestLobbyOriginSpoofingAndNumericPeerSorting(t *testing.T) {
	// 1. Untrusted external sender cannot forge Origin.
	l := &Lobby{
		ID:    "host-self",
		role:  RoleHost,
		peers: map[string]*Peer{},
		seen:  map[string]time.Time{},
		links: map[string]time.Time{},
	}
	pkt := Packet{
		Magic:  magic,
		Kind:   "hello",
		From:   "attacker",
		Name:   "Evil",
		Role:   RoleHost,
		Origin: "192.168.1.5",
	}
	raw, _ := json.Marshal(pkt)
	l.handlePacket(raw, &net.UDPAddr{IP: net.ParseIP("198.51.100.77"), Port: 28999})
	peers := l.Peers()
	if len(peers) != 1 {
		t.Fatalf("expected 1 peer, got %d", len(peers))
	}
	if peers[0].IP != "198.51.100.77" {
		t.Fatalf("untrusted Origin was accepted! got IP %q, want 198.51.100.77", peers[0].IP)
	}

	// 2. Trusted local/loopback relay CAN supply Origin.
	pkt2 := Packet{
		Magic:  magic,
		Kind:   "hello",
		From:   "relayed-1",
		Name:   "Relayed",
		Role:   RoleClient,
		Origin: "203.0.113.55",
	}
	raw2, _ := json.Marshal(pkt2)
	l.handlePacket(raw2, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 28999})
	var gotRelayed *Peer
	for _, p := range l.Peers() {
		if p.ID == "relayed-1" {
			cp := p
			gotRelayed = &cp
		}
	}
	if gotRelayed == nil || gotRelayed.IP != "203.0.113.55" {
		t.Fatalf("trusted loopback Origin not applied: %+v", gotRelayed)
	}

	// 3. Linked remote host CAN supply Origin.
	clientLobby := &Lobby{
		ID:     "remote-client",
		role:   RoleClient,
		remote: &net.UDPAddr{IP: net.ParseIP("198.51.100.10"), Port: 28999},
		peers:  map[string]*Peer{},
		seen:   map[string]time.Time{},
		links:  map[string]time.Time{},
	}
	clientLobby.handlePacket(raw2, &net.UDPAddr{IP: net.ParseIP("198.51.100.10"), Port: 28999})
	if ps := clientLobby.Peers(); len(ps) != 1 || ps[0].IP != "203.0.113.55" {
		t.Fatalf("linked host Origin not applied: %+v", ps)
	}

	// 4. Numeric IP sorting and 0.0.0.0 never winning.
	p2 := &Peer{ID: "a", IP: "192.168.1.2"}
	p10 := &Peer{ID: "b", IP: "192.168.1.10"}
	pZero := &Peer{ID: "c", IP: "0.0.0.0"}
	if !peerLess(p2, p10) {
		t.Fatal("expected 192.168.1.2 < 192.168.1.10 numerically")
	}
	if peerLess(pZero, p2) {
		t.Fatal("0.0.0.0 must never sort before a valid IP")
	}
	ready := findReadyHost([]Peer{
		{ID: "z", Role: RoleHost, IP: "0.0.0.0", WebPort: 28080, ReadyGames: []string{"tfc"}},
		{ID: "h10", Role: RoleHost, IP: "192.168.1.10", WebPort: 28080, ReadyGames: []string{"tfc"}},
		{ID: "h2", Role: RoleHost, IP: "192.168.1.2", WebPort: 28080, ReadyGames: []string{"tfc"}},
	}, "tfc")
	if ready == nil || ready.IP != "192.168.1.2" {
		t.Fatalf("findReadyHost = %+v, want 192.168.1.2", ready)
	}
}

func TestLateJoinerAutoJoinOncePerSession(t *testing.T) {
	origOpen := openGame
	origReach := reachCheck
	var opened atomic.Int32
	openGame = func(url string) *exec.Cmd {
		opened.Add(1)
		return nil
	}
	reachCheck = func(string, int, time.Duration) bool { return true }
	defer func() {
		openGame = origOpen
		reachCheck = origReach
	}()

	cfg := defaultConfig()
	lobby := &Lobby{
		ID:    "client-late",
		role:  RoleClient,
		name:  "Dalton",
		peers: map[string]*Peer{},
		seen:  map[string]time.Time{},
		links: map[string]time.Time{},
	}
	lobby.peers["host-1"] = &Peer{
		ID:          "host-1",
		Name:        "Brody",
		Role:        RoleHost,
		IP:          "192.168.1.5",
		Hosting:     "overcharge",
		HostSession: "sess-1",
		LastSeen:    time.Now(),
	}
	app := NewAppWithRole(cfg, lobby, 28080, RoleClient)
	app.mu.Lock()
	app.sessions["tok"] = &session{token: "tok", name: "Dalton", native: true, lastSeen: time.Now(), joined: time.Now()}
	app.mu.Unlock()

	// Trigger late auto-join (e.g. after sync or peer change).
	app.onSyncUpdate("overcharge", true, "Brody")

	deadline := time.Now().Add(2 * time.Second)
	for opened.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if opened.Load() != 1 {
		t.Fatalf("expected late joiner to open game once, got %d", opened.Load())
	}

	// Simulate player closing the game while host is still on sess-1.
	app.gameEnded(nil)
	app.maybeAutoJoinLate()
	time.Sleep(100 * time.Millisecond)
	if opened.Load() != 1 {
		t.Fatalf("expected no duplicate relaunch for same host session, got %d", opened.Load())
	}

	// Host starts a new match (sess-2) -> client auto-joins again.
	lobby.mu.Lock()
	lobby.peers["host-1"].HostSession = "sess-2"
	lobby.mu.Unlock()
	app.maybeAutoJoinLate()

	deadline = time.Now().Add(2 * time.Second)
	for opened.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if opened.Load() != 2 {
		t.Fatalf("expected auto-join for new host session sess-2, got %d", opened.Load())
	}
}
