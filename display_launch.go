package main

import (
	"os/exec"
	"strconv"
	"strings"
)

func (g *Game) isCoD() bool {
	return g != nil && (strings.EqualFold(g.ID, "cod2") || strings.EqualFold(g.ID, "cod4"))
}

func hasArg(args []string, flag string) bool {
	for _, a := range args {
		if strings.EqualFold(a, flag) {
			return true
		}
	}
	return false
}

// withHaloWindow adds -window (Halo's windowed switch) unless already present.
func withHaloWindow(args []string) []string {
	if hasArg(args, "-window") || hasArg(args, "/window") {
		return args
	}
	return append(append([]string(nil), args...), "-window")
}

// withCoDWindowed sets +set r_fullscreen 0, replacing an existing value.
func withCoDWindowed(args []string) []string {
	out := make([]string, 0, len(args)+3)
	done := false
	for i := 0; i < len(args); i++ {
		if i+2 < len(args) && args[i] == "+set" && strings.EqualFold(args[i+1], "r_fullscreen") {
			if !done {
				out = append(out, "+set", "r_fullscreen", "0")
				done = true
			}
			i += 2
			continue
		}
		out = append(out, args[i])
	}
	if !done {
		out = append(out, "+set", "r_fullscreen", "0")
	}
	return out
}

// hasAdapter reports whether args already pick a Halo display adapter.
func hasAdapter(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if low == "-adapter" || low == "/adapter" || strings.HasPrefix(low, "-adapter=") ||
			strings.HasPrefix(low, "-adapter:") || strings.HasPrefix(low, "/adapter=") || strings.HasPrefix(low, "/adapter:") {
			return true
		}
	}
	return false
}

// withHaloAdapter adds -adapter <n> so Halo runs fullscreen on monitor m,
// unless args already choose an adapter. Halo's adapter numbers are
// Direct3D's, which start at 0 for the primary adapter, while the launcher
// numbers monitors from 1 (primary first), so n is m.Index - 1.
func withHaloAdapter(args []string, m Monitor) []string {
	if hasAdapter(args) {
		return args
	}
	n := m.Index - 1
	if n < 0 {
		n = 0
	}
	return append(append([]string(nil), args...), "-adapter", strconv.Itoa(n))
}

// applyDisplayArgs adjusts a single-instance game's launch arguments for this
// PC's display mode.
//
// Halo ignores -vidmode when -window is also given, so Halo only gets -window
// in windowed mode. In borderless and fullscreen modes it runs fullscreen at
// -vidmode, on the chosen monitor through -adapter.
func (g *Game) applyDisplayArgs(args []string) []string {
	d := currentDisplay()
	if g.isHalo() {
		if d.Mode == displayModeWindowed {
			return withHaloWindow(args)
		}
		m := targetMonitor()
		if d.Monitor != "" || !m.Primary {
			return withHaloAdapter(args, m)
		}
		return args
	}
	if d.Mode == displayModeFullscreen {
		return args
	}
	switch {
	case g.isCoD():
		return withCoDWindowed(args)
	}
	return args
}

// placementFor returns how to place a single-instance game's window for this
// PC's display settings, and whether to place it at all.
func (g *Game) placementFor() (ScreenRect, bool, bool) {
	d := currentDisplay()
	ms := listMonitors()
	m := findMonitor(ms, d.Monitor)
	nonPrimary := d.Monitor != "" && !m.Primary
	switch {
	case g.isHalo():
		// Outside windowed mode Halo runs fullscreen (-vidmode/-adapter); leave it alone.
		if d.Mode != displayModeWindowed {
			return ScreenRect{}, false, false
		}
		return m.rect(), false, true
	case g.isCoD():
		if d.Mode == displayModeFullscreen {
			return ScreenRect{}, false, false
		}
		return m.rect(), d.Mode == displayModeBorderless, true
	case g.isTFC(), g.isQuake3():
		// TFC already runs borderless; place it on the chosen monitor.
		if nonPrimary || d.Mode == displayModeBorderless {
			return m.rect(), g.isTFC() || d.Mode == displayModeBorderless, true
		}
	}
	return ScreenRect{}, false, false
}

// placeGameWindow moves (and in borderless mode, un-decorates) a started
// game's main window onto the target monitor.
func (g *Game) placeGameWindow(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if rect, borderless, ok := g.placementFor(); ok {
		go placeProcessWindow(cmd.Process.Pid, rect, borderless, nil)
	}
}

// placeBrowserGameWindow places Overcharge's browser window on the target monitor.
func placeBrowserGameWindow(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	d := currentDisplay()
	m := findMonitor(listMonitors(), d.Monitor)
	nonPrimary := d.Monitor != "" && !m.Primary
	if nonPrimary || d.Mode == displayModeBorderless {
		go placeProcessWindow(cmd.Process.Pid, m.rect(), false, nil)
	}
}
