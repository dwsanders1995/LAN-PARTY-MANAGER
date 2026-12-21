package arena

import (
	"math"
	"math/rand"
)

// bot is the brain of a computer player: it walks the nav graph toward
// pickups, and shoots at whoever it can see.
type bot struct {
	rng   *rand.Rand
	skill float64 // 0..1

	path     []int
	goal     int
	repathAt float64

	target     int // player id, 0 for none
	seenSince  float64
	lastSeen   float64
	nextLook   float64
	aimErrYaw  float64
	aimErrPit  float64
	grudge     int
	grudgeTill float64

	strafe      float64
	strafeUntil float64
	stuckAt     float64
	stuckPos    Vec
	stuckCount  int
	jump        bool
	flying      bool
}

func newBot(rng *rand.Rand) *bot {
	return &bot{rng: rng, skill: 0.45 + rng.Float64()*0.4}
}

func (b *bot) reset() {
	b.path, b.goal, b.target, b.repathAt = nil, -1, 0, 0
	b.stuckCount = 0
}

func (b *bot) hurtBy(id int) {
	b.grudge = id
	b.grudgeTill = 0 // set on the next think, which knows the time
}

func angleDiff(a, b float64) float64 {
	d := math.Mod(a-b+math.Pi, 2*math.Pi)
	if d < 0 {
		d += 2 * math.Pi
	}
	return d - math.Pi
}

func yawTo(d Vec) float64 { return math.Atan2(-d.X, -d.Z) }

// itemValue is how much a bot wants a pickup right now.
func itemValue(p *Player, kind string) float64 {
	switch kind {
	case "health":
		if p.HP >= 100 {
			return 0
		}
		return (100 - p.HP) / 2
	case "mega":
		if p.HP >= 200 {
			return 0
		}
		return 50 + (100-math.Min(p.HP, 100))/2
	case "armor_heavy":
		return math.Max(0, 60-p.Armor/4)
	case "armor_light":
		return math.Max(0, 35-p.Armor/5)
	case "shard":
		return math.Max(0, 6-p.Armor/40)
	}
	if w := weaponForItem(kind); w >= 0 {
		if !p.Has[w] {
			return [NumWeapons]float64{0, 30, 55, 40, 50, 45, 45}[w]
		}
		if p.Ammo[w] < Weapons[w].Max/2 {
			return 6
		}
		return 0
	}
	if w := weaponForAmmo(kind); w >= 0 && p.Has[w] && p.Ammo[w] < Weapons[w].Max/2 {
		return 8
	}
	return 0
}

func (s *Server) pickGoal(p *Player) int {
	b := p.bot
	bestScore, bestNode := 0.0, -1
	for _, it := range s.items {
		if !it.avail {
			continue
		}
		v := itemValue(p, it.Kind)
		if v <= 0 {
			continue
		}
		score := v / (p.Pos.Dist(it.Pos) + 12)
		if score > bestScore {
			bestScore, bestNode = score, s.nav.nearest(it.Pos)
		}
	}
	if bestNode >= 0 && bestScore > 0.15 {
		return bestNode
	}
	// The arenas are big, so most of the time go looking for the nearest
	// enemy instead of wandering.
	if b.rng.Float64() < 0.7 {
		var near *Player
		for _, q := range s.players {
			if q != p && q.Alive && (near == nil || p.Pos.Dist(q.Pos) < p.Pos.Dist(near.Pos)) {
				near = q
			}
		}
		if near != nil {
			if n := s.nav.nearest(near.Pos); n >= 0 && len(s.nav.Nodes[n].Links) > 0 {
				return n
			}
		}
	}
	for i := 0; i < 10; i++ {
		n := b.rng.Intn(len(s.nav.Nodes))
		if !s.nav.Nodes[n].Pad && len(s.nav.Nodes[n].Links) > 0 {
			return n
		}
	}
	return bestNode
}

