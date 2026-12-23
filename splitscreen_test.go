package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func argPair(args []string, key, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == key && args[i+1] == val {
			return true
		}
	}
	return false
}

func argSetPair(args []string, cvar, val string) bool {
	for i := 0; i+2 < len(args); i++ {
		if args[i] == "+set" && args[i+1] == cvar && args[i+2] == val {
			return true
		}
	}
	return false
}

func hasEnv(env []string, kv string) bool {
	return slices.Contains(env, kv)
}

func TestSplitLayout(t *testing.T) {
	// 1 player: full screen
	r1 := SplitLayout(1920, 1080, 1)
	if len(r1) != 1 || r1[0] != (ScreenRect{0, 0, 1920, 1080}) {
		t.Fatalf("1-player layout = %+v", r1)
	}

	// 2 players: side-by-side 50/50
	r2 := SplitLayout(1920, 1080, 2)
	want2 := []ScreenRect{
		{0, 0, 960, 1080},
		{960, 0, 960, 1080},
	}
	if !slices.Equal(r2, want2) {
		t.Fatalf("2-player layout = %+v, want %+v", r2, want2)
	}

	// 3 players: 2x2 grid (first 3 quadrants)
	r3 := SplitLayout(1920, 1080, 3)
	want3 := []ScreenRect{
		{0, 0, 960, 540},
		{960, 0, 960, 540},
		{0, 540, 960, 540},
	}
	if !slices.Equal(r3, want3) {
		t.Fatalf("3-player layout = %+v, want %+v", r3, want3)
	}

	// 4 players: full 2x2 grid (including odd dimensions)
	r4 := SplitLayout(1367, 769, 4)
	want4 := []ScreenRect{
		{0, 0, 683, 384},
		{683, 0, 684, 384},
		{0, 384, 683, 385},
		{683, 384, 684, 385},
	}
	if !slices.Equal(r4, want4) {
		t.Fatalf("4-player odd layout = %+v, want %+v", r4, want4)
	}
}

