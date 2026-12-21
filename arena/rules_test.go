package arena

import (
	"math"
	"testing"
)

func TestRulesApplyToEveryone(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	s := New(cfg)
	s.Start()
	defer s.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetMatch() // skip the vote screen
	p := s.addPlayer("Dalton", nil)
	s.setRules(Rules{StartWeapons: "all", Off: []string{"lance", "blaster", "bogus"}, Damage: 2, InfiniteAmmo: true,
		RespawnDelay: 5, StartHealth: 150, StartArmor: 50, HealthPickups: false, ArmorPickups: true})
	r := s.cfg.Rules
	if len(r.Off) != 1 || r.Off[0] != "lance" {
		t.Fatalf("off = %v (the blaster can't be turned off)", r.Off)
	}
	s.respawn(p)
	if p.HP != 150 || p.Armor != 50 {
		t.Fatalf("hp %v armor %v", p.HP, p.Armor)
	}
	if !p.Has[WHavoc] || !p.Has[WArc] || p.Has[WLance] {
		t.Fatalf("weapons %v", p.Has)
	}
	for _, it := range s.items {
		if (it.Kind == "health" || it.Kind == "mega" || it.Kind == "lance" || it.Kind == "ammo_havoc") && it.avail {
			t.Fatalf("%s is still in the arena", it.Kind)
		}
	}
	ammo := p.Ammo[WBlaster]
	p.W, p.Fire = WBlaster, true
	s.fire(p, s.now())
	if p.Ammo[WBlaster] != ammo {
		t.Fatal("infinite ammo still used ammo")
	}
	q := s.addPlayer("Brody", nil)
	s.respawn(q)
	q.Armor = 0
	q.shieldUntil = 0 // past spawn protection
	s.damage(q, p, 10, WBlaster, Vec{})
	if q.HP != 130 {
		t.Fatalf("double damage: hp = %v, want 130", q.HP)
	}
}

func TestMatchWinReported(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinPlayers, cfg.FragLimit = 0, 1
	s := New(cfg)
	got := make(chan string, 1)
	s.OnMatchEnd = func(w string, human bool) {
		if human {
			got <- w
		}
	}
	s.Start()
	defer s.Stop()
	s.mu.Lock()
	s.resetMatch() // skip the vote screen
	a, b := s.addPlayer("Dalton", nil), s.addPlayer("Brody", nil)
	s.respawn(a)
	s.respawn(b)
	b.shieldUntil = 0
	s.damage(b, a, 999, WLance, Vec{})
	s.mu.Unlock()
	if w := <-got; w != "Dalton" {
		t.Fatalf("winner %q", w)
	}
}

func TestMovementRules(t *testing.T) {
	r := Rules{RunSpeed: 9, Gravity: -1, DoubleJump: true}.clean()
	if r.RunSpeed != 2.5 || r.Gravity != 1 || !r.DoubleJump {
		t.Fatalf("clean: %+v", r)
	}
	d := DefaultRules()
	if d.RunSpeed != 1.4 || d.Gravity != 1 || d.DoubleJump {
		t.Fatalf("defaults: %+v", d)
	}

	// gravity is shared by everyone, bots included, through the level
	s := New(DefaultConfig())
	fall := func() float64 {
		b := &Body{Pos: Vec{0, 30, 0}}
		for i := 0; i < 30; i++ {
			s.level.Move(b, 1.0/60)
		}
		return 30 - b.Pos.Y
	}
	normal := fall()
	s.mu.Lock()
	r = s.cfg.Rules
	r.Gravity = 0.5
	s.setRules(r)
	s.mu.Unlock()
	if low := fall(); math.Abs(low-normal/2) > 0.05 {
		t.Fatalf("low gravity fell %.2f, normal %.2f", low, normal)
	}
}

func TestIonRepeaterHits(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	cfg.Rules.Map = "foundry"
	s := New(cfg)
	a := s.addPlayer("A", nil)
	b := s.addPlayer("B", nil)
	s.respawn(a)
	s.respawn(b)
	b.shieldUntil = 0
	a.Pos, a.Yaw, a.Pitch = Vec{0, 0, -14}, 0, 0 // facing -Z
	b.Pos = Vec{0, 0, -20}
	a.Has[WIon], a.Ammo[WIon], a.W = true, 10, WIon
	s.fire(a, s.now())
	if len(s.projs) != 1 || s.projs[0].w != WIon {
		t.Fatalf("projectiles %v", s.projs)
	}
	for i := 0; i < 60 && len(s.projs) > 0; i++ {
		s.stepProjectiles(1.0/60, s.now())
	}
	if b.HP != 100-Weapons[WIon].Damage {
		t.Fatalf("B has %v HP after an ion bolt", b.HP)
	}
}

