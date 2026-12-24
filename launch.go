package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
		a = expandDisplay(a) // {width}, {height}, {refresh}, {fps}: this PC's display settings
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

// clientExe returns the game program to run, relative to the game folder:
// ClientExe, or the first of AltClientExes that is installed, found in the
// folder itself or a few folders down (players often drop the whole install
// folder in), or, for FindAnyExe games, any program in the folder.
func (g *Game) clientExe() string {
	if exe := detectGame(g).exe; exe != "" {
		return exe
	}
	return g.ClientExe
}

// hasClient reports whether dir holds any program that runs this game.
func (g *Game) hasClient(dir string) bool {
	for _, exe := range g.exeNames() {
		if _, err := os.Stat(filepath.Join(dir, normPath(exe))); err == nil {
			return true
		}
	}
	return false
}

func (g *Game) exeNames() []string {
	var out []string
	for _, exe := range append([]string{g.ClientExe}, g.AltClientExes...) {
		if exe != "" {
			out = append(out, exe)
		}
	}
	return out
}

// detection is what a scan of a game folder found.
type detection struct {
	exe string // program, relative to the game folder ("" if none)
	rom string // disc image, absolute ("" if none or not needed)
	at  time.Time
}

var (
	detectMu    sync.Mutex
	detectCache = map[string]detection{}
	lastScan    time.Time
)

// detectTTL is how long a folder scan is trusted before it is redone.
const detectTTL = 20 * time.Second

// rescanGames forgets every folder scan, so the next look checks the disk.
func rescanGames() {
	detectMu.Lock()
	detectCache = map[string]detection{}
	lastScan = time.Now()
	detectMu.Unlock()
}

// lastGameScan is when the game folders were last scanned.
func lastGameScan() time.Time {
	detectMu.Lock()
	defer detectMu.Unlock()
	return lastScan
}

func detectGame(g *Game) detection {
	if g.Browser() {
		return detection{}
	}
	dir := g.dir()
	if g.isTFC() {
		key := "tfc|" + strings.ToLower(dir)
		detectMu.Lock()
		d, ok := detectCache[key]
		detectMu.Unlock()
		if ok && time.Since(d.at) < detectTTL {
			return d
		}
		d = detectTFC(dir)
		d.at = time.Now()
		detectMu.Lock()
		detectCache[key] = d
		if lastScan.IsZero() || d.at.After(lastScan) {
			lastScan = d.at
		}
		detectMu.Unlock()
		return d
	}
	if g.isQuake3() {
		key := "quake3|" + strings.ToLower(dir)
		detectMu.Lock()
		d, ok := detectCache[key]
		detectMu.Unlock()
		if ok && time.Since(d.at) < detectTTL {
			return d
		}
		// the named programs at their usual place are cheap to check every time
		exact := ""
		for _, exe := range g.exeNames() {
			if info, err := os.Stat(filepath.Join(dir, normPath(exe))); err == nil && info.Mode().IsRegular() {
				exact = exe
				break
			}
		}
		if exact != "" {
			return detection{exe: exact, at: time.Now()}
		}
		d = scanGameDir(dir, g.exeNames(), g.FindAnyExe, g.RomExts)
		if d.exe == "" {
			// Not extracted yet: a Quake III zip counts as the game being there.
			if z := findQuake3Zip(dir); z != "" {
				if rel, err := filepath.Rel(dir, z); err == nil {
					d.exe = rel
				}
			}
		}
		d.at = time.Now()
		detectMu.Lock()
		detectCache[key] = d
		if lastScan.IsZero() || d.at.After(lastScan) {
			lastScan = d.at
		}
		detectMu.Unlock()
		return d
	}
	if g.isHalo() {
		key := "halo|" + strings.ToLower(dir)
		detectMu.Lock()
		d, ok := detectCache[key]
		detectMu.Unlock()
		if ok && time.Since(d.at) < detectTTL {
			return d
		}
		d = scanGameDir(dir, g.exeNames(), g.FindAnyExe, g.RomExts)
		if !haloInstalled(dir) {
			// Not extracted yet: a Halo zip counts as the game being there.
			if z := findHaloZip(dir); z != "" {
				if rel, err := filepath.Rel(dir, z); err == nil {
					d.exe = rel
				}
			}
		}
		d.at = time.Now()
		detectMu.Lock()
		detectCache[key] = d
		if lastScan.IsZero() || d.at.After(lastScan) {
			lastScan = d.at
		}
		detectMu.Unlock()
		return d
	}
	// the named programs at their usual place are cheap to check every time
	exact := ""
	for _, exe := range g.exeNames() {
		if info, err := os.Stat(filepath.Join(dir, normPath(exe))); err == nil && info.Mode().IsRegular() {
			exact = exe
			break
		}
	}
	if exact != "" && len(g.RomExts) == 0 {
		return detection{exe: exact, at: time.Now()}
	}
	key := strings.ToLower(dir) + "|" + strings.ToLower(strings.Join(g.exeNames(), "|"))
	detectMu.Lock()
	d, ok := detectCache[key]
	detectMu.Unlock()
	if ok && time.Since(d.at) < detectTTL {
		if exact != "" {
			d.exe = exact
		}
		return d
	}
	d = scanGameDir(dir, g.exeNames(), g.FindAnyExe, g.RomExts)
	d.at = time.Now()
	if exact != "" {
		d.exe = exact
	}
	detectMu.Lock()
	detectCache[key] = d
	if lastScan.IsZero() || d.at.After(lastScan) {
		lastScan = d.at
	}
	detectMu.Unlock()
	return d
}

