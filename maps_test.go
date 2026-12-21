package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func writeMapTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTFCMapScanExtractedFolder(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Half-Life")
	writeMapTestFile(t, filepath.Join(root, "hl.exe"), "x")
	for _, m := range []string{"well.bsp", "DUSTBOWL.BSP", "2fort.bsp", "mymap.Bsp", "readme.txt", "bad name.bsp"} {
		writeMapTestFile(t, filepath.Join(root, "tfc", "maps", m), "bsp")
	}
	writeMapTestFile(t, filepath.Join(root, "valve", "maps", "c1a0.bsp"), "bsp") // not a TFC map

	g := Game{ID: "tfc", Dir: dir, HostArgs: append([]string(nil), defaultTFCHostArgs...)}
	got := g.Maps()
	if len(got) == 0 || got[0] != "2fort" {
		t.Fatalf("Maps() = %v, want 2fort first", got)
	}
	for _, want := range []string{"mymap", "DUSTBOWL", "well", "badlands"} {
		if !slices.Contains(got, want) {
			t.Errorf("Maps() = %v, missing %s", got, want)
		}
	}
	for _, bad := range []string{"c1a0", "readme", "bad name"} {
		if slices.Contains(got, bad) {
			t.Errorf("Maps() = %v, should not contain %q", got, bad)
		}
	}
	if n := strings.Count(strings.ToLower(strings.Join(got, ",")), "dustbowl"); n != 1 {
		t.Errorf("dustbowl listed %d times in %v", n, got)
	}
	rest := append([]string(nil), got[1:]...)
	sorted := append([]string(nil), rest...)
	slices.SortFunc(sorted, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	if !reflect.DeepEqual(rest, sorted) {
		t.Errorf("maps after 2fort not alphabetical: %v", rest)
	}
	if g.defaultMap() != "2fort" {
		t.Errorf("defaultMap = %q, want 2fort", g.defaultMap())
	}
}

func TestTFCMapScanInsideZip(t *testing.T) {
	for _, wrapper := range []string{"", "Half-Life"} {
		dir := t.TempDir()
		zp := filepath.Join(dir, "Half-Life.zip")
		f, err := os.Create(zp)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		prefix := ""
		if wrapper != "" {
			prefix = wrapper + "/"
		}
		for _, n := range []string{"hl.exe", "tfc/liblist.gam", "tfc/maps/2fort.bsp", "tfc/maps/Warpath.BSP",
			"tfc\\maps\\rock2.bsp", "tfc/maps/zipcustom.bsp", "valve/maps/c0a0.bsp", "tfc/maps/sub/deep.bsp"} {
			w, err := zw.Create(prefix + n)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte("x"))
		}
		zw.Close()
		f.Close()

		g := Game{ID: "tfc", Dir: dir, HostArgs: append([]string(nil), defaultTFCHostArgs...)}
		got := g.Maps()
		if len(got) == 0 || got[0] != "2fort" {
			t.Fatalf("wrapper %q: Maps() = %v, want 2fort first", wrapper, got)
		}
		if !slices.Contains(got, "zipcustom") {
			t.Errorf("wrapper %q: Maps() = %v, missing zipcustom from the zip", wrapper, got)
		}
		for _, want := range []string{"Warpath", "rock2"} {
			if !slices.Contains(got, want) {
				t.Errorf("wrapper %q: Maps() = %v, missing %s", wrapper, got, want)
			}
		}
		for _, bad := range []string{"c0a0", "deep"} {
			if slices.Contains(got, bad) {
				t.Errorf("wrapper %q: Maps() = %v, should not contain %q", wrapper, got, bad)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, tfcExtractFolderName)); err == nil {
			t.Errorf("wrapper %q: scanning maps extracted the zip", wrapper)
		}
	}
}

func TestMapListsWithoutFiles(t *testing.T) {
	cfg := defaultConfig()
	want := map[string]string{"tfc": "2fort", "quake3": "q3dm17", "cod2": "mp_toujane", "cod4": "mp_crash"}
	for id, def := range want {
		g := cfg.game(id)
		if g == nil {
			t.Fatalf("no %s game", id)
		}
		g.Dir = t.TempDir()
		if !g.SupportsMaps() {
			t.Errorf("%s should support maps", id)
		}
		maps := g.Maps()
		if len(maps) == 0 || maps[0] != def || g.defaultMap() != def {
			t.Errorf("%s: Maps() = %v default %q, want %s first", id, maps, g.defaultMap(), def)
		}
	}
	for _, id := range []string{"overcharge", "diablo2", "halo", "burnout3"} {
		if g := cfg.game(id); g != nil && g.SupportsMaps() {
			t.Errorf("%s should not have a map picker", id)
		}
	}
}

