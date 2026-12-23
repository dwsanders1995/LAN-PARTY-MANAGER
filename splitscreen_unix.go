//go:build !windows

package main

func primaryScreenSize() (int, int) {
	return 1920, 1080
}

func tileProcessWindow(pid int, rect ScreenRect, stop <-chan struct{}) {
	// Window tiling is only needed on Windows.
}
