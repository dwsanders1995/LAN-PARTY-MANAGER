package arena

import "testing"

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

func TestLongshotPenetratesWalls(t *testing.T) {
	s := sniperServer(t, "starfall")
	a := s.addPlayer("A", nil)
	b := s.addPlayer("B", nil)
	s.resetMatch()
	// the central dais (x -4..4, y 0..2) stands between them
	a.Pos = Vec{-8, 0, 0}
	b.Pos = Vec{8, 0, 0}
	for _, p := range []*Player{a, b} {
		p.Vel, p.Pitch, p.shieldUntil, p.hist = Vec{}, 0, 0, [histLen]histEntry{}
	}
	a.Yaw = facePlusX
	dir := Vec{1, 0, 0}
	eye := a.eye()
	if v, end := s.trace(a, eye, dir, 400, s.now()); v != nil || end.X > 0 {
		t.Fatalf("plain trace should stop at the dais, ended at x %.1f", end.X)
	}
	hits, _, _ := s.tracePierce(a, eye, dir, 400, s.now())
	if len(hits) != 1 || hits[0].p != b {
		t.Fatalf("pierce through the dais hit %d players, want B", len(hits))
	}
	a.Has[WLongshot], a.Ammo[WLongshot], a.W = true, 5, WLongshot
	a.nextFire = 0
	before := b.HP + b.Armor
	s.fire(a, s.now())
	if b.HP+b.Armor >= before {
		t.Fatal("Longshot didn't shoot through the dais")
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
