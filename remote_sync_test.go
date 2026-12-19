package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHostSyncEndpointsReachableFromRemoteAddress(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "ioquake3.x86_64.exe"), "exe")
	writeTestFile(t, filepath.Join(dir, "baseq3", "pak0.pk3"), "pak-data")
	app := newTestAppWithRole(t, []Game{{ID: "quake3", Name: "Quake III", Dir: dir, ClientExe: "ioquake3.x86_64.exe", DataFiles: []string{"baseq3/pak0.pk3"}}}, RoleHost)
	h := app.Handler()
	for _, path := range []string{"/api/games/manifest", "/api/games/file?game=quake3&path=baseq3/pak0.pk3"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "99.27.90.49:51000" // remote Client over the internet, no session
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s from remote IP = %d, want 200", path, rec.Code)
		}
	}
}

func TestSyncClientHasNoTotalTimeout(t *testing.T) {
	sm := NewSyncManagerWithRole(nil, RoleClient, nil)
	if sm.httpClient.Timeout != 0 {
		t.Fatalf("sync http client Timeout = %s, want 0 (no total timeout for large WAN downloads)", sm.httpClient.Timeout)
	}
	tr, ok := sm.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport %T", sm.httpClient.Transport)
	}
	if tr.ResponseHeaderTimeout <= 0 {
		t.Fatal("expected a ResponseHeaderTimeout on the sync transport")
	}
	if manifestTimeout > 15*time.Second {
		t.Fatalf("manifestTimeout = %s, want <= 15s", manifestTimeout)
	}
}

func TestStallReaderAbortsOnlyWhenStalled(t *testing.T) {
	pr, pw := io.Pipe()
	sr := newStallReader(pr, 150*time.Millisecond)
	defer sr.Stop()

	// Slow but progressing: chunks arrive within the stall window.
	go func() {
		for i := 0; i < 5; i++ {
			time.Sleep(60 * time.Millisecond)
			pw.Write([]byte("chunk"))
		}
		pw.Close()
	}()
	data, err := io.ReadAll(sr)
	if err != nil || string(data) != strings.Repeat("chunk", 5) {
		t.Fatalf("progressing slow read = %q, %v", data, err)
	}

	pr2, pw2 := io.Pipe()
	defer pw2.Close()
	sr2 := newStallReader(pr2, 100*time.Millisecond)
	defer sr2.Stop()
	start := time.Now()
	_, err = io.ReadAll(sr2)
	if err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Fatalf("stalled read error = %v, want stall error", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("stall detection took too long: %s", time.Since(start))
	}
}

func TestRemoteHostSyncEndToEndAndClientMissingMessage(t *testing.T) {
	hostDir := filepath.Join(t.TempDir(), "host")
	clientDir := filepath.Join(t.TempDir(), "client")
	writeTestFile(t, filepath.Join(hostDir, "ioquake3.x86_64.exe"), "exe")
	writeTestFile(t, filepath.Join(hostDir, "baseq3", "pak0.pk3"), strings.Repeat("pak", 1000))
	game := func(dir string) Game {
		return Game{ID: "quake3", Name: "Quake III", Dir: dir, ClientExe: "ioquake3.x86_64.exe", DataFiles: []string{"baseq3/pak0.pk3"},
			SetupHelp: "Choose the folder on the host PC where Quake III is installed."}
	}
	hostSrv := httptest.NewServer(newTestAppWithRole(t, []Game{game(hostDir)}, RoleHost).Handler())
	defer hostSrv.Close()
	hostURL := hostSrv.Listener.Addr().String()
	_, portStr, _ := net.SplitHostPort(hostURL)
	port := 0
	for _, c := range portStr {
		port = port*10 + int(c-'0')
	}

	clientApp := newTestAppWithRole(t, []Game{game(clientDir)}, RoleClient)
	// Client linked over the internet to a Host with a public IP.
	clientApp.lobby.mu.Lock()
	clientApp.lobby.remote = &net.UDPAddr{IP: net.ParseIP("99.27.90.49"), Port: 28999}
	clientApp.lobby.peers["dalton"] = &Peer{ID: "dalton", Name: "Booty", Role: RoleHost, IP: "127.0.0.1", WebPort: port,
		ReadyGames: []string{"quake3"}, LastSeen: time.Now()}
	clientApp.lobby.mu.Unlock()

	// Before syncing, the Client's missing-game message must not tell it to choose the host's folder.
	msg := clientApp.missingMessage(&clientApp.cfg.Games[0], false)
	if msg == "" || strings.Contains(msg, "Choose the folder") || !strings.Contains(msg, "syncing from the host") {
		t.Fatalf("client missing message = %q", msg)
	}

	started, err := clientApp.sync.TriggerSync("quake3", clientApp.lobby.Peers())
	if err != nil || started != 1 {
		t.Fatalf("TriggerSync on linked client = %d, %v", started, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if clientApp.sync.Status("quake3").State == "ready" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := clientApp.sync.Status("quake3"); st.State != "ready" {
		t.Fatalf("client status = %+v, want ready", st)
	}
	if _, err := os.Stat(filepath.Join(clientDir, "baseq3", "pak0.pk3")); err != nil {
		t.Fatalf("pak not synced: %v", err)
	}
}
