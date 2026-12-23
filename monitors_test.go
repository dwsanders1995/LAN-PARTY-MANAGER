package main

import (
	"reflect"
	"strings"
	"testing"
)

func testMonitors() []Monitor {
	return sortMonitors([]Monitor{
		{ID: `\\.\DISPLAY2`, X: -1920, Y: 0, Width: 1920, Height: 1080, Refresh: 60},
		{ID: `\\.\DISPLAY1`, X: 0, Y: 0, Width: 2560, Height: 1440, Refresh: 144, Primary: true},
		{ID: `\\.\DISPLAY3`, X: 2560, Y: 0, Width: 1920, Height: 1080, Refresh: 0},
	})
}

func withMonitors(t *testing.T, ms []Monitor) {
	t.Helper()
	old := listMonitors
	listMonitors = func() []Monitor { return ms }
	t.Cleanup(func() { listMonitors = old })
}

func withDisplay(t *testing.T, d Display) {
	t.Helper()
	old := currentDisplay()
	setDisplay(d)
	t.Cleanup(func() { setDisplay(old) })
}

func TestMonitorSortAndLabels(t *testing.T) {
	ms := testMonitors()
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	if !reflect.DeepEqual(ids, []string{`\\.\DISPLAY1`, `\\.\DISPLAY2`, `\\.\DISPLAY3`}) {
		t.Fatalf("order = %v, want primary first then left to right", ids)
	}
	if ms[0].Index != 1 || ms[1].Index != 2 || ms[2].Index != 3 {
		t.Errorf("indexes = %d %d %d", ms[0].Index, ms[1].Index, ms[2].Index)
	}
	if ms[0].Name != "Monitor 1 — 2560×1440 @ 144 Hz (Primary)" {
		t.Errorf("primary label = %q", ms[0].Name)
	}
	if ms[2].Refresh != 60 || !strings.Contains(ms[2].Name, "@ 60 Hz") {
		t.Errorf("refresh 0 should default to 60: %+v", ms[2])
	}

	if m := findMonitor(ms, ""); m.ID != `\\.\DISPLAY1` {
		t.Errorf("empty id = %s, want primary", m.ID)
	}
	if m := findMonitor(ms, `\\.\display2`); m.X != -1920 {
		t.Errorf("case-insensitive lookup failed: %+v", m)
	}
	if m := findMonitor(ms, `\\.\DISPLAY9`); !m.Primary {
		t.Errorf("unknown id should fall back to primary: %+v", m)
	}
	if got := enumerateMonitors(); len(got) == 0 {
		t.Error("enumerateMonitors returned nothing")
	}
}

func gameByID(t *testing.T, id string) *Game {
	t.Helper()
	for _, g := range defaultConfig().Games {
		if g.ID == id {
			return &g
		}
	}
	t.Fatalf("no game %s", id)
	return nil
}

