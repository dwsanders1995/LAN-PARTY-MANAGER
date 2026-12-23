package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Host map picker: the host chooses which map the listen server starts on
// for games launched with +map <name> (Team Fortress Classic, Quake III
// Arena, Call of Duty 2 and Call of Duty 4), and for Halo (started on its
// host's own Halo through lpm_host_init.txt, or on its dedicated server when
// haloceded.exe or haloded.exe is in the Halo folder).

// stockMaps are the maps offered when a game's own map files aren't scanned
// (or can't be). The first entry is the game's usual default.
var stockMaps = map[string][]string{
	"tfc": {"2fort", "well", "badlands", "dustbowl", "rock2", "warpath", "casbah", "crossover2",
		"cz2", "epicenter", "flagrun", "hunted", "push", "ravelin", "avanti"},
	"quake3": {"q3dm17", "q3dm1", "q3dm2", "q3dm4", "q3dm6", "q3dm7", "q3dm8", "q3dm9", "q3dm11",
		"q3dm12", "q3dm13", "q3dm14", "q3dm15", "q3tourney2", "q3tourney4", "q3ctf1", "q3ctf2",
		"q3ctf3", "q3ctf4"},
	"cod2": {"mp_toujane", "mp_carentan", "mp_burgundy", "mp_dawnville", "mp_matmata", "mp_breakout",
		"mp_brecourt", "mp_decoy", "mp_downtown", "mp_farmhouse", "mp_leningrad", "mp_railyard",
		"mp_trainstation"},
	"cod4": {"mp_crash", "mp_shipment", "mp_killhouse", "mp_backlot", "mp_bloc", "mp_bog",
		"mp_broadcast", "mp_cargoship", "mp_citystreets", "mp_convoy", "mp_countdown", "mp_crossfire",
		"mp_farm", "mp_overgrown", "mp_pipeline", "mp_showdown", "mp_strike", "mp_vacant"},
}

// mapNameRE is what a map name may contain: letters, digits, _ and -. That
// rules out spaces, quotes, semicolons, slashes, dots and anything else that
// could add console commands to the launch arguments.
var mapNameRE = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

// validMapName reports whether name is safe to pass after +map.
func validMapName(name string) bool {
	return mapNameRE.MatchString(name) && !strings.Contains(name, "..")
}

// mapArgIndex returns the index of the map name after +map in args, or -1.
func mapArgIndex(args []string) int {
	for i := 0; i+1 < len(args); i++ {
		if strings.EqualFold(args[i], "+map") {
			return i + 1
		}
	}
	return -1
}

// SupportsMaps reports whether the host can pick this game's map.
func (g *Game) SupportsMaps() bool {
	if g == nil || g.Browser() {
		return false
	}
	if g.isHalo() {
		return true
	}
	if _, ok := stockMaps[strings.ToLower(g.ID)]; !ok {
		return false
	}
	return g.isTFC() || mapArgIndex(g.HostArgs) >= 0
}

// defaultMap is the map the game hosts on when none is picked: the +map in
// its host arguments, or the usual stock default.
func (g *Game) defaultMap() string {
	id := strings.ToLower(g.ID)
	if g.isHalo() {
		return haloStockMaps[0]
	}
	if i := mapArgIndex(g.HostArgs); i >= 0 && validMapName(g.HostArgs[i]) {
		return g.HostArgs[i]
	}
	if g.isTFC() {
		if i := mapArgIndex(defaultTFCHostArgs); i >= 0 {
			return defaultTFCHostArgs[i]
		}
	}
	if list := stockMaps[id]; len(list) > 0 {
		return list[0]
	}
	return ""
}

// resolveMap turns the map the host picked into the map to launch. An empty
// choice means the default; an unsafe name is an error.
func (g *Game) resolveMap(choice string) (string, error) {
	choice = strings.TrimSpace(choice)
	if g.isHalo() {
		if strings.HasSuffix(strings.ToLower(choice), ".map") {
			choice = choice[:len(choice)-4]
		}
		if choice == "" {
			return g.defaultMap(), nil
		}
		if !validHaloMapName(choice) {
			return "", errBadHaloMap
		}
		return choice, nil
	}
	if strings.HasSuffix(strings.ToLower(choice), ".bsp") {
		choice = choice[:len(choice)-4]
	}
	if choice == "" {
		return g.defaultMap(), nil
	}
	if !validMapName(choice) {
		return "", errBadMap
	}
	return choice, nil
}

var errBadMap = mapError("Map names can only use letters, numbers, _ and -.")

var errBadHaloMap = mapError("Halo map names can only use letters, numbers, spaces, _ and -.")

type mapError string

func (e mapError) Error() string { return string(e) }

// hostArgsForMap returns the host arguments with +map set to m, without
// changing args itself.
func hostArgsForMap(args []string, m string) []string {
	out := append([]string(nil), args...)
	if m == "" {
		return out
	}
	if i := mapArgIndex(out); i >= 0 {
		out[i] = m
		return out
	}
	return append(out, "+map", m)
}

