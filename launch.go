package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// expand fills in {name}, {urlname} (the name with spaces as _, for
// Unreal-style URLs that end at a space) and {host}.
func expand(args []string, name, host string) []string {
	urlName := strings.Map(func(r rune) rune {
		switch r {
		case ' ':
			return '_'
		case '?', '#', '=':
			return -1
		}
		return r
	}, name)
	out := make([]string, len(args))
	for i, a := range args {
		a = strings.ReplaceAll(a, "{name}", name)
		a = strings.ReplaceAll(a, "{urlname}", urlName)
		out[i] = strings.ReplaceAll(a, "{host}", host)
	}
	return out
}

func normPath(p string) string {
	return filepath.FromSlash(strings.ReplaceAll(p, `\`, "/"))
}

func (g *Game) dir() string {
	d := normPath(g.Dir)
	if filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(exeDir(), d)
}

// clientExe returns the game program to run: ClientExe, or the first of
// AltClientExes that is installed when ClientExe isn't.
func (g *Game) clientExe() string {
	for _, exe := range append([]string{g.ClientExe}, g.AltClientExes...) {
		if exe == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(g.dir(), normPath(exe))); err == nil {
			return exe
		}
	}
	return g.ClientExe
}

// hasClient reports whether dir holds any program that runs this game.
func (g *Game) hasClient(dir string) bool {
	for _, exe := range append([]string{g.ClientExe}, g.AltClientExes...) {
		if exe == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, normPath(exe))); err == nil {
			return true
		}
	}
	return false
}

// MissingFiles lists the programs and data files this game needs that are not installed.
func (g *Game) MissingFiles(hosting bool) []string {
	var missing []string
	check := func(exe string) {
		if exe == "" {
			return
		}
		p := filepath.Join(g.dir(), normPath(exe))
		if _, err := os.Stat(p); err != nil {
			missing = append(missing, p)
		}
	}
	check(g.clientExe())
	if hosting {
		check(g.ServerExe)
	}
	for _, f := range g.DataFiles {
		check(f)
	}
	return missing
}

func (g *Game) command(exe string, args []string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(g.dir(), normPath(exe)), args...)
	cmd.Dir = g.dir()
	return cmd
}

// Host starts the game as host (and its dedicated server, if it has one),
// and calls done when the player quits the game.
func (g *Game) Host(name string, done func(error)) error {
	if err := g.ensureEngine(); err != nil {
		return fmt.Errorf("setting up %s: %w", g.Name, err)
	}
	var server *exec.Cmd
	if g.ServerExe != "" {
		server = g.command(g.ServerExe, g.ServerArgs)
		if err := server.Start(); err != nil {
			return fmt.Errorf("starting %s: %w", g.ServerExe, err)
		}
		time.Sleep(1500 * time.Millisecond) // let the server open its port
	}
	exe := g.clientExe()
	client := g.command(exe, expand(g.HostArgs, name, "127.0.0.1"))
	if err := client.Start(); err != nil {
		if server != nil {
			server.Process.Kill()
		}
		return fmt.Errorf("starting %s: %w", exe, err)
	}
	go func() {
		err := client.Wait()
		if server != nil { // the host quit, so the match is over
			server.Process.Kill()
			server.Wait()
		}
		done(err)
	}()
	return nil
}

// Join starts the game and connects to the host.
func (g *Game) Join(name, host string, done func(error)) error {
	if err := g.ensureEngine(); err != nil {
		return fmt.Errorf("setting up %s: %w", g.Name, err)
	}
	exe := g.clientExe()
	client := g.command(exe, expand(g.JoinArgs, name, host))
	if err := client.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", exe, err)
	}
	go func() { done(client.Wait()) }()
	return nil
}
