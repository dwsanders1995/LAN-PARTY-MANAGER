package arena

// Weapon slots.
const (
	WBlaster = iota
	WScatter
	WHavoc
	WArc
	WLance
	NumWeapons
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
	Speed   float64 `json:"speed"` // projectile speed; 0 is hitscan
	Splash  float64 `json:"splash"`
	Start   int     `json:"start"` // ammo when picked up
	Pickup  int     `json:"pickup"`
	Max     int     `json:"max"`
	Color   string  `json:"color"`
}

var Weapons = [NumWeapons]WeaponDef{
	WBlaster: {Name: "Pulse Blaster", Key: "blaster", Refire: 0.1, Damage: 7, Pellets: 1, Spread: 0.012, Range: 200, Start: 100, Pickup: 50, Max: 200, Color: "#4fd8ff"},
	WScatter: {Name: "Scattergun", Key: "scatter", Refire: 0.95, Damage: 6, Pellets: 11, Spread: 0.065, Range: 120, Start: 10, Pickup: 10, Max: 30, Color: "#ffb347"},
	WHavoc:   {Name: "Havoc Launcher", Key: "havoc", Refire: 0.8, Damage: 100, Pellets: 1, Range: 200, Speed: 30, Splash: 3.6, Start: 10, Pickup: 5, Max: 25, Color: "#ff5a4f"},
	WArc:     {Name: "Arc Caster", Key: "arc", Refire: 0.05, Damage: 4.5, Pellets: 1, Range: 22, Start: 100, Pickup: 50, Max: 200, Color: "#b98cff"},
	WLance:   {Name: "Lance", Key: "lance", Refire: 1.4, Damage: 100, Pellets: 1, Range: 300, Start: 10, Pickup: 5, Max: 25, Color: "#7dff8a"},
}

// itemRespawn is how long each pickup takes to come back, in seconds.
func itemRespawn(kind string) float64 {
	switch kind {
	case "mega":
		return 35
	case "health", "armor_light", "armor_heavy", "shard":
		return 25
	case "scatter", "havoc", "arc", "lance":
		return 5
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
