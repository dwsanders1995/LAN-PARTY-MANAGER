package arena

import "math"

// The v2.10.7 weapons: Bow and Arrow, Super Bazooka, Paint Gun, Ice Gun and
// Laser Rifle. Their shot-by-shot numbers are in Weapons; what makes each
// one special is tuned here. (The Sub-machine Gun is a plain hitscan gun.)
const (
	// Bow: each kill since the shooter last died makes the blast bigger.
	arrowGrow    = 0.6 // units of blast radius per kill
	arrowGrowD   = 8.0 // blast damage per kill
	arrowMaxR    = 8.0
	arrowMaxD    = 120.0
	maxKnock     = 24.0 // the hardest any blast throws a player
	paintRadius  = 1.6
	paintMax     = 160 // splats in the arena; the oldest dries up after that
	poisonEvery  = 0.5 // seconds between poison ticks
	poisonDamage = 6.0 // per tick
	poisonLinger = 3.0 // seconds of poison after leaving the paint
	chillTime    = 10.0
	chillPer     = 0.88 // speed left after each hit; hits multiply
	chillFloor   = 0.25 // the slowest a player gets
	chillMax     = 12   // hits that count at once
	laserMin     = 20.0 // Laser Rifle damage for a quick tap
)

// status is what weapons are doing to (or for) one player. A respawn
// clears it.
type status struct {
	chills     []float64 // when each Ice Gun hit wears off, soonest first
	poisonTill float64
	poisonNext float64
	poisonBy   *Player
	chargeAt   float64 // when the Laser Rifle started charging, 0 if it isn't
	reloadAt   float64 // when the Super Bazooka is loaded again
}

// splat is paint on a surface.
type splat struct {
	id     int
	owner  *Player
	pos    Vec
	normal Vec
}

type splatJSON struct {
	ID int        `json:"id"`
	A  [3]float64 `json:"a"`
	N  [3]float64 `json:"n"`
	R  float64    `json:"r"`
}

func (q *splat) json() splatJSON {
	return splatJSON{q.id, vecJSON(q.pos), vecJSON(q.normal), paintRadius}
}

// arrowBlast is an arrow's blast radius and damage after kills kills.
func arrowBlast(kills int) (radius, dmg float64) {
	w, k := &Weapons[WBow], float64(kills)
	return math.Min(arrowMaxR, w.Splash+arrowGrow*k), math.Min(arrowMaxD, w.SplashD+arrowGrowD*k)
}

// laserDamage is the Laser Rifle's damage for a charge of 0-1. It climbs
// slowly at first, so holding on for the full charge is what pays.
func laserDamage(charge float64) float64 {
	return laserMin + (Weapons[WLaser].Damage-laserMin)*charge*charge
}

// charge is how far p's Laser Rifle has charged, 0-1.
func (p *Player) charge(now float64) float64 {
	if p.fx.chargeAt <= 0 {
		return 0
	}
	return clamp((now-p.fx.chargeAt)/Weapons[WLaser].Charge, 0, 1)
}

// impact is a projectile hitting something: direct, or the level.
func (s *Server) impact(q *proj, at, dir Vec, direct *Player) {
	switch q.w {
	case WBow:
		s.blast(q.owner, q.w, at, direct, q.blast, q.blastD)
	case WPaint:
		s.broadcast(map[string]any{"t": "fx", "k": "boom", "w": q.w, "a": vecJSON(at)})
		if direct != nil {
			// poison first: if the hit itself kills, the poison goes with it
			s.poison(direct, q.owner, s.now())
			s.damage(direct, q.owner, Weapons[q.w].Damage, q.w, Vec{})
		} else if !q.ghost {
			s.addSplat(q.owner, at, dir)
		}
	case WIce:
		s.broadcast(map[string]any{"t": "fx", "k": "boom", "w": q.w, "a": vecJSON(at)})
		if direct != nil {
			s.chill(direct, q.owner, s.now())
			s.damage(direct, q.owner, Weapons[q.w].Damage, q.w, Vec{})
		}
	default:
		s.explode(q.owner, q.w, at, direct)
	}
}

// ---------- Ice Gun ----------

// chill slows p for chillTime. Every hit counts on its own, so they stack.
func (s *Server) chill(p, by *Player, now float64) {
	if !s.canHurt(p, by) {
		return
	}
	if len(p.fx.chills) >= chillMax {
		p.fx.chills = p.fx.chills[1:]
	}
	p.fx.chills = append(p.fx.chills, now+chillTime)
	p.Slow = chillScale(len(p.fx.chills))
}

// chillScale is how fast a player with n hits on them moves and turns.
func chillScale(n int) float64 {
	if n == 0 {
		return 1
	}
	return math.Max(chillFloor, math.Pow(chillPer, float64(n)))
}

// ---------- Paint Gun ----------

// addSplat paints the surface a paintball flying along dir hit near at.
func (s *Server) addSplat(owner *Player, at, dir Vec) {
	pos, n, ok := s.level.surface(at, dir, 0.3)
	if !ok {
		return // it ran out in mid-air
	}
	if len(s.paint) >= paintMax {
		s.dropSplat(0)
	}
	s.nextSplat++
	q := &splat{id: s.nextSplat, owner: owner, pos: pos, normal: n}
	s.paint = append(s.paint, q)
	s.broadcast(map[string]any{"t": "paint", "add": q.json()})
}

func (s *Server) dropSplat(i int) {
	s.broadcast(map[string]any{"t": "paint", "del": s.paint[i].id})
	s.paint = append(s.paint[:i:i], s.paint[i+1:]...)
}

