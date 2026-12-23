package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeHaloFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHaloMapScanFiltersResourceAndCampaignMaps(t *testing.T) {
	dir := t.TempDir()
	writeHaloFiles(t, dir, "haloce.exe",
		"maps/bloodgulch.map", "maps/Sidewinder.MAP", "maps/bitmaps.map", "maps/sounds.map", "maps/loc.map", "maps/ui.map",
		"maps/a10.map", "maps/a30.map", "maps/a50.map", "maps/b30.map", "maps/b40.map", "maps/c10.map", "maps/c20.map",
		"maps/c40.map", "maps/d20.map", "maps/d40.map",
		"maps/my_custom.map", "maps/readme.txt")
	rescanGames()
	g := &Game{ID: "halo", Dir: dir, ClientExe: "haloce.exe", FindAnyExe: true}
	if !g.SupportsMaps() {
		t.Fatal("Halo should support the host map picker")
	}
	maps := g.Maps()
	if len(maps) == 0 || maps[0] != "bloodgulch" {
		t.Fatalf("Maps() = %v, want bloodgulch first", maps)
	}
	got := map[string]bool{}
	for _, m := range maps {
		if got[strings.ToLower(m)] {
			t.Errorf("duplicate map %s in %v", m, maps)
		}
		got[strings.ToLower(m)] = true
	}
	for _, bad := range []string{"bitmaps", "sounds", "loc", "ui", "a10", "a30", "a50", "b30", "b40", "c10", "c20", "c40", "d20", "d40", "readme"} {
		if got[bad] {
			t.Errorf("%s should not be offered: %v", bad, maps)
		}
	}
	for _, want := range []string{"sidewinder", "my_custom", "timberland"} {
		if !got[want] {
			t.Errorf("%s missing from %v", want, maps)
		}
	}

	for in, want := range map[string]string{"": "bloodgulch", "Sidewinder.map": "Sidewinder", "my custom": "my custom"} {
		if m, err := g.resolveMap(in); err != nil || m != want {
			t.Errorf("resolveMap(%q) = %q, %v; want %q", in, m, err, want)
		}
	}
	for _, bad := range []string{"a\"b", "x;sv_kick", "../x"} {
		if _, err := g.resolveMap(bad); err == nil {
			t.Errorf("resolveMap(%q) accepted", bad)
		}
	}
}

func TestHaloGametypesAndInitFile(t *testing.T) {
	g := &Game{ID: "halo"}
	if gt, err := g.resolveGametype(""); err != nil || gt != "slayer" {
		t.Errorf("default gametype = %q, %v", gt, err)
	}
	if gt, err := g.resolveGametype("Team Slayer"); err != nil || gt != "team slayer" {
		t.Errorf("team slayer = %q, %v", gt, err)
	}
	if _, err := g.resolveGametype("nonsense"); err == nil {
		t.Error("unknown gametype accepted")
	}
	var ids []string
	for _, gt := range haloGametypes() {
		ids = append(ids, gt.ID)
	}
	joined := "|" + strings.Join(ids, "|") + "|"
	for _, want := range []string{"slayer", "team slayer", "ctf", "oddball", "king", "race"} {
		if !strings.Contains(joined, "|"+want+"|") {
			t.Errorf("gametype %q missing from %v", want, ids)
		}
	}

	want := "sv_name \"Bob's LAN Party\"\r\nsv_public 0\r\nsv_maxplayers 16\r\nsv_mapcycle_add bloodgulch \"team slayer\"\r\nsv_mapcycle_begin\r\n"
	if got := haloInitText("Bob", "bloodgulch", "team slayer"); !strings.HasSuffix(got, want) {
		t.Errorf("init file = %q, want suffix %q", got, want)
	}
	if got := haloInitText("B\"ob;", "my map", "ctf"); !strings.Contains(got, "sv_name \"Bob's LAN Party\"") || !strings.Contains(got, "sv_mapcycle_add \"my map\" ctf") {
		t.Errorf("init file quoting = %q", got)
	}
}

func TestHaloJoinConnectArgsAndMigration(t *testing.T) {
	h := gameByID(t, "halo")
	if !reflect.DeepEqual(h.JoinArgs, []string{"-vidmode", "{width},{height},{refresh}", "-connect", "{host}:2302"}) {
		t.Errorf("default Halo join args = %v", h.JoinArgs)
	}
	if hasConnect(h.HostArgs) {
		t.Errorf("host args should not connect: %v", h.HostArgs)
	}
	for _, old := range [][]string{{"-vidmode", "{width},{height},{refresh}"}, nil} {
		merged := mergeGames([]Game{{ID: "halo", JoinArgs: old}})
		for i := range merged {
			if merged[i].ID == "halo" && (!hasConnect(merged[i].JoinArgs) || !hasVidMode(merged[i].JoinArgs)) {
				t.Errorf("old launcher.json not migrated: %v", merged[i].JoinArgs)
			}
		}
	}
	custom := mergeGames([]Game{{ID: "halo", JoinArgs: []string{"-connect", "1.2.3.4:2302"}}})
	for i := range custom {
		if custom[i].ID == "halo" && strings.Count(strings.Join(custom[i].JoinArgs, " "), "-connect") != 1 {
			t.Errorf("custom -connect changed: %v", custom[i].JoinArgs)
		}
	}
}