func TestMapNameValidation(t *testing.T) {
	for _, ok := range []string{"2fort", "q3dm17", "mp_toujane", "my-map_2", "WELL"} {
		if !validMapName(ok) {
			t.Errorf("validMapName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"bad name", "a;quit", "a\"b", "a'b", "../x", "..", "maps/2fort", "maps\\2fort",
		"a\nb", "a\rb", "+quit", "a&b", "a|b", "a$b", "c1a0.bsp", "a" + string(rune(96)) + "b", strings.Repeat("a", 65), "\u00e9"} {
		if validMapName(bad) {
			t.Errorf("validMapName(%q) = true", bad)
		}
	}
	g := Game{ID: "cod2", HostArgs: []string{"+map", "mp_toujane"}}
	if m, err := g.resolveMap(""); err != nil || m != "mp_toujane" {
		t.Errorf("empty choice = %q, %v; want default mp_toujane", m, err)
	}
	if m, err := g.resolveMap("  mp_carentan.bsp "); err != nil || m != "mp_carentan" {
		t.Errorf("custom .bsp choice = %q, %v", m, err)
	}
	for _, bad := range []string{"mp x", "x;quit", "../../evil", "\"x\""} {
		if _, err := g.resolveMap(bad); err == nil {
			t.Errorf("resolveMap(%q) accepted", bad)
		}
	}
}

func TestHostArgsForMapDoesNotMutate(t *testing.T) {
	cfg := defaultConfig()
	cases := map[string]string{"tfc": "dustbowl", "quake3": "q3ctf1", "cod2": "mp_carentan", "cod4": "mp_shipment"}
	for id, m := range cases {
		g := *cfg.game(id)
		before := append([]string(nil), g.HostArgs...)
		out := hostArgsForMap(g.HostArgs, m)
		i := mapArgIndex(out)
		if i < 0 || out[i] != m {
			t.Errorf("%s: hostArgsForMap = %v, want +map %s", id, out, m)
		}
		if strings.Count(strings.Join(out, " "), "+map") != 1 {
			t.Errorf("%s: more than one +map in %v", id, out)
		}
		if !reflect.DeepEqual(g.HostArgs, before) {
			t.Errorf("%s: HostArgs mutated: %v -> %v", id, before, g.HostArgs)
		}
	}
	dir := t.TempDir()
	makeTestHalfLifeZip(t, filepath.Join(dir, "Half-Life.zip"), "")
	tfc := *cfg.game("tfc")
	tfc.Dir = dir
	cmd, err := tfcHostCommand(&tfc, "Brody", "well")
	if err != nil {
		t.Fatal(err)
	}
	if i := mapArgIndex(cmd.Args); i < 0 || cmd.Args[i] != "well" {
		t.Errorf("tfc host args = %v, want +map well", cmd.Args)
	}
	if i := mapArgIndex(tfc.HostArgs); tfc.HostArgs[i] != "2fort" {
		t.Errorf("tfc HostArgs changed to %v", tfc.HostArgs)
	}
}

func TestStateExposesHostMaps(t *testing.T) {
	app := newTestApp(t, defaultConfig().Games)
	if !app.isHost() {
		t.Skip("host only")
	}
	h := app.Handler()
	tok := joinNative(t, h, "Brody")
	st := getState(t, h, tok)
	games, _ := st["games"].([]any)
	seen := map[string]bool{}
	for _, gi := range games {
		g := gi.(map[string]any)
		id := g["id"].(string)
		maps, has := g["maps"].([]any)
		switch id {
		case "tfc", "quake3", "cod2", "cod4":
			if !has || len(maps) == 0 || g["defaultMap"] == nil {
				t.Errorf("%s: state missing maps/defaultMap: %v", id, g)
			}
			seen[id] = true
		default:
			if has {
				t.Errorf("%s: unexpected maps %v", id, maps)
			}
		}
	}
	if len(seen) != 4 {
		t.Errorf("map games in state: %v", seen)
	}
}

func TestStartRejectsUnsafeMap(t *testing.T) {
	app := newTestApp(t, defaultConfig().Games)
	if !app.isHost() {
		t.Skip("host only")
	}
	h := app.Handler()
	tok := joinNative(t, h, "Brody")
	rec := postJSON(t, h, "/api/start", tok, "{\"game\":\"cod4\",\"map\":\"mp_crash;quit\"}", "127.0.0.1:5000")
	body := rec.Body.String()
	if strings.Contains(body, "not set up") {
		t.Skip("CoD 4 not installed here")
	}
	if rec.Code == 200 || !strings.Contains(body, "Map names") {
		t.Fatalf("start with unsafe map = %d %s", rec.Code, body)
	}
	app.mu.Lock()
	inGame := app.inGame
	app.mu.Unlock()
	if inGame {
		t.Fatal("unsafe map started a game")
	}
}
