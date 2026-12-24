package arena

import (
	"encoding/json"
	"testing"
	"time"
)

// Every arena works at every size: spawns are clear, pads land where they
// aim, and bots can walk from any copy to the pickups in all the others.
func TestSizedLevels(t *testing.T) {
	for _, key := range LevelKeys {
		one := NewLevel(key)
		for _, size := range MapSizes[1:] {
			t.Run(key+"/"+size, func(t *testing.T) {
				L := NewSizedLevel(key, size)
				nx, nz := tileCounts(size)
				if n := nx * nz; len(L.Spawns) != n*len(one.Spawns) || len(L.Items) != n*len(one.Items) {
					t.Fatalf("%d spawns and %d items, want %d copies of %d and %d", len(L.Spawns), len(L.Items), n, len(one.Spawns), len(one.Items))
				}
				spawnsAreClear(t, L)
				padsLandOnTarget(t, L)
				navReachesItems(t, L)
				for _, sp := range L.Spawns {
					if L.OutOfBounds(sp.Pos) {
						t.Errorf("spawn %v counts as out of bounds", sp.Pos)
					}
				}
				// and back again, from the farthest copy to the first
				g := buildNav(L)
				if g.path(g.nearest(L.Spawns[len(L.Spawns)-1].Pos), g.nearest(L.Spawns[0].Pos)) == nil {
					t.Error("no path back from the last copy to the first")
				}
			})
		}
	}
}

func TestSizedFoundryKeepsItsOuterWalls(t *testing.T) {
	L := NewSizedLevel("foundry", "large")
	edgeX, edgeZ := L.Bounds+L.TileX, L.Bounds+L.TileZ
	for _, p := range []Vec{{edgeX + 1, 0, 0}, {-edgeX - 1, 0, 0}, {0, 0, edgeZ + 1}, {0, 0, -edgeZ - 1}} {
		if !L.OutOfBounds(p) {
			t.Errorf("%v should be out of bounds", p)
		}
		if !L.blocked(p) {
			t.Errorf("no outer wall at %v", p)
		}
	}
	if L.OutOfBounds(Vec{edgeX - 2, 0, edgeZ - 2}) {
		t.Error("the corner copy counts as out of bounds")
	}
	// the wall between two copies is gone
	if !L.Visible(Vec{-10, 1, L.TileZ}, Vec{10, 1, L.TileZ}) {
		t.Error("a wall still stands between two copies")
	}
}

func TestMapSizeRule(t *testing.T) {
	r := DefaultRules()
	r.MapSize = ""
	if got := r.clean().MapSize; got != "small" {
		t.Errorf("saved settings without a size give %q, want small", got)
	}
	s := New(DefaultConfig())
	r = s.Rules()
	r.MapSize = "medium"
	s.SetRules(r)
	if s.level.Size != "medium" || s.level.TileX == 0 {
		t.Fatalf("level size %q", s.level.Size)
	}
	start := time.Now()
	r.MapSize = "large"
	r.Map = "foundry"
	s.SetRules(r)
	t.Logf("large foundry ready in %v", time.Since(start))
}

func TestBotsPlayALargeMap(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Rules.MapSize = "large"
	cfg.MinPlayers = 8
	s := New(cfg)
	s.running = true
	s.resetMatch()
	s.rebalanceBots()
	falls := 0
	for i := 0; i < 60*90; i++ {
		s.epoch = s.epoch.Add(-time.Second / 60)
		s.step(1.0 / 60)
		for _, p := range s.players {
			if p.Alive && p.Pos.Y < -3 {
				falls++
			}
		}
	}
	deaths := 0
	for _, p := range s.players {
		deaths += p.Deaths
	}
	t.Logf("%d deaths, %d ticks spent falling", deaths, falls)
	if deaths == 0 {
		t.Error("bots never found each other")
	}
}

func fallTester(t *testing.T, hp float64, dmg int) (*Server, *Player) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Rules.Map = "foundry"
	cfg.Rules.FallDamage = dmg
	s := New(cfg)
	p := s.addPlayer("tester", nil)
	s.respawn(p)
	p.HP = hp
	return s, p
}

