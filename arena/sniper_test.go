package arena

import (
	"math"
	"testing"
)

func sniperServer(t *testing.T, mapKey string) *Server {
	t.Helper()
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	cfg.Rules.Map = mapKey
	cfg.Rules.SpawnShield = -1
	return New(cfg)
}

const facePlusX = -1.5707963267948966

func TestLongshotPenetratesPlayers(t *testing.T) {
	s := sniperServer(t, "starfall")
	a := s.addPlayer("A", nil)
	b := s.addPlayer("B", nil)
	c := s.addPlayer("C", nil)
	s.resetMatch()
	a.Pos = Vec{14, 0, 0}
	b.Pos = Vec{18, 0, 0}
	c.Pos = Vec{22, 0, 0}
	for _, p := range []*Player{a, b, c} {
		p.Vel, p.Yaw, p.Pitch = Vec{}, facePlusX, 0
		p.shieldUntil = 0
		p.hist = [histLen]histEntry{}
	}
	dir := Vec{1, 0, 0}
	eye := a.eye()
	hits, pts, end := s.tracePierce(a, eye, dir, Weapons[WLongshot].Range, s.now())
	if len(hits) != 2 || hits[0].p != b || hits[1].p != c || len(pts) != 2 {
		t.Fatalf("pierce hits %d, want B then C", len(hits))
	}
	if d := eye.Dist(end); d < Weapons[WLongshot].Range-1e-6 {
		t.Fatalf("piercing shot ended after %.1f, want full range", d)
	}
	if v, _ := s.trace(a, eye, dir, Weapons[WLongshot].Range, s.now()); v != b {
		t.Fatal("plain trace should stop at B")
	}

	a.Has[WLongshot], a.Ammo[WLongshot], a.W = true, 5, WLongshot
	a.nextFire = 0
	bh, ch := b.HP+b.Armor, c.HP+c.Armor
	s.fire(a, s.now())
	if b.HP+b.Armor >= bh || c.HP+c.Armor >= ch {
		t.Fatalf("Longshot didn't hit both: B %.0f->%.0f, C %.0f->%.0f", bh, b.HP+b.Armor, ch, c.HP+c.Armor)
	}
}

// wallTest sets up a Longshot duel along +X through an empty level holding
// only the given boxes. Everyone has 1000 HP and no armor, so damage taken
// can be read straight off HP.
func wallTest(t *testing.T, boxes ...Box) (*Server, *Player) {
	t.Helper()
	s := sniperServer(t, "starfall")
	a := s.addPlayer("A", nil)
	for _, n := range []string{"B", "C", "D", "Front"} {
		s.addPlayer(n, nil)
	}
	s.resetMatch()
	s.level.Boxes = boxes
	return s, a
}

func wallTarget(s *Server, name string, x float64) *Player {
	var p *Player
	for _, q := range s.players {
		if q.Name == name {
			p = q
		}
	}
	p.Pos = Vec{x, 0, 0}
	p.Vel, p.Yaw, p.Pitch, p.shieldUntil, p.hist = Vec{}, 0, 0, 0, [histLen]histEntry{}
	p.HP, p.Armor = 1000, 0
	return p
}

// slab is a wall across the X axis from x0 to x1, tall enough to catch a
// standing player's shot.
func slab(x0, x1 float64, mat string) Box { return box(x0, -1, -5, x1, 5, 5, mat) }

func shootLongshot(s *Server, a *Player) {
	a.Pos = Vec{0, 0, 0}
	a.Vel, a.Yaw, a.Pitch, a.shieldUntil, a.hist = Vec{}, facePlusX, 0, 0, [histLen]histEntry{}
	a.Has[WLongshot], a.Ammo[WLongshot], a.W = true, 5, WLongshot
	a.nextFire = 0
	s.fire(a, s.now())
}

