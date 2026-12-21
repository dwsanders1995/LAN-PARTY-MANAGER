package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A player on a client launcher hears the host's Spotify: the client
// launcher passes on the host's stream, and capture stops once they leave.
func TestClientHearsHostStream(t *testing.T) {
	stopped := make(chan struct{})
	old := startCaptureFunc
	startCaptureFunc = func(emit func([]byte) bool) error {
		go func() {
			defer close(stopped)
			for emit([]byte{1, 2, 3, 4}) {
				time.Sleep(5 * time.Millisecond)
			}
		}()
		return nil
	}
	defer func() { startCaptureFunc = old }()

	host := newTestApp(t, nil)
	hostSrv := httptest.NewServer(host.Handler())
	defer hostSrv.Close()
	port := hostSrv.Listener.Addr().(*net.TCPAddr).Port
	client := newTestAppWithRole(t, nil, RoleClient)
	client.lobby.peers["h1"] = &Peer{ID: "h1", Name: "Dalton", IP: "127.0.0.1", Role: RoleHost, WebPort: port, LastSeen: time.Now()}
	host.lobby.peers[client.lobby.ID] = &Peer{ID: client.lobby.ID, Name: "Brody", IP: "203.0.113.9", Role: RoleClient,
		LastSeen: time.Now(), Players: []PlayerInfo{{Name: "Brody"}}}
	clientSrv := httptest.NewServer(client.Handler())
	defer clientSrv.Close()
	tok := joinNative(t, client.Handler(), "Brody")

	req, _ := http.NewRequest(http.MethodGet, clientSrv.URL+"/api/music/listen", nil)
	req.Header.Set("X-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("X-Audio-Rate") != "32000" {
		t.Fatalf("listen = %d %v", resp.StatusCode, resp.Header)
	}
	buf := make([]byte, 8)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || !bytes.Equal(buf, []byte{1, 2, 3, 4, 1, 2, 3, 4}) {
		t.Fatalf("sound = %v, %v", buf, err)
	}
	resp.Body.Close()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("capture kept running after the player left")
	}

	// someone not in the lobby hears nothing
	req, _ = http.NewRequest(http.MethodGet, hostSrv.URL+"/api/music/listen", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stranger listen = %v, %v", resp, err)
	}
}
