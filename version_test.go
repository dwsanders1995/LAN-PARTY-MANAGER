package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestStateAndInfoReturnVersion(t *testing.T) {
	old := version
	version = "v9.9.9"
	defer func() { version = old }()

	app := newTestApp(t, nil)
	h := app.Handler()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	h.ServeHTTP(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["version"] != "v9.9.9" || info["role"] != RoleHost {
		t.Fatalf("/api/info = %v, want version v9.9.9 and role host", info)
	}

	tok := joinLocal(t, h, "Host")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("X-Token", tok)
	h.ServeHTTP(rec, req)
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st["version"] != "v9.9.9" {
		t.Fatalf("/api/state version = %v, want v9.9.9", st["version"])
	}
}

func TestStaticAssetsAreNotCached(t *testing.T) {
	h := newTestApp(t, nil).Handler()
	for _, path := range []string{"/", "/index.html", "/app.js", "/style.css"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK && rec.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", path, cc)
		}
	}
}

func TestClassifyRunningLauncher(t *testing.T) {
	cases := []struct {
		name                               string
		gotRole, gotVersion, role, version string
		want                               probeKind
	}{
		{"same host", RoleHost, "v1.5.1", RoleHost, "v1.5.1", probeSame},
		{"same client dev", RoleClient, "dev", RoleClient, "dev", probeSame},
		{"different role", RoleHost, "v1.5.1", RoleClient, "v1.5.1", probeDifferent},
		{"different version", RoleClient, "v1.5.0", RoleClient, "v1.5.1", probeDifferent},
		{"older launcher without role or version", "", "", RoleClient, "v1.5.1", probeDifferent},
		{"role but no version", RoleHost, "", RoleHost, "v1.5.1", probeDifferent},
	}
	for _, c := range cases {
		if got := classifyRunning(c.gotRole, c.gotVersion, c.role, c.version).kind; got != c.want {
			t.Errorf("%s: kind = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestPortInUseMessage(t *testing.T) {
	msg := portInUseMessage(28080, classifyRunning(RoleHost, "v1.5.0", RoleClient, "v1.5.1"), RoleClient)
	if !strings.Contains(msg, "Another launcher (Host v1.5.0) is still running on port 28080.") ||
		!strings.Contains(msg, "open LAN Party Client again") {
		t.Fatalf("unexpected message: %q", msg)
	}
	msg = portInUseMessage(28080, classifyRunning("", "", RoleClient, "v1.5.1"), RoleClient)
	if !strings.Contains(msg, "Another launcher (an older version) is still running on port 28080.") {
		t.Fatalf("unexpected older-launcher message: %q", msg)
	}
}

// serveOnFreePort starts h on a loopback port and returns that port.
func serveOnFreePort(t *testing.T, h http.Handler) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return port
}

func TestProbeRunningLauncher(t *testing.T) {
	oldRole, oldVersion := role, version
	defer func() { role, version = oldRole, oldVersion }()
	role, version = RoleClient, "v1.5.1"

	same := serveOnFreePort(t, newTestAppWithRole(t, nil, RoleClient).Handler())
	version = "v1.5.1"
	if got := probeRunning(same); got.kind != probeSame {
		t.Errorf("same client launcher: kind = %d, want probeSame (%+v)", got.kind, got)
	}

	host := serveOnFreePort(t, newTestAppWithRole(t, nil, RoleHost).Handler())
	if got := probeRunning(host); got.kind != probeDifferent || got.role != RoleHost {
		t.Errorf("host on port: %+v, want probeDifferent with role host", got)
	}

	// A pre-v1.5.0 launcher answers /api/info without role or version.
	older := serveOnFreePort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/state" {
			http.Error(w, "not in lobby", http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]any{"native": true, "guide": ""})
	}))
	if got := probeRunning(older); got.kind != probeDifferent {
		t.Errorf("older launcher: %+v, want probeDifferent", got)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	closed, _ := strconv.Atoi(portStr)
	if got := probeRunning(closed); got.kind != probeUnreachable {
		t.Errorf("closed port: %+v, want probeUnreachable", got)
	}
}

func TestOneExeLauncher(t *testing.T) {
	// a one-exe launcher of the same version is "the same launcher", in any role
	for _, got := range []string{RoleAsk, RoleHost, RoleClient} {
		want := RoleAsk
		if got != RoleAsk {
			want = got
		}
		if k := classifyRunning(got, "v1.7.2", want, "v1.7.2").kind; k != probeSame {
			t.Fatalf("%s: kind %v", got, k)
		}
	}
	if k := classifyRunning(RoleAsk, "v1.7.1", RoleAsk, "v1.7.2").kind; k != probeDifferent {
		t.Fatal("another version counted as the same launcher")
	}

	choice := make(chan string, 1)
	h := chooserHandler("client", choice)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/choose", nil))
	if !strings.Contains(rec.Body.String(), `"last":"client"`) {
		t.Fatalf("last = %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "Join a party") {
		t.Fatal("no start screen")
	}
	if rec := postJSON(t, h, "/api/choose", "", `{"Role":"host"}`, "10.0.0.9:5000"); rec.Code == 200 {
		t.Fatal("another PC picked this PC's role")
	}
	if rec := postJSON(t, h, "/api/choose", "", `{"Role":"host"}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatalf("choose = %d %s", rec.Code, rec.Body.String())
	}
	if r := <-choice; r != RoleHost {
		t.Fatalf("chose %q", r)
	}
}
