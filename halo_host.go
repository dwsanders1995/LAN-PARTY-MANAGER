package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Halo: Combat Evolved hosting and joining.
//
// Halo's client takes -connect <ip>:<port> to join a server right after it
// loads, so everyone who joins is sent straight to the host's game on UDP
// 2302. The host picks the map and gametype in the launcher.
//
// Without Halo's dedicated server, the host's own Halo (halo.exe or
// haloce.exe) hosts the match. Halo's client ignores -exec (that switch only
// works on the dedicated server) and instead runs a file named init.txt in
// the folder it starts from, so the launcher writes init.txt with
// sv_map <map> "<gametype>" there (backing up the player's own init.txt to
// init.txt.lpm-backup) and starts Halo with -console, so it loads straight
// into that map as a listen server on UDP 2302. When Halo closes, the
// player's own init.txt is put back.
//
// When Halo's dedicated server (haloceded.exe for Custom Edition,
// haloded.exe for Halo PC) is in the Halo folder, the launcher writes
// lpm_init.txt with the chosen map and gametype, starts the dedicated server
// on UDP 2302, then starts the host's own Halo with -cport 2303 -connect
// 127.0.0.1:2302 so the host lands in the match too.

const (
	haloServerPort = 2302 // Halo's default server port
	haloClientPort = 2303 // Halo's default client port, used by the host's own client next to the dedicated server
	haloInitFile   = "lpm_init.txt"
	// haloHostInitFile is the old script name from v2.10.2, which Halo's
	// client never ran; it is still kept out of sync.
	haloHostInitFile = "lpm_host_init.txt"
	// haloClientInitFile is the file Halo's client runs on startup.
	haloClientInitFile = "init.txt"
	// haloClientInitBackup is where the player's own init.txt is kept while
	// the launcher's init.txt is in place.
	haloClientInitBackup = "init.txt.lpm-backup"
	// haloClientInitMarker marks an init.txt written by the launcher.
	haloClientInitMarker = "; managed by LAN Party Manager"
	haloMaxPlayers       = 16
)

// haloServerWait is how long the host waits after starting the dedicated
// server before starting its own client. Tests shorten it.
var haloServerWait = 3 * time.Second

var haloConnectJoinArgs = []string{"-connect", fmt.Sprintf("{host}:%d", haloServerPort)}

// haloDedicatedExeNames are Halo's dedicated server programs, Custom Edition first.
var haloDedicatedExeNames = []string{"haloceded.exe", "haloded.exe"}

// haloRoot is the folder Halo runs from (the one holding haloce.exe or
// halo.exe), which is the game folder or a folder inside it.
func (g *Game) haloRoot() string {
	dir := g.dir()
	if exe := detectGame(g).exe; exe != "" && !strings.HasSuffix(strings.ToLower(exe), ".zip") {
		return filepath.Dir(filepath.Join(dir, normPath(exe)))
	}
	return dir
}

// haloDedicatedExe finds Halo's dedicated server: next to Halo's program
// first, then in the game folder or a folder a few levels down. It returns
// the path relative to the game folder, or "".
func (g *Game) haloDedicatedExe() string {
	dir := g.dir()
	roots := []string{g.haloRoot(), dir}
	for _, root := range roots {
		for _, n := range haloDedicatedExeNames {
			if p := findChildCI(root, n); p != "" && tfcIsFile(p) {
				if rel, err := filepath.Rel(dir, p); err == nil {
					return rel
				}
			}
		}
	}
	found := ""
	var walk func(cur string, depth int)
	walk = func(cur string, depth int) {
		if found != "" || depth > scanDepth {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return
		}
		for _, want := range haloDedicatedExeNames {
			for _, e := range entries {
				if !e.IsDir() && strings.EqualFold(e.Name(), want) {
					if rel, err := filepath.Rel(dir, filepath.Join(cur, e.Name())); err == nil {
						found = rel
					}
					return
				}
			}
		}
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				walk(filepath.Join(cur, e.Name()), depth+1)
			}
		}
	}
	walk(dir, 0)
	return found
}

// ---------- maps ----------

// haloStockMaps are Halo's built-in multiplayer maps, Blood Gulch first.
var haloStockMaps = []string{"bloodgulch", "sidewinder", "damnation", "ratrace", "prisoner", "hangemhigh",
	"chillout", "carousel", "beavercreek", "boardingaction", "wizard", "putput", "longest", "icefields",
	"deathisland", "dangercanyon", "infinity", "timberland", "gephyrophobia"}

// haloNonMultiplayerMaps are .map files in Halo's maps folder that aren't
// multiplayer maps: shared resources and campaign levels.
var haloNonMultiplayerMaps = map[string]bool{
	"bitmaps": true, "sounds": true, "loc": true, "ui": true,
	"a10": true, "a30": true, "a50": true, "b30": true, "b40": true,
	"c10": true, "c20": true, "c40": true, "d20": true, "d40": true,
}

