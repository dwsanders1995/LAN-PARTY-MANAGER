package main

import (
	"encoding/json"
	"fmt"
	"lanlauncher/arena"
	"os"
	"path/filepath"
	"strings"
)

// Game describes how to host and join one game.
// In argument lists, {name} is replaced with the player's name and
// {host} with the IP address of the player hosting the game.
type Game struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind "browser" is a game built into the launcher: the host's launcher
	// serves it and every player opens it in a browser window. It has no
	// files, so Dir, ClientExe and the argument lists are unused.
	Kind      string `json:"kind,omitempty"`
	Dir       string `json:"dir"`       // folder holding the game, relative to the launcher
	ClientExe string `json:"clientExe"` // game program, relative to Dir
	// AltClientExes are other programs that run the game, tried in order when
	// ClientExe is missing (such as the original quake3.exe from a player's own copy).
	AltClientExes []string `json:"altClientExes,omitempty"`
	// FindAnyExe lets the launcher find the game's program anywhere in its
	// folder (a few levels down) when none of the named programs is there,
	// so players can drop their install in as it is.
	FindAnyExe bool `json:"findAnyExe,omitempty"`
	// RomExts are disc image types for games played through an emulator:
	// {rom} in the arguments becomes the first such file in the folder.
	RomExts    []string `json:"romExts,omitempty"`
	HostArgs   []string `json:"hostArgs"`   // client arguments for the player who hosts
	JoinArgs   []string `json:"joinArgs"`   // client arguments for everyone who joins
	ServerExe  string   `json:"serverExe"`  // optional dedicated server started by the host first
	ServerArgs []string `json:"serverArgs"` // arguments for ServerExe
	JoinDelay  int      `json:"joinDelaySeconds"`
	SetupHelp  string   `json:"setupHelp"` // shown when the game files are missing

	// DataFiles are game data files (relative to Dir) every player needs.
	DataFiles []string `json:"dataFiles"`
	// Steam says where to copy the data from when the player owns the game on Steam.
	Steam *SteamSource `json:"steam,omitempty"`
}

// SteamSource says how to copy a player's own copy of the game into the game
// folder: found automatically in their Steam library, a GOG install or a
// usual install folder, or in a folder they pick with "Locate game folder".
type SteamSource struct {
	Folder  string   `json:"folder"`            // folder under steamapps\common, e.g. "Quake 3 Arena"
	Names   []string `json:"names,omitempty"`   // other folder names the game is often installed as
	Copy    []string `json:"copy"`              // data files or folders to copy, relative to the install and to Dir
	Program []string `json:"program,omitempty"` // also copied when this launcher lacks ClientExe and the install has it
}

type Config struct {
	PlayerName   string `json:"playerName"`
	LobbyAddress string `json:"lobbyAddress"` // host's public address, for players outside the LAN
	// LastAddress is the last host address this PC joined by, kept when a
	// later join leaves the address empty, so the join screen offers it again.
	LastAddress string `json:"lastAddress,omitempty"`
	LobbyPort   int    `json:"lobbyPort"` // UDP port launchers use to find each other
	WebPort     int    `json:"webPort"`   // TCP port of the lobby page
	// ArenaPort is the TCP port the host serves Overcharge on. It is separate
	// from WebPort so it can be forwarded for internet players without also
	// exposing the LAN game-file sync.
	ArenaPort int `json:"arenaPort"`
	// OverchargeBots is how many players bots fill an Overcharge match up
	// to; 0 means no bots. The host can change it from the game's menu.
	OverchargeBots int `json:"overchargeBots"`
	// OverchargeRules are the host's match settings (weapons, respawn,
	// health), changed from the game's Esc menu.
	OverchargeRules *arena.Rules `json:"overchargeRules,omitempty"`
	// Spotify: the host's playlist (as an embed URL), their Spotify app's
	// Client ID, and the sign-in that lets the launcher queue songs.
	SpotifyPlaylist string `json:"spotifyPlaylist,omitempty"`
	SpotifyClientID string `json:"spotifyClientId,omitempty"`
	SpotifyRefresh  string `json:"spotifyRefresh,omitempty"`
	// LastRole is what the player picked last time the launcher started
	// (host or client); the start screen picks it again for them.
	LastRole string `json:"lastRole,omitempty"`
	// SetupGuideURL is shown to players joining from outside the host's
	// network. Empty hides the link.
	SetupGuideURL string `json:"setupGuideURL"`
	// Display: this PC's global resolution and refresh rate, used by game
	// arguments through {width}, {height}, {refresh} and {fps}. Unset or
	// out-of-range values mean 1920x1080 at 60 Hz.
	DisplayWidth   int `json:"display_width,omitempty"`
	DisplayHeight  int `json:"display_height,omitempty"`
	DisplayRefresh int `json:"display_refresh,omitempty"`
	// DisplayMonitor is the monitor games open on (device id; empty = primary).
	DisplayMonitor string `json:"display_monitor,omitempty"`
	// DisplayMode is borderless (default), windowed or fullscreen.
	DisplayMode string `json:"display_mode,omitempty"`
	// SplitLayout is per-monitor or single for split screen on this PC.
	SplitLayout string `json:"split_layout,omitempty"`
	Games       []Game `json:"games"`
}

