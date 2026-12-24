package arena

import (
	"fmt"
	"math"
	"sort"
)

// Modes are the game modes the host can pick in the Esc menu.
var Modes = []string{"ffa", "gungame", "tdm", "ctf", "zombies"}

// Teams in team deathmatch and capture the flag.
const (
	TeamRed  = 1
	TeamBlue = 2
)

var teamNames = [3]string{"", "Red", "Blue"}
var teamHues = [3]float64{0, 0.0, 0.6}

// displayHue is the color hue other players see for p: the player's own
// color, except in team modes, where everyone on a team wears the team
// color (Red or Blue). The player's own Hue is never changed, so their
// chosen color comes back when the mode isn't a team mode.
func (s *Server) displayHue(p *Player) float64 {
	if p.team != 0 && p.team < len(teamHues) {
		return teamHues[p.team]
	}
	return p.Hue
}

// gunLadder is the weapon order in Gun Game: a kill moves the killer up one
// rung, and a kill with the last one (the knife) wins.
var gunLadder = []int{WBlaster, WSMG, WScatter, WIon, WBazooka, WHavoc, WArc, WPaint, WIce,
	WLance, WLongshot, WLaser, WBow, WGrenade, WKnife}

// Mode settings.
const (
	ctfCaptures    = 3    // captures to win capture the flag
	flagReturn     = 20.0 // seconds a dropped flag waits before it goes home
	zombieMaxAlive = 20
	nukeRadius     = 14.0
	nukeDamage     = 260.0
	nukeDelay      = 3.0
)

// flag is a capture the flag flag.
type flag struct {
	team     int
	base     Vec
	pos      Vec
	carrier  *Player
	dropped  bool
	returnAt float64
}

// drone is a Drone Nuke flying to its target.
type drone struct {
	id     int
	owner  *Player
	target *Player
	pos    Vec
	aim    Vec // where it blows up if the target is gone
	at     float64
}

func (s *Server) mode() string     { return s.cfg.Rules.Mode }
func (s *Server) teamMode() bool   { return s.mode() == "tdm" || s.mode() == "ctf" }
func (s *Server) zombieMode() bool { return s.mode() == "zombies" }

// foes reports whether a and b fight each other.
func (s *Server) foes(a, b *Player) bool {
	if a == nil || b == nil || a == b {
		return false
	}
	if s.zombieMode() {
		return a.zombie != b.zombie
	}
	if s.teamMode() && a.team != 0 && a.team == b.team {
		return false
	}
	return true
}

// setupMode gets the players ready for the current mode at the start of a
// match: teams, flags, zombie waves and Gun Game loadouts.
func (s *Server) setupMode() {
	// zombies only live in zombies mode, and only for one match
	for id, p := range s.players {
		if p.zombie {
			delete(s.players, id)
		}
	}
	s.drones = nil
	s.flags = nil
	s.caps = [3]int{}
	s.wave, s.waveLeft, s.waveAt, s.nextZombie = 0, 0, s.now()+5, 0
	if s.teamMode() {
		s.assignTeams()
	} else {
		for _, p := range s.players {
			p.team = 0
		}
	}
	s.findBases()
	if s.mode() == "ctf" {
		for t := TeamRed; t <= TeamBlue; t++ {
			s.flags = append(s.flags, &flag{team: t, base: s.bases[t], pos: s.bases[t]})
		}
	}
	s.scoreDirty = true
}

// assignTeams splits the players into two even teams, people first so they
// spread out, then bots.
func (s *Server) assignTeams() {
	var ps []*Player
	for _, p := range s.players {
		if !p.zombie {
			ps = append(ps, p)
		}
	}
	sort.Slice(ps, func(i, j int) bool {
		if (ps[i].bot == nil) != (ps[j].bot == nil) {
			return ps[i].bot == nil
		}
		return ps[i].ID < ps[j].ID
	})
	for i, p := range ps {
		p.team = TeamRed + i%2
	}
}