// Maps lists the maps the host can pick for this game, the default first,
// then the rest alphabetically. TFC maps are scanned from the installed
// files (or Half-Life.zip) and topped up with the stock list.
func (g *Game) Maps() []string {
	if !g.SupportsMaps() {
		return nil
	}
	id := strings.ToLower(g.ID)
	seen := map[string]bool{}
	var list []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		key := strings.ToLower(name)
		valid := validMapName(name)
		if id == "halo" {
			valid = validHaloMapName(name)
		}
		if !valid || seen[key] {
			return
		}
		seen[key] = true
		list = append(list, name)
	}
	def := g.defaultMap()
	add(def)
	if id == "halo" {
		for _, m := range scanHaloMaps(g.haloRoot()) {
			add(m)
		}
		for _, m := range haloStockMaps {
			add(m)
		}
	}
	if id == "tfc" {
		for _, m := range scanTFCMaps(g.dir()) {
			add(m)
		}
	}
	stock := stockMaps[id]
	if g.isCOD4() {
		if installed := scanCOD4Maps(g.cod4Root()); len(installed) > 0 {
			stock = installed
		}
	}
	for _, m := range stock {
		add(m)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if strings.EqualFold(list[i], def) != strings.EqualFold(list[j], def) {
			return strings.EqualFold(list[i], def)
		}
		return strings.ToLower(list[i]) < strings.ToLower(list[j])
	})
	return list
}

// scanTFCMaps finds tfc/maps/*.bsp in the extracted TFC install under dir,
// or, if nothing is extracted yet, inside Half-Life.zip.
// The host lobby asks for the map list every second, so scanned TFC map
// lists are cached until the maps folder (or Half-Life.zip) changes, and
// rechecked at most every tfcMapCacheTTL.
const tfcMapCacheTTL = 5 * time.Second

type tfcMapCacheEntry struct {
	key     string
	maps    []string
	checked time.Time
}

var (
	tfcMapCacheMu sync.Mutex
	tfcMapCache   = map[string]tfcMapCacheEntry{}
	tfcMapScans   int // scans actually performed (tests)
)

func stamp(path string) string {
	if path == "" {
		return "-"
	}
	st, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", st.ModTime().UnixNano(), st.Size())
}

// tfcMapScanKey changes whenever the TFC install location, its tfc/maps
// folder, or Half-Life.zip changes.
func tfcMapScanKey(dir string) string {
	root := locateTFCRoot(dir)
	maps := ""
	if root != "" {
		if tfc := findChildCI(root, "tfc"); tfc != "" {
			maps = findChildCI(tfc, "maps")
		}
	}
	return root + "|" + maps + "|" + stamp(maps) + "|" + stamp(findTFCZip(dir))
}

func scanTFCMaps(dir string) []string {
	if dir == "" || !tfcIsDir(dir) {
		return nil
	}
	now := time.Now()
	tfcMapCacheMu.Lock()
	if c, ok := tfcMapCache[dir]; ok && now.Sub(c.checked) < tfcMapCacheTTL {
		tfcMapCacheMu.Unlock()
		return append([]string(nil), c.maps...)
	}
	tfcMapCacheMu.Unlock()

	key := tfcMapScanKey(dir)
	tfcMapCacheMu.Lock()
	if c, ok := tfcMapCache[dir]; ok && c.key == key {
		c.checked = now
		tfcMapCache[dir] = c
		tfcMapCacheMu.Unlock()
		return append([]string(nil), c.maps...)
	}
	tfcMapCacheMu.Unlock()

	maps := scanTFCMapsUncached(dir)
	tfcMapCacheMu.Lock()
	tfcMapScans++
	tfcMapCache[dir] = tfcMapCacheEntry{key: key, maps: maps, checked: now}
	tfcMapCacheMu.Unlock()
	return append([]string(nil), maps...)
}

func scanTFCMapsUncached(dir string) []string {
	if root := locateTFCRoot(dir); root != "" {
		if maps := tfcMapsInRoot(root); len(maps) > 0 {
			return maps
		}
	}
	if z := findTFCZip(dir); z != "" {
		return tfcMapsInZip(z)
	}
	return nil
}

func bspMapName(name string) string {
	if !strings.EqualFold(filepath.Ext(name), ".bsp") {
		return ""
	}
	return name[:len(name)-len(".bsp")]
}

func tfcMapsInRoot(root string) []string {
	tfc := findChildCI(root, "tfc")
	if tfc == "" {
		return nil
	}
	maps := findChildCI(tfc, "maps")
	if maps == "" || !tfcIsDir(maps) {
		return nil
	}
	entries, err := os.ReadDir(maps)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if m := bspMapName(e.Name()); m != "" {
			out = append(out, m)
		}
	}
	return out
}

// tfcMapsInZip lists tfc/maps/*.bsp entries in a Half-Life zip, wherever the
// Half-Life folder sits inside it (Half-Life/tfc/maps/..., tfc/maps/...).
func tfcMapsInZip(zipPath string) []string {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil
	}
	defer zr.Close()
	var out []string
	for _, f := range zr.File {
		name := normZipName(f.Name)
		if unsafeZipName(name) || strings.HasSuffix(name, "/") {
			continue
		}
		parts := strings.Split(name, "/")
		n := len(parts)
		if n < 3 || !strings.EqualFold(parts[n-2], "maps") || !strings.EqualFold(parts[n-3], "tfc") {
			continue
		}
		if m := bspMapName(parts[n-1]); m != "" {
			out = append(out, m)
		}
	}
	return out
}
