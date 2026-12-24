package arena

import "math"

// Vec is a 3D vector. Y is up. One unit is about one meter.
type Vec struct{ X, Y, Z float64 }

func (a Vec) Add(b Vec) Vec          { return Vec{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec) Sub(b Vec) Vec          { return Vec{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec) Mul(s float64) Vec      { return Vec{a.X * s, a.Y * s, a.Z * s} }
func (a Vec) Dot(b Vec) float64      { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec) Len() float64           { return math.Sqrt(a.Dot(a)) }
func (a Vec) Dist(b Vec) float64     { return a.Sub(b).Len() }
func (a Vec) FlatDist(b Vec) float64 { return math.Hypot(a.X-b.X, a.Z-b.Z) }
func (a Vec) Norm() Vec {
	l := a.Len()
	if l < 1e-9 {
		return Vec{}
	}
	return a.Mul(1 / l)
}

// Box is a solid axis-aligned block of the level.
type Box struct {
	Min Vec    `json:"min"`
	Max Vec    `json:"max"`
	Mat string `json:"mat"` // look: floor, wall, trim, metal, step, glow, hull
}

// Pad is a launch pad: standing on it throws the player at Vel.
type Pad struct {
	Pos    Vec     `json:"pos"`
	Radius float64 `json:"r"`
	Vel    Vec     `json:"vel"`
	Target Vec     `json:"target"` // where the throw lands, for bots
}

// Spawn is a place players appear, facing Yaw (radians, 0 looks toward -Z).
type Spawn struct {
	Pos Vec     `json:"pos"`
	Yaw float64 `json:"yaw"`
}

// ItemSpot is where a pickup sits and comes back after it is taken.
type ItemSpot struct {
	Kind string `json:"kind"`
	Pos  Vec    `json:"pos"`
}

// Level is one arena map. The client draws it from the same data.
type Level struct {
	Key    string     `json:"key"`
	Name   string     `json:"name"`
	Theme  string     `json:"theme"` // the client's look: "foundry" or "space"
	Size   string     `json:"size"`  // one of MapSizes
	Boxes  []Box      `json:"boxes"`
	Pads   []Pad      `json:"pads"`
	Spawns []Spawn    `json:"spawns"`
	Items  []ItemSpot `json:"items"`
	Lights []Vec      `json:"lights"`
	// TileX and TileZ are how far the centers of the outermost copies are
	// from the middle on the bigger sizes, 0 for a single arena.
	TileX float64 `json:"tileX"`
	TileZ float64 `json:"tileZ"`
	// GravityScale is the host's gravity setting (0 means normal). The
	// client gets it with the rules, so it isn't part of the level JSON.
	GravityScale float64 `json:"-"`
	// Bounds is the half width of the square one copy's outer walls enclose and
	// WallTop is how high those walls go. A player past the walls or on top
	// of them is out of bounds and dies. Bounds 0 means no check.
	Bounds  float64 `json:"-"`
	WallTop float64 `json:"-"`

	index *boxIndex // see near
}

// OutOfBounds reports whether a player standing at p has left the arena:
// through or over an outer wall, or up on top of one. Hugging a wall from
// the inside is fine.
func (L *Level) OutOfBounds(p Vec) bool {
	if L.Bounds <= 0 {
		return false
	}
	edge := L.Bounds - PlayerHalf // farthest a player's center gets inside the walls
	far := math.Max(math.Abs(p.X)-L.TileX, math.Abs(p.Z)-L.TileZ)
	if far > edge+0.05 {
		return true
	}
	return far > edge-0.01 && p.Y >= L.WallTop-0.01
}

func box(x0, y0, z0, x1, y1, z1 float64, mat string) Box {
	return Box{Min: Vec{math.Min(x0, x1), math.Min(y0, y1), math.Min(z0, z1)},
		Max: Vec{math.Max(x0, x1), math.Max(y0, y1), math.Max(z0, z1)}, Mat: mat}
}

// padTo builds a launch pad at from that lands at to, peaking apex units
// above the higher of the two.
func padTo(from, to Vec, apex float64) Pad {
	peak := math.Max(from.Y, to.Y) + apex
	vy := math.Sqrt(2 * Gravity * (peak - from.Y))
	tUp := vy / Gravity
	tDown := math.Sqrt(2 * (peak - to.Y) / Gravity)
	t := tUp + tDown
	return Pad{Pos: from, Radius: 1.1, Target: to,
		Vel: Vec{(to.X - from.X) / t, vy, (to.Z - from.Z) / t}}
}

// Foundry is the built-in arena: a sunken yard ringed by raised corner
// decks, two high catwalks, and a central dais with the Lance on top.
func Foundry() *Level {
	const W = 30.0 // half width of the yard
	L := &Level{Key: "foundry", Name: "Foundry", Theme: "foundry", Bounds: W, WallTop: 14}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }

	// floor and outer walls
	add(box(-W-1, -1, -W-1, W+1, 0, W+1, "floor"))
	add(box(-W-1, 0, -W-1, W+1, L.WallTop, -W, "wall"))
	add(box(-W-1, 0, W, W+1, L.WallTop, W+1, "wall"))
	add(box(-W-1, 0, -W, -W, L.WallTop, W, "wall"))
	add(box(W, 0, -W, W+1, L.WallTop, W, "wall"))

	for _, sx := range []float64{-1, 1} {
		for _, sz := range []float64{-1, 1} {
			// raised corner deck, 5 high
			add(box(sx*20, 0, sz*20, sx*W, 5, sz*W, "metal"))
			add(box(sx*20, 5, sz*20, sx*20.25, 5.6, sz*24, "trim")) // lip on the inner edge
			// stairs along the east and west walls up to the deck
			for i := 0; i < 10; i++ {
				h := 0.5 * float64(i+1)
				z0 := sz * (10 + float64(i))
				add(box(sx*26, 0, z0, sx*W, h, z0+sz*1, "step"))
			}
			// pillars in the yard
			add(box(sx*17, 0, sz*7, sx*19, 8, sz*9, "wall"))
			// low cover
			add(box(sx*8.5, 0, sz*18.5, sx*11.5, 1.2, sz*19.5, "metal"))
		}
		// catwalks along the north and south walls joining the corner decks
		add(box(-20, 4.5, sx*26, 20, 5, sx*W, "metal"))
		add(box(-20, 5, sx*26, 20, 5.9, sx*26.2, "trim")) // railing
		// stairs up the central dais on the east and west sides
		for i := 0; i < 6; i++ {
			h := 3 - 0.5*float64(i)
			x0 := sx * (6 + float64(i))
			add(box(x0, 0, -2.5, x0+sx*1, h, 2.5, "step"))
		}
	}
	// central dais
	add(box(-6, 0, -6, 6, 3, 6, "metal"))
	add(box(-6, 3, -6, -2.5, 3.4, -5.6, "trim"))
	add(box(2.5, 3, -6, 6, 3.4, -5.6, "trim"))
	add(box(-6, 3, 5.6, -2.5, 3.4, 6, "trim"))
	add(box(2.5, 3, 5.6, 6, 3.4, 6, "trim"))
	// glowing beacon pillar on the dais' north and south faces
	add(box(-1, 0, -6.4, 1, 2.6, -6, "glow"))
	add(box(-1, 0, 6, 1, 2.6, 6.4, "glow"))

	// launch pads: yard to catwalks, corner decks to the dais
	L.Pads = append(L.Pads,
		padTo(Vec{0, 0, -14}, Vec{0, 5, -28}, 2.2),
		padTo(Vec{0, 0, 14}, Vec{0, 5, 28}, 2.2),
	)
	for _, sx := range []float64{-1, 1} {
		for _, sz := range []float64{-1, 1} {
			L.Pads = append(L.Pads, padTo(Vec{sx * 23, 5, sz * 23}, Vec{sx * 2.5, 3, sz * 2.5}, 3.5))
		}
	}

	L.Spawns = []Spawn{
		{Vec{0, 0, -22}, 0}, {Vec{0, 0, 22}, math.Pi},
		{Vec{-22, 0, 0}, -math.Pi / 2}, {Vec{22, 0, 0}, math.Pi / 2},
		{Vec{-12, 0, -12}, math.Pi / 4}, {Vec{12, 0, 12}, math.Pi * 1.25},
		{Vec{12, 0, -12}, -math.Pi / 4}, {Vec{-12, 0, 12}, -math.Pi * 1.25},
		{Vec{-25, 5, -25}, math.Pi * 0.75}, {Vec{25, 5, 25}, -math.Pi * 0.25},
		{Vec{25, 5, -25}, -math.Pi * 0.75}, {Vec{-25, 5, 25}, math.Pi * 0.25},
		{Vec{-10, 5, 28}, math.Pi / 2}, {Vec{10, 5, -28}, -math.Pi / 2},
		{Vec{0, 3, 3}, 0}, {Vec{0, 3, -3}, math.Pi},
	}

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("lance", 0, 3, 0)
	it("longshot", -23, 5, 23)
	it("ammo_longshot", 23, 5, -23)
	it("havoc", 0, 5, -28)
	it("arc", 0, 5, 28)
	it("scatter", -22, 0, 0)
	it("scatter", 22, 0, 0)
	it("mega", -27, 5, -27)
	it("armor_heavy", 27, 5, 27)
	it("armor_light", 27, 5, -27)
	it("armor_light", -27, 5, 27)
	for _, p := range [][2]float64{{-8, -8}, {8, -8}, {-8, 8}, {8, 8}} {
		it("shard", p[0], 0, p[1])
	}
	for _, p := range [][2]float64{{-28, -3}, {28, 3}, {-14, -24}, {14, 24}, {-24, 14}, {24, -14}} {
		it("health", p[0], 0, p[1])
	}
	it("health", -4, 3, 4)
	it("health", 4, 3, -4)
	it("ammo_havoc", 4, 5, -28)
	it("ammo_arc", -4, 5, 28)
	it("ammo_lance", 28, 5, 22)
	it("ammo_scatter", -28, 5, -22)
	it("ion", 14, 0, 0)
	it("ammo_ion", -14, 0, 0)
	it("smg", 19.75, 0, 11.75)
	it("bow", -14.25, 0, 28.25)
	it("bazooka", 11.75, 0, -19.25)
	it("paint", -19.25, 0, -12.25)
	it("ice", -12.25, 0, 18.75)
	it("laser", 14.75, 0, -28.25)
	it("ammo_smg", -28.25, 0, 6.75)
	it("ammo_bow", -5.25, 0, -21.25)
	it("ammo_ice", 5.75, 0, 20.75)

	L.Lights = []Vec{{0, 9, 0}, {-22, 10, -22}, {22, 10, 22}, {22, 10, -22}, {-22, 10, 22}}
	return L
}
