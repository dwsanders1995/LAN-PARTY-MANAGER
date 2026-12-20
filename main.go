package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

func appTitle() string {
	if role == RoleAsk {
		return "LAN Party Launcher"
	}
	if isHostRole(role) {
		return "LAN Party Host"
	}
	return "LAN Party Client"
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		fatal("Could not read launcher.json:\n" + err.Error())
	}
	unified = role == RoleAsk
	localURL := fmt.Sprintf("http://127.0.0.1:%d/", cfg.WebPort)

	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.WebPort))
	if err != nil {
		// Most likely a launcher is already running on this port.
		switch probe := probeRunning(cfg.WebPort); probe.kind {
		case probeSame:
			// Same launcher role and version: just show its lobby again.
			openWindow(localURL)
			return
		case probeDifferent:
			fatal(portInUseMessage(cfg.WebPort, probe, role))
			return
		}
		fatal(fmt.Sprintf("Could not open port %d for the lobby page:\n%v", cfg.WebPort, err))
	}

	handler := &swapHandler{}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		// No WriteTimeout: large LAN game-file downloads can stream for minutes.
	}
	go srv.Serve(ln)

	quit := make(chan struct{}, 1)
	// The launcher runs until its window is closed, or the player presses Leave.
	watchWindow := func() bool {
		window := openWindow(localURL)
		if window == nil {
			return false
		}
		opened := time.Now()
		go func() {
			window.Wait()
			// An instant exit means the browser handed the window to a copy
			// already running; then the player quits with the Leave button.
			if time.Since(opened) > 5*time.Second {
				quit <- struct{}{}
			}
		}()
		return true
	}
	windowOpen := false
	if role == RoleAsk {
		// one exe for everyone: ask whether this PC hosts or joins
		choice := make(chan string, 1)
		handler.set(chooserHandler(cfg.LastRole, choice))
		windowOpen = watchWindow()
		select {
		case role = <-choice:
		case <-quit:
			os.Exit(0)
		}
		cfg.LastRole = role
		saveConfig(cfg)
	}
	if !isHostRole(role) {
		for i := range cfg.Games {
			cfg.Games[i].Dir = defaultGameDir(cfg.Games[i].ID)
		}
	}

	lobby, err := NewLobby(cfg.PlayerName, cfg.LobbyPort)
	if err != nil {
		fatal(err.Error())
	}
	app := NewApp(cfg, lobby, cfg.WebPort)
	if app.isHost() {
		app.boardFile = boardPath()
		app.board = loadBoard(app.boardFile)
		sortBoard(app.board)
	}
	app.onQuit = func() { quit <- struct{}{} }
	handler.set(app.Handler())

	if app.isHost() {
		for _, err := range EnsureGameFolders(cfg.Games) {
			app.addChat("* Could not set up the games folder: " + err.Error())
		}
		go app.ImportSteamData()
		go app.ServeArena()
		go app.WatchPublicIP()
		go app.WatchMusic()
	} else {
		app.StartSync()
	}
	go app.WatchGames()

	lobby.Start()
	go func() {
		for range time.Tick(5 * time.Second) {
			app.Reap()
		}
	}()

	if !windowOpen {
		watchWindow()
	}
	<-quit
	app.StopSync()
	lobby.Close()
	time.Sleep(200 * time.Millisecond) // let the goodbye packet go out
	os.Exit(0)
}

type probeKind int

const (
	probeUnreachable probeKind = iota // nothing answered HTTP on the port
	probeSame                         // a launcher with the same role and version
	probeDifferent                    // another launcher: different role/version, or older than v1.5.0
)

type runningLauncher struct {
	kind    probeKind
	role    string
	version string
}

