package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// CoD4x is a community server and client for Call of Duty 4 version 1.7. When
// the game folder is set up for it, the host's launcher runs the CoD4x server
// and everyone, the host included, joins that. Any other Call of Duty 4 folder
// is hosted by the host player's own game, as before.

const (
	// cod4xFolder holds the client files inside the game folder, so they reach
	// every PC with the rest of the game.
	cod4xFolder    = "cod4x"
	cod4xServerExe = "cod4x18_dedrun.exe"
	cod4xProtocol  = "021"
	cod4xLoader    = "mss32.dll"   // starts CoD4x; stands in for the game's own sound library
	cod4xSound     = "miles32.dll" // the game's own mss32.dll, renamed
	cod4xExeSize   = 3330048       // iw3mp.exe version 1.7
)

// cod4xFile is a client file and where CoD4x expects it, inside cod4xHome.
type cod4xFile struct{ name, dir, sha256 string }

// cod4xFiles are the official releases: client 21.8 and launcher 1.1.3. Only
// exactly these are ever installed.
var cod4xFiles = []cod4xFile{
	{"launcher.dll", "bin", "61b43581397d7be1b6002cc37fae5d4ed12e88e037550c7053db312a5a342c08"},
	{"cod4x_021.dll", "bin/cod4x_021", "f92e9480abc882d39fff35367ca5a2baffca2d70a69ebb2f64e4f1e3bb041908"},
	{"jcod4x_00.iwd", "main", "8188b0bedb08aebbd51aad023ed6bb8a0e9fb996d682ae5c787407bfb66e3733"},
	{"cod4x_ambfix.ff", "zone", "a94db0826dbfeca936209bf3b43c2eab6ff6f3480a86ecb9a4e76c766b70eacd"},
	{"cod4x_patch.ff", "zone", "e55cd5dfe89833b80ca4b37c0ca6f18c0056fcac9d97eb08003307c55645e71d"},
	{"cod4x_patchv2.ff", "zone", "02a834ca1c1278ec9bd2113f402850454f5c39aa787603dc5132cbb114fda01a"},
}

// cod4xReady reports whether the game in root is version 1.7 with everything
// CoD4x needs.
func cod4xReady(root string) bool {
	size := func(p ...string) int64 {
		info, err := os.Stat(filepath.Join(append([]string{root}, p...)...))
		if err != nil || !info.Mode().IsRegular() {
			return 0
		}
		return info.Size()
	}
	for _, f := range cod4xFiles {
		if size(cod4xFolder, f.name) == 0 {
			return false
		}
	}
	loader, sound := size(cod4xLoader), size(cod4xSound)
	return size(cod4xServerExe) > 0 && loader > 0 && sound > 0 && loader != sound &&
		size(cod4Exe) == cod4xExeSize && usesLargeMemory(filepath.Join(root, cod4Exe))
}

// usesLargeMemory reports whether a program is marked as able to use more than
// 2 GB. CoD4x stops to replace an iw3mp.exe that isn't.
func usesLargeMemory(exe string) bool {
	f, err := os.Open(exe)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4)
	if _, err := f.ReadAt(b, 0x3c); err != nil {
		return false
	}
	pe := int64(b[0]) | int64(b[1])<<8 | int64(b[2])<<16 | int64(b[3])<<24
	if _, err := f.ReadAt(b[:2], pe+22); err != nil { // the header's Characteristics
		return false
	}
	return b[0]&0x20 != 0
}

// cod4xHome is where CoD4x keeps its client files and the players' profiles.
// It always uses this folder, whichever copy of the game is running.
func cod4xHome() (string, error) {
	dir, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "CallofDuty4MW"), nil
}

func hasSHA256(path, want string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == want
}

