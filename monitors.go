package main

import (
	"fmt"
	"sort"
	"strings"
)

// Monitor is one connected display.
type Monitor struct {
	ID      string `json:"id"`    // device name, e.g. \\.\DISPLAY1
	Index   int    `json:"index"` // 1-based, in sorted order (primary first)
	Name    string `json:"name"`  // label shown in the lobby
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Refresh int    `json:"refresh"`
	Primary bool   `json:"primary"`
	// Adapter is this monitor's 0-based Direct3D 9 adapter index, or nil when
	// it isn't known (Direct3D 9 unavailable, or not Windows).
	Adapter *int `json:"-"`
}

// d3dAdapter is the 0-based adapter number Direct3D 9 games (Halo's -adapter)
// use for this monitor. When Direct3D didn't report it, it falls back to the
// launcher's own order, which counts from 1 with the primary monitor first.
func (m Monitor) d3dAdapter() int {
	if m.Adapter != nil && *m.Adapter >= 0 {
		return *m.Adapter
	}
	return max(0, m.Index-1)
}

func (m Monitor) rect() ScreenRect { return ScreenRect{X: m.X, Y: m.Y, W: m.Width, H: m.Height} }

// sortMonitors puts the primary monitor first, then the others left to right
// (top to bottom on ties), numbers them and builds their labels.
func sortMonitors(ms []Monitor) []Monitor {
	out := append([]Monitor(nil), ms...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].X != out[j].X {
			return out[i].X < out[j].X
		}
		if out[i].Y != out[j].Y {
			return out[i].Y < out[j].Y
		}
		return out[i].ID < out[j].ID
	})
	for i := range out {
		if out[i].Refresh <= 1 {
			out[i].Refresh = 60
		}
		out[i].Index = i + 1
		label := fmt.Sprintf("Monitor %d — %d×%d @ %d Hz", i+1, out[i].Width, out[i].Height, out[i].Refresh)
		if out[i].Primary {
			label += " (Primary)"
		}
		out[i].Name = label
	}
	return out
}

// listMonitors returns the connected monitors, primary first. Tests may override it.
var listMonitors = enumerateMonitors

// findMonitor returns the monitor with device id (case-insensitive), or the
// primary monitor when id is empty or unknown.
func findMonitor(ms []Monitor, id string) Monitor {
	if id != "" {
		for _, m := range ms {
			if strings.EqualFold(m.ID, id) {
				return m
			}
		}
	}
	for _, m := range ms {
		if m.Primary {
			return m
		}
	}
	if len(ms) > 0 {
		return ms[0]
	}
	w, h := primaryScreenSize()
	return Monitor{Index: 1, Width: w, Height: h, Refresh: 60, Primary: true}
}

func monitorKnown(ms []Monitor, id string) bool {
	for _, m := range ms {
		if strings.EqualFold(m.ID, id) {
			return true
		}
	}
	return false
}
