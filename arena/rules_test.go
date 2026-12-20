package arena

import "testing"

func TestRulesApplyToEveryone(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinPlayers = 0
	s := New(cfg)
	s.Start()
	defer s.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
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
	a, b := s.addPlayer("Dalton", nil), s.addPlayer("Brody", nil)
	s.respawn(a)
	s.respawn(b)
	s.damage(b, a, 999, WLance, Vec{})
	s.mu.Unlock()
	if w := <-got; w != "Dalton" {
		t.Fatalf("winner %q", w)
	}
}