func makeFakeQuake3Dir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "baseq3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ioquake3.x86_64.exe"), []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "baseq3", "pak0.pk3"), []byte("pak"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func makeFakeTFCRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tfc"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"xash3d.exe", "xash.dll", "SDL2.dll", "ref_gl.dll"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("real-"+f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestQuake3SplitCommand_KBMAndPad(t *testing.T) {
	dir := makeFakeQuake3Dir(t)
	g := &Game{
		ID:        "quake3",
		Name:      "Quake III Arena",
		Dir:       dir,
		ClientExe: "ioquake3.x86_64.exe",
		HostArgs:  []string{"+set", "name", "{name}", "+map", "q3dm17"},
		JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
	}
	rects := SplitLayout(1920, 1080, 2)

	// Slot 0: KB/M host
	cmd0, err := quake3SplitCommand(g, 0, localPlayer{Name: "Brody", Dev: "kbm", Pad: -1}, rects[0], true, "127.0.0.1", "q3dm6")
	if err != nil {
		t.Fatalf("slot 0 error: %v", err)
	}
	if !argPair(cmd0.Args, "+map", "q3dm6") {
		t.Fatalf("slot 0 should host q3dm6: %v", cmd0.Args)
	}
	if !argSetPair(cmd0.Args, "in_joystick", "0") {
		t.Fatalf("slot 0 kbm should disable joystick: %v", cmd0.Args)
	}
	if !argSetPair(cmd0.Args, "r_customwidth", "960") || !argSetPair(cmd0.Args, "r_customheight", "1080") {
		t.Fatalf("slot 0 missing 960x1080 dimensions: %v", cmd0.Args)
	}
	if argSetPair(cmd0.Args, "s_volume", "0") {
		t.Fatalf("slot 0 should keep audio enabled: %v", cmd0.Args)
	}

	// Slot 1: Xbox controller joining local host
	cmd1, err := quake3SplitCommand(g, 1, localPlayer{Name: "Dalton", Dev: "pad", Pad: 0, PadID: "Xbox Wireless Controller (045e)"}, rects[1], true, "192.168.1.50", "q3dm6")
	if err != nil {
		t.Fatalf("slot 1 error: %v", err)
	}
	if !argPair(cmd1.Args, "+connect", "127.0.0.1") {
		t.Fatalf("host slot 1 should join 127.0.0.1: %v", cmd1.Args)
	}
	if !argSetPair(cmd1.Args, "in_joystick", "1") || !argSetPair(cmd1.Args, "in_joystickUseAnalog", "1") || !argSetPair(cmd1.Args, "in_joystickNo", "0") {
		t.Fatalf("slot 1 pad args missing: %v", cmd1.Args)
	}
	if !argSetPair(cmd1.Args, "s_volume", "0") {
		t.Fatalf("slot 1 should mute audio: %v", cmd1.Args)
	}
	if !hasEnv(cmd1.Env, "SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS=1") {
		t.Fatalf("slot 1 missing SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS=1")
	}

	// Verify autoexec.cfg was created for slot 1 and preserved on re-run.
	autoexec := filepath.Join(dir, ".split", "slot1", "baseq3", "autoexec.cfg")
	data, err := os.ReadFile(autoexec)
	if err != nil || !strings.Contains(string(data), "in_joystickUseAnalog") {
		t.Fatalf("autoexec.cfg not generated properly: err=%v", err)
	}
	custom := "// my custom binds\n"
	if err := os.WriteFile(autoexec, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := quake3SplitCommand(g, 1, localPlayer{Name: "Dalton", Dev: "pad", Pad: 0}, rects[1], false, "10.0.0.5", ""); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(autoexec)
	if string(got) != custom {
		t.Fatalf("existing autoexec.cfg was overwritten")
	}
}

func TestQuake3SplitCommand_FourXboxControllers(t *testing.T) {
	dir := makeFakeQuake3Dir(t)
	g := &Game{
		ID:        "quake3",
		Name:      "Quake III Arena",
		Dir:       dir,
		ClientExe: "ioquake3.x86_64.exe",
		HostArgs:  []string{"+set", "name", "{name}", "+map", "q3dm17"},
		JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
	}
	locals := []localPlayer{
		{Name: "P1", Dev: "pad", Pad: 0, PadID: "Xbox Wireless Controller (045e-0b12)"},
		{Name: "P2", Dev: "pad", Pad: 1, PadID: "Xbox Wireless Controller (045e-0b12)"},
		{Name: "P3", Dev: "pad", Pad: 2, PadID: "Xbox Wireless Controller (045e-0b12)"},
		{Name: "P4", Dev: "pad", Pad: 3, PadID: "Xbox Wireless Controller (045e-0b12)"},
	}
	rects := SplitLayout(1920, 1080, len(locals))
	for i, lp := range locals {
		cmd, err := quake3SplitCommand(g, i, lp, rects[i], true, "127.0.0.1", "q3dm17")
		if err != nil {
			t.Fatalf("slot %d error: %v", i, err)
		}
		wantHome := filepath.Join(dir, ".split", "slot"+string(rune('0'+i)))
		if !argSetPair(cmd.Args, "fs_homepath", wantHome) {
			t.Fatalf("slot %d wrong fs_homepath: %v", i, cmd.Args)
		}
		if !argSetPair(cmd.Args, "in_joystick", "1") || !argSetPair(cmd.Args, "in_joystickNo", string(rune('0'+i))) {
			t.Fatalf("slot %d wrong joystick index: %v", i, cmd.Args)
		}
		if !argSetPair(cmd.Args, "r_customwidth", "960") || !argSetPair(cmd.Args, "r_customheight", "540") {
			t.Fatalf("slot %d wrong 2x2 rect size: %v", i, cmd.Args)
		}
		if !hasEnv(cmd.Env, "SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS=1") {
			t.Fatalf("slot %d missing background joystick env", i)
		}
		if i == 0 {
			if !argPair(cmd.Args, "+map", "q3dm17") {
				t.Fatalf("slot 0 should host q3dm17: %v", cmd.Args)
			}
			if argSetPair(cmd.Args, "s_volume", "0") {
				t.Fatalf("slot 0 should not be muted")
			}
		} else {
			if !argPair(cmd.Args, "+connect", "127.0.0.1") {
				t.Fatalf("slot %d should join 127.0.0.1: %v", i, cmd.Args)
			}
			if !argSetPair(cmd.Args, "s_volume", "0") {
				t.Fatalf("slot %d should be muted", i)
			}
		}
	}
}

func TestTFCSplitCommand_MixedAndPresets(t *testing.T) {
	root := makeFakeTFCRoot(t)
	g := &Game{
		ID:       "tfc",
		Name:     "Team Fortress Classic",
		Dir:      root,
		HostArgs: append([]string(nil), defaultTFCHostArgs...),
		JoinArgs: append([]string(nil), defaultTFCJoinArgs...),
	}
	rects := SplitLayout(1920, 1080, 3)

	// Slot 0: KB/M host
	cmd0, err := tfcSplitCommand(g, root, 0, localPlayer{Name: "Brody", Dev: "kbm", Pad: -1}, rects[0], true, "127.0.0.1", 27015, "2fort")
	if err != nil {
		t.Fatalf("slot 0 error: %v", err)
	}
	if !argPair(cmd0.Args, "+joy_enable", "0") {
		t.Fatalf("slot 0 kbm should set +joy_enable 0: %v", cmd0.Args)
	}
	if slices.Contains(cmd0.Args, "-borderless") || slices.Contains(cmd0.Args, "-fullscreen") {
		t.Fatalf("slot 0 should strip fullscreen/borderless flags: %v", cmd0.Args)
	}
	if !slices.Contains(cmd0.Args, "-windowed") || !slices.Contains(cmd0.Args, "-nowriteconfig") {
		t.Fatalf("slot 0 missing -windowed/-nowriteconfig: %v", cmd0.Args)
	}
	if slices.Contains(cmd0.Args, "-nosound") {
		t.Fatalf("slot 0 should keep sound enabled")
	}

	// Slot 1: PlayStation DualSense client
	cmd1, err := tfcSplitCommand(g, root, 1, localPlayer{Name: "P2", Dev: "pad", Pad: 0, PadID: "DualSense Wireless Controller (054c-0ce6)"}, rects[1], false, "192.168.1.10", 27020, "2fort")
	if err != nil {
		t.Fatalf("slot 1 error: %v", err)
	}
	if !argPair(cmd1.Args, "+joy_enable", "1") || !argPair(cmd1.Args, "+exec", "gamepad_presets/playstation.cfg") {
		t.Fatalf("slot 1 should use playstation preset: %v", cmd1.Args)
	}
	if !argPair(cmd1.Args, "+connect", "192.168.1.10:27020") {
		t.Fatalf("slot 1 should connect to 192.168.1.10:27020: %v", cmd1.Args)
	}
	if !slices.Contains(cmd1.Args, "-nosound") {
		t.Fatalf("slot 1 should pass -nosound")
	}
	if !hasEnv(cmd1.Env, "LPM_PAD_INDEX=0") || !hasEnv(cmd1.Env, "SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS=1") {
		t.Fatalf("slot 1 missing pad env vars")
	}

	// Verify SDL2 proxy & SDL2_real.dll were staged into .split/slot1
	slot1Dir := filepath.Join(root, ".split", "slot1")
	proxyBytes, err := os.ReadFile(filepath.Join(slot1Dir, "SDL2.dll"))
	if err != nil || !bytes.Equal(proxyBytes, sdl2PadProxyDLL) {
		t.Fatalf("staged SDL2.dll does not match embedded proxy (err=%v, len=%d)", err, len(proxyBytes))
	}
	realBytes, err := os.ReadFile(filepath.Join(slot1Dir, "SDL2_real.dll"))
	if err != nil || string(realBytes) != "real-SDL2.dll" {
		t.Fatalf("staged SDL2_real.dll mismatch: err=%v, got=%q", err, string(realBytes))
	}
}

func TestTFCSplitCommand_FourXboxControllers(t *testing.T) {
	root := makeFakeTFCRoot(t)
	g := &Game{
		ID:       "tfc",
		Name:     "Team Fortress Classic",
		Dir:      root,
		HostArgs: []string{"-game", "tfc", "-ref", "gl", "-borderless", "+name", "{name}", "+port", "27020", "+map", "2fort"},
		JoinArgs: append([]string(nil), defaultTFCJoinArgs...),
	}
	locals := []localPlayer{
		{Name: "P1", Dev: "pad", Pad: 0, PadID: "Xbox Controller (045e)"},
		{Name: "P2", Dev: "pad", Pad: 1, PadID: "Xbox Controller (045e)"},
		{Name: "P3", Dev: "pad", Pad: 2, PadID: "Xbox Controller (045e)"},
		{Name: "P4", Dev: "pad", Pad: 3, PadID: "Xbox Controller (045e)"},
	}
	rects := SplitLayout(1920, 1080, len(locals))
	for i, lp := range locals {
		cmd, err := tfcSplitCommand(g, root, i, lp, rects[i], true, "127.0.0.1", 27020, "2fort")
		if err != nil {
			t.Fatalf("slot %d error: %v", i, err)
		}
		if cmd.Dir != root {
			t.Fatalf("slot %d cmd.Dir = %q, want %q", i, cmd.Dir, root)
		}
		if !argPair(cmd.Args, "-width", "960") || !argPair(cmd.Args, "-height", "540") {
			t.Fatalf("slot %d wrong 2x2 dimensions: %v", i, cmd.Args)
		}
		if !argPair(cmd.Args, "+joy_enable", "1") || !argPair(cmd.Args, "+exec", "gamepad_presets/xbox.cfg") {
			t.Fatalf("slot %d should enable xbox preset: %v", i, cmd.Args)
		}
		if !hasEnv(cmd.Env, "LPM_PAD_INDEX="+string(rune('0'+i))) {
			t.Fatalf("slot %d missing LPM_PAD_INDEX=%d", i, i)
		}
		if !hasEnv(cmd.Env, "SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS=1") {
			t.Fatalf("slot %d missing SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS=1", i)
		}
		if !hasEnv(cmd.Env, "XASH3D_BASEDIR="+root) {
			t.Fatalf("slot %d missing XASH3D_BASEDIR", i)
		}
		if i == 0 {
			if !argPair(cmd.Args, "+map", "2fort") {
				t.Fatalf("slot 0 should host 2fort: %v", cmd.Args)
			}
			if slices.Contains(cmd.Args, "-nosound") {
				t.Fatalf("slot 0 should not have -nosound")
			}
		} else {
			if !argPair(cmd.Args, "+connect", "127.0.0.1:27020") {
				t.Fatalf("slot %d should join 127.0.0.1:27020: %v", i, cmd.Args)
			}
			if !slices.Contains(cmd.Args, "-nosound") {
				t.Fatalf("slot %d should have -nosound", i)
			}
		}
	}
}

func TestLocalsFourControllersAPI(t *testing.T) {
	cfg := defaultConfig()
	lobby, err := NewLobbyWithRole("Brody", 0, RoleHost)
	if err != nil {
		t.Fatalf("NewLobbyWithRole: %v", err)
	}
	defer lobby.Close()
	app := NewAppWithRole(cfg, lobby, 8080, RoleHost)
	h := app.Handler()

	// Join as native host player (initially slot 0 = kbm).
	req := httptest.NewRequest("POST", "/api/join", strings.NewReader(`{"name":"Brody"}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("join failed: %d %s", rec.Code, rec.Body.String())
	}
	var joinResp struct{ Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &joinResp); err != nil || joinResp.Token == "" {
		t.Fatalf("join returned no token: %s", rec.Body.String())
	}

	postLocals := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/locals", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:50000"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Token", joinResp.Token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// Reassign Player 1 (slot 0) to Xbox controller 0.
	if w := postLocals(`{"action":"device","slot":0,"dev":"pad","pad":0,"padId":"Xbox 0"}`); w.Code != http.StatusOK {
		t.Fatalf("reassign slot 0 failed: %d %s", w.Code, w.Body.String())
	}
	// Duplicate pad 0 should be rejected.
	if w := postLocals(`{"action":"add","name":"Dup","dev":"pad","pad":0,"padId":"Xbox 0"}`); w.Code == http.StatusOK {
		t.Fatalf("expected duplicate pad 0 to be rejected")
	}
	// Add Players 2, 3, 4 on pads 1, 2, 3.
	for i := 1; i < 4; i++ {
		body := `{"action":"add","name":"P` + string(rune('1'+i)) + `","dev":"pad","pad":` + string(rune('0'+i)) + `,"padId":"Xbox ` + string(rune('0'+i)) + `"}`
		if w := postLocals(body); w.Code != http.StatusOK {
			t.Fatalf("add pad %d failed: %d %s", i, w.Code, w.Body.String())
		}
	}

	locals := app.snapshotLocals("Brody")
	if len(locals) != 4 {
		t.Fatalf("expected 4 locals, got %d", len(locals))
	}
	for i, lp := range locals {
		if lp.Dev != "pad" || lp.Pad != i {
			t.Fatalf("slot %d = %+v, want pad %d", i, lp, i)
		}
	}
}

func TestSplitMultiProcessTrackingAndStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is Unix-only")
	}
	origExtra := splitExtraJoinDelay
	origStagger := splitClientStaggerDelay
	splitExtraJoinDelay = 0
	splitClientStaggerDelay = 0
	t.Cleanup(func() {
		splitExtraJoinDelay = origExtra
		splitClientStaggerDelay = origStagger
	})

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "baseq3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "baseq3", "pak0.pk3"), []byte("pak"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeExe := filepath.Join(dir, "ioquake3.x86_64.exe")
	if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	g := &Game{
		ID:        "quake3",
		Name:      "Quake III Arena",
		Dir:       dir,
		ClientExe: "ioquake3.x86_64.exe",
		HostArgs:  []string{"+set", "name", "{name}", "+map", "q3dm17"},
		JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
	}

	doneCh := make(chan error, 1)
	locals := []localPlayer{
		{Name: "P1", Dev: "pad", Pad: 0},
		{Name: "P2", Dev: "pad", Pad: 1},
		{Name: "P3", Dev: "pad", Pad: 2},
		{Name: "P4", Dev: "pad", Pad: 3},
	}
	sess, _, err := g.LaunchSplit(locals, true, "127.0.0.1", 0, "q3dm17", func(e error) {
		doneCh <- e
	})
	if err != nil {
		t.Fatalf("LaunchSplit failed: %v", err)
	}

	// Wait until all 4 child processes are registered.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		n := len(sess.procs)
		sess.mu.Unlock()
		if n == 4 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	sess.mu.Lock()
	n := len(sess.procs)
	sess.mu.Unlock()
	if n != 4 {
		sess.killAll()
		t.Fatalf("expected 4 tracked split-screen processes, got %d", n)
	}

	// Verify game hasn't exited yet, then killAll() stops every window cleanly.
	select {
	case <-doneCh:
		t.Fatalf("done fired before processes exited")
	default:
	}

	sess.killAll()
	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("done did not fire after killAll")
	}
}