// haloMapNameRE is what a Halo map name may contain. Halo map names can have
// spaces; quotes, semicolons and line breaks are refused because the name is
// written into the dedicated server's init file.
var haloMapNameRE = regexp.MustCompile(`^[A-Za-z0-9_\- ]{1,64}$`)

func validHaloMapName(name string) bool {
	return haloMapNameRE.MatchString(name) && strings.TrimSpace(name) == name && !strings.Contains(name, "  ")
}

// scanHaloMaps lists the multiplayer maps in Halo's maps folder: every .map
// except resource files and campaign levels.
func scanHaloMaps(root string) []string {
	maps := findChildCI(root, "maps")
	if maps == "" || !tfcIsDir(maps) {
		return nil
	}
	entries, err := os.ReadDir(maps)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".map") {
			continue
		}
		name := e.Name()[:len(e.Name())-len(".map")]
		if haloNonMultiplayerMaps[strings.ToLower(name)] || !validHaloMapName(name) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// ---------- gametypes ----------

// haloGametype is one choice in the host's Halo gametype picker.
type haloGametype struct {
	ID   string `json:"id"`   // name Halo knows, e.g. "team slayer"
	Name string `json:"name"` // label shown in the launcher
}

// haloStockGametypes are Halo's built-in gametypes offered in the picker.
var haloStockGametypes = []haloGametype{
	{"slayer", "Slayer"},
	{"team slayer", "Team Slayer"},
	{"ctf", "CTF"},
	{"oddball", "Oddball"},
	{"king", "King of the Hill"},
	{"race", "Race"},
}

const haloDefaultGametype = "slayer"

// haloSavegameDirs are the folders where Halo keeps custom gametypes (one
// folder per gametype), under the user's documents.
func haloSavegameDirs() []string {
	var bases []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		bases = append(bases, filepath.Join(home, "Documents"), filepath.Join(home, "OneDrive", "Documents"),
			filepath.Join(home, "My Documents"))
	}
	if up := os.Getenv("USERPROFILE"); up != "" {
		bases = append(bases, filepath.Join(up, "Documents"))
	}
	var out []string
	for _, b := range bases {
		for _, game := range []string{"Halo CE", "Halo"} {
			out = append(out, filepath.Join(b, "My Games", game, "savegames"))
		}
	}
	return out
}

// haloCustomGametypes lists custom gametype folders in Halo's savegames folders.
func haloCustomGametypes() []string {
	var out []string
	for _, dir := range haloSavegameDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && validHaloMapName(e.Name()) {
				out = append(out, e.Name())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// haloGametypes is the picker's list: the stock gametypes, then custom ones.
func haloGametypes() []haloGametype {
	out := append([]haloGametype(nil), haloStockGametypes...)
	seen := map[string]bool{}
	for _, g := range out {
		seen[g.ID] = true
	}
	for _, c := range haloCustomGametypes() {
		key := strings.ToLower(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, haloGametype{ID: c, Name: c})
	}
	return out
}

// resolveGametype turns the gametype the host picked into the one to start.
// Empty means Slayer.
func (g *Game) resolveGametype(choice string) (string, error) {
	if g.isCOD4() {
		return resolveCOD4Mode(choice)
	}
	choice = strings.TrimSpace(choice)
	if choice == "" {
		return haloDefaultGametype, nil
	}
	for _, gt := range haloGametypes() {
		if strings.EqualFold(gt.ID, choice) {
			return gt.ID, nil
		}
	}
	return "", mapError("Unknown Halo gametype.")
}

// ---------- init file ----------

// haloQuote quotes a name for a Halo console command when it has spaces.
func haloQuote(s string) string {
	if strings.Contains(s, " ") {
		return `"` + s + `"`
	}
	return s
}

// haloServerName makes a host name safe for sv_name.
func haloServerName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '"' || r == ';' || r < ' ' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" {
		return "LAN Party"
	}
	return name + "'s LAN Party"
}