// skipExe reports programs that are installers or helpers, never the game.
func skipExe(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"unins", "setup", "install", "redist", "vcredist", "dxsetup", "dxwebsetup", "directx",
		"crash", "update", "patch", "config", "punkbuster", "pbsvc", "uninst", "register", "activation", "launcher_helper", "cod4x18_dedrun", "dotnet", "physx", "oalinst"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

const scanDepth = 3

// scanGameDir looks for the game's program (and disc image) in dir and up to
// scanDepth folders below it.
func scanGameDir(dir string, names []string, anyExe bool, romExts []string) detection {
	var d detection
	// named programs at their exact place first (keeps paths like System\UnrealTournament.exe)
	for _, exe := range names {
		if info, err := os.Stat(filepath.Join(dir, normPath(exe))); err == nil && info.Mode().IsRegular() {
			d.exe = exe
			break
		}
	}
	wantName := map[string]int{}
	for i, exe := range names {
		wantName[strings.ToLower(filepath.Base(normPath(exe)))] = i
	}
	bestNamed, bestNamedRank := "", len(names)
	anyFound, anyDepth := "", scanDepth+1
	isRom := func(name string) bool {
		n := strings.ToLower(name)
		for _, ext := range romExts {
			if strings.HasSuffix(n, strings.ToLower(ext)) {
				return true
			}
		}
		return false
	}
	var walk func(abs, rel string, depth int)
	walk = func(abs, rel string, depth int) {
		entries, err := os.ReadDir(abs)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			relPath := name
			if rel != "" {
				relPath = rel + string(filepath.Separator) + name
			}
			if e.IsDir() {
				if depth < scanDepth {
					walk(filepath.Join(abs, name), relPath, depth+1)
				}
				continue
			}
			lower := strings.ToLower(name)
			if rank, ok := wantName[lower]; ok && rank < bestNamedRank {
				bestNamed, bestNamedRank = relPath, rank
			}
			if anyExe && strings.HasSuffix(lower, ".exe") && !skipExe(name) && depth < anyDepth {
				anyFound, anyDepth = relPath, depth
			}
			if d.rom == "" && len(romExts) > 0 && isRom(name) {
				d.rom = filepath.Join(abs, name)
			}
		}
	}
	walk(dir, "", 0)
	switch {
	case d.exe != "":
	case bestNamed != "":
		d.exe = bestNamed
	case anyFound != "":
		d.exe = anyFound
	}
	return d
}