func TestDisplayModeArgInjection(t *testing.T) {
	withMonitors(t, testMonitors())
	halo := gameByID(t, "halo")
	cod2 := gameByID(t, "cod2")
	cod4 := gameByID(t, "cod4")

	// Halo ignores -vidmode together with -window: only windowed mode adds -window.
	for _, mode := range []string{"borderless", "fullscreen"} {
		withDisplay(t, Display{Mode: mode})
		got := halo.applyDisplayArgs(halo.expandFor(halo.HostArgs, "Bob", "127.0.0.1"))
		if !reflect.DeepEqual(got, []string{"-vidmode", "1920,1080,60"}) {
			t.Errorf("%s: halo args = %v, want -vidmode only", mode, got)
		}
		if _, _, ok := halo.placementFor(); ok {
			t.Errorf("%s: fullscreen Halo should not be moved or un-decorated", mode)
		}
	}
	for _, mode := range []string{"borderless", "windowed"} {
		withDisplay(t, Display{Mode: mode})
		for _, g := range []*Game{cod2, cod4} {
			got := g.applyDisplayArgs(g.expandFor(g.JoinArgs, "Bob", "10.0.0.1"))
			if strings.Count(strings.Join(got, " "), "r_fullscreen") != 1 || !strings.HasSuffix(strings.Join(got, " "), "+set r_fullscreen 0") {
				t.Errorf("%s %s: args = %v", mode, g.ID, got)
			}
		}
		replaced := withCoDWindowed([]string{"+set", "r_fullscreen", "1", "+map", "mp_crash"})
		if !reflect.DeepEqual(replaced, []string{"+set", "r_fullscreen", "0", "+map", "mp_crash"}) {
			t.Errorf("existing r_fullscreen not replaced: %v", replaced)
		}
	}

	withDisplay(t, Display{Mode: "windowed"})
	got := halo.applyDisplayArgs(halo.expandFor(halo.HostArgs, "Bob", "127.0.0.1"))
	if !reflect.DeepEqual(got, []string{"-vidmode", "1920,1080,60", "-window"}) {
		t.Errorf("windowed: halo args = %v", got)
	}
	if again := withHaloWindow(got); len(again) != len(got) {
		t.Errorf("windowed: -window duplicated: %v", again)
	}
	if hasAdapter(got) {
		t.Errorf("windowed: halo got -adapter: %v", got)
	}

	// A chosen non-primary monitor: -adapter with Direct3D's 0-based number.
	for _, tc := range []struct {
		mode, monitor, want string
	}{
		{"borderless", `\\.\DISPLAY2`, "1"},
		{"fullscreen", `\\.\DISPLAY3`, "2"},
		{"borderless", `\\.\DISPLAY1`, "0"}, // primary picked explicitly
	} {
		withDisplay(t, Display{Mode: tc.mode, Monitor: tc.monitor})
		got := halo.applyDisplayArgs([]string{"-vidmode", "1920,1080,60"})
		if !reflect.DeepEqual(got, []string{"-vidmode", "1920,1080,60", "-adapter", tc.want}) {
			t.Errorf("%s on %s: halo args = %v, want -adapter %s", tc.mode, tc.monitor, got, tc.want)
		}
	}
	withDisplay(t, Display{Mode: "borderless", Monitor: `\\.\DISPLAY2`})
	if got := halo.applyDisplayArgs([]string{"-adapter", "0"}); !reflect.DeepEqual(got, []string{"-adapter", "0"}) {
		t.Errorf("custom -adapter changed: %v", got)
	}
	withDisplay(t, Display{Mode: "windowed", Monitor: `\\.\DISPLAY2`})
	if got := halo.applyDisplayArgs([]string{"-vidmode", "1920,1080,60"}); hasAdapter(got) || !hasArg(got, "-window") {
		t.Errorf("windowed halo on second monitor = %v", got)
	}
	if _, borderless, ok := halo.placementFor(); !ok || borderless {
		t.Errorf("windowed halo should be moved but keep its borders: %v %v", ok, borderless)
	}
	withDisplay(t, Display{Mode: "fullscreen"})
	if got := cod2.applyDisplayArgs(cod2.HostArgs); strings.Contains(strings.Join(got, " "), "r_fullscreen") {
		t.Errorf("fullscreen cod2 changed: %v", got)
	}
	if _, _, ok := halo.placementFor(); ok {
		t.Error("fullscreen halo should not be placed")
	}

	// Borderless CoD 2 on the left monitor: placed on its bounds without borders.
	withDisplay(t, Display{Mode: "borderless", Monitor: `\\.\DISPLAY2`})
	rect, borderless, ok := cod2.placementFor()
	if !ok || !borderless || rect != (ScreenRect{X: -1920, Y: 0, W: 1920, H: 1080}) {
		t.Errorf("cod2 placement = %+v %v %v", rect, borderless, ok)
	}
	withDisplay(t, Display{Mode: "windowed", Monitor: `\\.\DISPLAY2`})
	if _, borderless, ok := cod4.placementFor(); !ok || borderless {
		t.Errorf("windowed cod4 should be moved but keep borders: %v %v", ok, borderless)
	}
}

