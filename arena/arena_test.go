package arena

import (
	"testing"
	"time"
)

func TestNavGraphReachesItems(t *testing.T) {
	for _, key := range LevelKeys {
		t.Run(key, func(t *testing.T) { navReachesItems(t, NewLevel(key)) })
	}
}

func navReachesItems(t *testing.T, L *Level) {
	g := buildNav(L)
	if len(g.Nodes) < 120 {
		t.Fatalf("only %d nav nodes", len(g.Nodes))
	}
	start := g.nearest(L.Spawns[0].Pos)
	for _, it := range L.Items {
		n := g.nearest(it.Pos)
		if g.Nodes[n].Pos.Dist(it.Pos) > 2.5 {
			t.Errorf("%s at %v has no nav node nearby (closest %v)", it.Kind, it.Pos, g.Nodes[n].Pos)
		}
		if g.path(start, n) == nil {
			t.Errorf("no path from the yard to %s at %v", it.Kind, it.Pos)
		}
	}
}

func TestSpawnsAreClear(t *testing.T) {
	for _, key := range LevelKeys {
		spawnsAreClear(t, NewLevel(key))
	}
}

func spawnsAreClear(t *testing.T, L *Level) {
	for _, sp := range L.Spawns {
		if L.blocked(sp.Pos.Add(Vec{0, 0.01, 0})) {
			t.Errorf("spawn %v is inside a wall", sp.Pos)
		}
		if L.supportBelow(sp.Pos.X, sp.Pos.Z, sp.Pos.Y) != sp.Pos.Y {
			t.Errorf("spawn %v isn't standing on a floor", sp.Pos)
		}
	}
}

func TestPadsLandOnTarget(t *testing.T) {
	for _, key := range LevelKeys {
		padsLandOnTarget(t, NewLevel(key))
	}
}

func padsLandOnTarget(t *testing.T, L *Level) {
	for _, p := range L.Pads {
		b := &Body{Pos: p.Pos, OnGround: true}
		b.Vel = p.Vel
		b.OnGround = false
		for i := 0; i < 600 && !(b.OnGround && i > 5); i++ {
			L.Move(b, 1.0/60)
		}
		if !b.OnGround {
			t.Errorf("pad at %v never landed", p.Pos)
		}
		if b.Pos.Dist(p.Target) > 2 {
			t.Errorf("pad at %v aimed at %v lands at %v", p.Pos, p.Target, b.Pos)
		}
	}
}

func TestBotsPlayAMatch(t *testing.T) {
	// The arenas are big (v2.5.1), so one three-minute match can be quiet;
	// across all of them the bots should find plenty of fights.
	total := 0
	for _, key := range LevelKeys {
		t.Run(key, func(t *testing.T) { total += botsPlayAMatch(t, key) })
	}
	if total < 15 {
		t.Errorf("bots only died %d times in five three-minute matches", total)
	}
}

func botsPlayAMatch(t *testing.T, key string) int {
	cfg := DefaultConfig()
	cfg.Rules.Map = key
	cfg.MinPlayers = 6
	s := New(cfg)
	s.running = true
	s.resetMatch()
	s.rebalanceBots()
	// simulate three minutes of bots-only play without the real clock
	falls := 0
	falling := map[*Player]bool{}
	for i := 0; i < 60*180; i++ {
		s.epoch = s.epoch.Add(-time.Second / 60)
		s.step(1.0 / 60)
		for _, p := range s.players {
			if p.Alive && p.Pos.Y < -3 && !falling[p] {
				falls++
				t.Logf("fall: %s at %.1f %.1f %.1f vel %.1f %.1f %.1f hp %.0f", p.Name, p.Pos.X, p.Pos.Y, p.Pos.Z, p.Vel.X, p.Vel.Y, p.Vel.Z, p.HP)
			}
			falling[p] = p.Alive && p.Pos.Y < -3
		}
	}
	t.Logf("%d falls off the map (over %v, vote %v, winner %q)", falls, s.matchOver, s.voting, s.winner)
	if falls > 12 {
		t.Errorf("bots fell off the map %d times in three minutes", falls)
	}
	total := 0
	for _, p := range s.players {
		t.Logf("%-8s frags %3d deaths %3d pos %.1f %.1f %.1f", p.Name, p.Frags, p.Deaths, p.Pos.X, p.Pos.Y, p.Pos.Z)
		total += p.Deaths
	}
	return total
}

func TestOutOfBounds(t *testing.T) {
	L := Foundry()
	for _, sp := range L.Spawns {
		if L.OutOfBounds(sp.Pos) {
			t.Errorf("spawn %v counts as out of bounds", sp.Pos)
		}
	}
	for _, it := range L.Items {
		if L.OutOfBounds(it.Pos) {
			t.Errorf("%s at %v counts as out of bounds", it.Kind, it.Pos)
		}
	}
	in := []Vec{
		{29.6, 0, 0}, {-29.6, 5, 29.6}, // hugging the walls from inside
		{29.6, 13, 0}, // jumping high beside a wall
		{0, 30, 0},    // flying high over the middle
	}
	for _, p := range in {
		if L.OutOfBounds(p) {
			t.Errorf("%v should be in bounds", p)
		}
	}
	out := []Vec{
		{31.5, 0, 0}, {0, 0, -40}, {-35, 20, 10}, // past a wall
		{30.5, 14, 0}, {0, 14, -29.8}, // standing on top of a wall
		{30.2, 16, 0}, // flying over a wall
	}
	for _, p := range out {
		if !L.OutOfBounds(p) {
			t.Errorf("%v should be out of bounds", p)
		}
	}
}

func TestOutOfBoundsPlayerRespawns(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Rules.Map = "foundry"
	s := New(cfg)
	p := s.addPlayer("tester", nil)
	s.respawn(p)
	seq := p.spawnSeq
	for _, pos := range []Vec{{0, 15, 33 * MapScale}, {0, -25, 0}} {
		p.Pos = pos
		s.step(1.0 / tickRate)
		if !p.Alive || s.level.OutOfBounds(p.Pos) || p.Pos.Y < -20 {
			t.Fatalf("player at %v wasn't put back in the arena", pos)
		}
	}
	if p.spawnSeq != seq+2 {
		t.Fatalf("respawned %d times, want 2", p.spawnSeq-seq)
	}
	if p.Deaths != 0 || p.Frags != -1 {
		t.Fatalf("deaths %d frags %d, want 0 and -1 (falling off costs a frag, the walls don't)", p.Deaths, p.Frags)
	}
	s.cfg.Rules.FallNoPenalty = true
	p.Pos = Vec{0, -25, 0}
	s.step(1.0 / tickRate)
	if p.Frags != -1 {
		t.Fatalf("frags %d after a fall with the penalty off, want -1", p.Frags)
	}
}
