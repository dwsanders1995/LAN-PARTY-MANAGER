package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeHaloZip(t *testing.T, zipPath, prefix, exe string, extra map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		exe:                 "fake-halo",
		"strings.dll":       "fake-strings",
		"maps/bitmaps.map":  "fake-bitmaps",
		"controls/defaults": "x",
	}
	for k, v := range extra {
		files[k] = v
	}
	for rel, content := range files {
		name := rel
		if prefix != "" {
			name = prefix + "/" + rel
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func haloTestGame(dir string) *Game {
	for _, g := range defaultConfig().Games {
		if g.ID == "halo" {
			g.Dir = dir
			return &g
		}
	}
	panic("no halo")
}

func assertHaloExtracted(t *testing.T, dir, exe string) {
	t.Helper()
	for _, rel := range []string{exe, "strings.dll", filepath.Join("maps", "bitmaps.map")} {
		if !tfcIsFile(filepath.Join(dir, rel)) {
			t.Errorf("missing extracted %s in %s", rel, dir)
		}
	}
}

func noHiddenLeft(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("temporary folder left behind: %s", e.Name())
		}
	}
}

func TestHaloZipFlatExtraction(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	z := filepath.Join(dir, "halo.zip")
	writeHaloZip(t, z, "", "haloce.exe", nil)
	before := fileSum(t, z)
	if !haloNeedsPrepare(dir) {
		t.Fatal("zip-only folder should need preparing")
	}
	if err := PrepareHalo(dir); err != nil {
		t.Fatal(err)
	}
	assertHaloExtracted(t, dir, "haloce.exe")
	if fileSum(t, z) != before {
		t.Error("Halo.zip was modified")
	}
	if haloNeedsPrepare(dir) {
		t.Error("still needs preparing after extraction")
	}
	noHiddenLeft(t, dir)
}

func TestHaloZipNestedWrapperExtraction(t *testing.T) {
	for _, prefix := range []string{"Halo Custom Edition", "Halo", "HaloCE", "Games/Halo Custom Edition"} {
		t.Run(prefix, func(t *testing.T) {
			rescanGames()
			dir := t.TempDir()
			writeHaloZip(t, filepath.Join(dir, "Halo.zip"), prefix, "halo.exe", map[string]string{"readme-outside.txt": "x"})
			root, ok := haloZipRoot(filepath.Join(dir, "Halo.zip"))
			if !ok || root != prefix+"/" {
				t.Fatalf("root = %q, %v; want %q", root, ok, prefix+"/")
			}
			if err := PrepareHalo(dir); err != nil {
				t.Fatal(err)
			}
			assertHaloExtracted(t, dir, "halo.exe")
			top := strings.Split(prefix, "/")[0]
			if _, err := os.Stat(filepath.Join(dir, top)); err == nil {
				t.Errorf("wrapper folder %s was extracted instead of stripped", top)
			}
			noHiddenLeft(t, dir)
		})
	}
}