// defaultSetupGuide is the host's folder of setup readme files.
const defaultSetupGuide = "https://drive.google.com/drive/folders/1dxWhTZZ-BXCAzMeFlABqE0KbWuGfuWq-?usp=drive_link"

func defaultConfig() Config {
	return Config{
		LobbyPort:      28999,
		WebPort:        28080,
		ArenaPort:      27970,
		OverchargeBots: 4,
		SetupGuideURL:  defaultSetupGuide,
		Games: []Game{
			overchargeGame(),
			quake3Game(),
			{
				ID: "cod2", Name: "Call of Duty 2", Dir: gameDir("COD_2"), FindAnyExe: true,
				ClientExe: "CoD2MP_s.exe", AltClientExes: []string{"CoD2MP.exe", "CoD2SP_s.exe"},
				// the host starts a listen server and everyone connects to it
				HostArgs: []string{"+set", "name", "{name}", "+set", "sv_hostname", "{name}", "+set", "sv_punkbuster", "0",
					"+set", "g_gametype", "dm", "+map", "mp_toujane"},
				JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
				JoinDelay: 12,
				SetupHelp: "Put your Call of Duty 2 install (with CoD2MP_s.exe) in the GAMES\\COD_2 folder.",
			},
			{
				ID: "cod4", Name: "Call of Duty 4: Modern Warfare", Dir: gameDir("COD_4"), FindAnyExe: true,
				ClientExe: "iw3mp.exe",
				HostArgs: []string{"+set", "name", "{name}", "+set", "sv_hostname", "{name}", "+set", "sv_punkbuster", "0",
					"+set", "g_gametype", "dm", "+map", "mp_crash"},
				JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
				JoinDelay: 15,
				SetupHelp: "Put COD_4.zip (unpacked automatically the first time the game starts or is joined; the zip itself is kept) or your Call of Duty 4 install (with iw3mp.exe) in the GAMES\\COD_4 folder.",
			},
			{
				ID: "diablo2", Name: "Diablo II", Dir: gameDir("DIABLO_2"), FindAnyExe: true,
				ClientExe: "Game.exe", AltClientExes: []string{"Diablo II.exe", "D2R.exe"},
				SetupHelp: "Put your Diablo II install (with Game.exe or Diablo II.exe) in the GAMES\\DIABLO_2 folder. Everyone's game opens; the host creates a TCP/IP game and the others join it.",
			},
			{
				ID: "halo", Name: "Halo: Combat Evolved", Dir: gameDir("HALO"), FindAnyExe: true,
				ClientExe: "haloce.exe", AltClientExes: []string{"halo.exe"},
				// -vidmode takes this PC's global resolution and refresh rate.
				HostArgs: append([]string(nil), haloVidModeArgs...),
				// Everyone who joins connects straight to the host's game on UDP 2302.
				JoinArgs:  append(append([]string(nil), haloVidModeArgs...), haloConnectJoinArgs...),
				JoinDelay: 5,
				SetupHelp: "Put Halo.zip (unpacked automatically the first time it starts or is joined) or your Halo PC or Halo Custom Edition install (with halo.exe or haloce.exe) in the GAMES\\HALO folder. The host picks the map and gametype in the launcher, and the host's Halo starts that match automatically. Everyone who joins connects to the host's game automatically (-connect <host>:2302). If Halo's dedicated server (haloceded.exe for Custom Edition, or haloded.exe) is also in the GAMES\\HALO folder, the launcher runs the match on it instead, with the host joining it too.",
			},
			{
				ID: "nfsu2", Name: "Need for Speed: Underground 2", Dir: gameDir("NFSU2"), FindAnyExe: true,
				ClientExe: "speed2.exe",
				SetupHelp: "Put your Need for Speed Underground 2 install (with speed2.exe) in the GAMES\\NFSU2 folder. Everyone's game opens; the host creates a LAN race and the others join it.",
			},
			{
				ID: "golf", Name: "Golf With Your Friends", Dir: gameDir("GOLF_WITH_FRIENDS"), FindAnyExe: true,
				ClientExe: "Golf With Your Friends.exe", AltClientExes: []string{"GolfWithYourFriends.exe"},
				SetupHelp: "Put your Golf With Your Friends install (with Golf With Your Friends.exe) in the GAMES\\GOLF_WITH_FRIENDS folder. Everyone's game opens; the host makes a lobby in the game and the others join it.",
			},
			{
				ID: "tfc", Name: "Team Fortress Classic", Dir: gameDir("TEAM_FORTRESS_CLASSIC"),
				ClientExe: xashExeName, AltClientExes: []string{"hl.exe", "tfc.exe"},
				// Xash3D FWGS is bundled in the launcher and deployed automatically on launch.
				// The host starts a LAN listen server straight into 2fort Capture the Flag.
				HostArgs:  append([]string(nil), defaultTFCHostArgs...),
				JoinArgs:  append([]string(nil), defaultTFCJoinArgs...),
				JoinDelay: 12,
				SetupHelp: "Put Half-Life.zip or a Half-Life install with Team Fortress Classic (hl.exe and the tfc folder) in the GAMES\\TEAM_FORTRESS_CLASSIC folder. Steam-free Xash3D is bundled and prepared automatically when launching.",
			},
			ps2Game("burnout3", "Burnout 3: Takedown", "BURNOUT_3", "xemu.exe"),
			ps2Game("twistedmetal", "Twisted Metal: Black", "TWISTED_METAL_BLACK"),
		},
	}
}

