package arena

import "math"

// LevelKeys lists the arenas the host can pick, default first.
var LevelKeys = []string{"starfall", "foundry", "dustworks", "topside", "concourse", "backrooms", "testchamber"}

// arenaList names the arenas for the client's vote buttons.
func arenaList() []map[string]string {
	var out []map[string]string
	for _, k := range LevelKeys {
		out = append(out, map[string]string{"key": k, "name": NewLevel(k).Name})
	}
	return out
}

// NewLevel builds the arena with the given key, or the default one, at its
// small size.
func NewLevel(key string) *Level { return NewSizedLevel(key, "small") }

// drawLevel lays out one copy of an arena, before it is tiled and scaled.
func drawLevel(key string) *Level {
	var L *Level
	switch key {
	case "foundry":
		L = Foundry()
	case "dustworks":
		L = Dustworks()
	case "topside":
		L = Topside()
	case "concourse":
		L = Concourse()
	case "backrooms":
		L = Backrooms()
	case "testchamber":
		L = TestChamber()
	default:
		L = Starfall()
	}
	return L
}

// MapScale is how much bigger the arenas are across than they were drawn
// (v2.5.1 doubled them). Heights stay the same, so every jump, step and pad
// still works.
const MapScale = 2

// scale stretches the level across (x and z) by k. Pads throw players k
// times as far sideways in the same time, so they still land on target.
func (L *Level) scale(k float64) {
	sx := func(v Vec) Vec { return Vec{v.X * k, v.Y, v.Z * k} }
	for i := range L.Boxes {
		L.Boxes[i].Min, L.Boxes[i].Max = sx(L.Boxes[i].Min), sx(L.Boxes[i].Max)
	}
	for i := range L.Pads {
		p := &L.Pads[i]
		p.Pos, p.Vel, p.Target = sx(p.Pos), sx(p.Vel), sx(p.Target)
	}
	for i := range L.Spawns {
		L.Spawns[i].Pos = sx(L.Spawns[i].Pos)
	}
	for i := range L.Items {
		L.Items[i].Pos = sx(L.Items[i].Pos)
	}
	for i := range L.Lights {
		L.Lights[i] = sx(L.Lights[i])
	}
	L.Bounds *= k
	L.TileX *= k
	L.TileZ *= k
}

// faceCenter is the yaw that looks from (x, z) toward the middle.
func faceCenter(x, z float64) float64 { return math.Atan2(x, z) }

