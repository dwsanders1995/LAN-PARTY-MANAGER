package arena

import (
	"encoding/json"
	"testing"
	"time"
)

func modeServer(t *testing.T, mode string) *Server {
	t.Helper()
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	cfg.Rules.Map = "foundry"
	cfg.Rules.Mode = mode
	cfg.Rules.SpawnShield = -1
	s := New(cfg)
	return s
}

func TestGunGameLadder(t *testing.T) {
	s := modeServer(t, "gungame")
	a, b := s.addPlayer("A", nil), s.addPlayer("B", nil)
	s.resetMatch()
	if !a.Has[gunLadder[0]] || a.Has[WKnife] {
		t.Fatalf("start loadout %v", a.Has)
	}
	for _, it := range s.items {
		if it.avail && (weaponForItem(it.Kind) >= 0 || weaponForAmmo(it.Kind) >= 0) {
			t.Fatalf("%s is on the map in Gun Game", it.Kind)
		}
	}
	s.damage(b, a, 999, a.W, Vec{})
	if a.Frags != 1 || !a.Has[gunLadder[1]] || a.Has[gunLadder[0]] {
		t.Fatalf("after a kill: frags %d has %v", a.Frags, a.Has)
	}
	s.respawn(b)
	b.Frags = 3
	a.Frags = len(gunLadder) - 1
	s.gunGameLoadout(a)
	if a.W != WKnife {
		t.Fatal("last rung isn't the knife")
	}
	s.damage(b, a, 999, WKnife, Vec{})
	if b.Frags != 2 {
		t.Fatalf("knifed player has %d, want 2", b.Frags)
	}
	if !s.matchOver || s.winner != "A" {
		t.Fatalf("knife kill on the last rung didn't win: %v %q", s.matchOver, s.winner)
	}
}

func TestTeamsNoFriendlyFire(t *testing.T) {
	s := modeServer(t, "tdm")
	a, b, c := s.addPlayer("A", nil), s.addPlayer("B", nil), s.addPlayer("C", nil)
	s.resetMatch()
	if a.team == b.team && b.team == c.team {
		t.Fatal("everyone on one team")
	}
	var mate, foe *Player
	for _, q := range []*Player{b, c} {
		if q.team == a.team {
			mate = q
		} else {
			foe = q
		}
	}
	if mate != nil {
		s.damage(mate, a, 50, WBlaster, Vec{})
		if mate.HP != 100 {
			t.Fatal("friendly fire hurt a teammate")
		}
	}
	s.damage(foe, a, 999, WLance, Vec{})
	if s.teamFrags(a.team) != 1 {
		t.Fatal("team score didn't count the kill")
	}
}

func TestCaptureTheFlag(t *testing.T) {
	s := modeServer(t, "ctf")
	a, b := s.addPlayer("A", nil), s.addPlayer("B", nil)
	s.resetMatch()
	if a.team == b.team || len(s.flags) != 2 {
		t.Fatal("no teams or flags")
	}
	enemy := s.flags[2-a.team]
	own := s.flags[a.team-1]
	a.Pos = enemy.base
	s.stepFlags(s.now())
	if enemy.carrier != a {
		t.Fatal("didn't pick up the enemy flag")
	}
	a.Pos = own.base
	s.stepFlags(s.now())
	if s.caps[a.team] != 1 || enemy.carrier != nil {
		t.Fatalf("no capture: caps %v", s.caps)
	}
	// a carrier who dies drops it
	a.Pos = enemy.base
	s.stepFlags(s.now())
	s.damage(a, b, 999, WLance, Vec{})
	if enemy.carrier != nil || !enemy.dropped {
		t.Fatal("flag not dropped")
	}
}

func TestZombieWaves(t *testing.T) {
	s := modeServer(t, "zombies")
	a := s.addPlayer("A", nil)
	s.resetMatch()
	sim := func(secs float64) {
		for i := 0; i < int(secs*60); i++ {
			s.epoch = s.epoch.Add(-time.Second / 60)
			s.step(1.0 / 60)
		}
	}
	a.HP = 1e9 // survive while we watch
	sim(12)
	if s.wave < 1 {
		t.Fatalf("no wave started (wave %d)", s.wave)
	}
	zs := 0
	for _, p := range s.players {
		if p.zombie {
			zs++
		}
	}
	if zs == 0 {
		t.Fatal("no zombies spawned")
	}
	// kill them all and the next wave comes
	for i := 0; i < 400 && s.wave < 2; i++ {
		for _, p := range s.players {
			if p.zombie && p.Alive {
				s.damage(p, a, 9999, WLance, Vec{})
			}
		}
		sim(0.5)
	}
	if s.wave < 2 {
		t.Fatalf("still wave %d", s.wave)
	}
	if a.Frags == 0 {
		t.Fatal("zombie kills didn't count")
	}
	// everyone down: the zombies win
	a.HP = 1
	for _, p := range s.players {
		if p.zombie {
			s.damage(a, p, 999, -2, Vec{})
			break
		}
	}
	if a.Alive {
		s.damage(a, nil, 999, -1, Vec{})
	}
	if !s.matchOver {
		t.Fatal("match didn't end with everyone down")
	}
}

func TestDroneNuke(t *testing.T) {
	s := modeServer(t, "ffa")
	a, b := s.addPlayer("A", nil), s.addPlayer("B", nil)
	s.resetMatch()
	a.nukes = 1
	s.callNuke(a)
	if len(s.drones) != 1 || a.nukes != 0 {
		t.Fatal("no drone")
	}
	for i := 0; i < 60*4; i++ {
		s.epoch = s.epoch.Add(-time.Second / 60)
		s.stepDrones(s.now(), 1.0/60)
	}
	if b.Alive {
		t.Fatalf("target survived the nuke with %v HP", b.HP)
	}
	if !a.Alive {
		t.Fatal("the nuke hurt its owner")
	}
}

