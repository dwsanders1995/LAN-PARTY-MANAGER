package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// maxLocalPlayers is how many people can play on one launcher PC: one on
// keyboard and mouse and up to three on controllers, or any other mix.
const maxLocalPlayers = 4

// localPlayer is one person playing on this launcher PC. The first is the
// person who entered the lobby; the others joined from their controller (or
// the keyboard) in the lobby. Each is tied to the device they joined with.
type localPlayer struct {
	Name    string `json:"name"`
	Dev     string `json:"dev"`               // "kbm" (keyboard and mouse) or "pad" (controller)
	Pad     int    `json:"pad"`               // gamepad index, for "pad"
	PadID   string `json:"padId,omitempty"`   // gamepad id string, for "pad"
	Monitor string `json:"monitor,omitempty"` // split-screen monitor for this player (device id; empty = automatic)
	joined  time.Time
}

// handleLocals adds, removes or re-binds a local player on this PC.
func (a *App) handleLocals(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	var req struct {
		Action  string
		Slot    int
		Name    string
		Dev     string
		Pad     int
		PadID   string
		Monitor *string
	}
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if req.Dev != "pad" {
		req.Dev = "kbm"
		req.Pad, req.PadID = -1, ""
	}
	req.PadID = truncateRunes(req.PadID, 120)
	a.mu.Lock()
	msg := ""
	padTaken := func(skip int) bool {
		for i, lp := range a.locals {
			if i == skip {
				continue
			}
			if req.Dev == "kbm" && lp.Dev == "kbm" {
				return true
			}
			if req.Dev == "pad" && lp.Dev == "pad" && lp.Pad == req.Pad {
				return true
			}
		}
		return false
	}
	switch req.Action {
	case "add":
		name := cleanName(req.Name)
		switch {
		case name == "":
			msg = "Type a name for the new player."
		case len(a.locals) >= maxLocalPlayers:
			msg = fmt.Sprintf("This PC already has %d players.", maxLocalPlayers)
		case padTaken(-1):
			msg = "That device already belongs to a player on this PC."
		default:
			for _, lp := range a.locals {
				if strings.EqualFold(lp.Name, name) {
					msg = "Someone on this PC already uses that name."
				}
			}
		}
		if msg == "" {
			a.locals = append(a.locals, localPlayer{Name: name, Dev: req.Dev, Pad: req.Pad, PadID: req.PadID, joined: time.Now()})
		}
		if msg == "" {
			defer a.announce(fmt.Sprintf("* %s joined the lobby (%s)", name, devLabel(req.Dev)))
		}
	case "remove":
		if req.Slot <= 0 || req.Slot >= len(a.locals) {
			msg = "That player can't be removed here."
		} else {
			gone := a.locals[req.Slot].Name
			a.locals = append(a.locals[:req.Slot], a.locals[req.Slot+1:]...)
			defer a.announce("* " + gone + " left the lobby")
		}
	case "monitor":
		// Choose which monitor this local player uses in split screen.
		if req.Slot < 0 || req.Slot >= len(a.locals) {
			msg = "Unknown player."
		} else if req.Monitor == nil || len(*req.Monitor) > 64 {
			msg = "Unknown monitor."
		} else {
			a.locals[req.Slot].Monitor = strings.TrimSpace(*req.Monitor)
		}
	case "device":
		if req.Slot < 0 || req.Slot >= len(a.locals) {
			msg = "Unknown player."
		} else if padTaken(req.Slot) {
			msg = "That device already belongs to a player on this PC."
		} else {
			lp := &a.locals[req.Slot]
			lp.Dev, lp.Pad, lp.PadID = req.Dev, req.Pad, req.PadID
		}
	default:
		msg = "Unknown action."
	}
	a.mu.Unlock()
	if msg != "" {
		apiError(w, msg)
		return
	}
	a.lobby.sendHello()
	writeJSON(w, map[string]any{"ok": true})
}

func devLabel(dev string) string {
	if dev == "pad" {
		return "controller"
	}
	return "keyboard & mouse"
}

// setFirstLocal makes name the first local player, keeping the others.
// The caller holds a.mu.
func (a *App) setFirstLocal(name string) {
	if len(a.locals) == 0 {
		a.locals = []localPlayer{{Name: name, Dev: "kbm", Pad: -1, joined: time.Now()}}
		return
	}
	if a.locals[0].Name != name {
		a.locals[0].Name = name
		a.locals[0].joined = time.Now()
	}
	// a second player with the same name would be confusing in game
	for i := len(a.locals) - 1; i > 0; i-- {
		if strings.EqualFold(a.locals[i].Name, name) {
			a.locals = append(a.locals[:i], a.locals[i+1:]...)
		}
	}
}