// clearPaint wipes all the paint in the arena.
func (s *Server) clearPaint() {
	if len(s.paint) == 0 {
		return
	}
	s.paint = nil
	s.broadcast(map[string]any{"t": "paint", "wipe": true})
}

func (s *Server) paintJSON() []splatJSON {
	out := make([]splatJSON, 0, len(s.paint))
	for _, q := range s.paint {
		out = append(out, q.json())
	}
	return out
}

// touches reports whether a player standing at p is in contact with the
// painted side of q.
func (q *splat) touches(p Vec) bool {
	c := Vec{
		clamp(q.pos.X, p.X-PlayerHalf, p.X+PlayerHalf),
		clamp(q.pos.Y, p.Y, p.Y+PlayerHeight),
		clamp(q.pos.Z, p.Z-PlayerHalf, p.Z+PlayerHalf),
	}
	d := c.Sub(q.pos)
	off := d.Dot(q.normal)
	if off < -0.1 || off > 0.3 || d.Sub(q.normal.Mul(off)).Len() > paintRadius {
		return false
	}
	// not from behind, through a thin floor or wall
	return p.Add(Vec{0, PlayerHeight / 2, 0}).Sub(q.pos).Dot(q.normal) > 0
}

// poison keeps p poisoned by by for poisonLinger more seconds.
func (s *Server) poison(p, by *Player, now float64) {
	if p == by || !s.canHurt(p, by) {
		return
	}
	if now >= p.fx.poisonTill {
		p.fx.poisonNext = now + poisonEvery
	}
	p.fx.poisonTill = now + poisonLinger
	p.fx.poisonBy = by
}

// stepStatus wears off chills, poisons whoever touches enemy paint and
// deals the poison's damage.
func (s *Server) stepStatus(now float64) {
	for i := len(s.paint) - 1; i >= 0; i-- {
		if q := s.paint[i]; s.players[q.owner.ID] != q.owner {
			s.dropSplat(i) // its owner left
		}
	}
	for _, p := range s.players {
		if !p.Alive {
			continue
		}
		n := 0
		for n < len(p.fx.chills) && now >= p.fx.chills[n] {
			n++
		}
		if n > 0 {
			p.fx.chills = p.fx.chills[n:]
			p.Slow = chillScale(len(p.fx.chills))
		}
		for _, q := range s.paint {
			if s.foes(q.owner, p) && q.touches(p.Pos) {
				s.poison(p, q.owner, now)
				break
			}
		}
		by := p.fx.poisonBy
		if by == nil {
			continue
		}
		if now >= p.fx.poisonTill || s.players[by.ID] != by {
			p.fx.poisonTill, p.fx.poisonBy = 0, nil
			continue
		}
		if now >= p.fx.poisonNext {
			p.fx.poisonNext += poisonEvery
			s.damage(p, by, poisonDamage, WPaint, Vec{})
		}
	}
}

// surface finds the level face a ray from a little behind at along dir
// enters within reach of at: the point and the face's normal.
func (L *Level) surface(at, dir Vec, reach float64) (Vec, Vec, bool) {
	o := at.Sub(dir.Mul(0.1))
	best, n, ok := reach+0.1, Vec{}, false
	for _, b := range L.Boxes {
		t, hit := rayBox(o, dir, b.Min, b.Max)
		if !hit || t >= best || t <= 0 {
			continue
		}
		best, ok = t, true
		p := o.Add(dir.Mul(t))
		// the face is the one p lies on that the ray goes into
		near := math.MaxFloat64
		for _, f := range [6]struct {
			d float64
			n Vec
		}{
			{p.X - b.Min.X, Vec{-1, 0, 0}}, {b.Max.X - p.X, Vec{1, 0, 0}},
			{p.Y - b.Min.Y, Vec{0, -1, 0}}, {b.Max.Y - p.Y, Vec{0, 1, 0}},
			{p.Z - b.Min.Z, Vec{0, 0, -1}}, {b.Max.Z - p.Z, Vec{0, 0, 1}},
		} {
			if d := math.Abs(f.d); f.n.Dot(dir) < 0 && d < near {
				near, n = d, f.n
			}
		}
	}
	return o.Add(dir.Mul(best)), n, ok
}

// ---------- Laser Rifle ----------

// stepCharge charges p's Laser Rifle while fire is held and shoots it when
// fire is let go.
func (s *Server) stepCharge(p *Player, now float64) {
	if s.matchOver || p.paused {
		p.fx.chargeAt = 0
		return
	}
	if p.Fire {
		if p.fx.chargeAt == 0 && now >= p.nextFire {
			p.fx.chargeAt = now
			p.shieldUntil = 0 // no charging up behind spawn protection
		}
		return
	}
	if p.fx.chargeAt == 0 {
		return
	}
	c := p.charge(now)
	p.fx.chargeAt = 0
	w := &Weapons[WLaser]
	p.nextFire = now + w.Refire
	if !s.cfg.Rules.InfiniteAmmo {
		p.Ammo[WLaser]--
	}
	rewind := now
	if p.bot == nil {
		rewind = math.Max(now-0.25, math.Min(now, p.viewTime))
	}
	eye, dir := p.eye(), aimDir(p.Yaw, p.Pitch)
	v, end := s.trace(p, eye, dir, w.Range, rewind)
	s.broadcast(map[string]any{"t": "fx", "k": "shot", "w": WLaser, "o": p.ID, "a": vecJSON(eye),
		"b": [][3]float64{vecJSON(end)}, "c": r2(c)})
	if v != nil {
		s.damage(v, p, laserDamage(c), WLaser, dir.Mul(2+10*c))
	}
}
