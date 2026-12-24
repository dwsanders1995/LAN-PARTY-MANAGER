package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Call of Duty 4 has no split screen or controller support on PC. Each person
// on this PC gets their own copy of the game in a borderless window filling
// part of the screen, and each controller is turned into key presses sent to
// its own player's window only, whichever window is in front.

// cod4SplitFolder holds the extra copies, inside the game folder. They are
// links to the installed game, so they take up almost no space.
const cod4SplitFolder = "splitscreen"

const cod4Port = 28960

// noPad marks a player on keyboard and mouse.
const noPad = -1

// cod4Seat is one person playing on this PC.
type cod4Seat struct {
	Name string
	Pad  int // XInput controller number, or noPad
}

// seatWindow is where one seat's game window goes.
type seatWindow struct {
	seat   cod4Seat
	screen cod4Screen
	pid    int
}

// cod4Seats matches this PC's lobby players to the controllers Windows sees.
// The lobby numbers controllers the way the browser does, which is usually the
// same number; any that differ get the remaining controllers in order.
func cod4Seats(locals []localPlayer, connected []int) ([]cod4Seat, error) {
	free := map[int]bool{}
	for _, slot := range connected {
		free[slot] = true
	}
	seats := make([]cod4Seat, len(locals))
	profiles := map[string]string{}
	for i, lp := range locals {
		seats[i] = cod4Seat{lp.Name, noPad}
		if lp.Dev == "pad" && free[lp.Pad] {
			seats[i].Pad = lp.Pad
			delete(free, lp.Pad)
		}
		key := strings.ToLower(cod4ProfileName(lp.Name))
		if other, ok := profiles[key]; ok {
			return nil, fmt.Errorf("%s and %s are too alike for Call of Duty 4. Change one of the names", other, lp.Name)
		}
		profiles[key] = lp.Name
	}
	for i, lp := range locals {
		if lp.Dev != "pad" || seats[i].Pad != noPad {
			continue
		}
		for _, slot := range connected {
			if free[slot] {
				seats[i].Pad = slot
				delete(free, slot)
				break
			}
		}
		if seats[i].Pad == noPad && len(locals) > 1 {
			return nil, fmt.Errorf("Windows doesn't see an Xbox controller for %s. Reconnect it, or remove that player from the lobby", lp.Name)
		}
	}
	return seats, nil
}

// cod4PadBinds are the keys the controllers are turned into; see padKeys.
var cod4PadBinds = []string{
	`bind W "+forward"`, `bind S "+back"`, `bind A "+moveleft"`, `bind D "+moveright"`,
	`bind J "+left"`, `bind L "+right"`, `bind I "+lookup"`, `bind K "+lookdown"`,
	`bind F9 "+attack"`, `bind F10 "+speed_throw"`,
	`bind SPACE "+gostand"`, `bind C "togglecrouch"`, `bind R "+usereload"`, `bind 1 "weapnext"`,
	`bind G "+frag"`, `bind Q "+smoke"`, `bind SHIFT "+breath_sprint"`, `bind E "+melee"`,
	`bind TAB "+scores"`,
	`bind UPARROW "+actionslot 1"`, `bind DOWNARROW "+actionslot 2"`,
	`bind LEFTARROW "+actionslot 3"`, `bind RIGHTARROW "+actionslot 4"`,
}

// cod4KeysBackup keeps a player's own keyboard controls while their profile
// has the controller's.
const cod4KeysBackup = "keyboard_binds.cfg"

// setCOD4Controls gives the profile the controller's keys, or puts the
// player's own keys back if they last played on a controller.
func setCOD4Controls(profileDir string, pad bool) error {
	cfg, backup := filepath.Join(profileDir, "config_mp.cfg"), filepath.Join(profileDir, cod4KeysBackup)
	data, err := os.ReadFile(cfg)
	if err != nil {
		return err
	}
	var binds, rest []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		switch f := strings.Fields(line); {
		case len(f) == 0:
		case f[0] == "bind" || f[0] == "unbindall":
			binds = append(binds, line)
		default:
			rest = append(rest, line)
		}
	}
	saved, err := os.ReadFile(backup)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	swapped := err == nil
	if !pad && !swapped {
		return nil
	}
	use := string(saved)
	if pad {
		if !swapped {
			if err := os.WriteFile(backup, []byte(crlf(binds)), 0o644); err != nil {
				return err
			}
		}
		use = crlf(append([]string{"unbindall"}, cod4PadBinds...))
	}
	if err := os.WriteFile(cfg, []byte(crlf(rest)+use), 0o644); err != nil {
		return err
	}
	if !pad {
		return os.Remove(backup)
	}
	return nil
}