// MissingFiles lists the programs and data files this game needs that are not installed.
func (g *Game) MissingFiles(hosting bool) []string {
	if g.Browser() {
		return nil
	}
	var missing []string
	if g.isQuake3() && !quake3Installed(g.dir()) && findQuake3Zip(g.dir()) != "" {
		// quake3.zip is extracted into the folder on the first start or join.
		return nil
	}
	if g.isHalo() && !haloInstalled(g.dir()) && findHaloZip(g.dir()) != "" {
		// Halo.zip is extracted into the folder on the first start or join.
		return nil
	}
	if g.isCOD4() && !cod4Installed(g.dir()) && findCoD4Zip(g.dir()) != "" {
		// COD_4.zip is extracted into the folder on the first start or join.
		return nil
	}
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
	full := filepath.Join(g.dir(), normPath(exe))
	cmd := exec.Command(full, args...)
	cmd.Dir = g.dir()
	// a program found inside the player's install folder runs from there
	named := false
	for _, n := range append(g.exeNames(), g.ServerExe) {
		if n != "" && strings.EqualFold(normPath(n), normPath(exe)) {
			named = true
		}
	}
	if !named {
		cmd.Dir = filepath.Dir(full)
	}
	return cmd
}

// expandFor fills in the placeholders for this game, including {rom}, the
// disc image found in its folder. Arguments naming {rom} are dropped when
// there is no disc image.
func (g *Game) expandFor(args []string, name, host string) []string {
	rom := ""
	for _, a := range args {
		if strings.Contains(a, "{rom}") {
			rom = detectGame(g).rom
			break
		}
	}
	var kept []string
	for _, a := range args {
		if strings.Contains(a, "{rom}") {
			if rom == "" {
				continue
			}
			a = strings.ReplaceAll(a, "{rom}", rom)
		}
		kept = append(kept, a)
	}
	return expand(kept, name, host)
}

// Host starts the game as host (and its dedicated server, if it has one),
// and calls done when the player quits the game.
func (g *Game) Host(name string, done func(error)) error {
	return g.HostMap(name, "", done)
}

// HostMap starts the game as host on map m ("" for the game's default map)
// and calls done when the player quits the game. The game's saved HostArgs
// are not changed.
func (g *Game) HostMap(name, m string, done func(error)) error {
	_, err := g.HostMapSession(name, m, done)
	return err
}

// HostMapSession is HostMap returning the tracked gameSession so the lobby can
// stop the running process cleanly.
func (g *Game) HostMapSession(name, m string, done func(error)) (*gameSession, error) {
	return g.HostMatchSession(name, m, "", done)
}

