package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCOD4ProfileName(t *testing.T) {
	for in, want := range map[string]string{
		"Dalton": "Dalton", "Big Dog": "Big_Dog", `..\..\x`: "x", "???": "Player", "con": "Player_con", "COM1": "Player_COM1",
	} {
		if got := cod4ProfileName(in); got != want {
			t.Errorf("cod4ProfileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrepareCOD4Profile(t *testing.T) {
	root := t.TempDir()
	if err := prepareCOD4Profile(root, "Big Dog"); err != nil {
		t.Fatal(err)
	}
	profiles := filepath.Join(root, "players", "profiles")
	cfg := filepath.Join(profiles, "Big_Dog", "config_mp.cfg")
	if b, _ := os.ReadFile(cfg); !strings.Contains(string(b), `seta name "Big Dog"`) {
		t.Errorf("config = %q", b)
	}
	// the player's saved controls survive another launch
	writeTestFile(t, cfg, "bind W +forward")
	if err := prepareCOD4Profile(root, "Big Dog"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(cfg); string(b) != "bind W +forward" {
		t.Errorf("existing config was replaced: %q", b)
	}
	if err := prepareCOD4Profile(root, "Brody"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(profiles, "active.txt")); string(b) != "Brody" {
		t.Errorf("active = %q", b)
	}
}

func TestCOD4MapsOnlyInstalled(t *testing.T) {
	root := filepath.Join(t.TempDir(), "games [lan]")
	cfg := defaultConfig()
	g := *cfg.game("cod4")
	g.Dir = root
	writeTestFile(t, filepath.Join(root, "Call of Duty 4", cod4Exe), "x")
	zone := filepath.Join(root, "Call of Duty 4", "zone", "english")
	for _, f := range []string{"mp_crash.ff", "mp_crash_load.ff", "mp_bog.ff", "common_mp.ff"} {
		writeTestFile(t, filepath.Join(zone, f), "x")
	}
	if got := g.Maps(); !slices.Equal(got, []string{"mp_crash", "mp_bog"}) {
		t.Errorf("Maps() = %v", got)
	}
}

func TestCOD4PlayersNotSynced(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, cod4Exe), "x")
	writeTestFile(t, filepath.Join(root, "main", "iw_00.iwd"), "x")
	writeTestFile(t, filepath.Join(root, "players", "profiles", "active.txt"), "Host")
	for _, f := range []string{cod4Marker, "servercache.dat", "COD4 KEY 123.txt", filepath.Join(cod4SplitFolder, "2", cod4Exe), filepath.Join("pb", "pbcl.db")} {
		writeTestFile(t, filepath.Join(root, f), "x")
	}
	cfg := defaultConfig()
	g := *cfg.game("cod4")
	g.Dir = root
	files, _, err := NewSyncManager([]Game{g}, nil).scanGameDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{cod4Exe, "main/iw_00.iwd"}) {
		t.Errorf("synced files = %v", paths)
	}
}

func TestCOD4Modes(t *testing.T) {
	cfg := defaultConfig()
	g := cfg.game("cod4")
	for _, id := range []string{"dm", "war", "dom", "sd", "koth"} {
		m, err := g.resolveGametype(id)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Join(setDvar(hostArgsForMap(g.HostArgs, "mp_bog"), "g_gametype", m), " ")
		if strings.Count(args, "g_gametype") != 1 || !strings.Contains(args, "+set g_gametype "+id+" ") || !strings.HasSuffix(args, "+map mp_bog") {
			t.Errorf("%s args = %s", id, args)
		}
	}
	if m, err := g.resolveGametype(""); err != nil || m != "dm" {
		t.Errorf("default mode = %v, %v", m, err)
	}
	if _, err := g.resolveGametype("dm;quit"); err == nil {
		t.Error("bad mode accepted")
	}
	if m, err := cfg.game("halo").resolveGametype(""); err != nil || m != haloDefaultGametype {
		t.Errorf("halo gametype = %v, %v", m, err)
	}
	if got := g.matchLabel("mp_crash", "dom"); got != "mp_crash, Domination" {
		t.Errorf("label = %q", got)
	}
}

func TestCOD4Resolution(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "players", "profiles", "Dalton", "config_mp.cfg")
	writeTestFile(t, path, "bind W \"+forward\"\r\nseta r_mode \"1024x768\"\r\nseta r_fullscreen \"0\"\r\nseta sensitivity \"3\"\r\n")
	for i := 0; i < 2; i++ {
		if err := setCOD4ProfileSettings(root, "Dalton", [][2]string{{"r_mode", "2560x1440"}, {"r_fullscreen", "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	want := "bind W \"+forward\"\r\nseta sensitivity \"3\"\r\nseta r_mode \"2560x1440\"\r\nseta r_fullscreen \"1\"\r\n"
	if string(b) != want {
		t.Errorf("config = %q", b)
	}
}

func TestPrepareCOD4(t *testing.T) {
	cfg := defaultConfig()
	g := *cfg.game("cod4")
	g.Dir = t.TempDir()
	writeTestFile(t, filepath.Join(g.Dir, cod4Exe), "x")
	marker := filepath.Join(g.Dir, cod4Marker)
	if err := prepareCOD4Profile(g.Dir, "Dalton"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // with the marker left behind, then without it
		if i == 0 {
			writeTestFile(t, marker, "pid!")
		}
		got, err := prepareCOD4(g.Dir, g.Dir, cod4Seat{"Dalton", noPad}, g.JoinArgs, cod4Screen{rect: ScreenRect{0, 720, 2560, 720}, mode: displayModeBorderless})
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Join(got, " ")
		for _, want := range []string{"+set r_fullscreen 0 ", "+set r_customMode 2560x720 ", "+set vid_ypos 720 "} {
			if !strings.Contains(args, want) {
				t.Errorf("args = %s, want %s", args, want)
			}
		}
		if !strings.HasSuffix(args, "+connect {host}") {
			t.Errorf("args = %s", args)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Error("the safe mode marker is still there")
		}
	}
	b, _ := os.ReadFile(filepath.Join(g.Dir, "players", "profiles", "Dalton", "config_mp.cfg"))
	if n := strings.Count(string(b), `seta com_introPlayed "1"`); n != 1 {
		t.Errorf("intro set %d times in %q", n, b)
	}
}

func TestCOD4HardwareQuestion(t *testing.T) {
	cfg := defaultConfig()
	g := *cfg.game("cod4")
	for config, want := range map[string]string{
		"": `seta com_recommendedSet "0"`, // new profile
		"seta com_recommendedSet \"1\"\r\nseta sys_configSum \"0\"\r\n":       `seta com_recommendedSet "0"`, // left unfinished
		"seta com_recommendedSet \"1\"\r\nseta sys_configSum \"4379996\"\r\n": `seta com_recommendedSet "1"`, // set up already
	} {
		g.Dir = t.TempDir()
		writeTestFile(t, filepath.Join(g.Dir, cod4Exe), "x")
		path := filepath.Join(g.Dir, "players", "profiles", "Dalton", "config_mp.cfg")
		if config != "" {
			writeTestFile(t, path, config)
		}
		if err := prepareCOD4Profile(g.Dir, "Dalton"); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareCOD4(g.Dir, g.Dir, cod4Seat{"Dalton", noPad}, g.JoinArgs, cod4Screen{rect: ScreenRect{0, 0, 2560, 1440}, mode: displayModeBorderless}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(path)
		if !strings.Contains(string(b), want) || strings.Count(string(b), "com_recommendedSet") != 1 {
			t.Errorf("from %q got %q, want %s", config, b, want)
		}
	}
}
