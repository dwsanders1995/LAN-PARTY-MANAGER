package arena

import "math"

// Rules are the host's match settings, changed from the game's Esc menu and
// applied to every player.
type Rules struct {
	// Map is the arena's key, one of LevelKeys.
	Map string `json:"map"`
	// MapSize is one of MapSizes: how many joined copies of the arena there
	// are. Empty means small, so older saved settings keep today's arenas.
	MapSize string `json:"mapSize"`
	// StartWeapons is "blaster" (everyone starts with the Pulse Blaster) or
	// "all" (everyone starts with every weapon that is turned on).
	StartWeapons string `json:"startWeapons"`
	// Off lists weapons (by key) whose pickups and ammo are removed from
	// the arena. The Pulse Blaster can't be turned off.
	Off          []string `json:"off"`
	Damage       float64  `json:"damage"` // weapon damage multiplier
	InfiniteAmmo bool     `json:"infiniteAmmo"`
	// RespawnDelay is how long the dead wait before they can respawn;
	// they come back on their own two seconds later.
	RespawnDelay float64 `json:"respawnDelay"`
	// SpawnShield is how many seconds a player who just spawned can't be
	// hurt by others (it ends early when they fire). 0 means the normal
	// 2 seconds, so older saved settings get it too; -1 turns it off.
	SpawnShield   float64 `json:"spawnShield"`
	StartHealth   int     `json:"startHealth"`
	StartArmor    int     `json:"startArmor"`
	HealthPickups bool    `json:"healthPickups"` // health and Overcharge Health in the arena
	ArmorPickups  bool    `json:"armorPickups"`
	// RunSpeed is how much faster players move while holding Shift (or
	// clicking in the left stick).
	RunSpeed float64 `json:"runSpeed"`
	// DoubleJump lets players jump once more in mid-air.
	DoubleJump bool `json:"doubleJump"`
	// Gravity scales the arena's gravity for everyone, bots included.
	Gravity float64 `json:"gravity"`
	// StreaksOff turns off the kill streak rewards.
	StreaksOff bool `json:"streaksOff"`
	// HostLockOn lets the host hold right-click to lock onto the nearest
	// enemy, see enemies through walls and shoot through walls. Off unless
	// the host turns it on.
	HostLockOn bool `json:"hostLockOn"`
	// Mode is the game mode: "ffa" (free-for-all), "gungame", "tdm" (team
	// deathmatch), "ctf" (capture the flag) or "zombies" (co-op waves).
	Mode string `json:"mode"`
	// FallNoPenalty stops falling off the map from costing a frag. It's
	// false by default, so falling off costs a frag unless the host turns
	// the penalty off.
	FallNoPenalty bool `json:"fallNoPenalty"`
	// FallDropsGun makes falling off the map in Gun Game cost a weapon level.
	FallDropsGun bool `json:"fallDropsGun"`
	// FallDamage is how much health leaving the arena costs: the player comes
	// back at a spawn point with the health they had minus this, or dies if
	// that leaves none. 0 puts them back with full health.
	FallDamage int `json:"fallDamage"`
	// GrenadeDamage scales grenade damage (0 means normal).
	GrenadeDamage float64 `json:"grenadeDamage"`
	// AssistStrength is how strongly aim assist helps the controller players
	// the host approved it for, from 0.1 (a nudge) to 1 (strong).
	AssistStrength float64 `json:"assistStrength"`
}

// MaxFallDamage is the most health leaving the arena can cost. It's as much
// as anyone can have, so it always kills.
const MaxFallDamage = 200

// DefaultSpawnShield is the normal spawn protection, in seconds.
const DefaultSpawnShield = 2

// DefaultRules are the classic Overcharge rules.
func DefaultRules() Rules {
	return Rules{Map: LevelKeys[0], MapSize: MapSizes[0], StartWeapons: "blaster", Off: []string{}, Damage: 1, RespawnDelay: 1, SpawnShield: DefaultSpawnShield,
		StartHealth: 100, HealthPickups: true, ArmorPickups: true, RunSpeed: 1.4, Gravity: 1,
		Mode: "ffa", GrenadeDamage: 1}
}

// clean keeps every setting in a sensible range.
func (r Rules) clean() Rules {
	if !contains(LevelKeys, r.Map) {
		r.Map = LevelKeys[0]
	}
	if !contains(MapSizes, r.MapSize) {
		r.MapSize = MapSizes[0]
	}
	r.FallDamage = max(0, min(r.FallDamage, MaxFallDamage))
	if !contains(Modes, r.Mode) {
		r.Mode = "ffa"
	}
	if r.GrenadeDamage == 0 || math.IsNaN(r.GrenadeDamage) {
		r.GrenadeDamage = 1
	}
	r.GrenadeDamage = clamp(r.GrenadeDamage, 0.25, 4)
	if r.StartWeapons != "all" {
		r.StartWeapons = "blaster"
	}
	var off []string
	for _, k := range r.Off {
		if w := weaponForItem(k); w > 0 && !contains(off, k) {
			off = append(off, k)
		}
	}
	if off == nil {
		off = []string{}
	}
	r.Off = off
	if r.Damage <= 0 || r.Damage != r.Damage {
		r.Damage = 1
	}
	r.Damage = clamp(r.Damage, 0.25, 4)
	r.RespawnDelay = clamp(r.RespawnDelay, 0, 30)
	switch {
	case r.SpawnShield < 0:
		r.SpawnShield = -1
	case r.SpawnShield == 0 || math.IsNaN(r.SpawnShield):
		r.SpawnShield = DefaultSpawnShield
	default:
		r.SpawnShield = clamp(r.SpawnShield, 0.5, 10)
	}
	if r.StartHealth <= 0 {
		r.StartHealth = 100
	}
	r.StartHealth = int(clamp(float64(r.StartHealth), 1, 200))
	r.StartArmor = int(clamp(float64(r.StartArmor), 0, 200))
	if r.RunSpeed <= 0 || r.RunSpeed != r.RunSpeed {
		r.RunSpeed = 1.4
	}
	r.RunSpeed = clamp(r.RunSpeed, 1, 2.5)
	if r.Gravity <= 0 || r.Gravity != r.Gravity {
		r.Gravity = 1
	}
	r.Gravity = clamp(r.Gravity, 0.25, 2)
	if r.AssistStrength <= 0 || r.AssistStrength != r.AssistStrength {
		r.AssistStrength = 0.5
	}
	r.AssistStrength = clamp(r.AssistStrength, 0.1, 1)
	return r
}

func clamp(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// weaponOn reports whether weapon w is in the arena.
func (r *Rules) weaponOn(w int) bool {
	return w == WBlaster || w == WKnife || !contains(r.Off, Weapons[w].Key)
}

// itemOn reports whether pickups of kind appear in the arena.
func (r *Rules) itemOn(kind string) bool {
	switch kind {
	case "health", "mega":
		return r.HealthPickups
	case "shard", "armor_light", "armor_heavy":
		return r.ArmorPickups
	}
	if w := weaponForItem(kind); w >= 0 {
		return r.weaponOn(w) && r.Mode != "gungame" // Gun Game hands out the weapons
	}
	if w := weaponForAmmo(kind); w >= 0 {
		return r.weaponOn(w) && !r.InfiniteAmmo && r.Mode != "gungame"
	}
	return true
}
