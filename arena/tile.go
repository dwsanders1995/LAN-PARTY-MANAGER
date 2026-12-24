package arena

import "math"

// MapSizes are the arena sizes the host can pick. Bigger sizes repeat the
// arena side by side, joined so players can move between the copies.
var MapSizes = []string{"small", "medium", "large"}

// tileCounts is how many copies of the arena a size has, across x and z.
func tileCounts(size string) (nx, nz int) {
	switch size {
	case "medium":
		return 2, 2
	case "large":
		return 4, 2
	}
	return 1, 1
}

// NewSizedLevel builds the arena with the given key at one of the MapSizes.
func NewSizedLevel(key, size string) *Level {
	L := drawLevel(key)
	nx, nz := tileCounts(size)
	if nx*nz > 1 {
		L = L.tile(nx, nz)
	}
	L.Size = size
	L.scale(MapScale)
	// lists go to the client as JSON: send [] rather than null for a map
	// without launch pads (the Backrooms), which the client loops over
	if L.Pads == nil {
		L.Pads = []Pad{}
	}
	L.buildIndex()
	return L
}

// tilePlan is how copies of one arena sit next to each other.
type tilePlan struct {
	pitchX, pitchZ float64 // distance between the centers of two copies
	// walled arenas have solid ground up to their outer walls: copies touch,
	// and the walls between them are left out.
	walled bool
	// bridges join two copies that are open space apart. Each is placed
	// relative to the copy on its low x (or z) side. cuts are the gaps made
	// in the roof edging where a bridge meets it, relative to each copy.
	bridgeX, bridgeZ []Box
	cutX, cutZ       []Box
}

func planTiles(key string) tilePlan {
	switch key {
	case "foundry":
		return tilePlan{pitchX: 60, pitchZ: 60, walled: true}
	case "dustworks":
		return tilePlan{pitchX: 40, pitchZ: 40, walled: true}
	case "concourse":
		return tilePlan{pitchX: 44, pitchZ: 28, walled: true}
	case "backrooms", "testchamber":
		return tilePlan{pitchX: 48, pitchZ: 48, walled: true}
	case "topside":
		p := tilePlan{pitchX: 46, pitchZ: 32,
			bridgeZ: []Box{
				box(-10.8, -0.6, 12, -8.2, 0, 20, "metal"), // roof A to roof A
				box(10.8, 2.4, 10, 13.4, 3, 22, "metal"),   // roof B to roof B
			},
			cutX: []Box{box(-20.2, 0, -8, -20, 1, -4, "")},
			cutZ: []Box{box(-10.8, 0, 12, -8.2, 1, 12.2, ""), box(-10.8, 0, -12.2, -8.2, 1, -12, "")},
		}
		// from roof B down to the next copy's roof A
		p.bridgeX = append(p.bridgeX, box(18, 2.4, -8, 21, 3, -4, "metal"))
		for i := 0; i < 5; i++ {
			x0 := 21 + float64(i)
			p.bridgeX = append(p.bridgeX, box(x0, -0.6, -8, x0+1, 2.5-0.5*float64(i), -4, "step"))
		}
		return p
	}
	// Starfall: bridges like the ones inside the arena. The north and south
	// ones sit to one side, clear of the launch pads.
	return tilePlan{pitchX: 78, pitchZ: 78,
		bridgeX: []Box{box(34, -0.6, -2, 44, 0, 2, "metal")},
		bridgeZ: []Box{box(2, 3.4, 34, 5, 4, 44, "metal")},
	}
}

// tile returns nx by nz joined copies of L, centered on the middle.
func (L *Level) tile(nx, nz int) *Level {
	plan := planTiles(L.Key)
	T := *L
	T.Boxes, T.Pads, T.Spawns, T.Items, T.Lights = nil, nil, nil, nil, nil
	T.TileX = float64(nx-1) / 2 * plan.pitchX
	T.TileZ = float64(nz-1) / 2 * plan.pitchZ
	for i := 0; i < nx; i++ {
		for k := 0; k < nz; k++ {
			off := Vec{float64(i)*plan.pitchX - T.TileX, 0, float64(k)*plan.pitchZ - T.TileZ}
			west, east, north, south := i > 0, i < nx-1, k > 0, k < nz-1 // sides with a neighbor
			boxes := L.Boxes
			if plan.walled {
				hx, hz := plan.pitchX/2, plan.pitchZ/2
				keep := Box{Min: Vec{math.Inf(-1), 0, math.Inf(-1)}, Max: Vec{math.Inf(1), 0, math.Inf(1)}}
				if west {
					keep.Min.X = -hx
				}
				if east {
					keep.Max.X = hx
				}
				if north {
					keep.Min.Z = -hz
				}
				if south {
					keep.Max.Z = hz
				}
				boxes = clipBoxes(boxes, keep)
			}
			for _, c := range plan.cutX {
				if (c.Min.X < 0 && west) || (c.Min.X > 0 && east) {
					boxes = cutTrim(boxes, c)
				}
			}
			for _, c := range plan.cutZ {
				if (c.Min.Z < 0 && north) || (c.Min.Z > 0 && south) {
					boxes = cutTrim(boxes, c)
				}
			}
			if east {
				boxes = append(boxes[:len(boxes):len(boxes)], plan.bridgeX...)
			}
			if south {
				boxes = append(boxes[:len(boxes):len(boxes)], plan.bridgeZ...)
			}
			for _, b := range boxes {
				b.Min, b.Max = b.Min.Add(off), b.Max.Add(off)
				T.Boxes = append(T.Boxes, b)
			}
			for _, p := range L.Pads {
				p.Pos, p.Target = p.Pos.Add(off), p.Target.Add(off)
				T.Pads = append(T.Pads, p)
			}
			for _, sp := range L.Spawns {
				sp.Pos = sp.Pos.Add(off)
				T.Spawns = append(T.Spawns, sp)
			}
			for _, it := range L.Items {
				it.Pos = it.Pos.Add(off)
				T.Items = append(T.Items, it)
			}
			for _, l := range L.Lights {
				T.Lights = append(T.Lights, l.Add(off))
			}
		}
	}
	return &T
}

