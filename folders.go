package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EnsureGameFolders creates the games folder next to the launcher, and a
// folder for each game, the first time the launcher runs. An empty game
// folder gets a short note saying what goes in it.
func EnsureGameFolders(games []Game) []error {
	var errs []error
	for i := range games {
		g := &games[i]
		dir := g.dir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			errs = append(errs, fmt.Errorf("creating %s: %w", dir, err))
			continue
		}
		entries, err := os.ReadDir(dir)
		empty := err == nil && len(entries) == 0
		if err := g.ensureEngine(); err != nil {
			errs = append(errs, fmt.Errorf("setting up %s's engine: %w", g.Name, err))
		}
		if !empty {
			continue
		}
		note := filepath.Join(dir, "PUT_"+strings.ToUpper(g.ID)+"_HERE.txt")
		text := fmt.Sprintf("Put %s's files in this folder. The launcher starts the game from here.\r\n\r\n", g.Name)
		if g.ClientExe != "" {
			text += "Program: " + normPath(g.ClientExe) + "\r\n"
		}
		if len(g.DataFiles) > 0 {
			var files []string
			for _, f := range g.DataFiles {
				files = append(files, normPath(f))
			}
			text += "Game data: " + strings.Join(files, ", ") + "\r\n"
		}
		if g.SetupHelp != "" {
			text += "\r\n" + g.SetupHelp + "\r\n"
		}
		if err := os.WriteFile(note, []byte(text), 0o644); err != nil {
			errs = append(errs, fmt.Errorf("writing %s: %w", note, err))
		}
	}
	return errs
}
