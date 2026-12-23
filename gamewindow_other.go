//go:build !windows

package main

import "os"

func desktopResolution() (width, height int) { return 0, 0 }

func connectedPads() []int { return nil }

func manageGameWindows(ready <-chan *seatWindow, seats int, server string, stop <-chan struct{}) {
	<-stop
}

func closeGameWindow(pid int) {}

func linkFolder(src, dst string) error { return os.Symlink(src, dst) }

func isFolderLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}
