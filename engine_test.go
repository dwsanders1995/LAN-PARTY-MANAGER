package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureEngineWritesIoquake3(t *testing.T) {
	dir := t.TempDir()
	// A Steam-style folder: Steam's quake3.exe, which won't run outside Steam.
	touch(t, filepath.Join(dir, "quake3.exe"))
	touch(t, filepath.Join(dir, "baseq3", "pak0.pk3"))
	mine := filepath.Join(dir, "SDL264.dll")
	if err := os.WriteFile(mine, []byte("player's own"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Game{ID: "quake3", Name: "Quake III", Dir: dir, ClientExe: "ioquake3.x86_64.exe",
		AltClientExes: []string{"quake3.exe"}, DataFiles: []string{`baseq3\pak0.pk3`}}
	if err := g.ensureEngine(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ioquake3.x86_64.exe", "ioq3ded.x86_64.exe", "renderer_opengl1_x86_64.dll",
		`baseq3\cgamex86_64.dll`, `baseq3\qagamex86_64.dll`, `baseq3\uix86_64.dll`} {
		if fi, err := os.Stat(filepath.Join(dir, normPath(f))); err != nil || fi.Size() == 0 {
			t.Fatalf("%s not written: %v", f, err)
		}
	}
	if b, _ := os.ReadFile(mine); string(b) != "player's own" {
		t.Fatal("overwrote a file that was already there")
	}
	if exe := g.clientExe(); exe != "ioquake3.x86_64.exe" {
		t.Fatalf("clientExe = %q, want ioquake3 over Steam's quake3.exe", exe)
	}
	ut := &Game{ID: "ut", Dir: t.TempDir()}
	if err := ut.ensureEngine(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(ut.dir()); len(entries) != 0 {
		t.Fatal("wrote files for a game with no bundled engine")
	}
}