func TestGrenadeAndKnife(t *testing.T) {
	s := modeServer(t, "ffa")
	s.cfg.Rules.GrenadeDamage = 2
	a, b := s.addPlayer("A", nil), s.addPlayer("B", nil)
	s.resetMatch()
	if !a.Has[WKnife] || a.Ammo[WGrenade] != 2 {
		t.Fatal("no knife or grenades at spawn")
	}
	a.Pos, a.Yaw, a.Pitch = Vec{0, 0, -14}, 0, 0
	b.Pos, b.Armor = Vec{0, 0, -15.5}, 0
	a.W = WKnife
	s.fire(a, s.now())
	if b.Alive {
		t.Fatalf("knife left %v HP", b.HP)
	}
	s.respawn(b)
	b.Pos, b.Armor = Vec{0, 0, -24}, 0
	a.W = WGrenade
	s.fire(a, s.now())
	if a.Ammo[WGrenade] != 1 {
		t.Fatal("grenade not used")
	}
	for i := 0; i < 60*3 && len(s.projs) > 0; i++ {
		s.epoch = s.epoch.Add(-time.Second / 60)
		s.stepProjectiles(1.0/60, s.now())
	}
	if len(s.projs) != 0 {
		t.Fatal("grenade never went off")
	}
	if b.HP >= 100 && b.Alive {
		t.Fatal("grenade did no damage")
	}
}

// Every mode runs a while with bots without getting stuck or crashing.
func TestModesWithBots(t *testing.T) {
	for _, mode := range Modes {
		t.Run(mode, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.MinPlayers = 6
			cfg.Rules.Map = "dustworks"
			cfg.Rules.Mode = mode
			s := New(cfg)
			s.rebalanceBots()
			s.resetMatch()
			for i := 0; i < 60*90; i++ {
				s.epoch = s.epoch.Add(-time.Second / 60)
				s.step(1.0 / 60)
			}
			deaths := 0
			for _, p := range s.players {
				deaths += p.Deaths
			}
			t.Logf("%s: %d deaths, wave %d, caps %v, over %v %q", mode, deaths, s.wave, s.caps, s.matchOver, s.winner)
			if deaths == 0 && mode != "zombies" {
				t.Error("no one died")
			}
		})
	}
}

// TestTeamModeColors: in both team modes (Capture the Flag and Team
// Deathmatch) the scoreboard shows each player's team hue, never their own
// color; FFA and Gun Game show players' own colors.
func TestTeamModeColors(t *testing.T) {
	shown := func(s *Server) map[int][2]float64 {
		b, err := json.Marshal(s.scores(s.now())["ps"])
		if err != nil {
			t.Fatal(err)
		}
		var rows []struct {
			I  int
			H  float64
			Tm int
		}
		if err := json.Unmarshal(b, &rows); err != nil {
			t.Fatal(err)
		}
		out := map[int][2]float64{}
		for _, r := range rows {
			out[r.I] = [2]float64{r.H, float64(r.Tm)}
		}
		return out
	}
	for _, mode := range []string{"ctf", "tdm"} {
		t.Run(mode, func(t *testing.T) { testTeamModeColors(t, mode, shown) })
	}
}

func testTeamModeColors(t *testing.T, mode string, shown func(s *Server) map[int][2]float64) {
	s := modeServer(t, mode)
	a := s.addPlayer("A", nil)
	bot := s.addPlayer("Bot", newBot(s.rng))
	b := s.addPlayer("B", nil)
	for _, p := range []*Player{a, bot, b} {
		p.Hue = 0.3 // everyone picked the same green
	}
	s.resetMatch()
	got := shown(s)
	for _, p := range []*Player{a, bot, b} {
		if p.team != TeamRed && p.team != TeamBlue {
			t.Fatalf("%s has no team in %s", p.Name, mode)
		}
		if got[p.ID][0] != teamHues[p.team] || int(got[p.ID][1]) != p.team {
			t.Errorf("%s: %s team %d shown hue %v, want team hue %v", mode, p.Name, p.team, got[p.ID][0], teamHues[p.team])
		}
		if p.Hue != 0.3 {
			t.Errorf("%s changed %s's own color to %v", mode, p.Name, p.Hue)
		}
	}
	if teamHues[TeamRed] != 0 || teamHues[TeamBlue] < 0.55 || teamHues[TeamBlue] > 0.7 {
		t.Errorf("team hues aren't red and blue: %v", teamHues)
	}
	// a player who changes their look mid-match still shows the team color
	s.setLook(a, &Look{H: 0.8, Hat: 3, Model: 1})
	if h := shown(s)[a.ID][0]; h != teamHues[a.team] {
		t.Errorf("%s: look change showed hue %v, want %v", mode, h, teamHues[a.team])
	}
	// back to a non-team mode: everyone's own color shows again
	s.cfg.Rules.Mode = "ffa"
	s.resetMatch()
	got = shown(s)
	for _, p := range []*Player{bot, b} {
		if got[p.ID][0] != 0.3 || got[p.ID][1] != 0 {
			t.Errorf("FFA: %s shown %v, want own color 0.3 and no team", p.Name, got[p.ID])
		}
	}
	if got[a.ID][0] != 0.8 {
		t.Errorf("FFA: A shown %v, want own color 0.8", got[a.ID][0])
	}
	// Gun Game keeps custom colors too
	s.cfg.Rules.Mode = "gungame"
	s.resetMatch()
	if h := shown(s)[b.ID][0]; h != 0.3 {
		t.Errorf("Gun Game: B shown %v, want own color 0.3", h)
	}
}
