package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

// openWindow shows the lobby in a chromeless Edge (or Chrome) app window.
// It returns that window's process, or nil when it fell back to the default
// browser and can't tell when the window closes.
func openWindow(url string) *exec.Cmd {
	profileName := "LANPartyHost-window"
	if unified {
		profileName = "LANParty-window"
	} else if !isHostRole(role) {
		profileName = "LANPartyClient-window"
	}
	profile := filepath.Join(os.TempDir(), profileName)
	for _, browser := range browserPaths() {
		if _, err := os.Stat(browser); err != nil {
			continue
		}
		cmd := exec.Command(browser, "--app="+url, "--user-data-dir="+profile,
			"--window-size=980,680", "--no-first-run", "--no-default-browser-check",
			// players hear the host's music as soon as the lobby opens
			"--autoplay-policy=no-user-gesture-required",
			// keep the lobby checking in while a game is fullscreen on top of it
			"--disable-background-timer-throttling", "--disable-renderer-backgrounding",
			"--disable-backgrounding-occluded-windows")
		if cmd.Start() == nil {
			return cmd
		}
	}
	exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	return nil
}

// openGameWindow opens a browser game in its own fullscreen Edge (or Chrome)
// app window. It uses a separate browser profile from the lobby window, so
// the window gets its own process and closing it ends the game. It returns
// nil when it fell back to the default browser.
func openGameWindow(url string) *exec.Cmd {
	profile := filepath.Join(os.TempDir(), "LANPartyLauncher-game")
	for _, browser := range browserPaths() {
		if _, err := os.Stat(browser); err != nil {
			continue
		}
		cmd := exec.Command(browser, "--app="+url, "--user-data-dir="+profile,
			"--start-fullscreen", "--no-first-run", "--no-default-browser-check",
			"--autoplay-policy=no-user-gesture-required",
			"--disable-background-timer-throttling", "--disable-renderer-backgrounding",
			"--disable-backgrounding-occluded-windows")
		if cmd.Start() == nil {
			return cmd
		}
	}
	exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	return nil
}

func browserPaths() []string {
	return []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("LocalAppData"), `Google\Chrome\Application\chrome.exe`),
	}
}

func fatal(msg string) {
	title, _ := syscall.UTF16PtrFromString(appTitle())
	text, _ := syscall.UTF16PtrFromString(msg)
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0,
		uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
	os.Exit(1)
}
