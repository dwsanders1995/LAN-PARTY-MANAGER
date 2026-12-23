package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Call of Duty 4 refuses to load a map or connect until a player profile is
// chosen, so the launcher makes one with the player's lobby name and selects
// it before the game starts.

const cod4Exe = "iw3mp.exe"

func (g *Game) isCOD4() bool { return g != nil && strings.EqualFold(g.ID, "cod4") }

// cod4Root is the folder iw3mp.exe runs from.
func (g *Game) cod4Root() string {
	return filepath.Dir(filepath.Join(g.dir(), normPath(g.clientExe())))
}

// cod4ProfileName turns a player's name into a safe profile folder name.
func cod4ProfileName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		case r == ' ':
			return '_'
		}
		return -1
	}, cleanName(name))
	if name == "" {
		return "Player"
	}
	// CON, NUL, COM1 and so on can't be folder names on Windows
	switch u := strings.ToUpper(name); {
	case u == "CON", u == "PRN", u == "AUX", u == "NUL",
		len(u) == 4 && (strings.HasPrefix(u, "COM") || strings.HasPrefix(u, "LPT")):
		return "Player_" + name
	}
	return name
}

// prepareCOD4Profile selects the profile for name in the game folder root,
// creating it if needed. A profile that already exists keeps its settings.
func prepareCOD4Profile(root, name string) error {
	profile := cod4ProfileName(name)
	profiles := filepath.Join(root, "players", "profiles")
	dir := filepath.Join(profiles, profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating the Call of Duty 4 profile: %w", err)
	}
	cfg := filepath.Join(dir, "config_mp.cfg")
	if _, err := os.Stat(cfg); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(cfg, []byte("seta name \""+cleanName(name)+"\"\r\n"), 0o644); err != nil {
			return fmt.Errorf("creating the Call of Duty 4 profile: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(profiles, "active.txt"), []byte(profile), 0o644); err != nil {
		return fmt.Errorf("selecting the Call of Duty 4 profile: %w", err)
	}
	return nil
}

// isCOD4PlayersDir reports whether path is a Call of Duty 4 install's players
// folder: each PC's own profiles, controls and stats, which are never synced.
func isCOD4PlayersDir(path string) bool {
	if !strings.EqualFold(filepath.Base(path), "players") {
		return false
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(path), cod4Exe))
	return err == nil && info.Mode().IsRegular()
}

// scanCOD4Maps lists the multiplayer maps installed under root. Version 1.0
// lacks the maps later patches added.
func scanCOD4Maps(root string) []string {
	files, _ := filepath.Glob(filepath.Join(escapeGlob(root), "zone", "*", "mp_*.ff"))
	var out []string
	for _, f := range files {
		m := strings.TrimSuffix(strings.ToLower(filepath.Base(f)), ".ff")
		if !strings.HasSuffix(m, "_load") {
			out = append(out, m)
		}
	}
	return out
}

// escapeGlob keeps [ in a folder name from being read as a pattern.
func escapeGlob(p string) string { return strings.ReplaceAll(p, "[", "[[]") }

// cod4Modes are the gametypes the host can pick, named as the game knows them
// (g_gametype), the default first.
var cod4Modes = []haloGametype{
	{"dm", "Free for All"},
	{"war", "Team Deathmatch"},
	{"dom", "Domination"},
	{"sd", "Search and Destroy"},
	{"koth", "Headquarters"},
}

// resolveCOD4Mode checks the gametype the host picked. Empty means the default.
func resolveCOD4Mode(choice string) (string, error) {
	if choice == "" {
		return cod4Modes[0].ID, nil
	}
	for _, m := range cod4Modes {
		if m.ID == choice {
			return m.ID, nil
		}
	}
	return "", mapError("Unknown Call of Duty 4 game mode.")
}

// setDvar returns args with "+set key value", replacing an earlier value. New
// settings go first, since they must come before +map and +connect.
func setDvar(args []string, key, value string) []string {
	out := append([]string(nil), args...)
	for i := 0; i+2 < len(out); i++ {
		if strings.EqualFold(out[i], "+set") && strings.EqualFold(out[i+1], key) {
			out[i+2] = value
			return out
		}
	}
	return append([]string{"+set", key, value}, out...)
}

// cod4Screen is how one copy of the game is shown.
type cod4Screen struct {
	rect ScreenRect
	mode string // displayModeBorderless, displayModeWindowed or displayModeFullscreen
	// monitor is the full screen monitor's Direct3D adapter, counted from 1 (0: automatic)
	monitor int
}

// cod4Screens places everyone on this PC by its display settings. One player
// gets the chosen monitor and display mode; split screen is always borderless.
func cod4Screens(locals []localPlayer, d Display, ms []Monitor) []cod4Screen {
	if len(locals) > 1 {
		out := make([]cod4Screen, len(locals))
		for i, r := range splitRectsByMonitor(splitMonitorIDs(locals, d, ms), ms) {
			out[i] = cod4Screen{rect: r, mode: displayModeBorderless}
		}
		return out
	}
	m := findMonitor(ms, d.Monitor)
	s := cod4Screen{rect: m.rect(), mode: d.Mode}
	switch d.Mode {
	case displayModeWindowed: // centered, leaving room for the title bar
		w, h := min(d.Width, m.Width*9/10), min(d.Height, m.Height*9/10)
		s.rect = ScreenRect{X: m.X + (m.Width-w)/2, Y: m.Y + (m.Height-h)/2, W: w, H: h}
	case displayModeFullscreen:
		s.monitor = m.d3dAdapter() + 1 // r_monitor counts adapters from 1
	}
	return []cod4Screen{s}
}