func TestHaloZipCaseInsensitiveAndOtherNames(t *testing.T) {
	for _, name := range []string{"Halo.ZIP", "HALO.ZIP", "Halo.zip"} {
		rescanGames()
		dir := t.TempDir()
		writeHaloZip(t, filepath.Join(dir, name), "", "haloce.exe", nil)
		if z := findHaloZip(dir); filepath.Base(z) != name {
			t.Fatalf("findHaloZip = %q, want %s", z, name)
		}
		g := haloTestGame(dir)
		if m := g.MissingFiles(true); len(m) != 0 {
			t.Fatalf("MissingFiles with %s = %v, want none", name, m)
		}
		if got := detectGame(g).exe; got != name {
			t.Errorf("detectGame exe = %q, want %s", got, name)
		}
		if err := PrepareHalo(dir); err != nil {
			t.Fatal(err)
		}
		assertHaloExtracted(t, dir, "haloce.exe")
		rescanGames()
		if got := detectGame(g).exe; got != "haloce.exe" {
			t.Errorf("detectGame exe after extraction = %q", got)
		}
	}

	// Halo.zip wins over another zip that also holds Halo.
	dir := t.TempDir()
	writeHaloZip(t, filepath.Join(dir, "aaa-backup.zip"), "", "halo.exe", nil)
	writeHaloZip(t, filepath.Join(dir, "Halo.zip"), "", "haloce.exe", nil)
	if z := findHaloZip(dir); filepath.Base(z) != "Halo.zip" {
		t.Errorf("findHaloZip preferred %q over Halo.zip", z)
	}

	// A differently named zip that holds Halo is found too.
	dir2 := t.TempDir()
	writeHaloZip(t, filepath.Join(dir2, "halo-ce-install.zip"), "Halo Custom Edition", "haloce.exe", nil)
	if err := os.WriteFile(filepath.Join(dir2, "other.zip"), []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if z := findHaloZip(dir2); filepath.Base(z) != "halo-ce-install.zip" {
		t.Fatalf("findHaloZip other name = %q", z)
	}

	// Halo.zip inside a dropped subfolder.
	dir3 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir3, "download"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeHaloZip(t, filepath.Join(dir3, "download", "Halo.zip"), "", "haloce.exe", nil)
	if m := haloTestGame(dir3).MissingFiles(false); len(m) != 0 {
		t.Fatalf("MissingFiles with subfolder zip = %v", m)
	}
	if err := PrepareHalo(dir3); err != nil {
		t.Fatal(err)
	}
	assertHaloExtracted(t, dir3, "haloce.exe")
}

func TestHaloZipSlipAndSymlinkProtection(t *testing.T) {
	for _, bad := range []string{"../evil.txt", "maps/../../evil.txt", "/abs/evil.txt", "C:/evil.txt"} {
		dir := t.TempDir()
		game := filepath.Join(dir, "HALO")
		if err := os.MkdirAll(game, 0o755); err != nil {
			t.Fatal(err)
		}
		writeHaloZip(t, filepath.Join(game, "Halo.zip"), "", "haloce.exe", map[string]string{bad: "evil"})
		if err := PrepareHalo(game); err == nil {
			t.Errorf("%s: extraction succeeded, want refusal", bad)
		}
		if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
			t.Errorf("%s: file escaped the game folder", bad)
		}
		if haloInstalledIn(game) {
			t.Errorf("%s: partial extraction left behind", bad)
		}
		noHiddenLeft(t, game)
	}

	dir := t.TempDir()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("haloce.exe")
	w.Write([]byte("x"))
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ = zw.CreateHeader(h)
	w.Write([]byte("../../outside"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "Halo.zip"), buf.Bytes(), 0o644)
	if err := PrepareHalo(dir); err == nil {
		t.Error("symlink entry: extraction succeeded, want refusal")
	}
	if haloInstalledIn(dir) {
		t.Error("symlink zip: partial extraction left behind")
	}
}

func TestHaloZipIdempotentWhenInstalled(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	z := filepath.Join(dir, "Halo.zip")
	writeHaloZip(t, z, "", "haloce.exe", nil)
	writeTestFile(t, filepath.Join(dir, "halo.exe"), "players-own-exe")
	before := fileSum(t, z)
	if haloNeedsPrepare(dir) {
		t.Fatal("installed game should not need preparing")
	}
	if err := PrepareHalo(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "halo.exe")); string(b) != "players-own-exe" {
		t.Error("existing halo.exe was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "haloce.exe")); err == nil {
		t.Error("zip was extracted although Halo was already installed")
	}
	if fileSum(t, z) != before {
		t.Error("Halo.zip was modified")
	}

	// Nested install (player dropped the whole Halo folder in) counts as installed.
	dir3 := t.TempDir()
	writeHaloZip(t, filepath.Join(dir3, "Halo.zip"), "", "haloce.exe", nil)
	writeTestFile(t, filepath.Join(dir3, "Halo Custom Edition", "haloce.exe"), "nested")
	if haloNeedsPrepare(dir3) {
		t.Error("nested install should not need preparing")
	}

	// Extract once, then again: second run is a no-op and keeps the zip.
	dir2 := t.TempDir()
	z2 := filepath.Join(dir2, "Halo.zip")
	writeHaloZip(t, z2, "Halo", "haloce.exe", nil)
	if err := PrepareHalo(dir2); err != nil {
		t.Fatal(err)
	}
	sum2 := fileSum(t, z2)
	writeTestFile(t, filepath.Join(dir2, "strings.dll"), "changed-after-extract")
	if err := PrepareHalo(dir2); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir2, "strings.dll")); string(b) != "changed-after-extract" {
		t.Error("second PrepareHalo re-extracted over existing files")
	}
	if fileSum(t, z2) != sum2 {
		t.Error("Halo.zip was modified")
	}
}

