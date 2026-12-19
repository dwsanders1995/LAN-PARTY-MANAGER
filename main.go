package main

import (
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
		// Most likely the launcher is already running: just show its lobby again.
		if resp, herr := http.Get(localURL); herr == nil {
			resp.Body.Close()
			openWindow(localURL)
			return
		}
		fatal(fmt.Sprintf("Could not open port %d for the lobby page:\n%v", cfg.WebPort, err))
	}

	lobby, err := NewLobby(cfg.PlayerName, cfg.LobbyPort)
	if err != nil {
		fatal(err.Error())
	}
	app := NewApp(cfg, lobby, cfg.WebPort)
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
	} else {
		app.StartSync()
	}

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