// haloInitText is the dedicated server's init file for one map and gametype.
func haloInitText(serverName, m, gametype string) string {
	lines := []string{
		"; Generated by LAN Party Launcher",
		"sv_name " + haloQuote(haloServerName(serverName)),
		"sv_public 0",
		fmt.Sprintf("sv_maxplayers %d", haloMaxPlayers),
		"sv_mapcycle_add " + haloQuote(m) + " " + haloQuote(gametype),
		"sv_mapcycle_begin",
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// haloClientHostInitText is the script the host's own Halo runs: it starts
// the chosen map and gametype as a listen server. Only commands the Halo
// client understands go here (no dedicated-server settings).
func haloClientHostInitText(m, gametype string) string {
	if strings.TrimSpace(m) == "" {
		m = haloStockMaps[0]
	}
	if strings.TrimSpace(gametype) == "" {
		gametype = haloDefaultGametype
	}
	return haloClientInitMarker + "\r\nsv_map " + haloQuote(m) + " " + haloQuote(gametype) + "\r\n"
}

// ---------- launch arguments ----------

func hasConnect(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if low == "-connect" || low == "/connect" || strings.HasPrefix(low, "-connect=") || strings.HasPrefix(low, "/connect=") {
			return true
		}
	}
	return false
}

// withHaloConnectDefault appends -connect {host}:2302 to Halo's join
// arguments unless they already connect somewhere.
func withHaloConnectDefault(args []string) []string {
	if hasConnect(args) {
		return args
	}
	return append(append([]string(nil), args...), haloConnectJoinArgs...)
}

// haloHostClientArgs are the host's own Halo arguments when the dedicated
// server runs beside it: client port 2303, then connect to 127.0.0.1:2302.
func haloHostClientArgs(args []string) []string {
	out := append([]string(nil), args...)
	if !hasArg(out, "-cport") {
		out = append(out, "-cport", fmt.Sprint(haloClientPort))
	}
	if !hasConnect(out) {
		out = append(out, "-connect", fmt.Sprintf("127.0.0.1:%d", haloServerPort))
	}
	return out
}

// haloClientHostArgs are the host's own Halo arguments when it hosts the
// match itself: -console, unless already set. Halo's client ignores -exec,
// so none is passed; the match starts from init.txt instead. A leftover
// "-exec lpm_host_init.txt" from older launcher settings is dropped.
func haloClientHostArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		low := strings.ToLower(a)
		if low == "-exec" || low == "/exec" {
			if i+1 < len(args) && strings.EqualFold(filepath.Base(args[i+1]), haloHostInitFile) {
				i++
			} else {
				out = append(out, a)
			}
			continue
		}
		if strings.HasPrefix(low, "-exec=") || strings.HasPrefix(low, "/exec=") {
			if strings.EqualFold(filepath.Base(a[strings.Index(a, "=")+1:]), haloHostInitFile) {
				continue
			}
		}
		out = append(out, a)
	}
	if !hasArg(out, "-console") && !hasArg(out, "/console") {
		out = append(out, "-console")
	}
	return out
}

// haloInitMu serializes changes to Halo's init.txt.
var haloInitMu sync.Mutex

// haloInitManaged reports whether the file at p is an init.txt written by the
// launcher (it carries the marker on its first line).
func haloInitManaged(p string) bool {
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(string(b), "\ufeff"), "\n")
	return strings.EqualFold(strings.TrimSpace(first), haloClientInitMarker)
}

// existingChildCI is findChildCI limited to regular files.
func existingChildCI(dir, name string) string {
	if p := findChildCI(dir, name); p != "" && tfcIsFile(p) {
		return p
	}
	return ""
}

// installHaloClientInit puts the launcher's init.txt (starting map m with
// gametype) in dir, the folder Halo's client starts from. A player's own
// init.txt is first saved as init.txt.lpm-backup, unless a backup is already
// there: after a crash that backup still holds the original.
func installHaloClientInit(dir, m, gametype string) error {
	haloInitMu.Lock()
	defer haloInitMu.Unlock()
	if err := restoreHaloInitLocked(dir); err != nil {
		return err
	}
	initPath := filepath.Join(dir, haloClientInitFile)
	if cur := existingChildCI(dir, haloClientInitFile); cur != "" {
		backup := filepath.Join(dir, haloClientInitBackup)
		if existingChildCI(dir, haloClientInitBackup) == "" {
			b, err := os.ReadFile(cur)
			if err != nil {
				return fmt.Errorf("backing up %s: %w", haloClientInitFile, err)
			}
			if err := os.WriteFile(backup, b, 0o644); err != nil {
				return fmt.Errorf("backing up %s: %w", haloClientInitFile, err)
			}
		}
		initPath = cur
	}
	if err := os.WriteFile(initPath, []byte(haloClientHostInitText(m, gametype)), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", haloClientInitFile, err)
	}
	return nil
}

// restoreHaloInit undoes installHaloClientInit in dir: it puts
// init.txt.lpm-backup back as init.txt, or removes the launcher's init.txt
// when there was no backup. It does nothing when the launcher's init.txt
// isn't there, so it is safe to call before every Halo start; that also
// clears an init.txt left behind when the launcher or Halo crashed while
// hosting.
func restoreHaloInit(dir string) error {
	if dir == "" {
		return nil
	}
	haloInitMu.Lock()
	defer haloInitMu.Unlock()
	return restoreHaloInitLocked(dir)
}