// localsParam is what a browser game needs to know about this PC's
// players: their names and devices, for split screen.
func (a *App) localsParam() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.locals) <= 1 && (len(a.locals) == 0 || a.locals[0].Dev == "kbm") {
		return ""
	}
	type lp struct {
		N  string `json:"n"`
		D  string `json:"d"`
		P  int    `json:"p"`
		ID string `json:"id,omitempty"`
	}
	var out []lp
	for _, l := range a.locals {
		out = append(out, lp{l.Name, l.Dev, l.Pad, l.PadID})
	}
	data, _ := json.Marshal(out)
	return string(data)
}

// gameURLWithLocals is gameURL plus this PC's local players.
func (a *App) gameURLWithLocals(host string, port int, name string) string {
	u := gameURL(host, port, name)
	if p := a.localsParam(); p != "" {
		u += "&locals=" + url.QueryEscape(p)
	}
	return u
}

// ---------- game folder scan ----------

// handleScan checks every game folder again right away.
func (a *App) handleScan(w http.ResponseWriter, r *http.Request) {
	if a.session(r) == nil {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return
	}
	found := a.rescan()
	writeJSON(w, map[string]any{"ok": true, "found": found})
}

// rescan forgets earlier folder scans, checks every game folder, and tells
// the lobby if what's ready changed. It returns how many games were found.
func (a *App) rescan() int {
	before := strings.Join(a.sync.ReadyGameIDs(), ",")
	rescanGames()
	n := 0
	for i := range a.cfg.Games {
		g := &a.cfg.Games[i]
		if !g.Browser() && len(g.MissingFiles(false)) == 0 {
			n++
		}
	}
	if strings.Join(a.sync.ReadyGameIDs(), ",") != before {
		a.lobby.sendHello()
		a.sync.Notify()
	}
	return n
}

// WatchGames scans the game folders every so often, so a game copied into
// the GAMES folder shows up without pressing Scan.
func (a *App) WatchGames() {
	for range time.Tick(15 * time.Second) {
		a.rescan()
	}
}

// ---------- scoreboard ----------

func boardPath() string { return filepath.Join(exeDir(), "scoreboard.json") }

func loadBoard(path string) []BoardRow {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var f struct {
		Players []BoardRow `json:"players"`
	}
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	return f.Players
}

func (a *App) saveBoard() {
	if a.boardFile == "" {
		return
	}
	a.mu.Lock()
	data, _ := json.MarshalIndent(map[string]any{"players": a.board}, "", "  ")
	a.mu.Unlock()
	os.WriteFile(a.boardFile, data, 0o644)
}

func sortBoard(rows []BoardRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Wins != rows[j].Wins {
			return rows[i].Wins > rows[j].Wins
		}
		return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
	})
}

// boardRows is the scoreboard to show: this host's, or the host's this
// client is connected to.
func (a *App) boardRows(peers []Peer) []BoardRow {
	if a.isHost() {
		a.mu.Lock()
		defer a.mu.Unlock()
		return append([]BoardRow{}, a.board...)
	}
	if hp := findHostPeer(peers); hp != nil {
		return hp.Board
	}
	return []BoardRow{}
}

// addWin changes name's wins at gameID by delta (+1 or -1).
func (a *App) addWin(name, gameID string, delta int) bool {
	name = cleanName(name)
	if name == "" {
		return false
	}
	a.mu.Lock()
	idx := -1
	for i := range a.board {
		if strings.EqualFold(a.board[i].Name, name) {
			idx = i
			break
		}
	}
	if idx < 0 {
		if delta <= 0 {
			a.mu.Unlock()
			return false
		}
		a.board = append(a.board, BoardRow{Name: name, Games: map[string]int{}})
		idx = len(a.board) - 1
	}
	row := &a.board[idx]
	if row.Games == nil {
		row.Games = map[string]int{}
	}
	if delta < 0 {
		if row.Wins == 0 {
			a.mu.Unlock()
			return false
		}
		row.Wins--
		if gameID != "" && row.Games[gameID] > 0 {
			row.Games[gameID]--
		} else {
			for id, n := range row.Games { // take it off any game
				if n > 0 {
					row.Games[id]--
					break
				}
			}
		}
	} else {
		row.Wins++
		if gameID != "" {
			row.Games[gameID]++
		}
	}
	for id, n := range row.Games {
		if n <= 0 {
			delete(row.Games, id)
		}
	}
	if row.Wins == 0 {
		a.board = append(a.board[:idx], a.board[idx+1:]...)
	}
	sortBoard(a.board)
	a.mu.Unlock()
	a.saveBoard()
	a.lobby.sendHello()
	return true
}