// quake3Game is Quake III Arena on ioquake3 (or the player's own quake3.exe).
func quake3Game() Game {
	return Game{
		ID:        "quake3",
		Name:      "Quake III Arena: Free-for-all",
		Dir:       gameDir("QUAKE_3"),
		ClientExe: "ioquake3.x86_64.exe",
		// Quake III 1.32 (Steam, GOG, CD) speaks the same network protocol
		// as ioquake3, so a player's own quake3.exe works too.
		AltClientExes: []string{"quake3.exe", "ioquake3.exe"},
		// The host runs a listen server: free-for-all (g_gametype 0) on
		// The Longest Yard. sv_strictAuth 0 lets players in without a CD key
		// check, since id's key server is long gone.
		HostArgs: []string{"+set", "name", "{name}", "+set", "sv_hostname", "{name}",
			"+set", "g_gametype", "0", "+set", "sv_maxclients", "16", "+set", "fraglimit", "25",
			"+set", "timelimit", "15", "+set", "sv_strictAuth", "0", "+map", "q3dm17"},
		JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
		JoinDelay: 5,
		DataFiles: []string{`baseq3\pak0.pk3`},
		Steam: &SteamSource{Folder: "Quake 3 Arena",
			Names: []string{"Quake III Arena", "Quake III", "Quake3", "Quake 3"},
			Copy: []string{
				`baseq3\pak0.pk3`, `baseq3\pak1.pk3`, `baseq3\pak2.pk3`, `baseq3\pak3.pk3`, `baseq3\pak4.pk3`,
				`baseq3\pak5.pk3`, `baseq3\pak6.pk3`, `baseq3\pak7.pk3`, `baseq3\pak8.pk3`},
			Program: []string{"quake3.exe"}},
		SetupHelp: "Put Quake III in the GAMES\\QUAKE_3 folder: quake3.zip (unpacked automatically the first time it starts), or the game files (ioquake3.x86_64.exe or quake3.exe, and baseq3\\pak0.pk3), or choose the folder where it is installed.",
	}
}

// ps2Game is a console game played through an emulator (PCSX2) kept in its
// GAMES folder with the player's own disc image. The disc image found in the
// folder is passed to the emulator.
func ps2Game(id, name, folder string, extraExes ...string) Game {
	return Game{
		ID: id, Name: name, Dir: gameDir(folder), FindAnyExe: true,
		ClientExe:     "pcsx2-qt.exe",
		AltClientExes: append([]string{"pcsx2.exe", "pcsx2x64.exe", "pcsx2-avx2.exe", "pcsx2-qtx64.exe", "pcsx2-qtx64-avx2.exe"}, extraExes...),
		RomExts:       []string{".iso", ".chd", ".cso", ".zso", ".bin", ".img", ".gz"},
		HostArgs:      []string{"{rom}"},
		JoinArgs:      []string{"{rom}"},
		SetupHelp: fmt.Sprintf("Put an emulator (such as PCSX2) and your own %s disc image (.iso or .chd) in the GAMES\\%s folder. "+
			"The launcher opens the emulator with the disc image it finds there.", name, folder),
	}
}

