//go:build !windows

package main

// enumerateMonitors is a fallback for non-Windows builds and tests: one
// primary 1920x1080 monitor at 60 Hz.
func enumerateMonitors() []Monitor {
	return sortMonitors([]Monitor{{ID: `\\.\DISPLAY1`, Width: 1920, Height: 1080, Refresh: 60, Primary: true}})
}
