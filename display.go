package main

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// Display is this PC's global resolution and refresh rate, saved in
// launcher.json (display_width, display_height, display_refresh). Any game's
// arguments can use it through {width}, {height}, {refresh} and {fps} (an
// alias of {refresh}); Halo starts with -vidmode {width},{height},{refresh}.
type Display struct {
	Width   int `json:"width"`
	Height  int `json:"height"`
	Refresh int `json:"refresh"`
	// Monitor is the target monitor's device id ("" = primary).
	Monitor string `json:"monitor"`
	// Mode is "borderless" (default), "windowed" or "fullscreen".
	Mode string `json:"mode"`
	// SplitLayout is "per-monitor" (one monitor per split-screen player) or
	// "single" (split on one monitor). "" picks per-monitor when 2+ monitors exist.
	SplitLayout string `json:"splitLayout"`
}

const (
	displayMinWidth, displayMaxWidth     = 640, 7680
	displayMinHeight, displayMaxHeight   = 480, 4320
	displayMinRefresh, displayMaxRefresh = 30, 360
)

func defaultDisplay() Display {
	return Display{Width: 1920, Height: 1080, Refresh: 60, Mode: displayModeBorderless}
}

const (
	displayModeBorderless = "borderless"
	displayModeWindowed   = "windowed"
	displayModeFullscreen = "fullscreen"

	splitLayoutPerMonitor = "per-monitor"
	splitLayoutSingle     = "single"
)

func validDisplayMode(m string) bool {
	return m == displayModeBorderless || m == displayModeWindowed || m == displayModeFullscreen
}

// validate checks the bounds. A zero field means "unset" and is valid.
func (d Display) validate() error {
	if d.Width != 0 && (d.Width < displayMinWidth || d.Width > displayMaxWidth) {
		return fmt.Errorf("Resolution width must be between %d and %d.", displayMinWidth, displayMaxWidth)
	}
	if d.Height != 0 && (d.Height < displayMinHeight || d.Height > displayMaxHeight) {
		return fmt.Errorf("Resolution height must be between %d and %d.", displayMinHeight, displayMaxHeight)
	}
	if d.Refresh != 0 && (d.Refresh < displayMinRefresh || d.Refresh > displayMaxRefresh) {
		return fmt.Errorf("Refresh rate must be between %d and %d Hz.", displayMinRefresh, displayMaxRefresh)
	}
	return nil
}

// effective fills unset or out-of-range fields with the defaults (1920x1080 at 60 Hz).
func (d Display) effective() Display {
	def := defaultDisplay()
	if d.Width < displayMinWidth || d.Width > displayMaxWidth {
		d.Width = def.Width
	}
	if d.Height < displayMinHeight || d.Height > displayMaxHeight {
		d.Height = def.Height
	}
	if d.Refresh < displayMinRefresh || d.Refresh > displayMaxRefresh {
		d.Refresh = def.Refresh
	}
	d.Mode = strings.ToLower(strings.TrimSpace(d.Mode))
	if !validDisplayMode(d.Mode) {
		d.Mode = displayModeBorderless
	}
	if d.SplitLayout != splitLayoutPerMonitor && d.SplitLayout != splitLayoutSingle {
		d.SplitLayout = ""
	}
	return d
}

var (
	displayMu      sync.RWMutex
	displayCurrent = defaultDisplay()
)

// display returns this PC's saved display settings, defaults filled in.
func (c Config) display() Display {
	return Display{Width: c.DisplayWidth, Height: c.DisplayHeight, Refresh: c.DisplayRefresh,
		Monitor: c.DisplayMonitor, Mode: c.DisplayMode, SplitLayout: c.SplitLayout}.effective()
}

// applyDisplay makes the saved display settings the ones argument expansion uses.
func (c Config) applyDisplay() { setDisplay(c.display()) }

// setDisplay records this PC's display settings for argument expansion.
func setDisplay(d Display) {
	displayMu.Lock()
	displayCurrent = d.effective()
	displayMu.Unlock()
}

// targetMonitor is the monitor this PC's display settings point at.
func targetMonitor() Monitor {
	return findMonitor(listMonitors(), currentDisplay().Monitor)
}

func currentDisplay() Display {
	displayMu.RLock()
	defer displayMu.RUnlock()
	return displayCurrent
}

// expandDisplay fills {width}, {height}, {refresh} and {fps} in one argument.
func expandDisplay(a string) string {
	if !strings.Contains(a, "{") {
		return a
	}
	d := currentDisplay()
	w, h, r := strconv.Itoa(d.Width), strconv.Itoa(d.Height), strconv.Itoa(d.Refresh)
	a = strings.ReplaceAll(a, "{width}", w)
	a = strings.ReplaceAll(a, "{height}", h)
	a = strings.ReplaceAll(a, "{refresh}", r)
	return strings.ReplaceAll(a, "{fps}", r)
}

// haloVidModeArgs are the arguments Halo gets for this PC's display settings.
var haloVidModeArgs = []string{"-vidmode", "{width},{height},{refresh}"}

// hasVidMode reports whether args already set -vidmode in any form.
func hasVidMode(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if low == "-vidmode" || low == "/vidmode" || strings.HasPrefix(low, "-vidmode=") ||
			strings.HasPrefix(low, "-vidmode:") || strings.HasPrefix(low, "/vidmode=") || strings.HasPrefix(low, "/vidmode:") {
			return true
		}
	}
	return false
}

// withHaloVidModeDefault appends -vidmode {width},{height},{refresh} unless
// args already contain a -vidmode of their own (which is kept as customized).
func withHaloVidModeDefault(args []string) []string {
	if hasVidMode(args) {
		return args
	}
	return append(append([]string(nil), args...), haloVidModeArgs...)
}