func (s *Server) botThink(p *Player, dt, now float64) {
	b := p.bot
	if !p.Alive || s.matchOver {
		p.Fire = false
		if !p.Alive {
			return
		}
	}
	if b.grudge != 0 && b.grudgeTill == 0 {
		b.grudgeTill = now + 3
	}

	// pick who to fight a few times a second
	if now >= b.nextLook {
		b.nextLook = now + 0.2
		eye := p.eye()
		best, bestD := 0, math.MaxFloat64
		for _, q := range s.players {
			if q == p || !q.Alive {
				continue
			}
			d := q.Pos.Dist(p.Pos)
			if d > 90 || !s.level.Visible(eye, q.Pos.Add(Vec{0, 1.2, 0})) {
				continue
			}
			// bots see in front of them much better than behind
			ahead := math.Abs(angleDiff(yawTo(q.Pos.Sub(p.Pos)), p.Yaw)) < 1.4
			if !ahead && d > 10 && q.ID != b.grudge {
				continue
			}
			if q.ID == b.grudge && now < b.grudgeTill {
				d *= 0.3
			}
			if d < bestD {
				best, bestD = q.ID, d
			}
		}
		if best != b.target {
			b.seenSince = now
			b.aimErrYaw = (b.rng.Float64() - 0.5) * (1.1 - b.skill) * 0.8
			b.aimErrPit = (b.rng.Float64() - 0.5) * (1.1 - b.skill) * 0.4
		}
		if best != 0 {
			b.lastSeen = now
		}
		b.target = best
	}
	target := s.players[b.target]
	if target != nil && !target.Alive {
		target, b.target = nil, 0
	}

	// walk the path
	if len(b.path) == 0 || now >= b.repathAt {
		if len(b.path) == 0 || b.goal < 0 {
			b.goal = s.pickGoal(p)
		}
		b.path = s.nav.path(s.nav.nearest(p.Pos), b.goal)
		b.repathAt = now + 4
		if b.path == nil {
			b.goal = -1
			b.repathAt = now + 0.5
		}
	}
	var wish Vec
	moveYaw := p.Yaw
	if p.OnGround {
		b.flying = false
	} else if p.Vel.Y > JumpSpeed+1 {
		b.flying = true // riding a pad: let it carry us
	}
	if len(b.path) > 0 && !b.flying {
		next := s.nav.Nodes[b.path[0]].Pos
		d := next.Sub(p.Pos)
		d.Y = 0
		if d.Len() < 0.7 && math.Abs(next.Y-p.Pos.Y) < 1.5 {
			b.path = b.path[1:]
			if len(b.path) == 0 {
				b.goal = -1
			}
		} else {
			wish = d.Norm()
			moveYaw = yawTo(wish)
		}
	}
	pathWish := wish
	b.jump = false
	if target != nil && p.OnGround {
		if now >= b.strafeUntil {
			b.strafe = float64(b.rng.Intn(3) - 1)
			b.strafeUntil = now + 0.4 + b.rng.Float64()*0.8
		}
		toT := target.Pos.Sub(p.Pos).Norm()
		right := Vec{-toT.Z, 0, toT.X}
		wish = wish.Mul(0.8).Add(right.Mul(b.strafe * 0.9))
		wish.Y = 0
		wish = wish.Norm()
		if b.rng.Float64() < dt*0.6*b.skill {
			b.jump = true
		}
	}

	// get unstuck
	if now >= b.stuckAt {
		if len(b.path) > 0 && p.Pos.Dist(b.stuckPos) < 0.6 {
			b.stuckCount++
			b.jump = true
			if b.stuckCount >= 3 {
				b.goal = s.pickGoal(p)
				b.path = nil
				b.stuckCount = 0
			}
		} else {
			b.stuckCount = 0
		}
		b.stuckPos = p.Pos
		b.stuckAt = now + 1
	}

	// aim and shoot
	p.Fire = false
	if target != nil {
		w := s.botWeapon(p, target)
		p.W = w
		aimAt := target.Pos.Add(Vec{0, 1.1, 0})
		dist := aimAt.Dist(p.eye())
		if sp := Weapons[w].Speed; sp > 0 {
			// lead the target; aim low with rockets for splash
			lead := dist / sp
			y := 1.0
			if w == WHavoc {
				y = 0.3
			}
			aimAt = target.Pos.Add(Vec{target.Vel.X * lead, y, target.Vel.Z * lead})
		}
		d := aimAt.Sub(p.eye())
		wantYaw := yawTo(d) + b.aimErrYaw
		wantPit := math.Atan2(d.Y, math.Hypot(d.X, d.Z)) + b.aimErrPit
		turn := (3 + 9*b.skill) * dt
		p.Yaw += math.Max(-turn, math.Min(turn, angleDiff(wantYaw, p.Yaw)))
		p.Pitch += math.Max(-turn, math.Min(turn, wantPit-p.Pitch))
		b.aimErrYaw *= 1 - dt*(0.8+b.skill*2)
		b.aimErrPit *= 1 - dt*(0.8+b.skill*2)
		errAng := math.Abs(angleDiff(yawTo(d), p.Yaw)) + math.Abs(math.Atan2(d.Y, math.Hypot(d.X, d.Z))-p.Pitch)
		reaction := 0.55 - 0.35*b.skill
		tol := 0.06 + 0.6/math.Max(dist, 1)
		if w == WHavoc || w == WScatter {
			tol *= 2
		}
		if now-b.seenSince > reaction && errAng < tol && dist < Weapons[w].Range {
			p.Fire = !s.matchOver
		}
	} else {
		turn := 6 * dt
		p.Yaw += math.Max(-turn, math.Min(turn, angleDiff(moveYaw, p.Yaw)))
		p.Pitch *= 1 - dt*3
	}

	// don't strafe or hop off a ledge into a long drop or open space
	if p.OnGround && !s.level.safeAhead(p.Pos, wish, b.jump, 3) {
		wish = pathWish
		b.jump = false
		if !s.level.safeAhead(p.Pos, wish, false, 1e6) {
			wish = Vec{}
		}
	}
	// and brake when already sliding toward open space
	if flat := (Vec{p.Vel.X, 0, p.Vel.Z}); p.OnGround && flat.Len() > 1 {
		if v := flat.Norm(); !s.level.safeAhead(p.Pos, v, false, 1e6) && wish.Dot(v) >= 0 {
			wish = v.Mul(-1)
			b.jump = false
		}
	}

	body := &p.Body
	s.level.Walk(body, wish, b.jump, dt)
}

// botWeapon picks a weapon for the distance to the target.
func (s *Server) botWeapon(p *Player, t *Player) int {
	d := p.Pos.Dist(t.Pos)
	score := func(w int) float64 {
		if !p.Has[w] || p.Ammo[w] <= 0 {
			return -1
		}
		switch w {
		case WLance:
			return 40 + math.Min(d, 40)
		case WLongshot:
			if d < 12 {
				return 15
			}
			return 38 + math.Min(d, 45)
		case WHavoc:
			if d < 3 {
				return 10
			}
			return 70 - math.Abs(d-12)
		case WArc:
			if d > 20 {
				return 5
			}
			return 60
		case WIon:
			if d < 16 {
				return 62
			}
			return 35 - d/4
		case WScatter:
			if d < 8 {
				return 75
			}
			return 30 - d
		}
		return 20
	}
	best, bs := WBlaster, -2.0
	for w := 0; w < NumWeapons; w++ {
		if sc := score(w); sc > bs {
			best, bs = w, sc
		}
	}
	return best
}
