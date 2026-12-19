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
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Dir        string   `json:"dir"`        // folder holding the game, relative to the launcher
	ClientExe  string   `json:"clientExe"`  // game program, relative to Dir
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

// SteamSource copies a player's own game data from their Steam library
// into the game folder, the first time the launcher runs.
type SteamSource struct {
	Folder string   `json:"folder"` // folder under steamapps\common, e.g. "Quake 2"
	Copy   []string `json:"copy"`   // files or folders to copy, relative to Folder and to Dir
}

type Config struct {
	PlayerName   string `json:"playerName"`
	LobbyAddress string `json:"lobbyAddress"` // host's public address, for players outside the LAN
	LobbyPort    int    `json:"lobbyPort"`    // UDP port launchers use to find each other
	WebPort      int    `json:"webPort"`      // TCP port of the lobby page
	Games        []Game `json:"games"`
}

func defaultConfig() Config {
	return Config{
		LobbyPort: 28999,
		WebPort:   28080,
		Games: []Game{
			{
				ID:        "quake2",
				Name:      "Quake II: Free-for-all",
				Dir:       `games\quake2`,
				ClientExe: "yquake2.exe",
				// Free-for-all deathmatch only: dmflags 0 turns off the model and
				// skin team modes, and coop is forced off.
				HostArgs: []string{"+set", "name", "{name}", "+set", "deathmatch", "1",
					"+set", "coop", "0", "+set", "dmflags", "0", "+set", "maxclients", "16",
					"+set", "fraglimit", "25", "+map", "q2dm1"},
				JoinArgs:  []string{"+set", "name", "{name}", "+connect", "{host}"},
				JoinDelay: 4,
				DataFiles: []string{`baseq2\pak0.pak`},
				Steam: &SteamSource{Folder: "Quake 2", Copy: []string{
					`baseq2\pak0.pak`, `baseq2\pak1.pak`, `baseq2\pak2.pak`, `baseq2\players`}},
				SetupHelp: "Put Yamagi Quake II (yquake2.exe) in games\\quake2. If you own Quake II on Steam, " +
					"the launcher copies its files automatically; otherwise copy the baseq2 folder from your own copy next to it.",
			},
			{
				ID:        "tf",
				Name:      "Team Fortress: 2fort CTF",
				Dir:       `games\quake`,
				ClientExe: "ezquake.exe",
				ServerExe: "mvdsv.exe",
				// Capture the flag on 2fort5 only: samelevel keeps the server on 2fort5
				// when a round ends instead of rotating to another map.
				ServerArgs: []string{"-game", "fortress", "+maxclients", "16", "+set", "samelevel", "1",
					"+set", "timelimit", "30", "+set", "fraglimit", "0", "+map", "2fort5"},
				HostArgs:  []string{"-game", "fortress", "+name", "{name}", "+connect", "127.0.0.1"},
				JoinArgs:  []string{"-game", "fortress", "+name", "{name}", "+connect", "{host}"},
				JoinDelay: 4,
				SetupHelp: "Put ezquake.exe and mvdsv.exe in games\\quake and the Team Fortress mod in games\\quake\\fortress. " +
					"If you own Quake on Steam, the launcher copies its id1 files automatically; otherwise copy id1 from your own copy.",
			},
		},
	}
}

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
	}
	if cfg.LobbyPort == 0 {
		cfg.LobbyPort = 28999
	}
	if cfg.WebPort == 0 {
		cfg.WebPort = 28080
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