// recordMatchWin records an Overcharge match won by a person (not a bot).
func (a *App) recordMatchWin(winner string) {
	if !a.isHost() || winner == "" {
		return
	}
	// the arena adds #2 to a name already taken in the match
	if i := strings.LastIndex(winner, "#"); i > 0 {
		winner = winner[:i]
	}
	if a.addWin(winner, "overcharge", 1) {
		a.announce(fmt.Sprintf("* %s won an Overcharge match (scoreboard updated)", winner))
	}
}

// handleScore lets the host record (or take back) a win for a player.
func (a *App) handleScore(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host keeps the scoreboard.")
		return
	}
	var req struct {
		Name, Game string
		Delta      int
		Reset      bool
	}
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if req.Reset {
		a.mu.Lock()
		a.board = []BoardRow{}
		a.mu.Unlock()
		a.saveBoard()
		a.lobby.sendHello()
		a.announce("* " + s.name + " reset the scoreboard")
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	g := a.cfg.game(req.Game)
	gameName := ""
	if g != nil {
		gameName = g.Name
	} else {
		req.Game = ""
	}
	delta := 1
	if req.Delta < 0 {
		delta = -1
	}
	if !a.addWin(req.Name, req.Game, delta) {
		apiError(w, "Pick a player first.")
		return
	}
	name := cleanName(req.Name)
	switch {
	case delta < 0:
		a.announce(fmt.Sprintf("* %s took a win back from %s", s.name, name))
	case gameName != "":
		a.announce(fmt.Sprintf("* %s won %s (recorded by %s)", name, gameName, s.name))
	default:
		a.announce(fmt.Sprintf("* %s won a match (recorded by %s)", name, s.name))
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- addresses ----------

// lanIPs lists this PC's IPv4 addresses that other PCs can connect to,
// home-network addresses first.
func lanIPs() []string {
	var private, other []string
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(ifc.Name)
		virtual := strings.Contains(name, "vethernet") || strings.Contains(name, "virtualbox") ||
			strings.Contains(name, "vmware") || strings.Contains(name, "docker") || strings.Contains(name, "wsl")
		addrs, _ := ifc.Addrs()
		for _, ad := range addrs {
			ipn, ok := ad.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || ipn.IP.IsLinkLocalUnicast() {
				continue
			}
			if ipn.IP.IsPrivate() && !virtual {
				private = append(private, ipn.IP.String())
			} else {
				other = append(other, ipn.IP.String())
			}
		}
	}
	return append(private, other...)
}

// ---------- reaching the host's game ----------

// canReach reports whether a TCP connection to host:port opens, trying for
// up to about wait.
func canReach(host string, port int, wait time.Duration) bool {
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	deadline := time.Now().Add(wait)
	for {
		c, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err == nil {
			c.Close()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Second)
	}
}

// unreachableURL is this launcher's page explaining that the host's game
// port can't be reached, shown instead of a blank window.
func (a *App) unreachableURL(host string, port int, target string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/unreachable.html?host=%s&port=%d&to=%s", a.port, url.QueryEscape(host), port, url.QueryEscape(target))
}

// reachCheck is replaced in tests.
var reachCheck = canReach

// ---------- public address ----------

// publicIPURL answers with this network's public IP address as plain text.
var publicIPURL = "https://api.ipify.org"

// WatchPublicIP looks up the host network's public IP address, which
// players outside the network connect to, and again every 10 minutes.
func (a *App) WatchPublicIP() {
	for {
		if ip := lookupPublicIP(); ip != "" {
			a.mu.Lock()
			a.publicIP = ip
			a.mu.Unlock()
			time.Sleep(10 * time.Minute)
		} else {
			a.mu.Lock()
			a.publicTried = true
			a.mu.Unlock()
			time.Sleep(time.Minute)
		}
	}
}

func lookupPublicIP() string {
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(publicIPURL)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var buf [64]byte
	n, _ := resp.Body.Read(buf[:])
	ip := net.ParseIP(strings.TrimSpace(string(buf[:n])))
	if ip == nil || ip.To4() == nil {
		return ""
	}
	return ip.String()
}