func TestDisplaySettingsPersistenceAndEndpointFields(t *testing.T) {
	withMonitors(t, testMonitors())
	old := currentDisplay()
	t.Cleanup(func() { setDisplay(old) })
	path := t.TempDir() + "/launcher.json"
	cfg, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DisplayMonitor, cfg.DisplayMode, cfg.SplitLayout = `\\.\DISPLAY3`, "windowed", "single"
	cfg.DisplayWidth, cfg.DisplayHeight, cfg.DisplayRefresh = 1600, 900, 75
	if err := saveConfigTo(path, cfg); err != nil {
		t.Fatal(err)
	}
	cfg2, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	d := cfg2.display()
	if d.Monitor != `\\.\DISPLAY3` || d.Mode != "windowed" || d.SplitLayout != "single" || !sameRes(d, 1600, 900, 75) {
		t.Errorf("reloaded display = %+v", d)
	}
	if currentDisplay().Mode != "windowed" {
		t.Errorf("currentDisplay mode = %q", currentDisplay().Mode)
	}
	cfg2.DisplayMode = "weird"
	if cfg2.display().Mode != "borderless" {
		t.Error("invalid mode should fall back to borderless")
	}

	app := newTestApp(t, defaultConfig().Games)
	h := app.Handler()
	tok := joinNative(t, h, "Host")
	st := getState(t, h, tok)
	mons, _ := st["monitors"].([]any)
	if len(mons) != 3 {
		t.Fatalf("state monitors = %v", st["monitors"])
	}
	rec := postJSON(t, h, "/api/display", tok, `{"monitor":"\\\\.\\DISPLAY2","mode":"fullscreen","splitLayout":"per-monitor"}`, "127.0.0.1:5000")
	if rec.Code != 200 {
		t.Fatalf("POST display = %d %s", rec.Code, rec.Body.String())
	}
	if c := currentDisplay(); c.Monitor != `\\.\DISPLAY2` || c.Mode != "fullscreen" || c.SplitLayout != "per-monitor" || !sameRes(c, 1920, 1080, 60) {
		t.Errorf("after partial save: %+v", c)
	}
	for _, bad := range []string{`{"mode":"tiny"}`, `{"splitLayout":"diagonal"}`} {
		if rec := postJSON(t, h, "/api/display", tok, bad, "127.0.0.1:5000"); rec.Code == 200 {
			t.Errorf("%s accepted", bad)
		}
	}
}

func lp(n int) []localPlayer {
	out := make([]localPlayer, n)
	for i := range out {
		out[i] = localPlayer{Name: "P"}
	}
	return out
}

func TestSplitScreenPerMonitorGeometry(t *testing.T) {
	ms := testMonitors() // primary 2560x1440 at (0,0); DISPLAY2 1920x1080 at (-1920,0); DISPLAY3 1920x1080 at (2560,0)

	// One monitor per player, 2 players on 3 monitors.
	rects := splitRectsByMonitor(splitMonitorIDs(lp(2), Display{SplitLayout: "per-monitor"}, ms), ms)
	want := []ScreenRect{{0, 0, 2560, 1440}, {-1920, 0, 1920, 1080}}
	if !reflect.DeepEqual(rects, want) {
		t.Errorf("per-monitor 2 players = %+v, want %+v", rects, want)
	}

	// Default with 2+ monitors is one monitor per player.
	ids := splitMonitorIDs(lp(3), Display{}, ms)
	if !reflect.DeepEqual(ids, []string{`\\.\DISPLAY1`, `\\.\DISPLAY2`, `\\.\DISPLAY3`}) {
		t.Errorf("default ids = %v", ids)
	}

	// 4 players across 2 monitors: cycle, so each monitor gets 2 side-by-side.
	two := ms[:2]
	rects = splitRectsByMonitor(splitMonitorIDs(lp(4), Display{SplitLayout: "per-monitor"}, two), two)
	want = []ScreenRect{{0, 0, 1280, 1440}, {-1920, 0, 960, 1080}, {1280, 0, 1280, 1440}, {-960, 0, 960, 1080}}
	if !reflect.DeepEqual(rects, want) {
		t.Errorf("4 players across 2 monitors = %+v, want %+v", rects, want)
	}

	// 3 players across 2 monitors: primary gets 2 (side by side), the other gets 1 full.
	rects = splitRectsByMonitor(splitMonitorIDs(lp(3), Display{SplitLayout: "per-monitor"}, two), two)
	want = []ScreenRect{{0, 0, 1280, 1440}, {-1920, 0, 1920, 1080}, {1280, 0, 1280, 1440}}
	if !reflect.DeepEqual(rects, want) {
		t.Errorf("3 players across 2 monitors = %+v, want %+v", rects, want)
	}

	// Split on one monitor: 2 side by side, 4 in a 2x2 grid, on the chosen monitor.
	rects = splitRectsByMonitor(splitMonitorIDs(lp(2), Display{SplitLayout: "single", Monitor: `\\.\DISPLAY2`}, ms), ms)
	want = []ScreenRect{{-1920, 0, 960, 1080}, {-960, 0, 960, 1080}}
	if !reflect.DeepEqual(rects, want) {
		t.Errorf("single monitor 2 players = %+v, want %+v", rects, want)
	}
	rects = splitRectsByMonitor(splitMonitorIDs(lp(4), Display{SplitLayout: "single"}, ms), ms)
	want = []ScreenRect{{0, 0, 1280, 720}, {1280, 0, 1280, 720}, {0, 720, 1280, 720}, {1280, 720, 1280, 720}}
	if !reflect.DeepEqual(rects, want) {
		t.Errorf("single monitor 4 players = %+v, want %+v", rects, want)
	}

	// Per-slot choice overrides the layout.
	ls := lp(2)
	ls[0].Monitor = `\\.\DISPLAY3`
	ls[1].Monitor = `\\.\DISPLAY3`
	rects = splitRectsByMonitor(splitMonitorIDs(ls, Display{SplitLayout: "per-monitor"}, ms), ms)
	want = []ScreenRect{{2560, 0, 960, 1080}, {3520, 0, 960, 1080}}
	if !reflect.DeepEqual(rects, want) {
		t.Errorf("per-slot monitors = %+v, want %+v", rects, want)
	}

	// One monitor connected, single layout: same as the old primary-screen tiling.
	one := ms[:1]
	rects = splitRectsByMonitor(splitMonitorIDs(lp(2), Display{}, one), one)
	if !reflect.DeepEqual(rects, []ScreenRect{{0, 0, 1280, 1440}, {1280, 0, 1280, 1440}}) {
		t.Errorf("single monitor default = %+v", rects)
	}
}

