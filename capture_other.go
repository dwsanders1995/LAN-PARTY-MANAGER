//go:build !windows

package main

import "errors"

func captureSupported() bool { return false }

// startCapture is only on Windows, where the host's Spotify runs.
func startCapture(emit func([]byte) bool) error {
	return errors.New("streaming the music works when the host runs the launcher on Windows")
}