// clipBoxes cuts boxes off at the sides of keep (x and z only), dropping
// the ones outside it: the outer walls on that side, and the rim of the
// floor under them.
func clipBoxes(boxes []Box, keep Box) []Box {
	var out []Box
	for _, b := range boxes {
		b.Min.X, b.Max.X = math.Max(b.Min.X, keep.Min.X), math.Min(b.Max.X, keep.Max.X)
		b.Min.Z, b.Max.Z = math.Max(b.Min.Z, keep.Min.Z), math.Min(b.Max.Z, keep.Max.Z)
		if b.Max.X-b.Min.X > 1e-6 && b.Max.Z-b.Min.Z > 1e-6 {
			out = append(out, b)
		}
	}
	return out
}

// cutTrim opens a gap the size of cut in any edging it crosses.
func cutTrim(boxes []Box, cut Box) []Box {
	var out []Box
	for _, b := range boxes {
		if b.Mat != "trim" || b.Max.X <= cut.Min.X || b.Min.X >= cut.Max.X || b.Max.Z <= cut.Min.Z || b.Min.Z >= cut.Max.Z ||
			b.Max.Y <= cut.Min.Y || b.Min.Y >= cut.Max.Y {
			out = append(out, b)
			continue
		}
		lo, hi := b, b
		if b.Max.X-b.Min.X > b.Max.Z-b.Min.Z {
			lo.Max.X, hi.Min.X = cut.Min.X, cut.Max.X
		} else {
			lo.Max.Z, hi.Min.Z = cut.Min.Z, cut.Max.Z
		}
		for _, p := range []Box{lo, hi} {
			if p.Max.X-p.Min.X > 1e-6 && p.Max.Z-p.Min.Z > 1e-6 {
				out = append(out, p)
			}
		}
	}
	return out
}

// reach is how far from the middle, along x and z, anything in the arena
// can be. Anyone farther out has flown away.
func (L *Level) reach() (x, z float64) {
	return 60*MapScale + L.TileX, 60*MapScale + L.TileZ
}

// spawnRoom is how far a spawn point should be from the nearest enemy on
// arenas made of several copies. Farthest away is best on a single one, but
// there it would mean a long walk back to the fight.
const spawnRoom = 70.0

// spawnScore rates a spawn point d away from the nearest enemy.
func (L *Level) spawnScore(d float64) float64 {
	if L.TileX == 0 && L.TileZ == 0 {
		return d
	}
	return -math.Abs(d - spawnRoom)
}

// ---------- box index ----------

// boxIndex finds the boxes over a spot on the map without looking at them
// all, which matters on the big sizes.
type boxIndex struct {
	n      int // how many boxes were indexed
	x0, z0 float64
	nx, nz int
	cells  [][]int32
}

const indexCell = 8.0

func (L *Level) buildIndex() {
	x0, z0, x1, z1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, b := range L.Boxes {
		x0, x1 = math.Min(x0, b.Min.X), math.Max(x1, b.Max.X)
		z0, z1 = math.Min(z0, b.Min.Z), math.Max(z1, b.Max.Z)
	}
	ix := &boxIndex{n: len(L.Boxes), x0: x0 - 1, z0: z0 - 1}
	ix.nx = int((x1+1-ix.x0)/indexCell) + 1
	ix.nz = int((z1+1-ix.z0)/indexCell) + 1
	ix.cells = make([][]int32, ix.nx*ix.nz)
	for i, b := range L.Boxes {
		cx0, cz0 := ix.at(b.Min.X-0.01, b.Min.Z-0.01)
		cx1, cz1 := ix.at(b.Max.X+0.01, b.Max.Z+0.01)
		for cx := cx0; cx <= cx1; cx++ {
			for cz := cz0; cz <= cz1; cz++ {
				c := cx*ix.nz + cz
				ix.cells[c] = append(ix.cells[c], int32(i))
			}
		}
	}
	L.index = ix
}

func (ix *boxIndex) at(x, z float64) (int, int) {
	return int(math.Floor((x - ix.x0) / indexCell)), int(math.Floor((z - ix.z0) / indexCell))
}

// near calls fn with every box that may touch the flat area given. A box
// can come up more than once.
func (L *Level) near(x0, z0, x1, z1 float64, fn func(b *Box)) {
	ix := L.index
	if ix == nil || ix.n != len(L.Boxes) { // built by hand, or changed since
		for i := range L.Boxes {
			fn(&L.Boxes[i])
		}
		return
	}
	cx0, cz0 := ix.at(x0, z0)
	cx1, cz1 := ix.at(x1, z1)
	for cx := max(cx0, 0); cx <= min(cx1, ix.nx-1); cx++ {
		for cz := max(cz0, 0); cz <= min(cz1, ix.nz-1); cz++ {
			for _, i := range ix.cells[cx*ix.nz+cz] {
				fn(&L.Boxes[i])
			}
		}
	}
}