func adapterPtr(i int) *int { return &i }

func TestD3DAdapter(t *testing.T) {
	for _, tc := range []struct {
		what string
		m    Monitor
		want int
	}{
		{"explicit adapter differs from order", Monitor{Index: 2, Adapter: adapterPtr(0)}, 0},
		{"explicit adapter 2", Monitor{Index: 1, Primary: true, Adapter: adapterPtr(2)}, 2},
		{"fallback to index-1", Monitor{Index: 3}, 2},
		{"fallback primary", Monitor{Index: 1, Primary: true}, 0},
		{"fallback unnumbered", Monitor{}, 0},
		{"negative adapter falls back", Monitor{Index: 2, Adapter: adapterPtr(-1)}, 1},
	} {
		if got := tc.m.d3dAdapter(); got != tc.want {
			t.Errorf("%s: d3dAdapter() = %d, want %d", tc.what, got, tc.want)
		}
	}
}

// When Direct3D 9 reports adapter indexes that differ from the launcher's
// primary-first order, Halo -adapter and CoD 4 r_monitor follow Direct3D.
func TestLaunchUsesD3DAdapterOrder(t *testing.T) {
	ms := testMonitors()          // DISPLAY1 primary (1), DISPLAY2 (2), DISPLAY3 (3)
	ms[0].Adapter = adapterPtr(1) // primary is Direct3D adapter 1
	ms[1].Adapter = adapterPtr(2)
	ms[2].Adapter = adapterPtr(0)
	withMonitors(t, ms)
	cfg := defaultConfig()
	var halo *Game
	for i := range cfg.Games {
		if cfg.Games[i].isHalo() {
			halo = &cfg.Games[i]
		}
	}
	if halo == nil {
		t.Fatal("no Halo game in default config")
	}
	for _, tc := range []struct{ monitor, adapter string }{
		{`\\.\DISPLAY3`, "0"},
		{`\\.\DISPLAY2`, "2"},
	} {
		withDisplay(t, Display{Mode: "fullscreen", Monitor: tc.monitor})
		got := halo.applyDisplayArgs([]string{"-vidmode", "1920,1080,60"})
		if !reflect.DeepEqual(got, []string{"-vidmode", "1920,1080,60", "-adapter", tc.adapter}) {
			t.Errorf("halo on %s = %v, want -adapter %s", tc.monitor, got, tc.adapter)
		}
	}
	// The primary monitor, picked explicitly, is Direct3D adapter 1 here.
	withDisplay(t, Display{Mode: "borderless", Monitor: `\\.\DISPLAY1`})
	got := halo.applyDisplayArgs([]string{"-vidmode", "1920,1080,60"})
	if !reflect.DeepEqual(got, []string{"-vidmode", "1920,1080,60", "-adapter", "1"}) {
		t.Errorf("halo on primary = %v, want -adapter 1", got)
	}

	solo := make([]localPlayer, 1)
	for _, tc := range []struct {
		monitor string
		want    string
	}{
		{"DISPLAY3", "1"}, {"DISPLAY2", "3"}, {"DISPLAY1", "2"},
	} {
		screens := cod4Screens(solo, Display{Width: 1920, Height: 1080, Mode: displayModeFullscreen, Monitor: `\\.\` + tc.monitor}, ms)
		settings := screens[0].settings()
		found := false
		for _, s := range settings {
			if s[0] == "r_monitor" {
				found = true
				if s[1] != tc.want {
					t.Errorf("cod4 fullscreen on %s: r_monitor = %s, want %s", tc.monitor, s[1], tc.want)
				}
			}
		}
		if !found {
			t.Errorf("cod4 fullscreen on %s: no r_monitor in %v", tc.monitor, settings)
		}
	}
}