func restoreHaloInitLocked(dir string) error {
	backup := existingChildCI(dir, haloClientInitBackup)
	cur := existingChildCI(dir, haloClientInitFile)
	managed := cur != "" && haloInitManaged(cur)
	if backup == "" {
		if managed {
			if err := os.Remove(cur); err != nil {
				return fmt.Errorf("removing %s: %w", haloClientInitFile, err)
			}
		}
		return nil
	}
	if cur != "" && !managed {
		// The player replaced init.txt themselves since; keep their file.
		return os.Remove(backup)
	}
	target := filepath.Join(dir, haloClientInitFile)
	if cur != "" {
		target = cur
	}
	if err := os.Rename(backup, target); err != nil {
		// Renaming over an existing file fails on some systems; copy instead.
		b, rerr := os.ReadFile(backup)
		if rerr != nil {
			return fmt.Errorf("restoring %s: %w", haloClientInitFile, err)
		}
		if werr := os.WriteFile(target, b, 0o644); werr != nil {
			return fmt.Errorf("restoring %s: %w", haloClientInitFile, werr)
		}
		os.Remove(backup)
	}
	return nil
}

// restoreHaloInitFor cleans up the launcher's init.txt in every folder Halo
// might start from: the game folder and the folder holding Halo's program.
func (g *Game) restoreHaloInitFor() {
	seen := map[string]bool{}
	for _, d := range []string{g.dir(), g.haloRoot(), g.command(g.clientExe(), nil).Dir} {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		if err := restoreHaloInit(d); err != nil {
			log.Printf("Halo: %v", err)
		}
	}
}

// hostHaloClient starts the host's own Halo straight into the chosen map and
// gametype as a listen server, using the launcher's init.txt in the folder
// Halo runs from. The player's own init.txt is restored when Halo closes.
func (g *Game) hostHaloClient(sess *gameSession, name, m, gametype string, done func(error)) (*gameSession, error) {
	exe := g.clientExe()
	args := haloClientHostArgs(g.applyDisplayArgs(g.expandFor(g.HostArgs, name, "127.0.0.1")))
	client := g.command(exe, args)
	dir := client.Dir
	if err := installHaloClientInit(dir, m, gametype); err != nil {
		return nil, err
	}
	if err := client.Start(); err != nil {
		restoreHaloInit(dir)
		return nil, fmt.Errorf("starting %s: %w", exe, err)
	}
	g.placeGameWindow(client)
	sess.add(client)
	go func() {
		err := client.Wait()
		sess.killAll()
		if rerr := restoreHaloInit(dir); rerr != nil {
			log.Printf("Halo: %v", rerr)
		}
		done(err)
	}()
	return sess, nil
}

// haloDedicatedArgs are the dedicated server's arguments.
func haloDedicatedArgs(initPath string) []string {
	return []string{"-port", fmt.Sprint(haloServerPort), "-exec", initPath}
}

// hostHaloDedicated starts Halo's dedicated server on the chosen map and
// gametype, then the host's Halo connected to it.
func (g *Game) hostHaloDedicated(sess *gameSession, ded, name, m, gametype string, done func(error)) (*gameSession, error) {
	dedPath := filepath.Join(g.dir(), normPath(ded))
	dedDir := filepath.Dir(dedPath)
	initPath := filepath.Join(dedDir, haloInitFile)
	if err := os.WriteFile(initPath, []byte(haloInitText(name, m, gametype)), 0o644); err != nil {
		return nil, fmt.Errorf("writing %s: %w", haloInitFile, err)
	}
	server := exec.Command(dedPath, haloDedicatedArgs(initPath)...)
	server.Dir = dedDir
	if err := server.Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", filepath.Base(ded), err)
	}
	sess.add(server)
	serverDone := make(chan struct{})
	go func() { server.Wait(); close(serverDone) }()
	select {
	case <-time.After(haloServerWait): // let the server load the map and open its port
	case <-serverDone:
		sess.killAll()
		return nil, fmt.Errorf("%s stopped right after starting. Check that UDP port %d is free.", filepath.Base(ded), haloServerPort)
	}

	exe := g.clientExe()
	args := haloHostClientArgs(g.applyDisplayArgs(g.expandFor(g.HostArgs, name, "127.0.0.1")))
	client := g.command(exe, args)
	if err := client.Start(); err != nil {
		sess.killAll()
		return nil, fmt.Errorf("starting %s: %w", exe, err)
	}
	g.placeGameWindow(client)
	sess.add(client)
	go func() {
		err := client.Wait()
		sess.killAll() // the host quit, so the match is over
		done(err)
	}()
	go func() {
		<-serverDone
		if !sess.isStopped() {
			// The dedicated server closed: end the match.
			sess.killAll()
		}
	}()
	return sess, nil
}