// HostMatchSession is HostMapSession with the gametype the host picked
// (Halo and Call of Duty 4).
func (g *Game) HostMatchSession(name, m, gametype string, done func(error)) (*gameSession, error) {
	sess := newGameSession()
	if g.isTFC() {
		client, err := tfcHostCommand(g, name, m)
		if err != nil {
			return nil, err
		}
		if err := client.Start(); err != nil {
			return nil, fmt.Errorf("starting %s: %w", xashExeName, err)
		}
		g.placeGameWindow(client)
		sess.add(client)
		go func() {
			err := client.Wait()
			sess.killAll()
			done(err)
		}()
		return sess, nil
	}
	if g.isQuake3() {
		if err := PrepareQuake3(g.dir()); err != nil {
			return nil, err
		}
	}
	if g.isHalo() {
		if err := PrepareHalo(g.dir()); err != nil {
			return nil, err
		}
		// Clear an init.txt left by a host session that crashed, so it can't
		// start a match here unexpectedly.
		g.restoreHaloInitFor()
		if ded := g.haloDedicatedExe(); ded != "" {
			if m == "" {
				m = g.defaultMap()
			}
			if gametype == "" {
				gametype = haloDefaultGametype
			}
			return g.hostHaloDedicated(sess, ded, name, m, gametype, done)
		}
		// No dedicated server: the host's own Halo starts the chosen map and
		// gametype as a listen server.
		if m == "" {
			m = g.defaultMap()
		}
		if gametype == "" {
			gametype = haloDefaultGametype
		}
		return g.hostHaloClient(sess, name, m, gametype, done)
	}
	if g.isCOD4() {
		return g.hostCOD4([]localPlayer{{Name: name, Dev: "kbm", Pad: noPad}}, m, gametype, done)
	}
	var server *exec.Cmd
	if g.ServerExe != "" {
		server = g.command(g.ServerExe, g.ServerArgs)
		if err := server.Start(); err != nil {
			return nil, fmt.Errorf("starting %s: %w", g.ServerExe, err)
		}
		sess.add(server)
		time.Sleep(1500 * time.Millisecond) // let the server open its port
	}
	exe := g.clientExe()
	hostArgs := g.HostArgs
	if m != "" && g.SupportsMaps() && !g.isHalo() { // Halo's map goes to its init file
		hostArgs = hostArgsForMap(g.HostArgs, m)
	}
	client := g.command(exe, g.applyDisplayArgs(g.expandFor(hostArgs, name, "127.0.0.1")))
	if err := client.Start(); err != nil {
		if server != nil {
			server.Process.Kill()
		}
		return nil, fmt.Errorf("starting %s: %w", exe, err)
	}
	g.placeGameWindow(client)
	sess.add(client)
	go func() {
		err := client.Wait()
		if server != nil { // the host quit, so the match is over
			server.Process.Kill()
			server.Wait()
		}
		sess.killAll()
		done(err)
	}()
	return sess, nil
}

// Join starts the game and connects to the host.
func (g *Game) Join(name, host string, done func(error)) error {
	return g.JoinPort(name, host, 0, done)
}

// JoinPort starts the game and connects to the host on the given port when
// supported (currently Team Fortress Classic; 0 falls back to the game default).
func (g *Game) JoinPort(name, host string, port int, done func(error)) error {
	_, err := g.JoinPortSession(name, host, port, done)
	return err
}

// JoinPortSession is JoinPort returning the tracked gameSession so the lobby
// can stop the running process cleanly.
func (g *Game) JoinPortSession(name, host string, port int, done func(error)) (*gameSession, error) {
	sess := newGameSession()
	if g.isQuake3() {
		if err := PrepareQuake3(g.dir()); err != nil {
			return nil, err
		}
	}
	if g.isHalo() {
		if err := PrepareHalo(g.dir()); err != nil {
			return nil, err
		}
		// A stale launcher init.txt would auto-host a match instead of joining.
		g.restoreHaloInitFor()
	}
	if g.isTFC() {
		client, err := tfcJoinCommand(g, name, host, port)
		if err != nil {
			return nil, err
		}
		if err := client.Start(); err != nil {
			return nil, fmt.Errorf("starting %s: %w", xashExeName, err)
		}
		g.placeGameWindow(client)
		sess.add(client)
		go func() {
			err := client.Wait()
			sess.killAll()
			done(err)
		}()
		return sess, nil
	}
	if g.isCOD4() {
		return g.joinCOD4([]localPlayer{{Name: name, Dev: "kbm", Pad: noPad}}, host, done)
	}
	exe := g.clientExe()
	client := g.command(exe, g.applyDisplayArgs(g.expandFor(g.JoinArgs, name, host)))
	if err := client.Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", exe, err)
	}
	g.placeGameWindow(client)
	sess.add(client)
	go func() {
		err := client.Wait()
		sess.killAll()
		done(err)
	}()
	return sess, nil
}