// installCOD4X puts the client files from the game folder where CoD4x looks
// for them. Files that are already right are left alone.
func installCOD4X(root, home string, files []cod4xFile) error {
	for _, f := range files {
		dst := filepath.Join(home, filepath.FromSlash(f.dir), f.name)
		if hasSHA256(dst, f.sha256) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, cod4xFolder, f.name))
		if err != nil {
			return err
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != f.sha256 {
			return fmt.Errorf("%s in the %s folder is damaged or not the official file", f.name, cod4xFolder)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".new"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

// carryCOD4Profile copies a player's profile from the game folder the first
// time they play with CoD4x, so their controls and rank come along.
func carryCOD4Profile(root, home, name string) error {
	sub := filepath.Join("players", "profiles", cod4ProfileName(name))
	src, dst := filepath.Join(root, sub), filepath.Join(home, sub)
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entries, err := os.ReadDir(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if err := shareFile(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), false); err != nil {
			return err
		}
	}
	return nil
}

// selectCOD4Profile chooses the profile the next copy of the game loads.
func selectCOD4Profile(root, name string) error {
	return os.WriteFile(filepath.Join(root, "players", "profiles", "active.txt"), []byte(cod4ProfileName(name)), 0o644)
}

// cod4xMatch is the match a CoD4x server runs.
type cod4xMatch struct{ name, gameMap, mode string }

// cod4xServerArgs starts a server for this network only. It isn't listed on
// the internet, and sv_noauth lets people play without Steam.
func cod4xServerArgs(m cod4xMatch, home string) []string {
	return []string{
		"+set", "dedicated", "1",
		"+set", "net_enabled", "1",
		"+set", "net_port", strconv.Itoa(cod4Port),
		"+set", "fs_homepath", filepath.Join(home, "server"),
		"+set", "sv_noauth", "1",
		"+set", "sv_punkbuster", "0",
		"+set", "g_logSync", "1",
		"+set", "sv_maxclients", "32",
		"+set", "sv_hostname", cleanName(m.name),
		"+set", "g_gametype", m.mode,
		"+map", m.gameMap,
	}
}

// startCOD4X starts the server, if this PC hosts, and then one copy of the
// game for each player on this PC. It calls done once they have all closed.
func (g *Game) startCOD4X(seats []cod4Seat, screens []cod4Screen, match *cod4xMatch, host string, done func(error)) (*gameSession, error) {
	root := g.cod4Root()
	home, err := cod4xHome()
	if err != nil {
		return nil, err
	}
	if err := installCOD4X(root, home, cod4xFiles); err != nil {
		return nil, fmt.Errorf("installing CoD4x: %w", err)
	}
	cmds := make([]*exec.Cmd, len(seats))
	windows := make([]*seatWindow, len(seats))
	for i, seat := range seats {
		dir := root
		if i > 0 {
			if dir, err = prepareCOD4Files(root, i+1); err != nil {
				return nil, fmt.Errorf("setting up split screen for %s: %w", seat.Name, err)
			}
		}
		if err := carryCOD4Profile(root, home, seat.Name); err != nil {
			return nil, fmt.Errorf("copying %s's Call of Duty 4 profile: %w", seat.Name, err)
		}
		if err := prepareCOD4Profile(home, seat.Name); err != nil {
			return nil, err
		}
		args := setDvar(g.JoinArgs, "net_port", strconv.Itoa(cod4Port+1+i)) // the server has cod4Port
		if args, err = prepareCOD4(home, dir, seat, args, screens[i]); err != nil {
			return nil, err
		}
		// naming the version skips CoD4x's own update question
		args = setDvar(args, "protocolversion", cod4xProtocol)
		cmd := exec.Command(filepath.Join(dir, cod4Exe), g.expandFor(args, seat.Name, host)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "__COMPAT_LAYER=HighDpiAware")
		cmds[i], windows[i] = cmd, &seatWindow{seat: seat, screen: screens[i]}
	}
	sess := newGameSession()
	var server *exec.Cmd
	if match != nil {
		if err := writeCOD4XScript(filepath.Join(home, "server")); err != nil {
			return nil, fmt.Errorf("setting up the CoD4x server: %w", err)
		}
		server = exec.Command(filepath.Join(root, cod4xServerExe), cod4xServerArgs(*match, home)...)
		server.Dir = root
		hideServerWindow(server)
		if err := server.Start(); err != nil {
			return nil, fmt.Errorf("starting the CoD4x server: %w", err)
		}
		sess.add(server)
	}
	go runCOD4X(sess, server, cmds, windows, home, host, done)
	return sess, nil
}

func runCOD4X(sess *gameSession, server *exec.Cmd, cmds []*exec.Cmd, windows []*seatWindow, home, host string, done func(error)) {
	addr := net.JoinHostPort(host, strconv.Itoa(cod4Port))
	serverGone := make(chan struct{})
	if server != nil {
		go func() { server.Wait(); close(serverGone) }()
	}
	up := waitCOD4XServer(addr, sess, serverGone)
	if sess.isStopped() {
		done(nil)
		return
	}
	if server != nil && !up {
		sess.killAll()
		done(errors.New("the CoD4x server didn't start"))
		return
	}

	stop, managed := make(chan struct{}), make(chan struct{})
	ready := make(chan *seatWindow, len(windows))
	go func() { manageGameWindows(ready, len(windows), addr, stop); close(managed) }()
	var playing sync.WaitGroup
	var first error
	for i, cmd := range cmds {
		if sess.isStopped() {
			break
		}
		name := windows[i].seat.Name
		err := selectCOD4Profile(home, name)
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			log.Printf("starting Call of Duty 4 for %s: %v", name, err)
			if first == nil {
				first = fmt.Errorf("starting %s for %s: %w", cod4Exe, name, err)
			}
			continue
		}
		sess.add(cmd) // closes it if the match was stopped just now
		windows[i].pid = cmd.Process.Pid
		ready <- windows[i]
		closed := make(chan struct{})
		playing.Add(1)
		go func() { cmd.Wait(); close(closed); playing.Done() }()
		if i < len(cmds)-1 {
			// Every copy reads the same chosen profile as it starts, and the
			// server lets in one player at a time from each PC.
			waitCOD4Server(addr, name, closed)
		}
	}
	playing.Wait()
	close(stop)
	<-managed
	sess.killAll() // the server too: with the host gone the match is over
	if server != nil {
		<-serverGone
	}
	done(first)
}

// waitCOD4XServer waits for the server to answer, and reports whether it did.
func waitCOD4XServer(addr string, sess *gameSession, gone <-chan struct{}) bool {
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end) && !sess.isStopped() && !isClosed(gone); time.Sleep(500 * time.Millisecond) {
		if cod4Pings(addr) != nil {
			return true
		}
	}
	return false
}