func TestFallDamage(t *testing.T) {
	below := Vec{0, -25, 0}
	past := Vec{0, 15, 33 * MapScale}
	for _, pos := range []Vec{below, past} {
		s, p := fallTester(t, 80, 30)
		p.Pos = pos
		s.step(1.0 / tickRate)
		if !p.Alive || p.HP != 50 || p.Deaths != 0 {
			t.Errorf("at %v: alive %v hp %v deaths %d, want 80-30=50 and no death", pos, p.Alive, p.HP, p.Deaths)
		}
	}
	// none left: a death, but only the usual frag penalty
	s, p := fallTester(t, 30, 30)
	p.Pos = below
	s.step(1.0 / tickRate)
	if p.Alive || p.Deaths != 1 || p.Frags != -1 {
		t.Errorf("alive %v deaths %d frags %d, want dead, 1 and -1", p.Alive, p.Deaths, p.Frags)
	}
	// off: back with full health
	s, p = fallTester(t, 30, 0)
	p.Pos = below
	s.step(1.0 / tickRate)
	if !p.Alive || p.HP != 100 {
		t.Errorf("alive %v hp %v with fall damage off, want 100", p.Alive, p.HP)
	}
	// opening the menu on the way down doesn't dodge it
	s, p = fallTester(t, 80, 30)
	p.paused = true
	p.Pos = below
	s.step(1.0 / tickRate)
	if p.HP != 50 {
		t.Errorf("hp %v after a fall with the menu open, want 50", p.HP)
	}
}

func TestGunGameFallDropsAWeapon(t *testing.T) {
	for _, on := range []bool{false, true} {
		s, p := fallTester(t, 100, 0)
		s.cfg.Rules.Mode = "gungame"
		s.cfg.Rules.FallDropsGun = on
		want := 2
		if on {
			want = 1
		}
		p.Frags = 2
		p.Pos = Vec{0, -25, 0}
		s.step(1.0 / tickRate)
		if p.Frags != want || !p.Has[gunLadder[want]] {
			t.Errorf("rule %v: level %d after a fall from 2, want %d with its weapon", on, p.Frags, want)
		}
		p.Frags = 0
		p.Pos = Vec{0, -25, 0}
		s.step(1.0 / tickRate)
		if p.Frags != 0 {
			t.Errorf("rule %v: level %d after a fall on the first weapon, want 0", on, p.Frags)
		}
	}
}

// received returns the types (and fx kinds) of the messages waiting for c.
func received(c *client) map[string]int {
	got := map[string]int{}
	for {
		select {
		case data := <-c.send:
			var m struct{ T, K string }
			json.Unmarshal(data, &m)
			got[m.T+m.K]++
		default:
			return got
		}
	}
}

func TestFinalWeaponIsAnnounced(t *testing.T) {
	s, p := fallTester(t, 100, 0)
	s.cfg.Rules.Mode = "gungame"
	c := &client{send: make(chan []byte, 256)}
	s.clients[c] = true
	q := s.addPlayer("other", nil)
	s.respawn(q)
	p.Frags = len(gunLadder) - 3
	s.scoreKill(q, p, WBlaster)
	if n := received(c)["final"]; n != 0 {
		t.Errorf("announced %d times one weapon early", n)
	}
	s.scoreKill(q, p, WBlaster)
	if n := received(c)["final"]; n != 1 {
		t.Errorf("announced %d times on reaching the last weapon, want 1", n)
	}
}

func TestGrenadeBouncesAreHeard(t *testing.T) {
	s, p := fallTester(t, 100, 0)
	c := &client{send: make(chan []byte, 256)}
	s.clients[c] = true
	q := &proj{w: WGrenade, owner: p, pos: Vec{20, 3, 20}, vel: Vec{8, 4, 0}, born: s.now()}
	now := s.now()
	for i := 0; i < 240; i++ {
		now += 1.0 / tickRate
		if !s.stepGrenade(q, 1.0/tickRate, now) {
			break
		}
	}
	got := received(c)
	if n := got["fxbounce"]; n < 1 || n > 6 {
		t.Errorf("%d bounces heard, want a few", n)
	}
	if got["fxboom"] != 1 {
		t.Errorf("%d explosions, want 1", got["fxboom"])
	}
}