func TestArenaVote(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	s := New(cfg)
	s.running = true
	s.resetMatch()
	mk := func(name string) *Player {
		p := s.addPlayer(name, nil)
		p.c = &client{send: make(chan []byte, 256)}
		s.respawn(p)
		return p
	}
	a, b, c := mk("A"), mk("B"), mk("C")
	s.handleMsg(a, &inMsg{T: "vote", Map: "foundry"})
	s.handleMsg(b, &inMsg{T: "vote", Map: "foundry"})
	s.handleMsg(c, &inMsg{T: "vote", Map: "bogus"})
	if v := s.votes(); v["foundry"] != 2 || v["starfall"] != 0 {
		t.Fatalf("votes %v", v)
	}
	if s.level.Key != "starfall" {
		t.Fatal("a vote changed the arena mid-match")
	}
	s.endMatch()
	s.restartAt = s.now()
	s.step(1.0 / tickRate)
	if s.level.Key != "foundry" || s.cfg.Rules.Map != "foundry" || s.matchOver {
		t.Fatalf("after the match the arena is %s (rules %s, over %v)", s.level.Key, s.cfg.Rules.Map, s.matchOver)
	}
	if v := s.votes(); v["foundry"] != 0 {
		t.Fatalf("votes weren't used up: %v", v)
	}
	// the host overrides: votes are cleared and the pick stays next match
	s.handleMsg(c, &inMsg{T: "vote", Map: "starfall"})
	r := s.cfg.Rules
	r.Map = "foundry"
	s.setRules(r)
	r.Map = "starfall"
	s.setRules(r)
	if v := s.votes(); v["starfall"] != 0 {
		t.Fatalf("host's pick didn't clear votes: %v", v)
	}
	s.endMatch()
	s.restartAt = s.now()
	s.step(1.0 / tickRate)
	if s.level.Key != "starfall" {
		t.Fatalf("host's pick was undone: %s", s.level.Key)
	}
}

func TestKillStreaks(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	cfg.Rules.Map = "foundry"
	s := New(cfg)
	s.running = true
	s.resetMatch()
	a := s.addPlayer("A", nil)
	s.respawn(a)
	var victims []*Player
	for i := 0; i < 7; i++ {
		v := s.addPlayer("V"+itoa(i), nil)
		s.respawn(v)
		victims = append(victims, v)
	}
	kill := func(v *Player) { v.shieldUntil = 0; s.damage(v, a, 999, WLance, Vec{}) }
	a.Armor = 0
	for _, v := range victims[:3] {
		kill(v)
	}
	if a.streak != 3 || a.Armor != 75 || a.Ammo[WBlaster] != Weapons[WBlaster].Max {
		t.Fatalf("after 3 kills: streak %d armor %v ammo %d", a.streak, a.Armor, a.Ammo[WBlaster])
	}
	kill(victims[3])
	kill(victims[4])
	if a.nukes != 1 {
		t.Fatal("no Drone Nuke after 5 kills")
	}
	b := s.addPlayer("B", nil)
	s.respawn(b)
	b.Armor, b.shieldUntil = 0, 0
	for _, v := range victims[:2] { // two more to reach 7
		s.respawn(v)
		kill(v)
	}
	if len(s.strikes) == 0 {
		t.Fatal("no Orbital Strike after 7 kills")
	}
	s.stepStrikes(s.now() + 10)
	if b.Alive {
		t.Fatal("the Orbital Strike missed")
	}
	// dying ends the streak; the host can turn streaks off
	s.damage(a, nil, 999, -1, Vec{})
	if a.streak != 0 {
		t.Fatal("streak kept after dying")
	}
	r := s.cfg.Rules
	r.StreaksOff = true
	s.setRules(r)
	s.respawn(a)
	for _, v := range victims[:3] {
		s.respawn(v)
		kill(v)
	}
	if a.Armor != 0 {
		t.Fatalf("Supply Drop with streaks off: armor %v", a.Armor)
	}
}

func TestAimAssistNeedsHost(t *testing.T) {
	s := New(DefaultConfig())
	host := s.addPlayer("Host", nil)
	host.c = &client{send: make(chan []byte, 256), host: true}
	guest := s.addPlayer("Guest", nil)
	guest.c = &client{send: make(chan []byte, 256)}
	s.handleMsg(guest, &inMsg{T: "assist", F: true})
	if guest.assist || !guest.assistReq {
		t.Fatal("a guest got aim assist without the host")
	}
	s.handleMsg(guest, &inMsg{T: "assistok", N: guest.ID, F: true})
	if guest.assist {
		t.Fatal("a guest approved their own aim assist")
	}
	s.handleMsg(host, &inMsg{T: "assistok", N: guest.ID, F: true})
	if !guest.assist || guest.assistReq {
		t.Fatal("the host's approval didn't stick")
	}
	s.handleMsg(host, &inMsg{T: "assist", F: true})
	if !host.assist {
		t.Fatal("the host has to approve their own aim assist")
	}
	if r := (Rules{AssistStrength: 7}).clean(); r.AssistStrength != 1 {
		t.Fatalf("strength %v", r.AssistStrength)
	}
}

