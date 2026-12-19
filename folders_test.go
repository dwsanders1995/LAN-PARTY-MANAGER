package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureGameFolders(t *testing.T) {
	root := t.TempDir()
	q3 := filepath.Join(root, "games", "quake3")
	ut := filepath.Join(root, "games", "ut")
	writeTestFile(t, filepath.Join(ut, "System", "UnrealTournament.exe"), "x") // already installed
	games := []Game{
		{ID: "quake3", Name: "Quake III", Dir: q3, ClientExe: "ioquake3.x86_64.exe", DataFiles: []string{`baseq3\pak0.pk3`}},
		{ID: "ut", Name: "UT", Dir: ut},
	}
	if errs := EnsureGameFolders(games); len(errs) > 0 {
		t.Fatal(errs)
	}
	note, err := os.ReadFile(filepath.Join(q3, "PUT_QUAKE3_HERE.txt"))
	if err != nil || !strings.Contains(string(note), "ioquake3.x86_64.exe") {
		t.Fatalf("note = %q, %v", note, err)
	}
	if _, err := os.Stat(filepath.Join(ut, "PUT_UT_HERE.txt")); err == nil {
		t.Error("wrote a note into a folder that already had the game")
	}
	// Running again changes nothing.
	if errs := EnsureGameFolders(games); len(errs) > 0 {
		t.Fatal(errs)
	}
}
