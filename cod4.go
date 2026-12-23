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

// gameMode is a mode the host can pick in the lobby.
type gameMode struct {
	ID   string `json:"id"` // what the game calls it (g_gametype)
	Name string `json:"name"`
}

var cod4Modes = []gameMode{
	{"dm", "Free for All"},
	{"war", "Team Deathmatch"},
	{"dom", "Domination"},
	{"sd", "Search and Destroy"},
	{"koth", "Headquarters"},
}

// Modes lists the modes the host can pick for this game, the default first.
func (g *Game) Modes() []gameMode {
	if g.isCOD4() {
		return cod4Modes
	}
	return nil
}

// resolveMode checks the mode the host picked. Empty means the default.
func (g *Game) resolveMode(choice string) (gameMode, error) {
	modes := g.Modes()
	if len(modes) == 0 {
		return gameMode{}, nil
	}
	if choice == "" {
		return modes[0], nil
	}
	for _, m := range modes {
		if m.ID == choice {
			return m, nil
		}
	}
	return gameMode{}, errors.New("Unknown game mode.")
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

// cod4Display is the settings for a window of the given size. The launcher
// removes the window's border once it opens.
func cod4Display(t tile) [][2]string {
	if t.W <= 0 || t.H <= 0 {
		return nil
	}
	return [][2]string{
		{"r_fullscreen", "0"},
		{"r_mode", "1280x720"},
		{"r_customMode", fmt.Sprintf("%dx%d", t.W, t.H)}, // used instead of r_mode
		{"vid_xpos", strconv.Itoa(t.X)},
		{"vid_ypos", strconv.Itoa(t.Y)},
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
func prepareCOD4(root, dir string, seat cod4Seat, args []string, t tile) ([]string, error) {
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
	display := cod4Display(t)
	if err := setCOD4ProfileSettings(root, seat.Name, append(settings, display...)); err != nil {
		return nil, fmt.Errorf("saving the Call of Duty 4 settings: %w", err)
	}
	for _, d := range display {
		args = setDvar(args, d[0], d[1])
	}
	return args, nil
}

// matchLabel is the map and, for games with modes, the mode: "mp_crash, Domination".
func matchLabel(gameMap string, mode gameMode) string {
	if mode.Name == "" {
		return gameMap
	}
	return gameMap + ", " + mode.Name
}