func TestHaloDedicatedDetectionAndArgs(t *testing.T) {
	dir := t.TempDir()
	writeHaloFiles(t, dir, "haloce.exe")
	rescanGames()
	g := &Game{ID: "halo", Dir: dir, ClientExe: "haloce.exe", FindAnyExe: true}
	if ded := g.haloDedicatedExe(); ded != "" {
		t.Errorf("no dedicated server, found %q", ded)
	}
	writeHaloFiles(t, dir, "Halo Custom Edition/haloce.exe", "Halo Custom Edition/HaloCEDed.exe")
	if ded := g.haloDedicatedExe(); !strings.EqualFold(filepath.Base(ded), "haloceded.exe") {
		t.Errorf("dedicated server in subfolder not found: %q", ded)
	}
	if got := haloDedicatedArgs("x/lpm_init.txt"); !reflect.DeepEqual(got, []string{"-port", "2302", "-exec", "x/lpm_init.txt"}) {
		t.Errorf("dedicated args = %v", got)
	}
	if got := haloHostClientArgs([]string{"-vidmode", "1920,1080,60"}); !reflect.DeepEqual(got,
		[]string{"-vidmode", "1920,1080,60", "-cport", "2303", "-connect", "127.0.0.1:2302"}) {
		t.Errorf("host client args = %v", got)
	}
}

// TestHaloHostLaunchDedicatedOrClient runs the host launch with stand-in
// programs and checks the arguments each one receives.
func TestHaloHostLaunchDedicatedOrClient(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell-script stand-ins")
	}
	withDisplay(t, Display{Mode: "borderless"})
	oldWait := haloServerWait
	haloServerWait = 300 * time.Millisecond
	t.Cleanup(func() { haloServerWait = oldWait })

	stub := func(dir, name, log string) {
		script := "#!/bin/sh\necho \"$0 $*\" >> " + log + "\n"
		if strings.Contains(name, "ded") {
			script += "sleep 30\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hostArgs := []string{"-vidmode", "{width},{height},{refresh}"}

	// With the dedicated server.
	dir := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	stub(dir, "haloce.exe", log)
	stub(dir, "haloceded.exe", log)
	rescanGames()
	g := &Game{ID: "halo", Dir: dir, ClientExe: "haloce.exe", HostArgs: hostArgs}
	done := make(chan error, 1)
	sess, err := g.HostMatchSession("Bob", "sidewinder", "ctf", func(e error) { done <- e })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("host client did not finish")
	}
	time.Sleep(200 * time.Millisecond)
	out, _ := os.ReadFile(log)
	s := string(out)
	if !strings.Contains(s, "haloceded.exe -port 2302 -exec "+filepath.Join(dir, haloInitFile)) {
		t.Errorf("dedicated server not started as expected:\n%s", s)
	}
	if !strings.Contains(s, "haloce.exe -vidmode 1920,1080,60 -cport 2303 -connect 127.0.0.1:2302") {
		t.Errorf("host client not connected to the dedicated server:\n%s", s)
	}
	init, err := os.ReadFile(filepath.Join(dir, haloInitFile))
	if err != nil || !strings.Contains(string(init), "sv_mapcycle_add sidewinder ctf") {
		t.Errorf("init file = %q, %v", init, err)
	}
	if !sess.isStopped() {
		t.Error("session should be stopped after the host client exits")
	}

	// Without the dedicated server: the host's own client auto-hosts the
	// chosen map and gametype through lpm_host_init.txt.
	dir2 := t.TempDir()
	log2 := filepath.Join(t.TempDir(), "log")
	stub(dir2, "haloce.exe", log2)
	rescanGames()
	g2 := &Game{ID: "halo", Dir: dir2, ClientExe: "haloce.exe", HostArgs: hostArgs}
	done2 := make(chan error, 1)
	if _, err := g2.HostMatchSession("Bob", "sidewinder", "team slayer", func(e error) { done2 <- e }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done2:
	case <-time.After(10 * time.Second):
		t.Fatal("host client did not finish")
	}
	out, _ = os.ReadFile(log2)
	if s := strings.TrimSpace(string(out)); !strings.HasSuffix(s, "haloce.exe -vidmode 1920,1080,60 -console -exec lpm_host_init.txt") {
		t.Errorf("client-only host launch = %q", s)
	}
	if strings.Contains(string(out), "-connect") {
		t.Errorf("client-only host should not connect anywhere:\n%s", out)
	}
	init2, err := os.ReadFile(filepath.Join(dir2, haloHostInitFile))
	if err != nil {
		t.Fatalf("lpm_host_init.txt not written: %v", err)
	}
	if got := string(init2); !strings.Contains(got, "sv_map sidewinder \"team slayer\"") {
		t.Errorf("lpm_host_init.txt = %q", got)
	}
	for _, bad := range []string{"sv_public", "sv_name", "sv_mapcycle", "sv_maxplayers"} {
		if strings.Contains(string(init2), bad) {
			t.Errorf("lpm_host_init.txt has dedicated-only command %s: %q", bad, init2)
		}
	}
	if _, err := os.Stat(filepath.Join(dir2, haloInitFile)); err == nil {
		t.Error("the dedicated server's init file should not be written without the dedicated server")
	}

	// Empty map and gametype default to bloodgulch and slayer.
	dir3 := t.TempDir()
	log3 := filepath.Join(t.TempDir(), "log")
	stub(dir3, "haloce.exe", log3)
	rescanGames()
	g3 := &Game{ID: "halo", Dir: dir3, ClientExe: "haloce.exe", HostArgs: hostArgs}
	done3 := make(chan error, 1)
	if _, err := g3.HostMatchSession("Bob", "", "", func(e error) { done3 <- e }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done3:
	case <-time.After(10 * time.Second):
		t.Fatal("host client did not finish")
	}
	init3, err := os.ReadFile(filepath.Join(dir3, haloHostInitFile))
	if err != nil || !strings.Contains(string(init3), "sv_map bloodgulch slayer") {
		t.Errorf("default lpm_host_init.txt = %q, %v", init3, err)
	}
}