// joinTeam puts a player who joins mid-match on the smaller team.
func (s *Server) joinTeam(p *Player) {
	if !s.teamMode() {
		p.team = 0
		return
	}
	var n [3]int
	for _, q := range s.players {
		if q != p && q.team != 0 {
			n[q.team]++
		}
	}
	p.team = TeamRed
	if n[TeamBlue] < n[TeamRed] {
		p.team = TeamBlue
	}
}

// findBases picks the two spawn points farthest apart as the team bases.
func (s *Server) findBases() {
	sp := s.level.Spawns
	best := -1.0
	for i := range sp {
		for j := i + 1; j < len(sp); j++ {
			if d := sp[i].Pos.FlatDist(sp[j].Pos); d > best {
				best = d
				s.bases[TeamRed], s.bases[TeamBlue] = sp[i].Pos, sp[j].Pos
			}
		}
	}
}

// teamSpawns keeps the spawn points on p's half of the arena.
func (s *Server) teamSpawns(p *Player, all []Spawn) []Spawn {
	if p.team == 0 || p.zombie {
		return all
	}
	own, other := s.bases[p.team], s.bases[3-p.team]
	var out []Spawn
	for _, sp := range all {
		if sp.Pos.FlatDist(own) <= sp.Pos.FlatDist(other) {
			out = append(out, sp)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// gunGameLoadout gives p only the weapon of its Gun Game rung.
func (s *Server) gunGameLoadout(p *Player) {
	rung := gunLadder[min(max(p.Frags, 0), len(gunLadder)-1)]
	p.Has = [NumWeapons]bool{}
	p.Ammo = [NumWeapons]int{}
	p.Has[rung] = true
	p.Ammo[rung] = 999
	p.W = rung
	if p.c != nil {
		s.sendTo(p.c, map[string]any{"t": "wsel", "w": rung})
	}
}

// scoreKill updates the score for p's death, killed by attacker (nil or p
// for a suicide), and checks whether the match is won.
func (s *Server) scoreKill(p, attacker *Player, weapon int) {
	suicide := attacker == nil || attacker == p
	switch s.mode() {
	case "gungame":
		if suicide {
			return
		}
		if weapon == WKnife && p.Frags > 0 {
			p.Frags-- // knifed: down a rung
			if p.c != nil {
				s.sendTo(p.c, map[string]any{"t": "note", "text": "Knifed! You dropped a weapon."})
			}
		}
		attacker.Frags++
		if attacker.Frags >= len(gunLadder) {
			s.endMatch()
			return
		}
		if attacker.Frags == len(gunLadder)-1 {
			s.broadcast(map[string]any{"t": "final", "p": attacker.ID})
		}
		if attacker.Alive {
			s.gunGameLoadout(attacker)
		}
		return
	case "zombies":
		if p.zombie && !suicide && !attacker.zombie {
			attacker.Frags++
		}
		if !p.zombie {
			s.checkZombiesWon()
		}
		return
	}
	if suicide {
		p.Frags--
		return
	}
	attacker.Frags++
	switch s.mode() {
	case "tdm":
		if s.teamFrags(attacker.team) >= s.cfg.FragLimit*2 {
			s.endMatch()
		}
	case "ctf":
	default:
		if attacker.Frags >= s.cfg.FragLimit {
			s.endMatch()
		}
	}
}

func (s *Server) teamFrags(t int) int {
	n := 0
	for _, p := range s.players {
		if p.team == t {
			n += p.Frags
		}
	}
	return n
}

// fragLimit is the score that wins, for the scoreboard.
func (s *Server) fragLimit() int {
	switch s.mode() {
	case "gungame":
		return len(gunLadder)
	case "tdm":
		return s.cfg.FragLimit * 2
	case "ctf":
		return ctfCaptures
	case "zombies":
		return 0
	}
	return s.cfg.FragLimit
}

// winnerName works out who won a match that is ending now. human says
// whether it was one person (for the lobby's scoreboard).
func (s *Server) winnerName() (string, bool) {
	switch s.mode() {
	case "tdm", "ctf":
		a, b := s.teamFrags(TeamRed), s.teamFrags(TeamBlue)
		if s.mode() == "ctf" {
			a, b = s.caps[TeamRed], s.caps[TeamBlue]
		}
		switch {
		case a > b:
			return "Red team", false
		case b > a:
			return "Blue team", false
		}
		return "Nobody (a draw)", false
	case "zombies":
		return fmt.Sprintf("The zombies (wave %d)", s.wave), false
	}
	var best *Player
	for _, p := range s.players {
		if p.zombie {
			continue
		}
		if best == nil || p.Frags > best.Frags || (p.Frags == best.Frags && p.Deaths < best.Deaths) {
			best = p
		}
	}
	if best == nil {
		return "", false
	}
	return best.Name, best.bot == nil
}

// stepMode runs the mode's own rules each tick.
func (s *Server) stepMode(now, dt float64) {
	s.stepDrones(now, dt)
	if s.matchOver {
		return
	}
	switch s.mode() {
	case "ctf":
		s.stepFlags(now)
	case "zombies":
		s.stepZombies(now)
	}
}

// ---------- capture the flag ----------

func (s *Server) stepFlags(now float64) {
	for _, f := range s.flags {
		if f.carrier != nil {
			if !f.carrier.Alive || s.players[f.carrier.ID] != f.carrier {
				s.dropFlag(f.carrier)
			} else {
				f.pos = f.carrier.Pos
			}
		}
		if f.dropped && now >= f.returnAt {
			s.returnFlag(f, "")
		}
	}
	for _, p := range s.players {
		if !p.Alive || p.team == 0 {
			continue
		}
		for _, f := range s.flags {
			if f.carrier != nil || p.Pos.FlatDist(f.pos) > 1.6 || math.Abs(p.Pos.Y-f.pos.Y) > 2 {
				continue
			}
			if f.team != p.team {
				f.carrier, f.dropped = p, false
				s.scoreDirty = true
				s.broadcastChat("", fmt.Sprintf("%s took the %s flag!", p.Name, teamNames[f.team]))
				s.broadcast(map[string]any{"t": "flag", "k": "take", "team": f.team})
			} else if f.dropped {
				s.returnFlag(f, p.Name)
			}
		}
		// capture: bring the enemy flag to your own flag while it's home
		own := s.flags[p.team-1]
		enemy := s.flags[2-p.team]
		if enemy.carrier == p && own.carrier == nil && !own.dropped &&
			p.Pos.FlatDist(own.base) < 2.2 && math.Abs(p.Pos.Y-own.base.Y) < 2 {
			s.caps[p.team]++
			p.Frags += 3
			s.returnFlag(enemy, "")
			s.scoreDirty = true
			s.broadcastChat("", fmt.Sprintf("%s captured the %s flag! %s %d, %s %d", p.Name, teamNames[enemy.team],
				teamNames[TeamRed], s.caps[TeamRed], teamNames[TeamBlue], s.caps[TeamBlue]))
			s.broadcast(map[string]any{"t": "flag", "k": "cap", "team": p.team})
			if s.caps[p.team] >= ctfCaptures {
				s.endMatch()
				return
			}
		}
	}
}

// dropFlag drops any flag p carries where p is.
func (s *Server) dropFlag(p *Player) {
	for _, f := range s.flags {
		if f.carrier == p {
			f.carrier, f.dropped = nil, true
			f.pos = p.Pos
			f.returnAt = s.now() + flagReturn
			s.scoreDirty = true
			s.broadcastChat("", fmt.Sprintf("%s dropped the %s flag", p.Name, teamNames[f.team]))
		}
	}
}

// returnFlag sends a flag home; by names who returned it, if anyone.
func (s *Server) returnFlag(f *flag, by string) {
	f.carrier, f.dropped, f.pos = nil, false, f.base
	s.scoreDirty = true
	if by != "" {
		s.broadcastChat("", fmt.Sprintf("%s returned the %s flag", by, teamNames[f.team]))
	} else if f.team != 0 {
		s.broadcast(map[string]any{"t": "flag", "k": "home", "team": f.team})
	}
}

// ---------- zombies ----------

func (s *Server) stepZombies(now float64) {
	alive := 0
	for _, p := range s.players {
		if p.zombie && p.Alive {
			alive++
		}
	}
	// clear away dead zombies after a moment
	for id, p := range s.players {
		if p.zombie && !p.Alive && now > p.diedAt+1.5 {
			delete(s.players, id)
			s.scoreDirty = true
		}
	}
	if s.waveLeft == 0 && alive == 0 && now >= s.waveAt {
		if s.wave > 0 && s.waveAt < now-0.5 {
			// a wave was just cleared: short break, then the next one
			s.waveAt = now + 6
			s.wave = -s.wave
			s.broadcastChat("", fmt.Sprintf("Wave %d cleared! The next wave comes in 6 seconds.", -s.wave))
			s.scoreDirty = true
			return
		}
		if s.wave < 0 {
			s.wave = -s.wave
		}
		s.wave++
		s.waveLeft = 4 + s.wave*3
		s.scoreDirty = true
		s.broadcastChat("", fmt.Sprintf("Wave %d: %d zombies!", s.wave, s.waveLeft))
		s.broadcast(map[string]any{"t": "wave", "n": s.wave})
		for _, p := range s.players {
			if !p.zombie && !p.Alive {
				s.respawn(p)
			}
		}
	}
	if s.wave > 0 && s.waveLeft > 0 && alive < zombieMaxAlive && now >= s.nextZombie {
		s.nextZombie = now + 0.7
		s.waveLeft--
		s.spawnZombie()
	}
}

func (s *Server) spawnZombie() {
	z := s.addPlayer("Zombie", newBot(s.rng))
	z.zombie = true
	z.Hue = 0.28
	z.Hat = 0
	z.Model = s.rng.Intn(3)
	// spawn away from the living
	type cand struct {
		sp Spawn
		d  float64
	}
	var cs []cand
	for _, sp := range s.level.Spawns {
		d := 1000.0
		for _, q := range s.players {
			if !q.zombie && q.Alive {
				d = math.Min(d, q.Pos.Dist(sp.Pos))
			}
		}
		cs = append(cs, cand{sp, s.level.spawnScore(d)})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].d > cs[j].d })
	pick := cs[s.rng.Intn(min(4, len(cs)))].sp
	z.Pos, z.Vel, z.OnGround, z.Yaw = pick.Pos, Vec{}, true, pick.Yaw
	z.HP = 60 + 12*float64(s.wave)
	z.Armor = 0
	z.Has, z.Ammo = [NumWeapons]bool{}, [NumWeapons]int{}
	z.Alive = true
	z.spawnSeq++
	z.bot.reset()
	s.broadcast(map[string]any{"t": "fx", "k": "spawn", "a": vecJSON(z.Pos)})
}

// checkZombiesWon ends the match when every survivor is down.
func (s *Server) checkZombiesWon() {
	any := false
	for _, p := range s.players {
		if !p.zombie {
			any = true
			if p.Alive {
				return
			}
		}
	}
	if any {
		s.endMatch()
	}
}

// zombieBite lets a zombie claw a survivor right next to it.
func (s *Server) zombieBite(z *Player, now float64) {
	if now < z.nextFire {
		return
	}
	for _, p := range s.players {
		if p.zombie || !p.Alive {
			continue
		}
		if z.Pos.FlatDist(p.Pos) < 1.5 && math.Abs(z.Pos.Y-p.Pos.Y) < 1.5 {
			z.nextFire = now + 0.9
			s.damage(p, z, 15+2*float64(max(s.wave, 1)), -2, p.Pos.Sub(z.Pos).Norm().Mul(3))
			return
		}
	}
}

// ---------- Drone Nuke ----------

// callNuke sends p's Drone Nuke at the enemy nearest p's crosshair.
func (s *Server) callNuke(p *Player) {
	if p.nukes <= 0 || !p.Alive || s.matchOver || p.paused {
		return
	}
	aim := aimDir(p.Yaw, p.Pitch)
	var best *Player
	bestScore := math.MaxFloat64
	for _, q := range s.players {
		if !q.Alive || !s.foes(p, q) {
			continue
		}
		d := q.Pos.Add(Vec{0, 1, 0}).Sub(p.eye())
		dist := d.Len()
		ang := math.Acos(math.Max(-1, math.Min(1, d.Mul(1/math.Max(dist, 0.01)).Dot(aim))))
		score := ang*100 + dist*0.05
		if score < bestScore {
			best, bestScore = q, score
		}
	}
	if best == nil {
		return
	}
	p.nukes--
	s.nextDrone++
	now := s.now()
	s.drones = append(s.drones, &drone{id: s.nextDrone, owner: p, target: best,
		pos: p.Pos.Add(Vec{0, 18, 0}), aim: best.Pos, at: now + nukeDelay})
	s.broadcastChat("", fmt.Sprintf("%s sent a Drone Nuke after %s!", p.Name, best.Name))
	if best.c != nil {
		s.sendTo(best.c, map[string]any{"t": "note", "text": "A Drone Nuke is coming for you. Run!"})
	}
	s.broadcast(map[string]any{"t": "fx", "k": "mark", "a": vecJSON(best.Pos), "d": nukeDelay, "big": true})
}

func (s *Server) stepDrones(now, dt float64) {
	keep := s.drones[:0]
	for _, d := range s.drones {
		if d.target != nil && d.target.Alive {
			d.aim = d.target.Pos
		}
		left := d.at - now
		if left > 0 {
			// fly toward a point above the target, dropping onto it at the end
			goal := d.aim.Add(Vec{0, math.Max(0, left*5), 0})
			k := math.Min(1, dt*3/math.Max(left, 0.1)+dt*2)
			d.pos = d.pos.Add(goal.Sub(d.pos).Mul(k))
			keep = append(keep, d)
			continue
		}
		s.detonate(d)
	}
	s.drones = keep
}

func (s *Server) detonate(d *drone) {
	at := d.aim.Add(Vec{0, 0.5, 0})
	s.broadcast(map[string]any{"t": "fx", "k": "boom", "w": WNuke, "a": vecJSON(at)})
	for _, p := range s.players {
		if !p.Alive || !s.foes(d.owner, p) {
			continue
		}
		center := p.Pos.Add(Vec{0, PlayerHeight / 2, 0})
		dist := center.Dist(at)
		if dist > nukeRadius {
			continue
		}
		push := center.Sub(at)
		if push.Len() < 0.01 {
			push = Vec{0, 1, 0}
		}
		s.damage(p, d.owner, nukeDamage*(1-dist/nukeRadius*0.7), WNuke, push.Norm().Mul(12).Add(Vec{0, 5, 0}))
	}
}

// modeScores adds the mode's numbers to a score message.
func (s *Server) modeScores(m map[string]any) {
	m["mode"] = s.mode()
	switch s.mode() {
	case "tdm":
		m["teams"] = []int{s.teamFrags(TeamRed), s.teamFrags(TeamBlue)}
	case "ctf":
		m["teams"] = []int{s.caps[TeamRed], s.caps[TeamBlue]}
	case "zombies":
		alive := 0
		for _, p := range s.players {
			if p.zombie && p.Alive {
				alive++
			}
		}
		w := s.wave
		if w < 0 {
			w = -w
		}
		m["wave"] = w
		m["zl"] = alive + s.waveLeft
	}
}

// modeSnapshot adds flags and drones to a snapshot.
func (s *Server) modeSnapshot(m map[string]any) {
	if len(s.flags) > 0 {
		type fl struct {
			T int        `json:"t"`
			P [3]float64 `json:"p"`
			C int        `json:"c"`
			B [3]float64 `json:"b"`
		}
		out := make([]fl, 0, 2)
		for _, f := range s.flags {
			c := 0
			if f.carrier != nil {
				c = f.carrier.ID
			}
			out = append(out, fl{f.team, vecJSON(f.pos), c, vecJSON(f.base)})
		}
		m["fl"] = out
	}
	if len(s.drones) > 0 {
		type dr struct {
			I int        `json:"i"`
			P [3]float64 `json:"p"`
		}
		out := make([]dr, 0, len(s.drones))
		for _, d := range s.drones {
			out = append(out, dr{d.id, vecJSON(d.pos)})
		}
		m["dr"] = out
	}
}
