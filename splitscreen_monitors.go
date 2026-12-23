package main

import "strings"

// splitMonitorIDs decides which monitor each split-screen slot goes on.
// A slot's own choice (locals[i].Monitor) wins. Otherwise "per-monitor"
// assigns slot i to monitor i (cycling), and "single" puts everyone on the
// PC's chosen monitor. With no saved layout, per-monitor is used when 2+
// monitors are connected.
func splitMonitorIDs(locals []localPlayer, d Display, ms []Monitor) []string {
	layout := d.SplitLayout
	if layout == "" {
		layout = splitLayoutSingle
		if len(ms) > 1 {
			layout = splitLayoutPerMonitor
		}
	}
	base := findMonitor(ms, d.Monitor)
	out := make([]string, len(locals))
	for i, lp := range locals {
		switch {
		case lp.Monitor != "" && monitorKnown(ms, lp.Monitor):
			out[i] = findMonitor(ms, lp.Monitor).ID
		case layout == splitLayoutPerMonitor && len(ms) > 0:
			out[i] = ms[i%len(ms)].ID
		default:
			out[i] = base.ID
		}
	}
	return out
}

// splitRectsByMonitor computes each slot's window rectangle: slots sharing a
// monitor split it (1: full monitor, 2: side by side, 3-4: 2x2 grid).
func splitRectsByMonitor(ids []string, ms []Monitor) []ScreenRect {
	groups := map[string][]int{}
	for i, id := range ids {
		k := strings.ToLower(id)
		groups[k] = append(groups[k], i)
	}
	rects := make([]ScreenRect, len(ids))
	for k, slots := range groups {
		m := findMonitor(ms, k)
		// findMonitor falls back to primary for ""; ids are known otherwise.
		local := SplitLayout(m.Width, m.Height, len(slots))
		for j, slot := range slots {
			r := local[j]
			rects[slot] = ScreenRect{X: m.X + r.X, Y: m.Y + r.Y, W: r.W, H: r.H}
		}
	}
	return rects
}