func crlf(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// prepareCOD4Files makes or refreshes the extra copy of the game for seat
// number n (2 to 4) and returns its folder.
func prepareCOD4Files(root string, n int) (string, error) {
	dir := filepath.Join(root, cod4SplitFolder, strconv.Itoa(n))
	for _, d := range []string{filepath.Join(dir, "players", "profiles"), filepath.Join(dir, "main"), filepath.Join(dir, "pb")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	sameFiles := func(sub string, want func(name string) bool, link bool) error {
		src, dst := filepath.Join(root, sub), filepath.Join(dir, sub)
		entries, err := os.ReadDir(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		keep := map[string]bool{}
		for _, e := range entries {
			if !e.Type().IsRegular() || !want(strings.ToLower(e.Name())) {
				continue
			}
			keep[strings.ToLower(e.Name())] = true
			if err := shareFile(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), link); err != nil {
				return err
			}
		}
		old, _ := os.ReadDir(dst)
		for _, e := range old { // files since removed from the installed game
			if l := strings.ToLower(e.Name()); e.Type().IsRegular() && want(l) && !keep[l] {
				if err := os.Remove(filepath.Join(dst, e.Name())); err != nil {
					return err
				}
			}
		}
		return nil
	}
	program := func(f string) bool {
		return f == "localization.txt" || strings.HasSuffix(f, ".exe") || strings.HasSuffix(f, ".dll") || strings.HasSuffix(f, ".bmp")
	}
	if err := sameFiles("", program, true); err != nil {
		return "", err
	}
	if err := sameFiles("main", func(f string) bool { return strings.HasSuffix(f, ".iwd") }, true); err != nil {
		return "", err
	}
	// PunkBuster updates its own files, so each copy has its own
	if err := sameFiles("pb", func(f string) bool { return strings.HasSuffix(f, ".dll") }, false); err != nil {
		return "", err
	}
	for _, sub := range []string{"zone", "miles", filepath.Join("main", "video")} {
		if _, err := os.Stat(filepath.Join(root, sub)); err != nil {
			continue
		}
		if err := shareFolder(filepath.Join(root, sub), filepath.Join(dir, sub)); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// prepareCOD4Copy is prepareCOD4Files for the player in that seat. Their
// profile is the one in the installed game, so it is the same in every seat.
func prepareCOD4Copy(root, name string, n int) (string, error) {
	dir, err := prepareCOD4Files(root, n)
	if err != nil {
		return "", err
	}
	profiles := filepath.Join(dir, "players", "profiles")
	profile := cod4ProfileName(name)
	entries, _ := os.ReadDir(profiles)
	for _, e := range entries { // links to whoever sat here before
		if !strings.EqualFold(e.Name(), profile) && isFolderLink(filepath.Join(profiles, e.Name())) {
			if err := os.Remove(filepath.Join(profiles, e.Name())); err != nil {
				return "", err
			}
		}
	}
	if err := shareFolder(filepath.Join(root, "players", "profiles", profile), filepath.Join(profiles, profile)); err != nil {
		return "", err
	}
	return dir, os.WriteFile(filepath.Join(profiles, "active.txt"), []byte(profile), 0o644)
}

// shareFile makes dst the same file as src: a second name for it when link is
// set, otherwise a copy made once.
func shareFile(src, dst string, link bool) error {
	have, err := os.Stat(dst)
	if err == nil {
		if !link {
			return nil
		}
		want, err := os.Stat(src)
		if err != nil {
			return err
		}
		if os.SameFile(have, want) {
			return nil
		}
		if err := os.Remove(dst); err != nil {
			return err
		}
	}
	if link {
		return os.Link(src, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// shareFolder makes dst a link to the folder src. It only ever replaces a
// link, never a real folder.
func shareFolder(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		if !isFolderLink(dst) {
			return fmt.Errorf("%s should be a link the launcher made, but it is a real folder", dst)
		}
		a, errA := os.Stat(src)
		b, errB := os.Stat(dst)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return nil
		}
		if err := os.Remove(dst); err != nil { // the link only
			return err
		}
	}
	return linkFolder(src, dst)
}

// isCOD4SplitDir reports whether path is the folder of extra copies inside a
// Call of Duty 4 install, which is never synced.
func isCOD4SplitDir(path string) bool {
	if !strings.EqualFold(filepath.Base(path), cod4SplitFolder) {
		return false
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(path), cod4Exe))
	return err == nil && info.Mode().IsRegular()
}

// hostCOD4 hosts a match on map m in the given mode for everyone on this PC.
func (g *Game) hostCOD4(locals []localPlayer, m, mode string, done func(error)) (*gameSession, error) {
	if len(locals) == 0 {
		return nil, errors.New("nobody is playing on this PC")
	}
	args := g.HostArgs
	if m != "" && g.SupportsMaps() {
		args = hostArgsForMap(args, m)
	}
	if mode != "" {
		args = setDvar(args, "g_gametype", mode)
	}
	if m == "" {
		m = g.defaultMap()
	}
	if mode == "" {
		mode = cod4Modes[0].ID
	}
	return g.startCOD4(locals, args, "127.0.0.1", &cod4xMatch{locals[0].Name, m, mode}, done)
}

// joinCOD4 connects everyone on this PC to a host.
func (g *Game) joinCOD4(locals []localPlayer, host string, done func(error)) (*gameSession, error) {
	return g.startCOD4(locals, g.JoinArgs, host, nil, done)
}

// startCOD4 starts one copy of the game for each player on this PC, the first
// with args, and calls done when they have all closed. When this PC hosts, the
// first copy is the server: the others start once it is running and close with
// it. match is what to host, or nil to join. A game set up for CoD4x is started
// by startCOD4X instead.
func (g *Game) startCOD4(locals []localPlayer, args []string, host string, match *cod4xMatch, done func(error)) (*gameSession, error) {
	if len(locals) == 0 {
		return nil, errors.New("nobody is playing on this PC")
	}
	if err := PrepareCoD4(g.dir()); err != nil {
		return nil, err
	}
	rescanGames()
	seats, err := cod4Seats(locals, connectedPads())
	if err != nil {
		return nil, err
	}
	screens := cod4Screens(locals, currentDisplay(), listMonitors())
	root := g.cod4Root()
	if cod4xReady(root) {
		return g.startCOD4X(seats, screens, match, host, done)
	}
	exe := filepath.Join(root, filepath.Base(normPath(g.clientExe())))
	cmds := make([]*exec.Cmd, len(seats))
	windows := make([]*seatWindow, len(seats))
	for i, seat := range seats {
		dir, seatArgs := root, args
		if err := prepareCOD4Profile(root, seat.Name); err != nil {
			return nil, err
		}
		if i > 0 {
			var err error
			if dir, err = prepareCOD4Copy(root, seat.Name, i+1); err != nil {
				return nil, fmt.Errorf("setting up split screen for %s: %w", seat.Name, err)
			}
			seatArgs = setDvar(g.JoinArgs, "net_port", strconv.Itoa(cod4Port+i))
		}
		seatArgs, err := prepareCOD4(root, dir, seat, seatArgs, screens[i])
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(filepath.Join(dir, filepath.Base(exe)), g.expandFor(seatArgs, seat.Name, host)...)
		cmd.Dir = dir
		// Windows must not stretch the window on a scaled display
		cmd.Env = append(os.Environ(), "__COMPAT_LAYER=HighDpiAware")
		cmds[i], windows[i] = cmd, &seatWindow{seat: seat, screen: screens[i]}
	}
	// the last profile prepared was selected; the installed game is seat 1's
	if err := prepareCOD4Profile(root, seats[0].Name); err != nil {
		return nil, err
	}
	if err := cmds[0].Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", cod4Exe, err)
	}
	windows[0].pid = cmds[0].Process.Pid
	sess := newGameSession()
	sess.add(cmds[0])
	go runCOD4(sess, cmds, windows, host, match != nil, done)
	return sess, nil
}

func runCOD4(sess *gameSession, cmds []*exec.Cmd, windows []*seatWindow, host string, hosting bool, done func(error)) {
	server := net.JoinHostPort(host, strconv.Itoa(cod4Port))
	stop := make(chan struct{})
	ready := make(chan *seatWindow, len(windows))
	managed := make(chan struct{})
	go func() { manageGameWindows(ready, len(windows), server, stop); close(managed) }()
	ready <- windows[0]

	var first error
	firstDone := make(chan struct{})
	go func() { first = cmds[0].Wait(); close(firstDone) }()

	if hosting && len(cmds) > 1 {
		waitCOD4Server(server, windows[0].seat.Name, firstDone)
	}
	var others sync.WaitGroup
	for i := 1; i < len(cmds); i++ {
		if sess.isStopped() || hosting && isClosed(firstDone) {
			break
		}
		if err := cmds[i].Start(); err != nil {
			log.Printf("starting Call of Duty 4 for %s: %v", windows[i].seat.Name, err)
			continue
		}
		if !sess.add(cmds[i]) { // stopped just now, which closed it
			cmds[i].Wait()
			break
		}
		windows[i].pid = cmds[i].Process.Pid
		ready <- windows[i]
		others.Add(1)
		go func(cmd *exec.Cmd, pid int) {
			defer others.Done()
			closed := make(chan struct{})
			go func() { cmd.Wait(); close(closed) }()
			if hosting {
				select {
				case <-closed:
					return
				case <-firstDone: // the match is over
				}
				closeGameWindow(pid)
				select {
				case <-closed:
				case <-time.After(5 * time.Second):
					cmd.Process.Kill()
				}
			}
			<-closed
		}(cmds[i], windows[i].pid)
	}
	<-firstDone
	others.Wait()
	close(stop)
	<-managed
	sess.killAll()
	done(first)
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// waitCOD4Server waits until the host player is in their own match.
func waitCOD4Server(server, name string, quit <-chan struct{}) {
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end) && !isClosed(quit); time.Sleep(500 * time.Millisecond) {
		if ping, ok := cod4Pings(server)[cod4StatusName(name)]; ok && ping < cod4Loading {
			return
		}
	}
}

// cod4Loading is the ping the server gives a player who is still loading.
const cod4Loading = 999

// cod4StatusName is how a player's name is compared with the server's list.
func cod4StatusName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// cod4Pings asks a server who is playing and returns their pings by name.
func cod4Pings(server string) map[string]int {
	conn, err := net.DialTimeout("udp", server, time.Second)
	if err != nil {
		return nil
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(700 * time.Millisecond))
	if _, err := conn.Write([]byte("\xff\xff\xff\xffgetstatus x")); err != nil {
		return nil
	}
	buf := make([]byte, 16384)
	n, err := conn.Read(buf)
	if err != nil {
		return nil
	}
	return parseCOD4Status(string(buf[:n]))
}

// parseCOD4Status reads the players from a getstatus reply: a header line, a
// settings line, then one line each of score, ping and "name".
func parseCOD4Status(reply string) map[string]int {
	out := map[string]int{}
	lines := strings.Split(reply, "\n")
	if len(lines) < 3 || !strings.Contains(lines[0], "statusResponse") {
		return out
	}
	for _, line := range lines[2:] {
		f := strings.SplitN(line, " ", 3)
		if len(f) != 3 {
			continue
		}
		if ping, err := strconv.Atoi(f[1]); err == nil {
			out[cod4StatusName(strings.Trim(strings.TrimSpace(f[2]), `"`))] = ping
		}
	}
	return out
}