func TestHaloMissingFilesWithoutZipOrGame(t *testing.T) {
	rescanGames()
	dir := t.TempDir()
	if m := haloTestGame(dir).MissingFiles(false); len(m) == 0 {
		t.Fatal("empty folder should be missing files")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("notes.txt")
	w.Write([]byte("hi"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "Halo.zip"), buf.Bytes(), 0o644)
	if m := haloTestGame(dir).MissingFiles(false); len(m) == 0 {
		t.Fatal("non-Halo zip should not make Halo ready")
	}
	if err := PrepareHalo(dir); err != nil {
		t.Fatal(err)
	}
}

func TestHaloManifestSkipsZipWhenExtracted(t *testing.T) {
	rescanGames()
	dir := filepath.Join(t.TempDir(), "HALO")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeHaloZip(t, filepath.Join(dir, "Halo.zip"), "Halo Custom Edition", "haloce.exe", nil)
	g := haloTestGame(dir)
	app := newTestApp(t, []Game{*g})
	mf := app.sync.BuildManifest()
	if len(mf.Games) != 1 || !mf.Games[0].Ready || !hasPath(mf.Games[0].Files, "Halo.zip") {
		t.Fatalf("zip-only manifest should be ready and include Halo.zip: %+v", mf.Games)
	}

	if err := PrepareHalo(dir); err != nil {
		t.Fatal(err)
	}
	app2 := newTestApp(t, []Game{*g})
	mf2 := app2.sync.BuildManifest()
	if len(mf2.Games) != 1 || !mf2.Games[0].Ready {
		t.Fatalf("extracted manifest = %+v, want ready", mf2.Games)
	}
	files := mf2.Games[0].Files
	if hasPath(files, "Halo.zip") {
		t.Errorf("manifest includes Halo.zip although Halo is extracted: %v", manifestPaths(files))
	}
	if !hasPath(files, "maps/bitmaps.map") || !hasPath(files, "haloce.exe") {
		t.Errorf("manifest missing extracted files: %v", manifestPaths(files))
	}
}

func TestHaloPreparingStatus(t *testing.T) {
	dir := t.TempDir()
	writeHaloZip(t, filepath.Join(dir, "Halo.zip"), "", "haloce.exe", nil)
	g := haloTestGame(dir)
	app := newTestApp(t, []Game{*g})
	if got := app.preparingStatus(g); got != "Preparing Halo: Combat Evolved..." {
		t.Errorf("preparingStatus = %q", got)
	}
}

// ---- global display settings ----

func TestDisplayDefaultsValidationAndPersistence(t *testing.T) {
	old := currentDisplay()
	t.Cleanup(func() { setDisplay(old) })

	path := filepath.Join(t.TempDir(), "launcher.json")
	cfg, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sameRes(cfg.display(), 1920, 1080, 60) || !sameRes(currentDisplay(), 1920, 1080, 60) || cfg.display().Mode != "borderless" {
		t.Fatalf("fresh config display = %+v / %+v, want 1920x1080@60", cfg.display(), currentDisplay())
	}

	// Saved values round-trip through launcher.json with the display_* keys.
	cfg.DisplayWidth, cfg.DisplayHeight, cfg.DisplayRefresh = 2560, 1440, 144
	if err := saveConfigTo(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, k := range []string{`"display_width": 2560`, `"display_height": 1440`, `"display_refresh": 144`} {
		if !bytes.Contains(raw, []byte(k)) {
			t.Errorf("launcher.json missing %s:\n%s", k, raw)
		}
	}
	setDisplay(defaultDisplay())
	cfg2, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sameRes(cfg2.display(), 2560, 1440, 144) || !sameRes(currentDisplay(), 2560, 1440, 144) {
		t.Fatalf("reloaded display = %+v / %+v", cfg2.display(), currentDisplay())
	}

	// Out-of-range saved values fall back to the defaults per field.
	os.WriteFile(path, []byte(`{"display_width": 100, "display_height": 900, "display_refresh": 1000}`), 0o644)
	cfg3, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sameRes(cfg3.display(), 1920, 900, 60) {
		t.Errorf("invalid saved display = %+v, want 1920x900@60", cfg3.display())
	}

	for _, tc := range []struct {
		d  Display
		ok bool
	}{
		{Display{Width: 640, Height: 480, Refresh: 30}, true}, {Display{Width: 7680, Height: 4320, Refresh: 360}, true}, {Display{Width: 1920, Height: 1080, Refresh: 60}, true},
		{Display{Width: 639, Height: 1080, Refresh: 60}, false}, {Display{Width: 7681, Height: 1080, Refresh: 60}, false},
		{Display{Width: 1920, Height: 479, Refresh: 60}, false}, {Display{Width: 1920, Height: 4321, Refresh: 60}, false},
		{Display{Width: 1920, Height: 1080, Refresh: 29}, false}, {Display{Width: 1920, Height: 1080, Refresh: 361}, false},
	} {
		if err := tc.d.validate(); (err == nil) != tc.ok {
			t.Errorf("validate(%+v) = %v, want ok=%v", tc.d, err, tc.ok)
		}
	}
}

func TestDisplayPlaceholdersExpandForAnyGame(t *testing.T) {
	old := currentDisplay()
	t.Cleanup(func() { setDisplay(old) })
	setDisplay(Display{Width: 2560, Height: 1440, Refresh: 144})

	g := &Game{ID: "cod2"}
	got := g.expandFor([]string{"-w", "{width}", "{height}x{refresh}", "+set", "r_displayRefresh", "{fps}", "{name}", "{host}"}, "Bob", "10.0.0.2")
	want := []string{"-w", "2560", "1440x144", "+set", "r_displayRefresh", "144", "Bob", "10.0.0.2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expandFor = %v, want %v", got, want)
	}

	setDisplay(Display{}) // unset -> defaults
	if got := expand([]string{"{width},{height},{refresh}"}, "", ""); got[0] != "1920,1080,60" {
		t.Errorf("default expansion = %v", got)
	}
}

func TestHaloVidModeArgsAndMergeMigration(t *testing.T) {
	old := currentDisplay()
	t.Cleanup(func() { setDisplay(old) })
	setDisplay(Display{Width: 1600, Height: 900, Refresh: 75})

	h := haloTestGame(t.TempDir())
	want := []string{"-vidmode", "1600,900,75"}
	if got := h.expandFor(h.HostArgs, "Bob", "127.0.0.1"); !reflect.DeepEqual(got, want) {
		t.Errorf("default Halo host args = %v, want %v", got, want)
	}
	wantJoin := []string{"-vidmode", "1600,900,75", "-connect", "10.0.0.1:2302"}
	if got := h.expandFor(h.JoinArgs, "Bob", "10.0.0.1"); !reflect.DeepEqual(got, wantJoin) {
		t.Errorf("default Halo join args = %v, want %v", got, want)
	}

	// Older launcher.json: Halo without -vidmode gets it on host and join.
	oldSaved := []Game{{ID: "halo", Dir: `GAMES\HALO`, ClientExe: "haloce.exe"}}
	merged := mergeGames(oldSaved)
	var halo *Game
	for i := range merged {
		if merged[i].ID == "halo" {
			halo = &merged[i]
		}
	}
	if halo == nil {
		t.Fatal("halo missing after merge")
	}
	if !reflect.DeepEqual(halo.HostArgs, []string{"-vidmode", "{width},{height},{refresh}"}) ||
		!reflect.DeepEqual(halo.JoinArgs, []string{"-vidmode", "{width},{height},{refresh}", "-connect", "{host}:2302"}) {
		t.Errorf("migrated Halo args = %v / %v", halo.HostArgs, halo.JoinArgs)
	}

	// A customized -vidmode is kept as is, and other custom args are kept with -vidmode added.
	custom := mergeGames([]Game{{ID: "halo", HostArgs: []string{"-vidmode", "1024,768,60"}, JoinArgs: []string{"-nosound"}}})
	for i := range custom {
		if custom[i].ID != "halo" {
			continue
		}
		if !reflect.DeepEqual(custom[i].HostArgs, []string{"-vidmode", "1024,768,60"}) {
			t.Errorf("custom -vidmode clobbered: %v", custom[i].HostArgs)
		}
		if !reflect.DeepEqual(custom[i].JoinArgs, []string{"-nosound", "-vidmode", "{width},{height},{refresh}", "-connect", "{host}:2302"}) {
			t.Errorf("custom join args = %v", custom[i].JoinArgs)
		}
	}
	// Merging twice doesn't duplicate -vidmode.
	again := mergeGames(merged)
	for i := range again {
		if again[i].ID == "halo" && (strings.Count(strings.Join(again[i].HostArgs, " "), "-vidmode") != 1 ||
			strings.Count(strings.Join(again[i].JoinArgs, " "), "-connect") != 1) {
			t.Errorf("second merge duplicated -vidmode: %v", again[i].HostArgs)
		}
	}
	// Other games are untouched.
	for i := range merged {
		if merged[i].ID != "halo" && hasVidMode(merged[i].HostArgs) {
			t.Errorf("%s unexpectedly got -vidmode", merged[i].ID)
		}
	}
}

func TestDisplayEndpoint(t *testing.T) {
	old := currentDisplay()
	t.Cleanup(func() { setDisplay(old) })
	setDisplay(defaultDisplay())

	app := newTestApp(t, defaultConfig().Games)
	var saved *Config
	app.saveCfg = func(c Config) error { cc := c; saved = &cc; return nil }
	h := app.Handler()
	tok := joinNative(t, h, "Host")

	st := getState(t, h, tok)
	d, _ := st["display"].(map[string]any)
	if d == nil || d["width"] != float64(1920) || d["height"] != float64(1080) || d["refresh"] != float64(60) {
		t.Fatalf("state display = %v, want defaults", st["display"])
	}

	rec := postJSON(t, h, "/api/display", tok, `{"width":2560,"height":1440,"refresh":144}`, "127.0.0.1:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/display = %d %s", rec.Code, rec.Body.String())
	}
	if saved == nil || saved.DisplayWidth != 2560 || saved.DisplayHeight != 1440 || saved.DisplayRefresh != 144 {
		t.Errorf("display settings not saved: %+v", saved)
	}
	if !sameRes(currentDisplay(), 2560, 1440, 144) {
		t.Errorf("currentDisplay = %+v", currentDisplay())
	}
	st = getState(t, h, tok)
	d, _ = st["display"].(map[string]any)
	if d == nil || d["width"] != float64(2560) || d["refresh"] != float64(144) {
		t.Errorf("state display after save = %v", st["display"])
	}

	// fps is accepted as an alias of refresh.
	rec = postJSON(t, h, "/api/display", tok, `{"width":1280,"height":720,"fps":120}`, "127.0.0.1:5000")
	if rec.Code != http.StatusOK || !sameRes(currentDisplay(), 1280, 720, 120) {
		t.Errorf("fps alias: %d %s %+v", rec.Code, rec.Body.String(), currentDisplay())
	}

	for _, bad := range []string{`{"width":320,"height":720,"refresh":60}`, `{"width":1920,"height":1080,"refresh":10}`, `{"width":1920,"height":5000,"refresh":60}`, `{"width":1920,"height":0}`} {
		rec = postJSON(t, h, "/api/display", tok, bad, "127.0.0.1:5000")
		if rec.Code == http.StatusOK {
			t.Errorf("%s: accepted, want rejection", bad)
		}
	}
	if !sameRes(currentDisplay(), 1280, 720, 120) {
		t.Errorf("rejected request changed display: %+v", currentDisplay())
	}

	// Saved config marshals with the display_* keys.
	b, _ := json.Marshal(app.cfg)
	if !bytes.Contains(b, []byte(`"display_refresh":120`)) {
		t.Errorf("config JSON missing display_refresh: %s", b)
	}
}

func sameRes(d Display, w, h, r int) bool {
	return d.Width == w && d.Height == h && d.Refresh == r
}