// probeRunning asks whatever holds the lobby port for its role and version.
func probeRunning(port int) runningLauncher {
	client := &http.Client{Timeout: 2 * time.Second}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	// /api/state needs a lobby session token, so an unauthenticated probe gets
	// 401 there; /api/info is public and reports the same role and version.
	gotRole, gotVersion, answered := "", "", false
	for _, path := range []string{"/api/state", "/api/info"} {
		resp, err := client.Get(base + path)
		if err != nil {
			if !answered {
				return runningLauncher{kind: probeUnreachable}
			}
			break
		}
		answered = true
		var info struct {
			Role    string `json:"role"`
			Version string `json:"version"`
		}
		err = json.NewDecoder(resp.Body).Decode(&info)
		resp.Body.Close()
		if err == nil && (info.Role != "" || info.Version != "") {
			gotRole, gotVersion = info.Role, info.Version
			break
		}
	}
	want := role
	if role == RoleAsk && (gotRole == RoleHost || gotRole == RoleClient || gotRole == RoleAsk) {
		want = gotRole // the one-exe launcher: whichever role it's in, it's this launcher
	}
	return classifyRunning(gotRole, gotVersion, want, version)
}

// classifyRunning decides whether a launcher already on the port is this same
// launcher. Launchers older than v1.5.0 report no role or version.
func classifyRunning(gotRole, gotVersion, wantRole, wantVersion string) runningLauncher {
	r := runningLauncher{kind: probeDifferent, role: gotRole, version: gotVersion}
	if gotRole == RoleAsk && wantRole == RoleAsk && gotVersion != "" && gotVersion == wantVersion {
		r.kind = probeSame
	}
	if (gotRole == RoleHost || gotRole == RoleClient) && gotVersion != "" &&
		gotRole == normalizeRole(wantRole) && gotVersion == wantVersion {
		r.kind = probeSame
	}
	return r
}

func roleLabel(r string) string {
	if r == RoleClient {
		return "Client"
	}
	return "Host"
}

// portInUseMessage explains that a different launcher is holding the lobby port.
func portInUseMessage(port int, running runningLauncher, wantRole string) string {
	var who string
	switch {
	case running.role != RoleHost && running.role != RoleClient:
		who = "an older version"
	case running.version == "":
		who = roleLabel(running.role) + " / older version"
	default:
		who = roleLabel(running.role) + " " + running.version
	}
	again := "LAN Party " + roleLabel(normalizeRole(wantRole))
	if wantRole == RoleAsk {
		again = "the LAN Party launcher"
	}
	return fmt.Sprintf("Another launcher (%s) is still running on port %d.\n\nClick Leave in that window (or end it in Task Manager), then open %s again.",
		who, port, again)
}

// swapHandler serves the start screen until the player picks a role, then
// the lobby.
type swapHandler struct {
	mu sync.RWMutex
	h  http.Handler
}

func (s *swapHandler) set(h http.Handler) {
	s.mu.Lock()
	s.h = h
	s.mu.Unlock()
}

func (s *swapHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	h := s.h
	s.mu.RUnlock()
	if h == nil {
		http.Error(w, "starting", http.StatusServiceUnavailable)
		return
	}
	h.ServeHTTP(w, r)
}

// chooserHandler is the start screen of the one-exe launcher: Host a party
// or Join a party. last is the previous choice, picked for the player.
func chooserHandler(last string, choice chan<- string) http.Handler {
	static, _ := fs.Sub(webFiles, "web")
	files := http.FileServer(http.FS(static))
	var once sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		page, err := fs.ReadFile(static, "choose.html")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"role": RoleAsk, "version": version})
	})
	mux.HandleFunc("GET /api/choose", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"last": normalizeLast(last), "version": version})
	})
	mux.HandleFunc("POST /api/choose", func(w http.ResponseWriter, r *http.Request) {
		if !isLoopback(r) {
			http.Error(w, "only this PC picks", http.StatusForbidden)
			return
		}
		var req struct{ Role string }
		if err := readJSON(r, &req); err != nil || (req.Role != RoleHost && req.Role != RoleClient) {
			apiError(w, "Pick Host or Join.")
			return
		}
		once.Do(func() { choice <- req.Role })
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.Handle("GET /", files)
	return mux
}

func normalizeLast(r string) string {
	if r == RoleClient {
		return RoleClient
	}
	if r == RoleHost {
		return RoleHost
	}
	return ""
}
