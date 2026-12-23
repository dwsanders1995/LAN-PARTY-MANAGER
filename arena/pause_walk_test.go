package arena

import (
	"math"
	"testing"
)

func pausedInput(p *Player, x, y, z float64, vy float64) *inMsg {
	return &inMsg{T: "in", SN: p.spawnSeq, P: [3]float64{x, y, z}, V: [3]float64{0, vy, 0}, W: -1, PZ: yes()}
}

func TestPausedPlayerCannotWalkWhileProtected(t *testing.T) {
	s, _, b := pauseServer()
	b.Pos = Vec{0, 0, 0}
	b.Vel = Vec{}
	s.handleMsg(b, &inMsg{T: "pause", On: true})
	// a modified client reports paused but walks 5 units sideways
	s.handleMsg(b, pausedInput(b, 5, 0, 0, 0))
	if d := math.Hypot(b.Pos.X, b.Pos.Z); d > pauseDrift+1e-9 {
		t.Fatalf("paused player walked %.2f units horizontally", d)
	}
	if !b.pauseProtected(s.now()) {
		t.Fatal("paused player lost protection")
	}
	// after unpausing, movement is accepted normally again
	s.handleMsg(b, &inMsg{T: "pause", On: false})
	s.handleMsg(b, &inMsg{T: "in", SN: b.spawnSeq, P: [3]float64{5, 0, 0}, W: -1, PZ: no()})
	if b.Pos.X != 5 {
		t.Fatalf("unpaused player position = %v, want x=5", b.Pos.X)
	}
}

func TestPausedPlayerKeepsFallingAndCoasting(t *testing.T) {
	s, _, b := pauseServer()
	b.Pos = Vec{0, 10, 0}
	b.Vel = Vec{6, 0, 0} // paused mid-air while moving
	s.handleMsg(b, &inMsg{T: "pause", On: true})
	// falls and coasts with its momentum: allowed
	s.handleMsg(b, pausedInput(b, 3, 4, 0, -12))
	if b.Pos.X != 3 || b.Pos.Y != 4 {
		t.Fatalf("paused coasting/falling player moved to %v, want (3, 4, 0)", b.Pos)
	}
	// vertical falling is never limited, even far down
	s.handleMsg(b, pausedInput(b, 3, -6, 0, -20))
	if b.Pos.Y != -6 {
		t.Fatalf("paused falling limited: y = %v", b.Pos.Y)
	}
}