func TestHaloClientHostArgsKeepsExistingConsoleAndExec(t *testing.T) {
	if got := haloClientHostArgs([]string{"-vidmode", "1,2,3"}); !reflect.DeepEqual(got, []string{"-vidmode", "1,2,3", "-console", "-exec", "lpm_host_init.txt"}) {
		t.Errorf("haloClientHostArgs = %v", got)
	}
	in := []string{"-console", "-exec", "mine.txt"}
	if got := haloClientHostArgs(in); !reflect.DeepEqual(got, in) {
		t.Errorf("haloClientHostArgs duplicated flags: %v", got)
	}
	if got := haloClientHostInitText("", ""); !strings.Contains(got, "sv_map bloodgulch slayer") {
		t.Errorf("defaults = %q", got)
	}
}

func TestHaloClientHostInitWrittenNextToNestedExe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell-script stand-ins")
	}
	withDisplay(t, Display{Mode: "borderless"})
	dir := t.TempDir()
	nested := filepath.Join(dir, "Halo CE")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(filepath.Join(nested, "haloce.exe"), []byte("#!/bin/sh\npwd >> "+log+"\necho \"$0 $*\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rescanGames()
	g := &Game{ID: "halo", Dir: dir, ClientExe: "haloce.exe", FindAnyExe: true, HostArgs: []string{"-vidmode", "{width},{height},{refresh}"}}
	done := make(chan error, 1)
	if _, err := g.HostMatchSession("Bob", "ratrace", "ctf", func(e error) { done <- e }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("host client did not finish")
	}
	out, _ := os.ReadFile(log)
	if !strings.Contains(string(out), "-console -exec lpm_host_init.txt") {
		t.Fatalf("nested host launch = %q", out)
	}
	cwd := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	if _, err := os.Stat(filepath.Join(cwd, haloHostInitFile)); err != nil {
		t.Errorf("lpm_host_init.txt not in Halo's working directory %q: %v", cwd, err)
	}
}

func TestMergeGamesMigratesHaloJoinDelay(t *testing.T) {
	find := func(games []Game) *Game {
		for i := range games {
			if games[i].ID == "halo" {
				return &games[i]
			}
		}
		t.Fatal("halo missing after merge")
		return nil
	}
	if got := find(mergeGames([]Game{{ID: "halo", JoinDelay: 0}})).JoinDelay; got != 5 {
		t.Errorf("Halo JoinDelay 0 merged to %d, want 5", got)
	}
	if got := find(mergeGames([]Game{{ID: "halo", JoinDelay: 9}})).JoinDelay; got != 9 {
		t.Errorf("custom Halo JoinDelay changed to %d", got)
	}
}

func TestHaloInitFilesExcludedFromSync(t *testing.T) {
	for _, n := range []string{"lpm_init.txt", "lpm_host_init.txt", "LPM_HOST_INIT.TXT"} {
		if !isSkippedSyncName(n) || !isSkippedSyncPath("Halo CE/"+n) {
			t.Errorf("%s should be excluded from sync", n)
		}
	}
	if isSkippedSyncName("init.txt") {
		t.Error("the player's own init.txt should still sync")
	}
}
