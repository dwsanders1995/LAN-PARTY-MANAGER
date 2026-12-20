package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

func appTitle() string {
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
	if !isHostRole(role) {
		for i := range cfg.Games {
			cfg.Games[i].Dir = defaultGameDir(cfg.Games[i].ID)
		}
	}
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
	quit := make(chan struct{}, 1)
	app.onQuit = func() { quit <- struct{}{} }

	srv := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		// No WriteTimeout: large LAN game-file downloads can stream for minutes.
	}
	go srv.Serve(ln)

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

	// The launcher runs until its window is closed, or the player presses Leave.
	if window := openWindow(localURL); window != nil {
		opened := time.Now()
		go func() {
			window.Wait()
			// An instant exit means the browser handed the window to a copy
			// already running; then the player quits with the Leave button.
			if time.Since(opened) > 5*time.Second {
				quit <- struct{}{}
			}
		}()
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
	return classifyRunning(gotRole, gotVersion, role, version)
}

// classifyRunning decides whether a launcher already on the port is this same
// launcher. Launchers older than v1.5.0 report no role or version.
func classifyRunning(gotRole, gotVersion, wantRole, wantVersion string) runningLauncher {
	r := runningLauncher{kind: probeDifferent, role: gotRole, version: gotVersion}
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
	return fmt.Sprintf("Another launcher (%s) is still running on port %d.\n\nClick Leave in that window (or end it in Task Manager), then open LAN Party %s again.",
		who, port, roleLabel(normalizeRole(wantRole)))
}
