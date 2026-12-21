package arena

import (
	"testing"
	"time"
)

func pauseServer() (*Server, *Player, *Player) {
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	cfg.Rules.SpawnShield = -1
	s := New(cfg)
	s.resetMatch()
	a := s.addPlayer("A", nil)
	b := s.addPlayer("B", nil)
	s.respawn(a)
	s.respawn(b)
	a.shieldUntil, b.shieldUntil = 0, 0
	return s, a, b
}

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

func TestPausedPlayerTakesNoDamage(t *testing.T) {
	s, a, b := pauseServer()
	s.handleMsg(b, &inMsg{T: "pause", On: true})
	if !b.paused {
		t.Fatal("pause message did not pause the player")
	}
	s.damage(b, a, 50, WBlaster, Vec{})
	s.damage(b, a, 50, WHavoc, Vec{0, 3, 0}) // explosion-style hit
	s.damage(b, b, 50, WGrenade, Vec{})      // own explosion
	s.damage(b, nil, 50, -1, Vec{})          // no attacker
	if b.HP != 100 {
		t.Fatalf("paused player hurt: hp %v", b.HP)
	}
	// the periodic input message carries the pause state too
	s.handleMsg(b, &inMsg{T: "in", SN: b.spawnSeq, P: [3]float64{b.Pos.X, b.Pos.Y, b.Pos.Z}, W: -1, PZ: yes()})
	s.damage(b, a, 50, WBlaster, Vec{})
	if b.HP != 100 {
		t.Fatalf("paused player hurt after input: hp %v", b.HP)
	}
	if !b.pauseProtected(s.now()) {
		t.Fatal("paused player not marked protected")
	}
}

func TestPauseProtectionLastsOneSecondAfterUnpause(t *testing.T) {
	s, a, b := pauseServer()
	s.handleMsg(b, &inMsg{T: "in", SN: b.spawnSeq, P: [3]float64{b.Pos.X, b.Pos.Y, b.Pos.Z}, W: -1, PZ: yes()})
	s.handleMsg(b, &inMsg{T: "pause", On: false})
	if b.paused {
		t.Fatal("still paused after unpause")
	}
	s.damage(b, a, 10, WBlaster, Vec{})
	if b.HP != 100 {
		t.Fatalf("hurt right after unpausing: hp %v", b.HP)
	}
	// firing during the grace must not end it
	b.shieldUntil = s.now() + 5
	b.W = WBlaster
	s.fire(b, s.now())
	s.damage(b, a, 10, WBlaster, Vec{})
	if b.HP != 100 {
		t.Fatalf("grace ended by firing: hp %v", b.HP)
	}
	b.pauseGraceUntil = s.now() + 0.9 // pretend 0.1 s passed
	s.damage(b, a, 10, WBlaster, Vec{})
	if b.HP != 100 {
		t.Fatalf("hurt 0.1 s after unpausing: hp %v", b.HP)
	}
	if pauseGrace != (1 * time.Second).Seconds() {
		t.Fatalf("grace is %v s, want 1", pauseGrace)
	}
	b.shieldUntil = 0
	b.pauseGraceUntil = s.now() - 0.001 // 1 s elapsed
	if b.pauseProtected(s.now()) {
		t.Fatal("still protected after the grace")
	}
	s.damage(b, a, 10, WBlaster, Vec{})
	if b.HP >= 100 {
		t.Fatalf("not hurt after the grace: hp %v", b.HP)
	}
}

func TestPausedPlayerCannotDealDamage(t *testing.T) {
	s, a, b := pauseServer()
	a.Has[WBlaster] = true
	a.Ammo[WBlaster] = 50
	a.W = WBlaster
	// stand B in front of A
	a.Pos = Vec{14, 0, 0}
	b.Pos = Vec{18, 0, 0}
	a.Yaw, a.Pitch = facePlusX, 0
	a.hist, b.hist = [histLen]histEntry{}, [histLen]histEntry{}
	s.handleMsg(a, &inMsg{T: "pause", On: true})
	// a client still reporting fire while paused is ignored
	s.handleMsg(a, &inMsg{T: "in", SN: a.spawnSeq, P: [3]float64{a.Pos.X, a.Pos.Y, a.Pos.Z}, W: WBlaster, Yaw: facePlusX, F: true})
	if a.Fire {
		t.Fatal("paused player kept firing")
	}
	a.Fire = true // even if set some other way
	a.nextFire = 0
	s.step(1.0 / 60)
	if b.HP != 100 {
		t.Fatalf("paused player shot B: hp %v", b.HP)
	}
	a.nukes = 1
	s.handleMsg(a, &inMsg{T: "nuke"})
	if a.nukes != 1 {
		t.Fatal("paused player called in a Drone Nuke")
	}
	// unpaused, after the grace, A can shoot again
	s.handleMsg(a, &inMsg{T: "pause", On: false})
	a.pauseGraceUntil = 0
	a.Pos, b.Pos = Vec{14, 0, 0}, Vec{18, 0, 0}
	a.Yaw, a.Pitch = facePlusX, 0
	s.handleMsg(a, &inMsg{T: "in", SN: a.spawnSeq, P: [3]float64{a.Pos.X, a.Pos.Y, a.Pos.Z}, W: WBlaster, Yaw: facePlusX, F: true})
	a.nextFire = 0
	s.step(1.0 / 60)
	if b.HP == 100 {
		t.Fatal("unpaused player could not shoot")
	}
}