// Starfall is an orbital arena: platforms floating in open space, joined by
// bridges and jump pads. There are no outer walls; falling off is death.
func Starfall() *Level {
	L := &Level{Key: "starfall", Name: "Starfall", Theme: "space"}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }
	// platform adds a slab whose top is at y, a narrower hull under it, and
	// glowing trim along its sides.
	platform := func(x0, z0, x1, z1, y float64) {
		add(box(x0, y-1.5, z0, x1, y, z1, "floor"))
		in := math.Min(x1-x0, z1-z0) * 0.2
		add(box(x0+in, y-4.5, z0+in, x1-in, y-1.5, z1-in, "hull"))
		add(box(x0-0.12, y-0.45, z0, x0, y-0.15, z1, "trim"))
		add(box(x1, y-0.45, z0, x1+0.12, y-0.15, z1, "trim"))
		add(box(x0, y-0.45, z0-0.12, x1, y-0.15, z0, "trim"))
		add(box(x0, y-0.45, z1, x1, y-0.15, z1+0.12, "trim"))
	}

	// central platform with a raised dais
	platform(-12, -12, 12, 12, 0)
	add(box(-4, 0, -4, 4, 2, 4, "metal"))
	for _, sx := range []float64{-1, 1} {
		for i := 0; i < 4; i++ {
			x0 := sx * (4 + float64(i))
			add(box(x0, 0, -2, x0+sx, 2-0.5*float64(i), 2, "step"))
		}
		for _, sz := range []float64{-1, 1} {
			add(box(sx*7, 0, sz*7, sx*9, 3, sz*9, "wall")) // pillars
		}
	}

	for _, s := range []float64{-1, 1} {
		// east and west platforms, joined to the middle by bridges
		platform(math.Min(s*22, s*34), -8, math.Max(s*22, s*34), 8, 0)
		add(box(math.Min(s*12, s*22), -0.6, -2, math.Max(s*12, s*22), 0, 2, "metal"))
		add(box(s*24, 0, 3, s*25, 1.2, 5, "metal"))
		add(box(s*24, 0, -5, s*25, 1.2, -3, "metal"))
		// north and south platforms, up high, reached by pad
		platform(-8, math.Min(s*22, s*34), 8, math.Max(s*22, s*34), 4)
		add(box(-8, 4, s*33.5, -6.5, 7, s*34, "wall"))
		add(box(6.5, 4, s*33.5, 8, 7, s*34, "wall"))
		for _, sz := range []float64{-1, 1} {
			// corner perches, highest of all
			platform(math.Min(s*22, s*30), math.Min(sz*22, sz*30), math.Max(s*22, s*30), math.Max(sz*22, sz*30), 8)
			add(box(s*29.2, 8, sz*29.2, s*30, 13, sz*30, "wall")) // pylon
		}
	}

	// pads: middle to north and south, back again; east and west up to the
	// perches; perches back down to the middle
	for _, s := range []float64{-1, 1} {
		L.Pads = append(L.Pads,
			padTo(Vec{0, 0, s * 9}, Vec{0, 4, s * 27}, 2.4),
			padTo(Vec{0, 4, s * 32}, Vec{0, 2, s * 2}, 2.5),
		)
		for _, sz := range []float64{-1, 1} {
			L.Pads = append(L.Pads,
				padTo(Vec{s * 28, 0, sz * 6}, Vec{s * 26, 8, sz * 26}, 3),
				padTo(Vec{s * 24, 8, sz * 24}, Vec{s * 5, 0, sz * 10}, 2.5),
			)
		}
	}

	sp := func(x, y, z float64) {
		L.Spawns = append(L.Spawns, Spawn{Vec{x, y, z}, faceCenter(x, z)})
	}
	sp(-9, 0, -3)
	sp(9, 0, 3)
	sp(3, 0, 10)
	sp(-3, 0, -10)
	sp(31, 0, -3)
	sp(-31, 0, 3)
	sp(5, 4, -25)
	sp(-5, 4, 25)
	sp(-5, 4, -31)
	sp(5, 4, 31)
	sp(27, 8, -25)
	sp(-27, 8, 25)
	sp(25, 8, 27)
	sp(-25, 8, -27)

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("havoc", 0, 2, 0)
	it("scatter", 30, 0, 0)
	it("scatter", -30, 0, 0)
	it("ion", -5, 4, -28)
	it("ammo_ion", 5, 4, -25)
	it("arc", 5, 4, 28)
	it("ammo_arc", -5, 4, 25)
	it("lance", -27, 8, -27)
	it("longshot", 28, 8, -24)
	it("ammo_longshot", -28, 8, 24)
	it("ammo_lance", -27, 8, -23)
	it("mega", 27, 8, 27)
	it("armor_heavy", -27, 8, 27)
	it("armor_light", 27, 8, -27)
	for _, p := range [][2]float64{{-2, 6}, {2, 6}, {-2, -6}, {2, -6}} {
		it("shard", p[0], 0, p[1])
	}
	it("health", 10, 0, 10)
	it("health", -10, 0, -10)
	it("health", 33, 0, -6)
	it("health", -33, 0, 6)
	it("health", 6, 4, -32)
	it("health", -6, 4, 32)
	it("ammo_havoc", 10, 0, -10)
	it("ammo_havoc", -10, 0, 10)
	it("ammo_scatter", 33, 0, 6)
	it("ammo_scatter", -33, 0, -6)
	it("ammo_blaster", 16, 0, 0)
	it("ammo_blaster", -16, 0, 0)
	it("smg", -8.25, 0, -1.25)
	it("bow", -1.25, 4, -22.25)
	it("bazooka", 0.75, 4, 22.75)
	it("paint", 22.75, 0, -1.25)
	it("ice", -23.25, 0, 0.75)
	it("laser", 5.75, 4, 33.75)
	it("ammo_smg", 11.75, 0, -4.25)
	it("ammo_bow", -22.25, 0, -7.25)
	it("ammo_ice", -7.25, 4, -33.25)

	L.Lights = []Vec{{0, 8, 0}, {28, 5, 0}, {-28, 5, 0}, {0, 9, -28}, {0, 9, 28}}
	return L
}

// fallLimit is the height below which a living player has fallen off the
// map and respawns. On Starfall the lowest floors are at 0 and the hulls
// under the platforms end at -4.5, so anyone below -8 is under the map.
// Other arenas keep -20. Players' own clients stop falling at -25, which has
// to stay below every limit here or they'd hang under the map.
func (s *Server) fallLimit() float64 {
	if s.level != nil && s.level.Key == "starfall" {
		return -8
	}
	return -20
}
