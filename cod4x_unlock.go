package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Everything in Call of Duty 4's multiplayer is unlocked by ranking up, which
// a LAN party has no time for. With CoD4x every player starts with all of it.
// Ranks and challenges are left as they are.

// The bits of a gun's stat: the gun itself, then what can be fitted to it.
const (
	cod4Gun      = 1
	cod4Acog     = 2
	cod4Reflex   = 4
	cod4Silencer = 8
	cod4Grip     = 16
	cod4Launcher = 32
	cod4Camos    = 256 | 512 | 1024 | 2048 | 4096
	cod4Gold     = 8192

	cod4SMG     = cod4Gun | cod4Reflex | cod4Silencer | cod4Acog | cod4Camos
	cod4Assault = cod4SMG | cod4Launcher
	cod4Sniper  = cod4Gun | cod4Acog | cod4Camos
	cod4Shotgun = cod4Gun | cod4Grip | cod4Reflex | cod4Camos
	cod4LMG     = cod4Shotgun | cod4Acog
)

// cod4Unlocks are the stats to set, numbered as in the game's mp/statstable.csv.
var cod4Unlocks = [][2]int{
	// M9, M1911, USP, Desert Eagle and the gold one
	{3000, cod4Gun | cod4Silencer}, {3001, cod4Gun | cod4Silencer}, {3002, cod4Gun | cod4Silencer}, {3003, cod4Gun}, {3004, cod4Gun},
	// MP5, Skorpion, Mini-Uzi, AK-74u, P90
	{3010, cod4SMG}, {3011, cod4SMG}, {3012, cod4SMG | cod4Gold}, {3013, cod4SMG}, {3014, cod4SMG},
	// AK-47, M14, MP44, G3, G36C, M16A4, M4
	{3020, cod4Assault | cod4Gold}, {3021, cod4Assault}, {3022, cod4Gun}, {3023, cod4Assault}, {3024, cod4Assault}, {3025, cod4Assault}, {3026, cod4Assault},
	// Dragunov, M40A3, Barrett, R700, M21
	{3060, cod4Sniper | cod4Gold}, {3061, cod4Sniper}, {3062, cod4Sniper}, {3064, cod4Sniper}, {3065, cod4Sniper},
	// M1014, W1200
	{3070, cod4Shotgun | cod4Gold}, {3071, cod4Shotgun},
	// RPD, M249 SAW, M60E4
	{3080, cod4LMG}, {3081, cod4LMG}, {3082, cod4LMG | cod4Gold},
	// perks
	{150, 1}, {151, 1}, {152, 1}, {153, 1}, {154, 1}, {155, 1}, {156, 1}, {157, 1}, {158, 1},
	{160, 1}, {161, 1}, {162, 1}, {163, 1}, {164, 1}, {165, 1}, {166, 1}, {167, 1},
	{173, 1}, {176, 1}, {184, 1}, {185, 1}, {186, 1},
	// the Demolitions and Sniper classes, then Create a Class
	{257, 1}, {258, 1}, {260, 1},
}

// Only the server may unlock things, so its script does it as players join.
//
//go:embed cod4x_callbacks.gsx
var cod4xCallbacks string

// writeCOD4XScript puts the script where the server with this home folder
// loads it in place of the game's own.
func writeCOD4XScript(serverHome string) error {
	var b strings.Builder
	for _, u := range cod4Unlocks {
		fmt.Fprintf(&b, "\tself unlockStat( %d, %d );\n", u[0], u[1])
	}
	script := strings.Replace(cod4xCallbacks, "\t// UNLOCKS\n", b.String(), 1)
	dir := filepath.Join(serverHome, "main", "maps", "mp", "gametypes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "_callbacksetup.gsx"), []byte(script), 0o644)
}
