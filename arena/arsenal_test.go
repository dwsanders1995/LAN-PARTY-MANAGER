package arena

import (
	"math"
	"testing"
	"time"
)

// arsenalServer has two players on Foundry's open floor, 10 units apart: a
// looks straight at b and holds weapon w. Time only moves through run.
func arsenalServer(t *testing.T, w int) (s *Server, a, b *Player, run func(secs float64)) {
	t.Helper()
	s = modeServer(t, "ffa")
	s.epoch = s.epoch.Add(-time.Minute)
	a, b = s.addPlayer("A", nil), s.addPlayer("B", nil)
	s.resetMatch()
	for i := range s.items {
		s.items[i].avail, s.items[i].respawnAt = false, math.MaxFloat64
	}
	a.Pos, b.Pos = Vec{-20, 0, -24}, Vec{-20, 0, -34}
	a.Yaw = 0 // toward -Z
	a.Has[w], a.Ammo[w], a.W, a.nextFire = true, 50, w, 0
	run = func(secs float64) {
		for i := 0; i < int(math.Round(secs*tickRate)); i++ {
			s.epoch = s.epoch.Add(-time.Second / tickRate)
			s.step(1.0 / tickRate)
		}
	}
	return
}

func TestSMGShreds(t *testing.T) {
	_, a, b, run := arsenalServer(t, WSMG)
	b.HP = 10000
	a.Fire = true
	run(1)
	shots := 50 - a.Ammo[WSMG]
	if shots < 25 {
		t.Fatalf("%d bullets in a second, want about 30", shots)
	}
	if per := (10000 - b.HP) / float64(shots); per > Weapons[WSMG].Damage || per < 2 {
		t.Fatalf("%.1f damage per bullet", per)
	}
	if dps, blaster := Weapons[WSMG].Damage/Weapons[WSMG].Refire, Weapons[WBlaster].Damage/Weapons[WBlaster].Refire; dps < 3*blaster {
		t.Fatalf("SMG does %.0f a second, the blaster %.0f", dps, blaster)
	}
}

func TestArrowBlastGrowsWithKills(t *testing.T) {
	s, a, b, _ := arsenalServer(t, WBow)
	shoot := func() *proj {
		a.nextFire = 0
		s.fire(a, s.now())
		return s.projs[len(s.projs)-1]
	}
	first := shoot()
	s.damage(b, a, 999, WBow, Vec{})
	second := shoot()
	if second.blast <= first.blast || second.blastD <= first.blastD {
		t.Fatalf("blast %v then %v after a kill", first.blast, second.blast)
	}
	if r, d := arrowBlast(1000); r != arrowMaxR || d != arrowMaxD {
		t.Fatalf("no cap: %v %v", r, d)
	}
	s.respawn(b)
	s.damage(a, b, 999, WBlaster, Vec{})
	s.respawn(a)
	a.Has[WBow], a.Ammo[WBow], a.W = true, 5, WBow
	if q := shoot(); q.blast != first.blast {
		t.Fatalf("blast %v after dying, want it back at %v", q.blast, first.blast)
	}
}

func TestBazookaReload(t *testing.T) {
	_, a, _, run := arsenalServer(t, WBazooka)
	a.Yaw = math.Pi
	a.Fire = true
	run(2)
	if a.Ammo[WBazooka] != 49 {
		t.Fatalf("fired %d in 2 s, want 1", 50-a.Ammo[WBazooka])
	}
	a.W = WBlaster // other weapons work while it reloads
	was := a.Ammo[WBlaster]
	run(0.1)
	if a.Ammo[WBlaster] == was {
		t.Fatal("couldn't fire the blaster during the reload")
	}
	a.W = WBazooka
	run(1)
	if a.Ammo[WBazooka] != 48 {
		t.Fatalf("fired %d in 3 s, want 2", 50-a.Ammo[WBazooka])
	}
}

