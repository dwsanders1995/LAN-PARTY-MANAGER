package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSplitTiles(t *testing.T) {
	for n, want := range map[int][]tile{
		1: {{0, 0, 2560, 1440}},
		2: {{0, 0, 2560, 720}, {0, 720, 2560, 720}},
		3: {{0, 0, 1280, 720}, {1280, 0, 1280, 720}, {0, 720, 1280, 720}},
		4: {{0, 0, 1280, 720}, {1280, 0, 1280, 720}, {0, 720, 1280, 720}, {1280, 720, 1280, 720}},
	} {
		if got := splitTiles(n, 2560, 1440); !reflect.DeepEqual(got, want) {
			t.Errorf("splitTiles(%d) = %v, want %v", n, got, want)
		}
	}
	if got := splitTiles(2, 1366, 767); got[0].H+got[1].H != 767 {
		t.Errorf("odd screen = %v", got)
	}
}

func TestCOD4Seats(t *testing.T) {
	kbm := func(n string) localPlayer { return localPlayer{Name: n, Dev: "kbm", Pad: -1} }
	pad := func(n string, i int) localPlayer { return localPlayer{Name: n, Dev: "pad", Pad: i} }
	for _, c := range []struct {
		what      string
		locals    []localPlayer
		connected []int
		want      []cod4Seat
		err       string
	}{
		{"nobody listed", nil, nil, []cod4Seat{{"Dalton", noPad}}, ""},
		{"same numbers", []localPlayer{kbm("Dalton"), pad("B", 1), pad("C", 0)}, []int{0, 1}, []cod4Seat{{"Dalton", noPad}, {"B", 1}, {"C", 0}}, ""},
		{"different numbers", []localPlayer{kbm("Dalton"), pad("B", 3), pad("C", 0)}, []int{0, 1}, []cod4Seat{{"Dalton", noPad}, {"B", 1}, {"C", 0}}, ""},
		{"alone, not an Xbox controller", []localPlayer{pad("Dalton", 0)}, nil, []cod4Seat{{"Dalton", noPad}}, ""},
		{"missing controller", []localPlayer{kbm("Dalton"), pad("B", 0), pad("C", 1)}, []int{0}, nil, "controller for C"},
		{"same profile", []localPlayer{kbm("Big Dog"), pad("big_dog", 0)}, []int{0}, nil, "too alike"},
	} {
		got, err := cod4Seats("Dalton", c.locals, c.connected)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err = %v", c.what, err)
			}
		} else if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", c.what, got, err, c.want)
		}
	}
}

func TestCOD4ControlsComeBack(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config_mp.cfg")
	read := func() string { b, _ := os.ReadFile(cfg); return string(b) }
	set := func(pad bool) {
		t.Helper()
		if err := setCOD4Controls(dir, pad); err != nil {
			t.Fatal(err)
		}
	}
	mine := "seta sensitivity \"3\"\r\nunbindall\r\nbind E \"+leanright\"\r\n"
	writeTestFile(t, cfg, mine)
	set(false)
	if read() != mine {
		t.Errorf("keyboard player's config changed: %q", read())
	}
	set(true)
	set(true) // again: the backup must stay the player's own keys
	if s := read(); strings.Contains(s, "leanright") || !strings.Contains(s, `bind E "+melee"`) || !strings.Contains(s, "sensitivity") {
		t.Errorf("controller config = %q", s)
	}
	set(false)
	if read() != mine {
		t.Errorf("keys not restored: %q", read())
	}
	if _, err := os.Stat(filepath.Join(dir, cod4KeysBackup)); !os.IsNotExist(err) {
		t.Error("backup left behind")
	}
}

func TestPrepareCOD4Copy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "COD 4 & [lan]")
	for _, f := range []string{cod4Exe, "localization.txt", "COD4 KEY 1.txt", "servercache.dat", "main/iw_00.iwd", "main/old.iwd",
		"main/games_mp.log", "main/video/a.bik", "zone/english/mp_crash.ff", "miles/x.flt", "pb/pbcl.dll"} {
		writeTestFile(t, filepath.Join(root, filepath.FromSlash(f)), f)
	}
	for _, n := range []string{"Dalton", "Brody"} {
		if err := prepareCOD4Profile(root, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := prepareCOD4Copy(root, "Dalton", 2); err != nil {
		t.Fatal(err)
	}
	// the game is updated, and someone else sits here next time
	os.Remove(filepath.Join(root, "main", "old.iwd"))
	os.Remove(filepath.Join(root, "main", "iw_00.iwd"))
	writeTestFile(t, filepath.Join(root, "main", "iw_00.iwd"), "new")
	dir, err := prepareCOD4Copy(root, "Brody", 2)
	if err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{cod4Exe: true, "localization.txt": true, "main/iw_00.iwd": true, "main/video/a.bik": true,
		"zone/english/mp_crash.ff": true, "miles/x.flt": true, "pb/pbcl.dll": true, "players/profiles/Brody/config_mp.cfg": true,
		"COD4 KEY 1.txt": false, "servercache.dat": false, "main/old.iwd": false, "main/games_mp.log": false, "players/profiles/Dalton": false} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); (err == nil) != want {
			t.Errorf("%s in the copy: %v, want %v", f, err == nil, want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "main", "iw_00.iwd")); string(b) != "new" {
		t.Errorf("stale game file %q", b)
	}
	// only the link to the last player went, not their profile
	if _, err := os.Stat(filepath.Join(root, "players", "profiles", "Dalton", "config_mp.cfg")); err != nil {
		t.Error(err)
	}
	// a real folder is never replaced
	real := filepath.Join(t.TempDir(), "real")
	writeTestFile(t, filepath.Join(real, "keep"), "x")
	if err := shareFolder(root, real); err == nil {
		t.Error("replaced a real folder")
	}
}

func TestParseCOD4Status(t *testing.T) {
	got := parseCOD4Status("\xff\xff\xff\xffstatusResponse\n\\mapname\\mp_crash\n10 9 \"Player1\"\n0 999 \"Big Dog\"\n")
	if want := map[string]int{"player1": 9, "big dog": 999}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := parseCOD4Status("junk"); len(got) != 0 {
		t.Errorf("junk = %v", got)
	}
}
