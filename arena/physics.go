package arena

import "math"

// Movement constants. web/game.js gets these from the server's welcome
// message, so players and bots move by the same rules.
const (
	Gravity      = 20.0
	JumpSpeed    = 7.2
	RunSpeed     = 8.5
	GroundAccel  = 10.0
	AirAccel     = 1.4
	AirSpeedCap  = 1.2 // air wish speed cap: small, which is what makes strafe-jumping work
	Friction     = 6.0
	StopSpeed    = 2.5
	StepHeight   = 0.55
	PlayerHalf   = 0.4 // half the player's width
	PlayerHeight = 1.8
	EyeHeight    = 1.6
	collideEps   = 1e-4
)

// Physics is sent to the client so its movement matches the server's.
func Physics() map[string]float64 {
	return map[string]float64{
		"gravity": Gravity, "jump": JumpSpeed, "run": RunSpeed, "accel": GroundAccel,
		"airAccel": AirAccel, "airCap": AirSpeedCap, "friction": Friction, "stop": StopSpeed,
		"step": StepHeight, "half": PlayerHalf, "height": PlayerHeight, "eye": EyeHeight,
	}
}

// overlaps reports the boxes a player standing at p would intersect.
func (L *Level) overlaps(p Vec, fn func(b *Box)) {
	minX, maxX := p.X-PlayerHalf, p.X+PlayerHalf
	minZ, maxZ := p.Z-PlayerHalf, p.Z+PlayerHalf
	minY, maxY := p.Y, p.Y+PlayerHeight
	for i := range L.Boxes {
		b := &L.Boxes[i]
		if minX < b.Max.X-collideEps && maxX > b.Min.X+collideEps &&
			minY < b.Max.Y-collideEps && maxY > b.Min.Y+collideEps &&
			minZ < b.Max.Z-collideEps && maxZ > b.Min.Z+collideEps {
			fn(b)
		}
	}
}

func (L *Level) blocked(p Vec) bool {
	hit := false
	L.overlaps(p, func(*Box) { hit = true })
	return hit
}

// Body is anything that moves like a player.
type Body struct {
	Pos, Vel Vec
	OnGround bool
	// Slow scales how fast the body moves (the Ice Gun). 0 means normal.
	Slow    float64
	padding bool // thrown by a launch pad and not down yet
}

// chillDrag is how quickly a chilled body in the air loses speed above its
// slowed running speed, so hopping doesn't dodge the slowness.
const chillDrag = 4.0

// speedScale is Slow as a multiplier.
func (b *Body) speedScale() float64 {
	if b.Slow <= 0 {
		return 1
	}
	return b.Slow
}

// moveAxis moves along x (axis 0) or z (axis 2), stepping up low ledges.
func (L *Level) moveAxis(b *Body, axis int, d float64) {
	n := b.Pos
	if axis == 0 {
		n.X += d
	} else {
		n.Z += d
	}
	if !L.blocked(n) {
		b.Pos = n
		return
	}
	if b.OnGround {
		top := -math.MaxFloat64
		L.overlaps(n, func(bx *Box) { top = math.Max(top, bx.Max.Y) })
		if top-b.Pos.Y <= StepHeight {
			s := n
			s.Y = top
			if !L.blocked(s) {
				b.Pos = s
				return
			}
		}
	}
	if axis == 0 {
		b.Vel.X = 0
	} else {
		b.Vel.Z = 0
	}
}

// gravity is the host's gravity setting as a multiple of normal.
func (L *Level) gravity() float64 {
	if L.GravityScale <= 0 {
		return 1
	}
	return L.GravityScale
}

// Move advances a body by dt under gravity, colliding with the level.
func (L *Level) Move(b *Body, dt float64) {
	b.Vel.Y -= Gravity * L.gravity() * dt
	speed := b.Vel.Len()
	steps := int(math.Ceil(speed * dt / 0.25))
	if steps < 1 {
		steps = 1
	}
	h := dt / float64(steps)
	for i := 0; i < steps; i++ {
		L.moveAxis(b, 0, b.Vel.X*h)
		L.moveAxis(b, 2, b.Vel.Z*h)
		if b.Vel.Y == 0 {
			continue // just landed this step
		}
		n := b.Pos
		n.Y += b.Vel.Y * h
		if !L.blocked(n) {
			b.Pos = n
			b.OnGround = false
			continue
		}
		if b.Vel.Y < 0 {
			top := -math.MaxFloat64
			L.overlaps(n, func(bx *Box) { top = math.Max(top, bx.Max.Y) })
			b.Pos.Y = top
			b.OnGround = true
		} else {
			bottom := math.MaxFloat64
			L.overlaps(n, func(bx *Box) { bottom = math.Min(bottom, bx.Min.Y) })
			b.Pos.Y = bottom - PlayerHeight
		}
		b.Vel.Y = 0
	}
}