// settings is what the game needs to be told. The launcher removes a
// borderless window's border once it opens.
func (s cod4Screen) settings() [][2]string {
	size := fmt.Sprintf("%dx%d", s.rect.W, s.rect.H)
	if s.mode == displayModeFullscreen {
		return [][2]string{{"r_fullscreen", "1"}, {"r_mode", size}, {"r_customMode", ""}, {"r_monitor", strconv.Itoa(s.monitor)}}
	}
	return [][2]string{
		{"r_fullscreen", "0"},
		{"r_mode", "1280x720"},
		{"r_customMode", size}, // used instead of r_mode
		{"r_monitor", "0"},
		{"vid_xpos", strconv.Itoa(s.rect.X)},
		{"vid_ypos", strconv.Itoa(s.rect.Y)},
	}
}

// setCOD4ProfileSettings puts settings in the saved profile, replacing their
// old values, because the game loads the profile after its arguments.
func setCOD4ProfileSettings(root, name string, settings [][2]string) error {
	path := filepath.Join(root, "players", "profiles", cod4ProfileName(name), "config_mp.cfg")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	replaced := func(key string) bool {
		for _, s := range settings {
			if strings.EqualFold(s[0], key) {
				return true
			}
		}
		return false
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.HasPrefix(f[0], "set") && replaced(f[1]) {
			continue
		}
		lines = append(lines, line)
	}
	text := strings.TrimRight(strings.Join(lines, "\r\n"), "\r\n") + "\r\n"
	for _, s := range settings {
		text += fmt.Sprintf("seta %s \"%s\"\r\n", s[0], s[1])
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// cod4Marker is left in the game folder while the game runs. If it is still
// there at the next start, the game asks whether to run in safe mode.
const cod4Marker = "__iw3mp"

// isCOD4RuntimeFile reports whether path is a file Call of Duty 4 writes for
// itself on each PC, or a note about its CD key. Neither is ever synced.
func isCOD4RuntimeFile(path string) bool {
	dir := filepath.Dir(path)
	switch strings.ToLower(filepath.Base(path)) {
	case cod4Marker, "servercache.dat", "hunkusage.dat":
	case "pbcl.db", "pbsv.dat":
		dir = filepath.Dir(dir)
	default:
		// a note with someone's CD key in it must not go to everyone
		if name := strings.ToLower(filepath.Base(path)); !strings.HasSuffix(name, ".txt") || !strings.Contains(name, "key") {
			return false
		}
	}
	info, err := os.Stat(filepath.Join(dir, cod4Exe))
	return err == nil && info.Mode().IsRegular()
}

// cod4HardwareSaved reports whether the profile holds the hardware details the
// game saves once it has set itself up for this PC.
func cod4HardwareSaved(root, name string) bool {
	data, err := os.ReadFile(filepath.Join(root, "players", "profiles", cod4ProfileName(name), "config_mp.cfg"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && strings.EqualFold(f[1], "sys_configSum") {
			sum := strings.Trim(f[2], `"`)
			return sum != "" && sum != "0"
		}
	}
	return false
}

// prepareCOD4 gets a seat's profile and settings ready and returns the
// arguments to start the game with. root is the installed game, which holds
// the profiles, and dir the copy the seat runs, which may be root itself.
func prepareCOD4(root, dir string, seat cod4Seat, args []string, screen cod4Screen) ([]string, error) {
	if err := os.Remove(filepath.Join(dir, cod4Marker)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("clearing Call of Duty 4's safe mode question: %w", err)
	}
	profile := filepath.Join(root, "players", "profiles", cod4ProfileName(seat.Name))
	if err := setCOD4Controls(profile, seat.Pad != noPad); err != nil {
		return nil, fmt.Errorf("setting up the Call of Duty 4 controls: %w", err)
	}
	// A new profile plays the intro first, and the game then forgets to
	// connect to the host, so mark the intro as played.
	settings := [][2]string{{"com_introPlayed", "1"}}
	if !cod4HardwareSaved(root, seat.Name) {
		// The game then sets itself up for this PC without asking. Left at 1
		// with no hardware details saved, it asks about new hardware instead.
		settings = append(settings, [2]string{"com_recommendedSet", "0"})
	}
	display := screen.settings()
	if err := setCOD4ProfileSettings(root, seat.Name, append(settings, display...)); err != nil {
		return nil, fmt.Errorf("saving the Call of Duty 4 settings: %w", err)
	}
	for _, d := range display {
		if d[1] != "" { // an empty value is only cleared in the profile
			args = setDvar(args, d[0], d[1])
		}
	}
	return args, nil
}

// matchLabel is the map and, for Call of Duty 4, the mode: "mp_crash, Domination".
func (g *Game) matchLabel(gameMap, gametype string) string {
	if g.isCOD4() {
		for _, m := range cod4Modes {
			if m.ID == gametype {
				return gameMap + ", " + m.Name
			}
		}
	}
	return gameMap
}