// eye shots are headshots (eye height 1.6 > 1.4), so full damage is 135.
const longshotHead = 90 * 1.5

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestLongshotPenetratesWalls(t *testing.T) {
	s := sniperServer(t, "starfall")
	a := s.addPlayer("A", nil)
	b := s.addPlayer("B", nil)
	s.resetMatch()
	// the central dais (x -8..8 once scaled, y 0..2) stands between them:
	// 16 units thick, so the round stops in it
	a.Pos = Vec{-14, 0, 0}
	b.Pos = Vec{14, 0, 0}
	for _, p := range []*Player{a, b} {
		p.Vel, p.Pitch, p.shieldUntil, p.hist = Vec{}, 0, 0, [histLen]histEntry{}
		p.HP, p.Armor = 1000, 0
	}
	a.Yaw = facePlusX
	dir := Vec{1, 0, 0}
	eye := a.eye()
	if v, end := s.trace(a, eye, dir, 400, s.now()); v != nil || end.X > 0 {
		t.Fatalf("plain trace should stop at the dais, ended at x %.1f", end.X)
	}
	hits, _, end := s.tracePierce(a, eye, dir, 400, s.now())
	if len(hits) != 0 {
		t.Fatalf("shot through the thick dais hit %d players, want none", len(hits))
	}
	if !near(end.X, -10) {
		t.Fatalf("shot into the dais ended at x %.2f, want the face of its stairs at -10", end.X)
	}
	shoot := func() {
		a.Has[WLongshot], a.Ammo[WLongshot], a.W = true, 5, WLongshot
		a.nextFire = 0
		s.fire(a, s.now())
	}
	shoot()
	if b.HP != 1000 {
		t.Fatalf("Longshot shot through the thick dais: B %.1f", b.HP)
	}

	// one thin wall (a 2-thick pillar): through it at 75%
	s, a = wallTest(t, slab(6, 8, "wall"))
	b = wallTarget(s, "B", 14)
	shootLongshot(s, a)
	if got := 1000 - b.HP; !near(got, longshotHead*0.75) {
		t.Errorf("through 1 wall: B took %.2f, want %.2f", got, longshotHead*0.75)
	}
}

func TestLongshotCollateralFullDamage(t *testing.T) {
	s, a := wallTest(t)
	b := wallTarget(s, "B", 10)
	c := wallTarget(s, "C", 20)
	d := wallTarget(s, "D", 30)
	a.Pos = Vec{0, 0, 0}
	hits, _, end := s.tracePierce(a, a.eye(), Vec{1, 0, 0}, 400, s.now())
	if len(hits) != 3 || hits[0].p != b || hits[1].p != c || hits[2].p != d {
		t.Fatalf("collateral hits %d, want B, C, D", len(hits))
	}
	if !near(end.X, 400) {
		t.Errorf("open shot ended at x %.1f, want range 400", end.X)
	}
	shootLongshot(s, a)
	for _, p := range []*Player{b, c, d} {
		if got := 1000 - p.HP; !near(got, longshotHead) {
			t.Errorf("collateral: %s took %.2f, want full %.2f", p.Name, got, longshotHead)
		}
	}
}

