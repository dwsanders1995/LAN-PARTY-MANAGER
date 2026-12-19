//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// openWindow opens the lobby in the default browser.
func openWindow(url string) *exec.Cmd {
	if os.Getenv("LAUNCHER_NO_WINDOW") != "" {
		fmt.Println("Lobby:", url)
		return nil
	}
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	exec.Command(opener, url).Start()
	return nil
}

// openGameWindow opens a browser game in the default browser.
func openGameWindow(url string) *exec.Cmd {
	openWindow(url)
	return nil
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
