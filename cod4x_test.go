package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putFile(t *testing.T, data []byte, path ...string) {
	t.Helper()
	p := filepath.Join(path...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCOD4XReady(t *testing.T) {
	root := t.TempDir()
	exe := make([]byte, cod4xExeSize)
	exe[0x3c] = 0x80
	exe[0x80+22] = 0x20
	putFile(t, exe, root, cod4Exe)
	putFile(t, []byte("server"), root, cod4xServerExe)
	putFile(t, []byte("sound library"), root, cod4xLoader)
	if cod4xReady(root) {
		t.Error("a plain game with only the server program counts as set up for CoD4x")
	}
	putFile(t, []byte("sound library"), root, cod4xSound)
	for _, f := range cod4xFiles {
		putFile(t, []byte("x"), root, cod4xFolder, f.name)
	}
	if cod4xReady(root) {
		t.Error("ready without the loader in place")
	}
	putFile(t, []byte("loader"), root, cod4xLoader)
	if !cod4xReady(root) {
		t.Error("a complete folder isn't ready")
	}
	exe[0x80+22] = 0
	putFile(t, exe, root, cod4Exe)
	if cod4xReady(root) {
		t.Error("ready with a program CoD4x would stop to replace")
	}
	putFile(t, []byte("version 1.0"), root, cod4Exe)
	if cod4xReady(root) {
		t.Error("ready with version 1.0 of the game")
	}
}

func TestInstallCOD4X(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	sum := sha256.Sum256([]byte("good"))
	files := []cod4xFile{{"a.dll", "bin/v", hex.EncodeToString(sum[:])}}
	putFile(t, []byte("bad"), root, cod4xFolder, "a.dll")
	dst := filepath.Join(home, "bin", "v", "a.dll")
	if err := installCOD4X(root, home, files); err == nil {
		t.Error("a changed file was accepted")
	}
	if _, err := os.Stat(dst); err == nil {
		t.Error("a changed file was installed")
	}
	putFile(t, []byte("good"), root, cod4xFolder, "a.dll")
	putFile(t, []byte("old"), dst)
	if err := installCOD4X(root, home, files); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "good" {
		t.Errorf("installed %q", b)
	}
}

func TestCarryCOD4Profile(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	if err := carryCOD4Profile(root, home, "New"); err != nil {
		t.Errorf("a player with no profile yet: %v", err)
	}
	putFile(t, []byte("mine"), root, "players", "profiles", "Dalton", "config_mp.cfg")
	for _, later := range []string{"mine", "changed since"} {
		if err := carryCOD4Profile(root, home, "Dalton"); err != nil {
			t.Fatal(err)
		}
		cfg := filepath.Join(home, "players", "profiles", "Dalton", "config_mp.cfg")
		if b, _ := os.ReadFile(cfg); string(b) != later {
			t.Errorf("profile = %q, want %q", b, later)
		}
		putFile(t, []byte("changed since"), cfg)
	}
}

func TestCOD4XServerArgs(t *testing.T) {
	args := cod4xServerArgs(cod4xMatch{"Dalton", "mp_killhouse", "dom"}, "home")
	s := strings.Join(args, " ")
	for _, want := range []string{"+set dedicated 1 ", "+set sv_noauth 1 ", "+set net_port 28960 ", "+set g_gametype dom +map mp_killhouse"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %s", want, s)
		}
	}
	if strings.Contains(s, "sv_authorizemode") {
		t.Error("the server's CD key check must be left as it is")
	}
}

func TestCOD4Unlocks(t *testing.T) {
	seen := map[int]bool{}
	for _, u := range cod4Unlocks {
		if seen[u[0]] {
			t.Errorf("stat %d is set twice", u[0])
		}
		seen[u[0]] = true
		if u[0] < 2000 && u[1] > 255 {
			t.Errorf("stat %d holds one byte, not %d", u[0], u[1])
		}
	}
	dir := t.TempDir()
	if err := writeCOD4XScript(dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "main", "maps", "mp", "gametypes", "_callbacksetup.gsx"))
	s := string(b)
	if n := strings.Count(s, "self unlockStat( "); n != len(cod4Unlocks) {
		t.Errorf("the script unlocks %d things, want %d", n, len(cod4Unlocks))
	}
	for _, f := range []string{"StartGameType", "PlayerConnect", "PlayerDisconnect", "PlayerDamage", "PlayerKilled", "PlayerLastStand"} {
		if !strings.Contains(s, "\nCodeCallback_"+f+"(") {
			t.Errorf("the server needs CodeCallback_%s", f)
		}
	}
}