func TestPaint(t *testing.T) {
	s, a, b, run := arsenalServer(t, WPaint)
	c := s.addPlayer("C", nil)
	s.respawn(c)
	c.Pos = Vec{20, 0, 20}
	a.Pitch = -1.2 // at the floor in front
	a.Fire = true
	run(0.1)
	a.Fire = false
	run(0.5)
	if len(s.paint) != 1 || s.paint[0].normal != (Vec{0, 1, 0}) || math.Abs(s.paint[0].pos.Y) > 1e-6 {
		t.Fatalf("paint %+v", s.paint)
	}
	if got := s.welcome(c)["paint"].([]splatJSON); len(got) != 1 {
		t.Fatal("someone joining doesn't get the paint")
	}
	spot := s.paint[0].pos
	a.Pos = spot
	run(1)
	if a.HP != 100 {
		t.Fatal("the painter's own paint hurt them")
	}
	b.Pos = spot.Add(Vec{0, 1.5, 0})
	b.OnGround = false
	if s.paint[0].touches(b.Pos) || s.paint[0].touches(spot.Add(Vec{0, -2, 0})) {
		t.Fatal("paint reaches a player above it or under the floor")
	}
	b.Pos = spot
	run(1.1)
	if b.HP != 100-2*poisonDamage {
		t.Fatalf("HP %v after 1.1 s in paint, want %v", b.HP, 100-2*poisonDamage)
	}
	b.Pos = Vec{-20, 0, -34}
	run(poisonLinger + 1)
	hp := b.HP
	run(1)
	if b.HP != hp || hp >= 100-2*poisonDamage {
		t.Fatalf("poison should linger, then wear off: %v then %v", hp, b.HP)
	}
	// a kill by anyone, with anything, wipes the paint
	s.damage(b, c, 999, WLance, Vec{})
	if len(s.paint) != 0 {
		t.Fatal("paint survived a kill")
	}
}

func TestPoisonKillCounts(t *testing.T) {
	s, a, b, run := arsenalServer(t, WPaint)
	s.addSplat(a, b.Pos, Vec{0, -1, 0})
	b.HP = 5
	run(1)
	if b.Alive || a.Frags != 1 || len(s.paint) != 0 {
		t.Fatalf("alive %v, frags %d, %d splats", b.Alive, a.Frags, len(s.paint))
	}
}

func TestPaintOnWallsAndLimit(t *testing.T) {
	s, a, b, _ := arsenalServer(t, WPaint)
	wall := -s.level.Bounds
	s.addSplat(a, Vec{0, 1, wall}, Vec{0, 0, -1})
	if len(s.paint) != 1 || s.paint[0].normal != (Vec{0, 0, 1}) {
		t.Fatalf("wall paint %+v", s.paint)
	}
	if !s.paint[0].touches(Vec{0, 0, wall + PlayerHalf}) || s.paint[0].touches(Vec{0, 0, wall + 2}) {
		t.Fatal("wall paint should only reach someone against the wall")
	}
	for i := 0; i < paintMax+20; i++ {
		s.addSplat(a, b.Pos, Vec{0, -1, 0})
	}
	if len(s.paint) != paintMax {
		t.Fatalf("%d splats, want the cap of %d", len(s.paint), paintMax)
	}
	delete(s.players, a.ID)
	s.stepStatus(s.now())
	if len(s.paint) != 0 {
		t.Fatal("paint outlived its owner leaving")
	}
}

func TestIceStacksAndWearsOff(t *testing.T) {
	s, a, b, run := arsenalServer(t, WIce)
	a.Fire = true
	run(0.35)
	one := b.speedScale()
	if one >= 1 || b.HP != 100-Weapons[WIce].Damage {
		t.Fatalf("after one hit: speed %v, HP %v", one, b.HP)
	}
	run(0.4)
	a.Fire = false
	run(0.4)
	if two := b.speedScale(); two >= one {
		t.Fatalf("hits don't stack: %v then %v", one, two)
	}
	run(chillTime)
	if b.speedScale() != 1 {
		t.Fatalf("still slowed after %v s: %v", chillTime, b.speedScale())
	}
	for i := 0; i < 50; i++ {
		s.chill(b, a, s.now())
	}
	if b.Slow != chillFloor {
		t.Fatalf("slowest %v, want %v", b.Slow, chillFloor)
	}
	s.respawn(b)
	if b.speedScale() != 1 {
		t.Fatal("still slowed after a respawn")
	}
	b.shieldUntil = s.now() + 1
	s.chill(b, a, s.now())
	if b.speedScale() != 1 {
		t.Fatal("spawn protection didn't stop the ice")
	}
}