// Accelerate is Quake-style acceleration toward wishDir: it only adds speed
// up to wishSpeed along wishDir, so turning while airborne gains speed.
func Accelerate(v *Vec, wishDir Vec, wishSpeed, accel, dt float64) {
	cur := v.X*wishDir.X + v.Z*wishDir.Z
	add := wishSpeed - cur
	if add <= 0 {
		return
	}
	a := accel * dt * wishSpeed
	if a > add {
		a = add
	}
	v.X += a * wishDir.X
	v.Z += a * wishDir.Z
}

// ApplyFriction slows a body on the ground.
func ApplyFriction(v *Vec, dt float64) {
	speed := math.Hypot(v.X, v.Z)
	if speed < 0.01 {
		v.X, v.Z = 0, 0
		return
	}
	control := math.Max(speed, StopSpeed)
	ns := math.Max(0, speed-control*Friction*dt)
	v.X *= ns / speed
	v.Z *= ns / speed
}

// Walk runs one movement step for a body steered by wishDir (flat, unit or
// zero), jumping when jump is held on the ground.
func (L *Level) Walk(b *Body, wishDir Vec, jump bool, dt float64) {
	run := RunSpeed * b.speedScale()
	if b.OnGround {
		b.padding = false
		if jump {
			b.Vel.Y = JumpSpeed
			b.OnGround = false
			Accelerate(&b.Vel, wishDir, math.Min(run, AirSpeedCap), AirAccel, dt)
		} else {
			ApplyFriction(&b.Vel, dt)
			Accelerate(&b.Vel, wishDir, run, GroundAccel, dt)
		}
	} else {
		Accelerate(&b.Vel, wishDir, AirSpeedCap, AirAccel*run/AirSpeedCap, dt)
	}
	if run < RunSpeed && !b.OnGround && !b.padding {
		if flat := math.Hypot(b.Vel.X, b.Vel.Z); flat > run {
			k := math.Max(run/flat, 1-chillDrag*dt)
			b.Vel.X *= k
			b.Vel.Z *= k
		}
	}
	L.Move(b, dt)
	if b.OnGround {
		for _, p := range L.Pads {
			if math.Abs(b.Pos.Y-p.Pos.Y) < 0.3 && b.Pos.FlatDist(p.Pos) < p.Radius {
				b.Vel = p.Vel.Mul(math.Sqrt(L.gravity()))
				b.OnGround = false
				b.padding = true
				b.Pos.Y += 0.05
			}
		}
	}
}

// Ray casts from o along unit dir d up to maxT and returns the distance to
// the first box hit (maxT when nothing is hit).
func (L *Level) Ray(o, d Vec, maxT float64) float64 {
	best := maxT
	for i := range L.Boxes {
		if t, ok := rayBox(o, d, L.Boxes[i].Min, L.Boxes[i].Max); ok && t < best {
			best = t
		}
	}
	return best
}

// rayBox is the slab test. It returns the entry distance (0 if o is inside).
func rayBox(o, d, mn, mx Vec) (float64, bool) {
	tmin, tmax := 0.0, math.MaxFloat64
	for _, ax := range [3][4]float64{{o.X, d.X, mn.X, mx.X}, {o.Y, d.Y, mn.Y, mx.Y}, {o.Z, d.Z, mn.Z, mx.Z}} {
		if math.Abs(ax[1]) < 1e-12 {
			if ax[0] < ax[2] || ax[0] > ax[3] {
				return 0, false
			}
			continue
		}
		t1 := (ax[2] - ax[0]) / ax[1]
		t2 := (ax[3] - ax[0]) / ax[1]
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tmin = math.Max(tmin, t1)
		tmax = math.Min(tmax, t2)
		if tmin > tmax {
			return 0, false
		}
	}
	return tmin, true
}

// Visible reports whether nothing solid lies between a and b.
func (L *Level) Visible(a, b Vec) bool {
	d := b.Sub(a)
	dist := d.Len()
	if dist < 1e-6 {
		return true
	}
	return L.Ray(a, d.Mul(1/dist), dist) >= dist-1e-3
}

// supportBelow returns the height of the highest surface under (x, z)
// no higher than y+StepHeight, or -1e9 if there is none.
func (L *Level) supportBelow(x, z, y float64) float64 {
	best := -1e9
	for i := range L.Boxes {
		b := &L.Boxes[i]
		if x >= b.Min.X && x <= b.Max.X && z >= b.Min.Z && z <= b.Max.Z &&
			b.Max.Y <= y+StepHeight+1e-6 && b.Max.Y > best {
			best = b.Max.Y
		}
	}
	return best
}

// safeAhead reports whether moving along dir (flat) from pos keeps solid
// ground no more than maxDrop below: checked a step or two ahead, and
// farther when jumping.
func (L *Level) safeAhead(pos, dir Vec, jump bool, maxDrop float64) bool {
	if dir.X == 0 && dir.Z == 0 {
		return true
	}
	dists := []float64{0.8, 1.6, 2.4}
	if jump {
		dists = append(dists, 3.2, 4.5, 6, 7.5)
	}
	for _, d := range dists {
		x, z := pos.X+dir.X*d, pos.Z+dir.Z*d
		if pos.Y-L.supportBelow(x, z, pos.Y) > maxDrop {
			return false
		}
	}
	return true
}