func TestLongshotWallFalloffAndLimits(t *testing.T) {
	// two walls: 50%; the target in front of the first wall takes full damage
	s, a := wallTest(t, slab(6, 8, "metal"), slab(12, 14, "crate"))
	front := wallTarget(s, "Front", 3)
	b := wallTarget(s, "B", 20)
	_, _, end := s.tracePierce(a, Vec{0, EyeHeight, 0}, Vec{1, 0, 0}, 400, s.now())
	if !near(end.X, 400) {
		t.Errorf("shot through two thin walls ended at x %.1f, want range 400", end.X)
	}
	shootLongshot(s, a)
	if got := 1000 - front.HP; !near(got, longshotHead) {
		t.Errorf("in front of the walls: Front took %.2f, want full %.2f", got, longshotHead)
	}
	if got := 1000 - b.HP; !near(got, longshotHead*0.5) {
		t.Errorf("through 2 walls: B took %.2f, want %.2f", got, longshotHead*0.5)
	}

	// a third wall stops the round at its face
	s, a = wallTest(t, slab(6, 8, "metal"), slab(12, 14, "crate"), slab(18, 20, "metal"))
	b = wallTarget(s, "B", 26)
	hits, _, end := s.tracePierce(a, Vec{0, EyeHeight, 0}, Vec{1, 0, 0}, 400, s.now())
	if len(hits) != 0 || !near(end.X, 18) {
		t.Errorf("third wall: hits %d, end x %.2f; want 0 hits and end at 18", len(hits), end.X)
	}
	shootLongshot(s, a)
	if b.HP != 1000 {
		t.Errorf("shot went through 3 walls: B took %.2f", 1000-b.HP)
	}

	// touching boxes (a deck and the hull under it) are one wall
	s, a = wallTest(t, box(6, 1.0, -5, 8, 3, 5, "floor"), box(6, -1, -5, 8, 1.0, 5, "hull"), slab(12, 14, "crate"))
	b = wallTarget(s, "B", 20)
	shootLongshot(s, a)
	if got := 1000 - b.HP; !near(got, longshotHead*0.5) {
		t.Errorf("touching deck+hull plus a crate: B took %.2f, want %.2f (two walls)", got, longshotHead*0.5)
	}

	// a thick block stops the round
	s, a = wallTest(t, slab(6, 6+longshotMaxThickness+1, "wall"))
	b = wallTarget(s, "B", 20)
	hits, _, end = s.tracePierce(a, Vec{0, EyeHeight, 0}, Vec{1, 0, 0}, 400, s.now())
	if len(hits) != 0 || !near(end.X, 6) {
		t.Errorf("thick block: hits %d, end x %.2f; want 0 hits and end at 6", len(hits), end.X)
	}

	// an outer boundary wall (2 thick, running the length of a side) stops it
	for _, key := range []string{"foundry", "dustworks", "concourse"} {
		L := NewLevel(key)
		n := 0
		for _, bx := range L.Boxes {
			if outerWall(bx) {
				n++
			}
		}
		if n != 4 {
			t.Errorf("%s: found %d outer walls, want 4", key, n)
		}
	}
	for _, key := range LevelKeys {
		for _, bx := range NewLevel(key).Boxes {
			if outerWall(bx) && bx.Mat != "wall" {
				t.Errorf("%s: non-wall box counted as outer wall", key)
			}
		}
	}
	s, a = wallTest(t, box(10, 0, -40, 12, 14, 40, "wall"))
	b = wallTarget(s, "B", 20)
	hits, _, end = s.tracePierce(a, Vec{0, EyeHeight, 0}, Vec{1, 0, 0}, 400, s.now())
	if len(hits) != 0 || !near(end.X, 10) {
		t.Errorf("outer wall: hits %d, end x %.2f; want 0 hits and end at 10", len(hits), end.X)
	}
}
func TestStarfallUnderMapRespawn(t *testing.T) {
	for _, mapKey := range []string{"starfall", "foundry"} {
		s := sniperServer(t, mapKey)
		p := s.addPlayer("Faller", nil)
		bot := s.addPlayer("Bot", newBot(s.rng))
		s.resetMatch()
		for _, q := range []*Player{p, bot} {
			q.Pos = Vec{3, -15, 3}
			frags := q.Frags
			s.step(1.0 / 60)
			if mapKey == "starfall" {
				if q.Pos.Y < 0 || !q.Alive {
					t.Errorf("starfall: %s still under the map at y %.1f", q.Name, q.Pos.Y)
				}
				if q.Frags != frags-1 {
					t.Errorf("starfall: falling under should cost a frag like falling off (%d -> %d)", frags, q.Frags)
				}
			} else if q.Pos.Y > -15 || q.Pos.Y < -16 {
				t.Errorf("%s: limit changed, player moved to y %.3f", mapKey, q.Pos.Y)
			}
		}
	}
}

func TestStarfallCarrierUnderMapReturnsFlag(t *testing.T) {
	s := sniperServer(t, "starfall")
	s.cfg.Rules.Mode = "ctf"
	a := s.addPlayer("A", nil)
	s.addPlayer("B", nil)
	s.resetMatch()
	enemy := s.flags[2-a.team]
	enemy.carrier = a
	a.Pos = Vec{0, -15, 0}
	s.step(1.0 / 60)
	if enemy.carrier != nil || enemy.pos.Y < 0 {
		t.Fatalf("flag stuck with the fallen carrier (carrier %v, y %.1f)", enemy.carrier != nil, enemy.pos.Y)
	}
	if a.Pos.Y < 0 {
		t.Fatalf("carrier still under the map at y %.1f", a.Pos.Y)
	}
}