func TestChillSlowsWalkingAndHopping(t *testing.T) {
	L := NewLevel("foundry")
	for _, jump := range []bool{false, true} {
		dist := func(slow float64) float64 {
			b := &Body{Pos: Vec{-20, 0, 30}, OnGround: true, Slow: slow, Vel: Vec{0, 0, -RunSpeed}}
			for i := 0; i < 120; i++ {
				L.Walk(b, Vec{0, 0, -1}, jump, 1.0/60)
			}
			return 30 - b.Pos.Z
		}
		if full, half := dist(0), dist(0.5); half > full*0.75 {
			t.Errorf("jump %v: %.1f units at half speed against %.1f", jump, half, full)
		}
	}
	// a pad still lands a chilled player on its target
	for _, p := range L.Pads {
		b := &Body{Pos: p.Pos, OnGround: true, Slow: chillFloor}
		for i := 0; i < 600 && (i < 5 || !b.OnGround); i++ {
			L.Walk(b, Vec{}, false, 1.0/60)
		}
		if b.Pos.Dist(p.Target) > 2 {
			t.Errorf("chilled off the pad at %v: landed %v, want %v", p.Pos, b.Pos, p.Target)
		}
	}
}

func TestLaserCharge(t *testing.T) {
	shot := func(hold float64) float64 {
		_, a, b, run := arsenalServer(t, WLaser)
		a.Fire = true
		run(hold)
		if b.HP != 100 || a.Ammo[WLaser] != 50 {
			t.Fatal("it fired before fire was let go")
		}
		a.Fire = false
		b.HP = 1000
		run(0.05)
		return 1000 - b.HP
	}
	// health above 100 ticks down, so leave slack
	tap, half, full, long := shot(0.05), shot(2.5), shot(5.05), shot(8)
	if math.Abs(tap-laserMin) > 3 || math.Abs(half-90) > 6 || math.Abs(full-300) > 8 || math.Abs(long-300) > 10 {
		t.Fatalf("tap %.0f, half %.0f, full %.0f, held on %.0f", tap, half, full, long)
	}
	s, a, b, run := arsenalServer(t, WLaser)
	a.Fire = true
	run(2)
	a.W = WBlaster
	a.Fire = false
	run(0.1)
	a.W = WLaser
	run(0.1)
	if b.HP != 100 || a.Ammo[WLaser] != 50 {
		t.Fatal("switching weapons should drop the charge")
	}
	a.Fire = true
	run(2)
	s.setPaused(a, true)
	run(0.1)
	if b.HP != 100 || a.fx.chargeAt != 0 {
		t.Fatal("pausing should drop the charge")
	}
}

func TestNewWeaponsAreOnEveryMap(t *testing.T) {
	for _, key := range LevelKeys {
		have := map[string]bool{}
		for _, it := range NewLevel(key).Items {
			have[it.Kind] = true
			if weaponForItem(it.Kind) < 0 && weaponForAmmo(it.Kind) < 0 && itemValue(&Player{HP: 1}, it.Kind) == 0 {
				t.Errorf("%s: bots don't know what %q is", key, it.Kind)
			}
		}
		for w := WSMG; w <= WLaser; w++ {
			if !have[Weapons[w].Key] {
				t.Errorf("%s has no %s", key, Weapons[w].Name)
			}
		}
	}
	seen := map[int]bool{}
	for _, w := range gunLadder {
		seen[w] = true
	}
	if len(seen) != NumWeapons || len(gunLadder) != NumWeapons || gunLadder[len(gunLadder)-1] != WKnife {
		t.Errorf("Gun Game should use every weapon once, knife last: %v", gunLadder)
	}
}

// Bots given every weapon should get kills with the new ones.
func TestBotsUseNewWeapons(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Rules.Map = "foundry"
	cfg.Rules.StartWeapons = "all"
	cfg.MinPlayers = 8
	cfg.FragLimit = 1000
	s := New(cfg)
	s.running = true
	s.resetMatch()
	s.rebalanceBots()
	fired := [NumWeapons]int{}
	for i := 0; i < 60*120; i++ {
		s.epoch = s.epoch.Add(-time.Second / tickRate)
		var was [32]([NumWeapons]int)
		for _, p := range s.players {
			was[p.ID] = p.Ammo
		}
		s.step(1.0 / tickRate)
		for _, p := range s.players {
			for w := range fired {
				if p.Ammo[w] < was[p.ID][w] {
					fired[w] += was[p.ID][w] - p.Ammo[w]
				}
			}
		}
	}
	for w := WSMG; w <= WLaser; w++ {
		t.Logf("%s: %d shots", Weapons[w].Name, fired[w])
		if fired[w] == 0 {
			t.Errorf("bots never fired the %s", Weapons[w].Name)
		}
	}
}
