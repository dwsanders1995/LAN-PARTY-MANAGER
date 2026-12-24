package arena

// Weapon slots.
const (
	WBlaster = iota
	WScatter
	WHavoc
	WArc
	WLance
	WIon
	WLongshot
	WKnife
	WGrenade
	WSMG
	WBow
	WBazooka
	WPaint
	WIce
	WLaser
	NumWeapons
	// WStrike marks a kill by an Orbital Strike kill streak, not a weapon.
	WStrike = 100
	// WNuke marks a kill by a Drone Nuke kill streak.
	WNuke = 101
)

// WeaponDef describes one weapon. The client gets the table in its welcome.
type WeaponDef struct {
	Name    string  `json:"name"`
	Key     string  `json:"key"`
	Refire  float64 `json:"refire"` // seconds between shots
	Damage  float64 `json:"damage"` // per pellet, beam tick, or direct hit
	Pellets int     `json:"pellets"`
	Spread  float64 `json:"spread"` // radians
	Range   float64 `json:"range"`
	Speed   float64 `json:"speed"`     // projectile speed; 0 is hitscan
	Splash  float64 `json:"splash"`    // splash radius
	SplashD float64 `json:"splashDmg"` // splash damage right at the blast
	Start   int     `json:"start"`     // ammo when picked up
	Pickup  int     `json:"pickup"`
	Max     int     `json:"max"`
	Color   string  `json:"color"`
	// Drop is how much of normal gravity pulls the weapon's shots down.
	Drop float64 `json:"drop,omitempty"`
	// Reload is how long the weapon itself takes to be ready again after a
	// shot, when that is longer than Refire. Other weapons can be used
	// while it reloads.
	Reload float64 `json:"reload,omitempty"`
	// Charge is how many seconds fire is held for a full-power shot, which
	// goes off when fire is let go. 0 means the weapon doesn't charge.
	Charge float64 `json:"charge,omitempty"`
}

var Weapons = [NumWeapons]WeaponDef{
	WBlaster:  {Name: "Pulse Blaster", Key: "blaster", Refire: 0.1, Damage: 7, Pellets: 1, Spread: 0.02, Range: 200, Start: 100, Pickup: 50, Max: 200, Color: "#ffd36b"},
	WScatter:  {Name: "Scattergun", Key: "scatter", Refire: 1, Damage: 9, Pellets: 11, Spread: 0.07, Range: 120, Start: 10, Pickup: 10, Max: 30, Color: "#ffb347"},
	WHavoc:    {Name: "Havoc Launcher", Key: "havoc", Refire: 0.8, Damage: 100, Pellets: 1, Range: 200, Speed: 49, Splash: 3.6, SplashD: 90, Start: 10, Pickup: 5, Max: 25, Color: "#ff5a4f"},
	WArc:      {Name: "Arc Caster", Key: "arc", Refire: 0.05, Damage: 6, Pellets: 1, Range: 22, Start: 100, Pickup: 50, Max: 200, Color: "#9fd4ff"},
	WLance:    {Name: "Lance", Key: "lance", Refire: 1.5, Damage: 100, Pellets: 1, Range: 300, Start: 10, Pickup: 5, Max: 25, Color: "#7dff8a"},
	WLongshot: {Name: "Longshot", Key: "longshot", Refire: 1.25, Damage: 90, Pellets: 1, Range: 400, Start: 8, Pickup: 5, Max: 20, Color: "#e8e4d8"},
	WKnife:    {Name: "Knife", Key: "knife", Refire: 0.55, Damage: 100, Pellets: 1, Range: 2.4, Start: 1, Max: 1, Color: "#d8dee8"},
	WGrenade:  {Name: "Grenades", Key: "grenade", Refire: 0.9, Pellets: 1, Range: 200, Speed: 19, Splash: 6.5, SplashD: 140, Start: 2, Pickup: 1, Max: 4, Color: "#8fd06b"},
	WIon:      {Name: "Ion Repeater", Key: "ion", Refire: 0.1, Damage: 20, Pellets: 1, Range: 200, Speed: 50, Splash: 1.3, SplashD: 15, Start: 50, Pickup: 30, Max: 200, Color: "#6b8cff"},
	WSMG:      {Name: "Sub-machine Gun", Key: "smg", Refire: 0.03, Damage: 8, Pellets: 1, Spread: 0.045, Range: 120, Start: 200, Pickup: 150, Max: 600, Color: "#ffe14d"},
	WBow:      {Name: "Bow and Arrow", Key: "bow", Refire: 0.7, Damage: 70, Pellets: 1, Range: 200, Speed: 65, Splash: 1.5, SplashD: 40, Start: 15, Pickup: 10, Max: 40, Color: "#d9a05b", Drop: 0.25},
	WBazooka:  {Name: "Super Bazooka", Key: "bazooka", Refire: 0.8, Reload: 2.5, Damage: 180, Pellets: 1, Range: 200, Speed: 38, Splash: 9, SplashD: 170, Start: 3, Pickup: 2, Max: 8, Color: "#ff3d1f"},
	WPaint:    {Name: "Paint Gun", Key: "paint", Refire: 0.2, Damage: 10, Pellets: 1, Range: 60, Speed: 38, Start: 40, Pickup: 25, Max: 120, Color: "#ff4fd8", Drop: 0.6},
	WIce:      {Name: "Ice Gun", Key: "ice", Refire: 0.4, Damage: 14, Pellets: 1, Range: 120, Speed: 60, Start: 30, Pickup: 20, Max: 90, Color: "#9fe8ff"},
	WLaser:    {Name: "Laser Rifle", Key: "laser", Refire: 0.5, Damage: 300, Pellets: 1, Range: 300, Charge: 5, Start: 8, Pickup: 4, Max: 20, Color: "#ff2a6d"},
}

// itemRespawn is how long each pickup takes to come back, in seconds.
func itemRespawn(kind string) float64 {
	switch kind {
	case "mega":
		return 35
	case "health", "armor_light", "armor_heavy", "shard":
		return 25
	case "scatter", "havoc", "arc", "lance", "ion", "longshot", "grenade",
		"smg", "bow", "paint", "ice", "laser":
		return 5
	case "bazooka":
		return 20
	}
	return 30
}

func weaponForItem(kind string) int {
	for i, w := range Weapons {
		if w.Key == kind {
			return i
		}
	}
	return -1
}

func weaponForAmmo(kind string) int {
	if len(kind) > 5 && kind[:5] == "ammo_" {
		return weaponForItem(kind[5:])
	}
	return -1
}

// Grenades bounce for grenadeFuse seconds, then blow up.
const grenadeFuse = 2.2
