package arena

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// floorUnder returns the highest box top at or below y under (x, z).
func floorUnder(L *Level, x, z, y float64) float64 {
	best := -1e9
	for _, b := range L.Boxes {
		if x >= b.Min.X && x <= b.Max.X && z >= b.Min.Z && z <= b.Max.Z && b.Max.Y <= y+1e-6 && b.Max.Y > best {
			best = b.Max.Y
		}
	}
	return best
}

func TestNewMapsAreListed(t *testing.T) {
	want := map[string][2]string{
		"backrooms":   {"Backrooms", "backrooms"},
		"testchamber": {"Test Chamber", "aperture"},
	}
	for key, w := range want {
		if !contains(LevelKeys, key) {
			t.Errorf("%s missing from LevelKeys %v", key, LevelKeys)
		}
		L := NewLevel(key)
		if L.Key != key || L.Name != w[0] || L.Theme != w[1] {
			t.Errorf("%s: key %q name %q theme %q, want %q %q", key, L.Key, L.Name, L.Theme, w[0], w[1])
		}
		if L.Bounds == 0 {
			t.Errorf("%s: walled arena without bounds", key)
		}
		r := DefaultRules()
		r.Map = key
		if got := r.clean().Map; got != key {
			t.Errorf("rules cleaned map %q to %q", key, got)
		}
	}
	listed := map[string]bool{}
	for _, m := range arenaList() {
		listed[m["key"]] = true
	}
	for key := range want {
		if !listed[key] {
			t.Errorf("%s missing from the vote list", key)
		}
	}
}

// Spawns and pickups on the new maps stand on a floor, aren't inside
// anything, are inside the walls, and don't share a spot.
func TestNewMapsSpawnsAndItemsArePlaced(t *testing.T) {
	for _, key := range []string{"backrooms", "testchamber"} {
		for _, size := range MapSizes {
			L := NewSizedLevel(key, size)
			check := func(what string, p Vec) {
				if L.blocked(p.Add(Vec{0, 0.01, 0})) {
					t.Errorf("%s/%s: %s at %v is inside a block", key, size, what, p)
				}
				if f := floorUnder(L, p.X, p.Z, p.Y); math.Abs(f-p.Y) > 1e-6 {
					t.Errorf("%s/%s: %s at %v stands on %v", key, size, what, p, f)
				}
				if L.OutOfBounds(p) {
					t.Errorf("%s/%s: %s at %v is out of bounds", key, size, what, p)
				}
			}
			for i, sp := range L.Spawns {
				check("spawn", sp.Pos)
				for _, other := range L.Spawns[i+1:] {
					if sp.Pos.Dist(other.Pos) < 2 {
						t.Errorf("%s/%s: spawns %v and %v overlap", key, size, sp.Pos, other.Pos)
					}
				}
			}
			for i, it := range L.Items {
				check(it.Kind, it.Pos)
				for _, other := range L.Items[i+1:] {
					if it.Pos.Dist(other.Pos) < 1 {
						t.Errorf("%s/%s: %s at %v and %s at %v overlap", key, size, it.Kind, it.Pos, other.Kind, other.Pos)
					}
				}
			}
			for _, b := range L.Boxes {
				if b.Min.X >= b.Max.X || b.Min.Y >= b.Max.Y || b.Min.Z >= b.Max.Z {
					t.Errorf("%s/%s: empty box %+v", key, size, b)
				}
			}
		}
	}
}

// Capture the flag on the new maps: the bases are far apart, and bots can
// walk from one base to the other.
func TestNewMapsCaptureTheFlagBases(t *testing.T) {
	for _, key := range []string{"backrooms", "testchamber"} {
		cfg := DefaultConfig()
		cfg.Rules.Map = key
		cfg.Rules.Mode = "ctf"
		s := New(cfg)
		s.findBases()
		red, blue := s.bases[TeamRed], s.bases[TeamBlue]
		if d := red.FlatDist(blue); d < 60 {
			t.Errorf("%s: bases %v and %v are only %.1f apart", key, red, blue, d)
		}
		g := buildNav(s.level)
		if g.path(g.nearest(red), g.nearest(blue)) == nil {
			t.Errorf("%s: no path between the bases", key)
		}
	}
}

// Every game mode runs with bots on the new maps without anyone getting
// stuck outside the arena.
func TestNewMapsModesWithBots(t *testing.T) {
	for _, key := range []string{"backrooms", "testchamber"} {
		for _, mode := range Modes {
			t.Run(key+"/"+mode, func(t *testing.T) {
				cfg := DefaultConfig()
				cfg.Rules.Map = key
				cfg.Rules.Mode = mode
				cfg.MinPlayers = 6
				s := New(cfg)
				s.running = true
				s.resetMatch()
				s.rebalanceBots()
				for i := 0; i < 60*60; i++ {
					s.epoch = s.epoch.Add(-time.Second / 60)
					s.step(1.0 / 60)
					for _, p := range s.players {
						if p.Alive && (s.level.OutOfBounds(p.Pos) || p.Pos.Y < s.fallLimit()) {
							t.Fatalf("%s alive outside the arena at %v", p.Name, p.Pos)
						}
					}
				}
				deaths := 0
				for _, p := range s.players {
					deaths += p.Deaths
				}
				t.Logf("%d deaths", deaths)
			})
		}
	}
}