// gameDir is the default folder of a game: GAMES\<folder> beside the
// LAUNCHER folder in a release ("LAN LAUNCHER V1.6.1\LAUNCHER" and
// "LAN LAUNCHER V1.6.1\GAMES"), or a GAMES folder next to the launcher.
func gameDir(folder string) string {
	return gamesRoot() + `\` + folder
}

// gamesRoot is where the GAMES folder is, relative to the launcher.
func gamesRoot() string {
	dir := exeDir()
	if strings.EqualFold(filepath.Base(dir), "LAUNCHER") {
		return `..\GAMES`
	}
	if info, err := os.Stat(filepath.Join(filepath.Dir(dir), "GAMES")); err == nil && info.IsDir() {
		if _, err := os.Stat(filepath.Join(dir, "GAMES")); err != nil {
			return `..\GAMES`
		}
	}
	return "GAMES"
}

// oldDefaultDirs are game folders older versions used by default; a
// launcher.json still pointing there moves to the GAMES folder.
var oldDefaultDirs = map[string]string{"quake3": `games\quake3`, "ut": `games\ut`}

// mergeGames brings a launcher.json game list from an older version up to
// date: every built-in game is listed, in the built-in order, keeping the
// player's own folder and settings, followed by games the player added.
// Unreal Tournament is no longer built in; it stays only if the player set
// its folder.
func mergeGames(loaded []Game) []Game {
	defaults := defaultConfig().Games
	if len(loaded) == 0 {
		return defaults
	}
	byID := map[string]*Game{}
	for i := range loaded {
		byID[loaded[i].ID] = &loaded[i]
	}
	var out []Game
	used := map[string]bool{}
	for _, def := range defaults {
		g := byID[def.ID]
		if g == nil {
			out = append(out, def)
			continue
		}
		used[def.ID] = true
		if old, ok := oldDefaultDirs[g.ID]; ok && (g.Dir == "" || strings.EqualFold(normPath(g.Dir), normPath(old))) {
			g.Dir = def.Dir
		}
		if g.Name == "" {
			g.Name = def.Name
		}
		if def.isHalo() {
			// Older launcher.json files have no -vidmode for Halo: add this
			// PC's display settings unless the player set their own -vidmode.
			g.HostArgs = withHaloVidModeDefault(g.HostArgs)
			g.JoinArgs = withHaloVidModeDefault(g.JoinArgs)
			// Older launcher.json files don't connect joiners to the host.
			g.JoinArgs = withHaloConnectDefault(g.JoinArgs)
			// Older launcher.json files start joiners right away; wait for the
			// host's Halo to finish loading the map first.
			if g.JoinDelay == 0 {
				g.JoinDelay = def.JoinDelay
			}
		}
		if def.isTFC() {
			if g.ClientExe == "" || strings.EqualFold(g.ClientExe, "hl.exe") {
				g.ClientExe = def.ClientExe
				g.AltClientExes = def.AltClientExes
				g.FindAnyExe = def.FindAnyExe
				g.HostArgs = append([]string(nil), def.HostArgs...)
				g.JoinArgs = append([]string(nil), def.JoinArgs...)
			} else {
				migrateTFCArgs(g)
			}
		}
		if len(g.AltClientExes) == 0 || strings.EqualFold(g.ClientExe, def.ClientExe) {
			g.AltClientExes = def.AltClientExes
		}
		if strings.EqualFold(g.ClientExe, def.ClientExe) || g.ClientExe == "" {
			g.FindAnyExe = def.FindAnyExe
		}
		if len(g.RomExts) == 0 {
			g.RomExts = def.RomExts
		}
		g.Kind = def.Kind
		g.SetupHelp = def.SetupHelp
		if def.Browser() {
			g.Name = def.Name // built-in games keep their current name
		}
		if def.Steam != nil {
			if g.Steam == nil {
				g.Steam = def.Steam
			} else {
				if len(g.Steam.Names) == 0 {
					g.Steam.Names = def.Steam.Names
				}
				if len(g.Steam.Program) == 0 {
					g.Steam.Program = def.Steam.Program
				}
			}
		}
		out = append(out, *g)
	}
	for _, g := range loaded {
		if used[g.ID] {
			continue
		}
		if old, ok := oldDefaultDirs[g.ID]; ok && g.ID == "ut" && (g.Dir == "" || strings.EqualFold(normPath(g.Dir), normPath(old))) {
			continue // the old built-in Unreal Tournament entry, never set up
		}
		used[g.ID] = true
		out = append(out, g)
	}
	return out
}

// migrateTFCArgs upgrades saved Team Fortress Classic arguments from earlier
// launcher versions: switches +sv_lan 1 to +sv_lan 0 so port-forwarded WAN
// clients can connect, and adds -borderless unless the user explicitly chose
// a display mode (-windowed, -borderless, or -fullscreen).
// The added flag is -borderless (fullscreen borderless window).
func migrateTFCArgs(g *Game) {
	if len(g.HostArgs) > 0 {
		hostArgs := append([]string(nil), g.HostArgs...)
		for i := 0; i+1 < len(hostArgs); i++ {
			if strings.EqualFold(hostArgs[i], "+sv_lan") && strings.TrimSpace(hostArgs[i+1]) == "1" {
				hostArgs[i+1] = "0"
			}
		}
		g.HostArgs = ensureTFCDisplayArg(hostArgs)
	}
	if len(g.JoinArgs) > 0 {
		g.JoinArgs = ensureTFCDisplayArg(append([]string(nil), g.JoinArgs...))
	}
}

func ensureTFCDisplayArg(args []string) []string {
	for _, a := range args {
		switch strings.ToLower(strings.TrimSpace(a)) {
		case "-fullscreen", "-windowed", "-borderless":
			return args
		}
	}
	// Insert -borderless right after "-ref <driver>" when present, else prepend.
	for i := 0; i+1 < len(args); i++ {
		if strings.EqualFold(args[i], "-ref") {
			out := make([]string, 0, len(args)+1)
			out = append(out, args[:i+2]...)
			out = append(out, "-borderless")
			out = append(out, args[i+2:]...)
			return out
		}
	}
	return append([]string{"-borderless"}, args...)
}

// overchargeGame is Overcharge, the arena shooter built into the launcher
// (see arena/).
func overchargeGame() Game {
	return Game{ID: "overcharge", Name: "Overcharge: Arena Shooter", Kind: "browser", JoinDelay: 2,
		SetupHelp: "Built into the launcher. It runs in a browser window, so there is nothing to install."}
}

// Browser reports whether the game is built in and runs in a browser.
func (g *Game) Browser() bool { return g.Kind == "browser" }

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func configPath() string { return filepath.Join(exeDir(), "launcher.json") }

// loadConfig reads launcher.json, creating it with defaults on first run.
func loadConfig() (Config, error) {
	return loadConfigFrom(configPath())
}

func loadConfigFrom(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		cfg := defaultConfig()
		cfg.applyDisplay()
		return cfg, saveConfigTo(path, cfg)
	}
	if err != nil {
		return Config{}, err
	}
	cfg := defaultConfig()
	cfg.Games = nil
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	cfg.Games = mergeGames(cfg.Games)
	if cfg.LobbyPort == 0 {
		cfg.LobbyPort = 28999
	}
	if cfg.WebPort == 0 {
		cfg.WebPort = 28080
	}
	if cfg.ArenaPort == 0 {
		cfg.ArenaPort = 27970
	}
	cfg.applyDisplay()
	return cfg, nil
}

func saveConfig(cfg Config) error {
	return saveConfigTo(configPath(), cfg)
}

func saveConfigTo(path string, cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (c *Config) game(id string) *Game {
	for i := range c.Games {
		if c.Games[i].ID == id {
			return &c.Games[i]
		}
	}
	return nil
}

// cleanName keeps names safe for Quake console commands.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || strings.ContainsRune(`"\;`, r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > 15 {
		s = s[:15]
	}
	return s
}

// truncateRunes trims s to at most max runes without splitting multi-byte UTF-8.
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}

// lastAddressFile keeps the last host address in the user's own settings
// folder too, so a new launcher version unzipped somewhere else still offers it.
func lastAddressFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "LANParty", "last-host-address.txt")
}

// rememberAddress saves addr as the last host address this PC joined by.
func rememberAddress(cfg *Config, addr string) {
	if addr == "" {
		return
	}
	cfg.LastAddress = addr
	if f := lastAddressFile(); f != "" {
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		_ = os.WriteFile(f, []byte(addr), 0o644)
	}
}

// previousAddress is the host address to offer on the join screen: the one
// used last time, from launcher.json or else from the user's settings folder.
func previousAddress(cfg Config) string {
	if cfg.LobbyAddress != "" {
		return cfg.LobbyAddress
	}
	if cfg.LastAddress != "" {
		return cfg.LastAddress
	}
	if f := lastAddressFile(); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}