func TestRespawnFromMenu(t *testing.T) {
	s := New(DefaultConfig())
	s.resetMatch()
	p := s.addPlayer("Stuck", nil)
	p.c = &client{send: make(chan []byte, 256)}
	s.respawn(p)
	p.Frags = 4
	seq := p.spawnSeq
	s.handleMsg(p, &inMsg{T: "unstick"})
	if p.spawnSeq != seq+1 || p.Deaths != 0 || p.Frags != 4 {
		t.Fatalf("respawn: seq %d deaths %d frags %d", p.spawnSeq-seq, p.Deaths, p.Frags)
	}
	s.handleMsg(p, &inMsg{T: "unstick"})
	if p.spawnSeq != seq+1 {
		t.Fatal("respawned again inside the cooldown")
	}
}

func TestHostLockOnShootsThroughWalls(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Rules.Map = "foundry"
	s := New(cfg)
	s.resetMatch()
	host := s.addPlayer("Host", nil)
	host.c = &client{send: make(chan []byte, 256), host: true}
	guest := s.addPlayer("Guest", nil)
	guest.c = &client{send: make(chan []byte, 256)}
	// Find a wall between two points on the floor.
	var o, d Vec
	var far float64
	found := false
	for x := -40.0; x <= 40 && !found; x += 2 {
		for z := -40.0; z <= 40 && !found; z += 2 {
			a := Vec{x, 1.5, z}
			dir := Vec{1, 0, 0}
			if s.level.OutOfBounds(a) || !s.level.Visible(a, a.Add(Vec{0, 0.1, 0})) {
				continue
			}
			if h := s.level.Ray(a, dir, 20); h > 1 && h < 6 && !s.level.OutOfBounds(a.Add(dir.Mul(h+3))) {
				o, d, far, found = a, dir, h+3, true
			}
		}
	}
	if !found {
		t.Skip("no wall found")
	}
	guest.Alive = true
	guest.Pos = o.Add(d.Mul(far)).Add(Vec{0, -1.5, 0})
	if v, _ := s.trace(host, o, d, 100, s.now()); v != nil {
		t.Fatal("hit through a wall without lock-on")
	}
	s.handleMsg(host, &inMsg{T: "in", L: true, SN: -1})
	if host.lock {
		t.Fatal("lock-on worked while the host setting is off")
	}
	s.cfg.Rules.HostLockOn = true
	s.handleMsg(guest, &inMsg{T: "in", L: true, SN: -1})
	if guest.lock {
		t.Fatal("a guest got lock-on")
	}
	s.handleMsg(host, &inMsg{T: "in", L: true, SN: -1})
	if v, _ := s.trace(host, o, d, 100, s.now()); v != guest {
		t.Fatal("lock-on didn't shoot through the wall")
	}
}

func TestPlayerLook(t *testing.T) {
	s := New(DefaultConfig())
	p := s.addPlayer("Looker", nil)
	auto := p.Hue
	s.handleMsg(p, &inMsg{T: "look", Look: &Look{H: 0.3, Hat: 9, Model: -2}})
	if p.Hue != 0.3 || p.Hat != NumHats || p.Model != 0 {
		t.Fatalf("look %v %d %d", p.Hue, p.Hat, p.Model)
	}
	s.handleMsg(p, &inMsg{T: "look", Look: &Look{H: -1, Hat: 2, Model: 4}})
	if p.Hue != auto || p.Hat != 2 || p.Model != 4 {
		t.Fatalf("look %v %d %d", p.Hue, p.Hat, p.Model)
	}
}

func TestChestSliderRange(t *testing.T) {
	s := New(DefaultConfig())
	p := s.addPlayer("Chest", nil)
	for _, tc := range []struct{ in, want float64 }{
		{0.3, 0.3}, {1, 1}, {2.5, 2.5}, {10, 10}, {10.5, 10}, {50, 10}, {75, 10}, {-3, 0}, {math.NaN(), 0}, {math.Inf(1), 10},
	} {
		s.handleMsg(p, &inMsg{T: "look", Look: &Look{H: -1, Model: 1, Chest: tc.in}})
		if p.Chest != tc.want {
			t.Errorf("chest %v: got %v, want %v", tc.in, p.Chest, tc.want)
		}
	}
}

func TestSpawnProtection(t *testing.T) {
	s := New(DefaultConfig())
	s.resetMatch()
	a := s.addPlayer("A", nil)
	b := s.addPlayer("B", nil)
	s.respawn(a)
	s.respawn(b)
	s.damage(b, a, 50, WBlaster, Vec{})
	if b.HP != 100 {
		t.Fatalf("hurt during spawn protection: %v", b.HP)
	}
	b.shieldUntil = 0
	s.damage(b, a, 50, WBlaster, Vec{})
	if b.HP == 100 {
		t.Fatal("not hurt after spawn protection")
	}
	if r := (Rules{}).clean(); r.SpawnShield != DefaultSpawnShield {
		t.Fatalf("old settings got %v", r.SpawnShield)
	}
	if r := (Rules{SpawnShield: -3}).clean(); r.SpawnShield != -1 {
		t.Fatalf("off became %v", r.SpawnShield)
	}
}
