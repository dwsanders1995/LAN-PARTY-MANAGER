package main

import (
	"encoding/json"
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
	HostArgs      []string `json:"hostArgs"`   // client arguments for the player who hosts
	JoinArgs      []string `json:"joinArgs"`   // client arguments for everyone who joins
	ServerExe     string   `json:"serverExe"`  // optional dedicated server started by the host first
	ServerArgs    []string `json:"serverArgs"` // arguments for ServerExe
	JoinDelay     int      `json:"joinDelaySeconds"`
	SetupHelp     string   `json:"setupHelp"` // shown when the game files are missing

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
	LobbyPort    int    `json:"lobbyPort"`    // UDP port launchers use to find each other
	WebPort      int    `json:"webPort"`      // TCP port of the lobby page
	// ArenaPort is the TCP port the host serves Overcharge on. It is separate
	// from WebPort so it can be forwarded for internet players without also
	// exposing the LAN game-file sync.
	ArenaPort int `json:"arenaPort"`
	// OverchargeBots is how many players bots fill an Overcharge match up
	// to; 0 means no bots. The host can change it from the game's menu.
	OverchargeBots int `json:"overchargeBots"`
	// SetupGuideURL is shown to players joining from outside the host's
	// network. Empty hides the link.
	SetupGuideURL string `json:"setupGuideURL"`
	Games         []Game `json:"games"`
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
			{
				ID:        "quake3",
				Name:      "Quake III Arena: Free-for-all",
				Dir:       `games\quake3`,
				ClientExe: "ioquake3.x86_64.exe",
				// Quake III 1.32 (Steam, GOG, CD) speaks the same network protocol
				// as ioquake3, so a player's own quake3.exe works too.
				AltClientExes: []string{"quake3.exe"},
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
				SetupHelp: "Choose the folder on the host PC where Quake III is installed (containing ioquake3.x86_64.exe or quake3.exe and baseq3\\pak0.pk3).",
			},
			{
				ID:        "ut",
				Name:      "Unreal Tournament: Deathmatch",
				Dir:       `games\ut`,
				ClientExe: `System\UnrealTournament.exe`,
				// The host runs a listen server on Deck16][ and everyone joins it by IP.
				// Unreal URLs can't hold spaces, so {urlname} has them swapped for _.
				HostArgs:  []string{`DM-Deck16][?Game=Botpack.DeathMatchPlus?Listen?MaxPlayers=16?FragLimit=25?TimeLimit=15?Name={urlname}`},
				JoinArgs:  []string{"{host}?Name={urlname}"},
				JoinDelay: 8,
				DataFiles: []string{`Maps\DM-Deck16][.unr`, `Textures\GenFX.utx`},
				Steam: &SteamSource{Folder: "Unreal Tournament",
					Names:   []string{"UnrealTournament", "Unreal Tournament GOTY", "Unreal Tournament Game of the Year Edition"},
					Copy:    []string{"Maps", "Textures", "Sounds", "Music"},
					Program: []string{"System", "System400", "Help", "Web"}},
				SetupHelp: "Choose the folder on the host PC where Unreal Tournament is installed (containing System\\UnrealTournament.exe, Maps, and Textures).",
			},
		},
	}
}

// overchargeGame is Overcharge, the arena shooter built into the launcher
// (see arena/).
func overchargeGame() Game {
	return Game{ID: "overcharge", Name: "Overcharge: Arena Free-for-all", Kind: "browser", JoinDelay: 2,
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
	if len(cfg.Games) == 0 {
		cfg.Games = defaultConfig().Games
	} else {
		// Overcharge needs no files, so add it to launcher.json files that
		// predate it.
		if cfg.game("overcharge") == nil {
			cfg.Games = append([]Game{overchargeGame()}, cfg.Games...)
		}
		// launcher.json from an older version: pick up new ways to find each
		// built-in game's files without touching the player's own settings.
		defaults := defaultConfig()
		for i := range cfg.Games {
			def := defaults.game(cfg.Games[i].ID)
			if def == nil {
				continue
			}
			g := &cfg.Games[i]
			if len(g.AltClientExes) == 0 && strings.EqualFold(g.ClientExe, def.ClientExe) {
				g.AltClientExes = def.AltClientExes
			}
			if def.Steam == nil {
				continue
			}
			if g.Steam == nil {
				g.Steam = def.Steam
				continue
			}
			if len(g.Steam.Names) == 0 {
				g.Steam.Names = def.Steam.Names
			}
			if len(g.Steam.Program) == 0 {
				g.Steam.Program = def.Steam.Program
			}
		}
	}
	if cfg.LobbyPort == 0 {
		cfg.LobbyPort = 28999
	}
	if cfg.WebPort == 0 {
		cfg.WebPort = 28080
	}
	if cfg.ArenaPort == 0 {
		cfg.ArenaPort = 27970
	}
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