// A map without launch pads still sends "pads": [] (not null), which the
// client's movement code loops over.
func TestNewMapsSendListsNotNull(t *testing.T) {
	for _, key := range LevelKeys {
		for _, size := range MapSizes {
			data, err := json.Marshal(NewSizedLevel(key, size))
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"pads", "boxes", "spawns", "items", "lights"} {
				if strings.Contains(string(data), `"`+field+`":null`) {
					t.Errorf("%s/%s: %s is null in the level JSON", key, size, field)
				}
			}
		}
	}
}

// stairRoute is a straight walk up one staircase, in the drawn (unscaled,
// untiled) coordinates of one copy of the Test Chamber.
type stairRoute struct {
	name    string
	bottom  Vec     // standing spot just before the first step
	dir     Vec     // up the stairs
	topY    float64 // height of the deck at the top
	topPast float64 // how far along dir, from bottom, the top deck starts
}

var testChamberStairs = []stairRoute{
	{"west catwalk", Vec{-11, 0, 0}, Vec{-1, 0, 0}, 4.5, 8},
	{"east catwalk", Vec{11, 0, 0}, Vec{1, 0, 0}, 4.5, 8},
	{"north gallery", Vec{0, -0.5, -7}, Vec{0, 0, -1}, 4.5, 11},
	{"south gallery", Vec{0, -0.5, 7}, Vec{0, 0, 1}, 4.5, 11},
	{"dais west", Vec{-11, -0.5, 0}, Vec{1, 0, 0}, 1.5, 5},
	{"dais east", Vec{11, -0.5, 0}, Vec{-1, 0, 0}, 1.5, 5},
}

// copyOffsets lists the centers of every copy of the arena in L.
func copyOffsets(L *Level) []Vec {
	nx, nz := tileCounts(L.Size)
	plan := planTiles(L.Key)
	var out []Vec
	for i := 0; i < nx; i++ {
		for k := 0; k < nz; k++ {
			out = append(out, Vec{(float64(i) - float64(nx-1)/2) * plan.pitchX * MapScale, 0, (float64(k) - float64(nz-1)/2) * plan.pitchZ * MapScale})
		}
	}
	return out
}

// walkNoJump walks b along dir for up to secs seconds without jumping and
// returns the highest point it stood on.
func walkNoJump(L *Level, b *Body, dir Vec, secs float64, stop func() bool) {
	for t := 0.0; t < secs; t += 1.0 / 60 {
		L.Walk(b, dir, false, 1.0/60)
		if stop != nil && stop() {
			return
		}
	}
}

// Every staircase in the Test Chamber can be walked up (no jumping) onto
// the deck it leads to, and back down, at every map size and in every copy.
func TestTestChamberStairsCanBeWalked(t *testing.T) {
	for _, size := range MapSizes {
		L := NewSizedLevel("testchamber", size)
		for _, off := range copyOffsets(L) {
			for _, rt := range testChamberStairs {
				for _, side := range []float64{-1.5, 0, 1.5} { // middle and both sides of the stair
					lat := Vec{-rt.dir.Z, 0, rt.dir.X}.Mul(side)
					start := Vec{rt.bottom.X * MapScale, rt.bottom.Y, rt.bottom.Z * MapScale}.Add(off).Add(lat)
					if L.blocked(start.Add(Vec{0, 0.01, 0})) {
						t.Errorf("%s/%s copy %v: start %v is blocked", size, rt.name, off, start)
						continue
					}
					b := &Body{Pos: start, OnGround: true}
					along := func() float64 { return b.Pos.Sub(start).Dot(rt.dir) }
					walkNoJump(L, b, rt.dir, 8, func() bool {
						return along() > rt.topPast*MapScale+1 && math.Abs(b.Pos.Y-rt.topY) < 1e-6
					})
					if math.Abs(b.Pos.Y-rt.topY) > 1e-6 || along() < rt.topPast*MapScale {
						t.Errorf("%s copy %v: walking up the %s stairs (side %.1f) stopped at %v, want the deck at y %.1f", size, off, rt.name, side, b.Pos, rt.topY)
						continue
					}
					// and back down to the floor at the bottom
					walkNoJump(L, b, rt.dir.Mul(-1), 8, func() bool { return along() < -0.5 })
					// past the foot of the stairs the floor may be one step lower
					// (the catwalk stairs come down on the ring, next to the sunken floor)
					if b.Pos.Y > rt.bottom.Y+1e-6 || b.Pos.Y < rt.bottom.Y-0.5-1e-6 || along() > -0.5 {
						t.Errorf("%s copy %v: walking down the %s stairs (side %.1f) ended at %v, want the floor at the bottom (y %.1f)", size, off, rt.name, side, b.Pos, rt.bottom.Y)
					}
				}
			}
		}
	}
}
