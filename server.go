package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"lanlauncher/arena"
)

//go:embed web
var webFiles embed.FS

var errUnsupportedMediaType = errors.New("Content-Type must be application/json")

// session is one lobby page: the PC's own player (opened from this computer)
// or a browser player on another computer.
type session struct {
	token    string
	name     string
	native   bool // opened on this PC, so it can start games installed here
	lastSeen time.Time
	joined   time.Time
}

type chatLine struct {
	Seq  int    `json:"seq"`
	Time string `json:"time"`
	Text string `json:"text"`
}

// App holds the launcher's state and serves the lobby page.
type App struct {
	role          string
	cfg           Config
	lobby         *Lobby
	port          int
	sync          *SyncManager
	clientExePath string
	arena         *arena.Server // Overcharge match server, running while this PC hosts it

	mu          sync.Mutex
	sessions    map[string]*session
	chat        []chatLine
	chatSeq     int
	chatCleared int // chatSeq when the chat was last cleared
	inGame      bool
	starting    bool         // Start was pressed and the game is being launched
	prevStatus  string       // status before "Preparing <game>..."
	prepStatus  string       // the "Preparing <game>..." status currently shown, if any
	status      string       // what this PC is doing, shown on its lobby page
	gameName    string       // game running on this PC, if any
	activeGame  *gameSession // running game process(es) on this PC, if any

	kickedPages    map[string]string // token of a removed lobby page -> message it shows
	locating       map[string]bool   // games whose files are being copied from the player's own install
	joinedSessions map[string]bool   // host launch sessions this client has already joined

	locals      []localPlayer // people playing on this PC; the first entered the lobby
	board       []BoardRow    // scoreboard, kept by the host
	boardFile   string        // where the scoreboard is saved ("" keeps it in memory)
	arenaGen    int           // counts Overcharge matches hosted here
	publicIP    string        // the host network's public address, once looked up
	publicTried bool          // a lookup of the public address has failed
	music       *music        // Spotify playlist and song requests, kept by the host

	saveCfg func(Config) error
	onQuit  func()   // called when this PC's player leaves the lobby
	audio   audioHub // the host's Spotify sound, streamed to players
}

func NewApp(cfg Config, lobby *Lobby, port int) *App {
	return NewAppWithRole(cfg, lobby, port, lobby.Role())
}

func NewAppWithRole(cfg Config, lobby *Lobby, port int, r string) *App {
	r = normalizeRole(r)
	a := &App{
		role:           r,
		cfg:            cfg,
		lobby:          lobby,
		port:           port,
		sessions:       map[string]*session{},
		status:         "Waiting in the lobby.",
		saveCfg:        saveConfig,
		kickedPages:    map[string]string{},
		locating:       map[string]bool{},
		joinedSessions: map[string]bool{},
	}
	a.sync = NewSyncManagerWithRole(cfg.Games, r, a.onSyncUpdate)
	a.sync.gameRunning = a.gameRunning
	arenaCfg := arena.DefaultConfig()
	arenaCfg.MinPlayers = cfg.OverchargeBots
	if cfg.OverchargeRules != nil {
		arenaCfg.Rules = *cfg.OverchargeRules
	}
	a.arena = arena.New(arenaCfg)
	a.arena.OnRulesChange = func(r arena.Rules) {
		a.mu.Lock()
		a.cfg.OverchargeRules = &r
		cfg := a.cfg
		a.mu.Unlock()
		if a.saveCfg != nil {
			a.saveCfg(cfg)
		}
	}
	a.arena.OnMatchEnd = func(winner string, human bool) {
		if human {
			a.recordMatchWin(winner)
		}
	}
	a.arena.OnEndRequested = func(by string) {
		a.endBrowserGame(by + " (the host) ended the game.")
	}
	a.music = newMusic(cfg)
	lobby.LocalMusic = func() *MusicInfo { return a.musicInfo(a.lobbySize()) }
	lobby.LocalBoard = func() []BoardRow {
		a.mu.Lock()
		defer a.mu.Unlock()
		return append([]BoardRow(nil), a.board...)
	}
	a.arena.OnBotsChange = func(n int) {
		a.mu.Lock()
		a.cfg.OverchargeBots = n
		cfg := a.cfg
		a.mu.Unlock()
		if a.saveCfg != nil {
			a.saveCfg(cfg)
		}
	}
	lobby.LocalPlayers = a.localPlayers
	lobby.LocalSyncInfo = func() (int, []string, string) {
		return a.port, a.sync.ReadyGameIDs(), a.sync.SyncingGameID()
	}
	lobby.OnChange = func() {
		a.sync.Notify()
		a.maybeAutoJoinLate()
	}
	lobby.OnChat = func(line string) { a.addChat(line) }
	lobby.OnLaunch = a.onLaunch
	lobby.OnKicked = a.onKicked
	lobby.OnClearChat = a.clearChat
	lobby.OnSecondHost = func(peer Peer) {
		who := peer.Name
		if who == "" {
			who = peer.IP
		}
		a.addChat(fmt.Sprintf("* Warning: another Host launcher (%s at %s) is running on the LAN. Only one PC should host.", who, peer.IP))
	}
	return a
}

func (a *App) isHost() bool {
	return isHostRole(a.role) && !a.lobby.Linked()
}

// StartSync starts the background LAN game-file auto-sync loop.
func (a *App) StartSync() {
	a.sync.Start(a.lobby.Peers)
}

// StopSync stops the background LAN game-file auto-sync loop.
func (a *App) StopSync() {
	a.sync.Stop()
}

func (a *App) onSyncUpdate(gameID string, finishedReady bool, sourcePeer string) {
	if finishedReady {
		rescanGames()
		if g := a.cfg.game(gameID); g != nil {
			a.addChat(fmt.Sprintf("* %s game files are up to date with %s", g.Name, sourcePeer))
		}
	}
	a.lobby.sendHello()
	if finishedReady {
		a.maybeAutoJoinLate()
	}
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	mux.Handle("/", noStore(http.FileServer(http.FS(static))))
	mux.HandleFunc("GET /download/client.exe", a.handleDownloadClient)
	mux.HandleFunc("GET /download/launcher.exe", a.handleDownloadClient)
	mux.HandleFunc("GET /api/info", a.handleInfo)
	mux.HandleFunc("POST /api/join", a.handleJoin)
	mux.HandleFunc("GET /api/state", a.handleState)
	mux.HandleFunc("POST /api/chat", a.handleChat)
	mux.HandleFunc("POST /api/start", a.handleStart)
	mux.HandleFunc("POST /api/stop", a.handleStop)
	mux.HandleFunc("POST /api/joingame", a.handleJoinGame)
	mux.HandleFunc("POST /api/leave", a.handleLeave)
	mux.HandleFunc("POST /api/kick", a.handleKick)
	mux.HandleFunc("POST /api/overchargemode", a.handleOverchargeMode)
	mux.HandleFunc("POST /api/overchargesize", a.handleOverchargeSize)
	mux.HandleFunc("POST /api/clearchat", a.handleClearChat)
	mux.HandleFunc("POST /api/locate", a.handleLocate)
	mux.HandleFunc("POST /api/gamefolder", a.handleGameFolder)
	mux.HandleFunc("POST /api/sync", a.handleSync)
	mux.HandleFunc("GET /api/games/manifest", a.handleGamesManifest)
	mux.HandleFunc("GET /api/games/file", a.handleGamesFile)
	mux.HandleFunc("POST /api/locals", a.handleLocals)
	mux.HandleFunc("POST /api/display", a.handleDisplay)
	mux.HandleFunc("POST /api/scan", a.handleScan)
	mux.HandleFunc("POST /api/score", a.handleScore)
	mux.HandleFunc("GET /api/music/search", a.handleMusicSearch)
	mux.HandleFunc("POST /api/music/request", a.handleMusicRequest)
	mux.HandleFunc("POST /api/music/vote", a.handleMusicVote)
	mux.HandleFunc("GET /api/music/listen", a.handleMusicListen)
	mux.HandleFunc("POST /api/music/skip", a.handleMusicSkip)
	mux.HandleFunc("POST /api/music/volume", a.handleMusicVolume)
	mux.HandleFunc("POST /api/music/control", a.handleMusicControl)
	mux.HandleFunc("POST /api/music/play", a.handleMusicPlay)
	mux.HandleFunc("POST /api/music/setup", a.handleMusicSetup)
	mux.HandleFunc("GET /api/music/connect", a.handleMusicConnect)
	mux.HandleFunc("GET /api/music/callback", a.handleMusicCallback)
	return mux
}

func isLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func hasJSONContentType(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func readJSON(r *http.Request, v any) error {
	if !hasJSONContentType(r) {
		return errUnsupportedMediaType
	}
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10)).Decode(v)
}

func writeJSONReadError(w http.ResponseWriter, err error) {
	if errors.Is(err, errUnsupportedMediaType) {
		http.Error(w, err.Error(), http.StatusUnsupportedMediaType)
		return
	}
	http.Error(w, "bad request", http.StatusBadRequest)
}

// session looks up the caller by token and marks them as still here.
func (a *App) session(r *http.Request) *session {
	token := r.Header.Get("X-Token")
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[token]
	if s != nil {
		s.lastSeen = time.Now()
	}
	return s
}

// launcherExeName is the one-exe launcher's file name for this version,
// such as LANParty-v1.7.2.exe.
func launcherExeName() string {
	if version == "" || version == "dev" {
		return "LANParty.exe"
	}
	return "LANParty-" + version + ".exe"
}

// handleDownloadClient serves LANPartyClient.exe from the Host so friends on
// the LAN always download the Client launcher, never a second Host.
func (a *App) handleDownloadClient(w http.ResponseWriter, r *http.Request) {
	if !a.isHost() {
		http.NotFound(w, r)
		return
	}
	if unified {
		// one exe for everyone: friends download this same launcher and pick Join
		self, err := os.Executable()
		if err != nil {
			http.Error(w, "could not find the launcher exe", http.StatusInternalServerError)
			return
		}
		f, err := os.Open(self)
		if err != nil {
			http.Error(w, "could not open the launcher exe", http.StatusInternalServerError)
			return
		}
		defer f.Close()
		info, _ := f.Stat()
		name := launcherExeName()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, name, info.ModTime(), f)
		return
	}
	if len(embeddedClientExe) > 0 {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="LANPartyClient.exe"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "LANPartyClient.exe", time.Time{}, bytes.NewReader(embeddedClientExe))
		return
	}
	path := a.clientExePath
	if path == "" {
		path = filepath.Join(exeDir(), "LANPartyClient.exe")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, "LANPartyClient.exe is not bundled in this build", http.StatusServiceUnavailable)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "could not open LANPartyClient.exe", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="LANPartyClient.exe"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "LANPartyClient.exe", info.ModTime(), f)
}

func (a *App) handleGamesManifest(w http.ResponseWriter, r *http.Request) {
	if !a.isHost() {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, a.sync.BuildManifest())
}

func (a *App) handleGamesFile(w http.ResponseWriter, r *http.Request) {
	if !a.isHost() {
		http.NotFound(w, r)
		return
	}
	gameID := r.URL.Query().Get("game")
	relPath := r.URL.Query().Get("path")
	absPath, info, err := a.sync.ResolveGameFile(gameID, relPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "invalid file path", http.StatusBadRequest)
		return
	}
	f, err := os.Open(absPath)
	if err != nil {
		http.Error(w, "could not read game file", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (a *App) handleSync(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	var req struct{ Game string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	started, err := a.sync.TriggerSync(strings.TrimSpace(req.Game), a.lobby.Peers())
	if err != nil {
		apiError(w, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "started": started})
}

// noStore disables browser caching so an upgraded launcher never shows stale UI files.
func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// handleInfo tells the landing page whether it runs on this PC, and what
// this PC's player used last time.
func (a *App) handleInfo(w http.ResponseWriter, r *http.Request) {
	info := map[string]any{"native": isLoopback(r), "role": a.role, "version": version}
	if isLoopback(r) {
		a.mu.Lock()
		info["name"] = a.cfg.PlayerName
		if !isHostRole(a.role) {
			info["address"] = previousAddress(a.cfg)
		}
		a.mu.Unlock()
	}
	writeJSON(w, info)
}

func (a *App) handleJoin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Address string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	name := cleanName(req.Name)
	if name == "" {
		http.Error(w, "Please type a name first.", http.StatusBadRequest)
		return
	}
	address := ""
	if !isHostRole(a.role) {
		address = strings.TrimSpace(req.Address)
		if isLoopback(r) {
			if err := a.lobby.SetRemote(address); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
	}
	s := &session{token: newID() + newID(), name: name, native: isLoopback(r), lastSeen: time.Now(), joined: time.Now()}
	a.mu.Lock()
	if s.native {
		// Enforce a single native session per PC so repeated local joins
		// replace the previous local session instead of piling up ghosts.
		for tok, existing := range a.sessions {
			if existing.native {
				delete(a.sessions, tok)
			}
		}
		a.lobby.SetName(name)
		a.setFirstLocal(name)
		a.cfg.PlayerName, a.cfg.LobbyAddress = name, address
		rememberAddress(&a.cfg, address)
		if a.saveCfg != nil {
			a.saveCfg(a.cfg)
		}
	}
	a.sessions[s.token] = s
	a.mu.Unlock()
	where := "from a browser"
	if s.native {
		where = "on a launcher PC"
	}
	a.announce(fmt.Sprintf("* %s joined the lobby %s", name, where))
	writeJSON(w, map[string]any{"token": s.token})
}

func (a *App) handleLeave(w http.ResponseWriter, r *http.Request) {
	if !hasJSONContentType(r) {
		http.Error(w, errUnsupportedMediaType.Error(), http.StatusUnsupportedMediaType)
		return
	}
	s := a.session(r)
	if s == nil {
		return
	}
	a.mu.Lock()
	delete(a.sessions, s.token)
	a.mu.Unlock()
	a.announce("* " + s.name + " left the lobby")
	if s.native && a.onQuit != nil {
		go a.onQuit()
	}
}

// handleClearChat lets the host empty the chat on every launcher in the lobby.
func (a *App) handleClearChat(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host can clear the chat.")
		return
	}
	a.clearChat(s.name)
	a.lobby.ClearChat()
	writeJSON(w, map[string]any{"ok": true})
}

// clearChat empties this launcher's chat history and notes who cleared it.
// Seq keeps counting up, so pages showing the old lines can tell they're gone.
func (a *App) clearChat(by string) {
	a.mu.Lock()
	a.chat = nil
	a.chatCleared = a.chatSeq
	a.mu.Unlock()
	if by == "" {
		by = "The host"
	}
	a.addChat("* " + by + " cleared the chat")
}

// handleOverchargeMode lets the host pick Overcharge's game mode from the
// lobby's game list. It's saved with the other Overcharge rules.
func (a *App) handleOverchargeMode(w http.ResponseWriter, r *http.Request) {
	if a.nativeSession(w, r) == nil {
		return
	}
	var req struct{ Mode string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host can change the game mode.")
		return
	}
	if !slices.Contains(arena.Modes, req.Mode) {
		apiError(w, "Unknown game mode.")
		return
	}
	a.changeOverchargeRules(func(r *arena.Rules) { r.Mode = req.Mode })
	writeJSON(w, map[string]any{"ok": true})
}

// handleOverchargeSize lets the host pick Overcharge's map size from the
// lobby's game list.
func (a *App) handleOverchargeSize(w http.ResponseWriter, r *http.Request) {
	if a.nativeSession(w, r) == nil {
		return
	}
	var req struct{ Size string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host can change the map size.")
		return
	}
	if !slices.Contains(arena.MapSizes, req.Size) {
		apiError(w, "Unknown map size.")
		return
	}
	a.changeOverchargeRules(func(r *arena.Rules) { r.MapSize = req.Size })
	writeJSON(w, map[string]any{"ok": true})
}

// changeOverchargeRules changes Overcharge's match settings and saves them.
func (a *App) changeOverchargeRules(change func(r *arena.Rules)) {
	rules := a.arena.Rules()
	change(&rules)
	a.arena.SetRules(rules)
	rules = a.arena.Rules()
	a.mu.Lock()
	a.cfg.OverchargeRules = &rules
	cfg := a.cfg
	a.mu.Unlock()
	if a.saveCfg != nil {
		a.saveCfg(cfg)
	}
}

// handleDisplay saves this PC's global display settings (monitor, mode,
// resolution, refresh rate, split-screen layout) in launcher.json. Each PC
// has its own monitor, so hosts and clients alike can change it. Games use
// the resolution and refresh rate through {width}, {height}, {refresh} and {fps}.
// Fields left out keep their saved values.
func (a *App) handleDisplay(w http.ResponseWriter, r *http.Request) {
	if a.nativeSession(w, r) == nil {
		return
	}
	var req struct {
		Width       *int    `json:"width"`
		Height      *int    `json:"height"`
		Refresh     *int    `json:"refresh"`
		FPS         *int    `json:"fps"`
		Monitor     *string `json:"monitor"`
		Mode        *string `json:"mode"`
		SplitLayout *string `json:"splitLayout"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if req.Refresh == nil {
		req.Refresh = req.FPS
	}
	a.mu.Lock()
	d := a.cfg.display()
	a.mu.Unlock()
	if req.Width != nil {
		d.Width = *req.Width
	}
	if req.Height != nil {
		d.Height = *req.Height
	}
	if req.Refresh != nil {
		d.Refresh = *req.Refresh
	}
	if (req.Width != nil && d.Width == 0) || (req.Height != nil && d.Height == 0) || (req.Refresh != nil && d.Refresh == 0) {
		apiError(w, "Send the resolution width, height and refresh rate.")
		return
	}
	if err := d.validate(); err != nil {
		apiError(w, err.Error())
		return
	}
	if req.Monitor != nil {
		m := strings.TrimSpace(*req.Monitor)
		if len(m) > 64 {
			apiError(w, "Unknown monitor.")
			return
		}
		d.Monitor = m
	}
	if req.Mode != nil {
		m := strings.ToLower(strings.TrimSpace(*req.Mode))
		if !validDisplayMode(m) {
			apiError(w, "Display mode must be borderless, windowed or fullscreen.")
			return
		}
		d.Mode = m
	}
	if req.SplitLayout != nil {
		l := strings.ToLower(strings.TrimSpace(*req.SplitLayout))
		if l != "" && l != splitLayoutPerMonitor && l != splitLayoutSingle {
			apiError(w, "Split-screen layout must be per-monitor or single.")
			return
		}
		d.SplitLayout = l
	}
	d = d.effective()
	a.mu.Lock()
	a.cfg.DisplayWidth, a.cfg.DisplayHeight, a.cfg.DisplayRefresh = d.Width, d.Height, d.Refresh
	a.cfg.DisplayMonitor, a.cfg.DisplayMode, a.cfg.SplitLayout = d.Monitor, d.Mode, d.SplitLayout
	cfg := a.cfg
	a.mu.Unlock()
	if a.saveCfg != nil {
		if err := a.saveCfg(cfg); err != nil {
			apiError(w, "Could not save the display settings: "+err.Error())
			return
		}
	}
	setDisplay(d)
	writeJSON(w, map[string]any{"ok": true, "display": d})
}

// handleKick lets the host (the player at a launcher PC that did not join
// another lobby by address) remove someone from the lobby.
func (a *App) handleKick(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	var req struct{ Key string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host can remove players.")
		return
	}
	parts := strings.Split(req.Key, "\x00")
	switch {
	case len(parts) == 2 && parts[0] == "local":
		if !a.removeWebPlayer(parts[1], s.name) {
			apiError(w, "That player already left.")
			return
		}
	case len(parts) == 3 && parts[0] == "peer":
		var target *Peer
		for _, p := range a.lobby.Peers() {
			if p.ID == parts[1] {
				target = &p
				break
			}
		}
		name := parts[2]
		if target == nil || (name == "" && len(target.Players) == 0) {
			apiError(w, "That player already left.")
			return
		}
		if name == "" {
			name = target.Players[0].Name
		}
		a.lobby.Kick(target.ID, parts[2])
		a.announce(fmt.Sprintf("* %s removed %s from the lobby", s.name, name))
	default:
		apiError(w, "Unknown player.")
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// dropWebSessions removes the browser players called name from this
// launcher and tells their pages why. It reports whether any were here.
func (a *App) dropWebSessions(name, by string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	found := false
	for tok, sess := range a.sessions {
		if sess.native || sess.name != name {
			continue
		}
		delete(a.sessions, tok)
		a.kickedPages[tok] = kickedMessage(by)
		found = true
	}
	return found
}

func kickedMessage(by string) string {
	return by + " removed you from the lobby. Enter your name to rejoin."
}

// removeWebPlayer drops a browser player on this launcher. They can rejoin
// right away. It reports whether they were here.
func (a *App) removeWebPlayer(name, by string) bool {
	found := a.dropWebSessions(name, by)
	if found {
		a.announce(fmt.Sprintf("* %s removed %s from the lobby", by, name))
	}
	return found
}

// onKicked runs when a host removes this PC's player (player "") or one of
// the browser players on this launcher. Either can rejoin right away.
func (a *App) onKicked(player, by string) {
	if player != "" {
		a.dropWebSessions(player, by)
		return
	}
	a.mu.Lock()
	for tok := range a.sessions {
		delete(a.sessions, tok)
		a.kickedPages[tok] = kickedMessage(by)
	}
	a.mu.Unlock()
	a.lobby.SetRemote("")
	a.addChat("* " + by + " removed you from the lobby")
}

type playerView struct {
	Name       string   `json:"name"`
	Role       string   `json:"role,omitempty"`
	Status     string   `json:"status"`
	Where      string   `json:"where"`
	Web        bool     `json:"web"`
	You        bool     `json:"you"`
	HostID     string   `json:"hostId,omitempty"` // set on the PC player of a launcher that is hosting
	HostGame   string   `json:"hostGame,omitempty"`
	HostMap    string   `json:"hostMap,omitempty"`
	ReadyGames []string `json:"readyGames,omitempty"`
	Syncing    string   `json:"syncing,omitempty"`
	KickKey    string   `json:"kickKey,omitempty"` // what /api/kick needs to remove this player
	Up         int      `json:"up"`                // seconds connected to the lobby
	Dev        string   `json:"dev,omitempty"`     // a launcher PC player's device: "kbm" or "pad"
	Slot       *int     `json:"slot,omitempty"`    // this PC's local player number minus one; set for every local player, even Player 1 (slot 0)
	Local      bool     `json:"local,omitempty"`   // plays on the same PC as the page
}

type gameView struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Installed        bool           `json:"installed"`
	Sync             GameSyncStatus `json:"sync"`
	PeerAvailable    bool           `json:"peerAvailable"`
	SetupHelp        string         `json:"setupHelp,omitempty"`
	CanLocate        bool           `json:"canLocate,omitempty"` // the player can pick their own install folder
	Locating         bool           `json:"locating,omitempty"`  // copying from the player's own install
	Folder           string         `json:"folder,omitempty"`    // folder the game runs from on this PC
	CustomFolder     bool           `json:"customFolder,omitempty"`
	Browser          bool           `json:"browser,omitempty"` // built in, plays in a browser
	Maps             []string       `json:"maps,omitempty"`    // maps the host can pick (games launched with +map)
	DefaultMap       string         `json:"defaultMap,omitempty"`
	Gametypes        []haloGametype `json:"gametypes,omitempty"` // gametypes the host can pick (Halo, Call of Duty 4)
	DefaultGametype  string         `json:"defaultGametype,omitempty"`
	DedicatedMissing bool           `json:"dedicatedMissing,omitempty"` // Halo: no haloceded.exe/haloded.exe, so the host's own Halo hosts the match
	Found            bool           `json:"found"`                      // the game's program is in its folder on this PC
	Exe              string         `json:"exe,omitempty"`              // the program found, relative to its folder
	FolderName       string         `json:"folderName,omitempty"`
}

func (a *App) handleState(w http.ResponseWriter, r *http.Request) {
	s := a.session(r)
	if s == nil {
		a.mu.Lock()
		msg, kicked := a.kickedPages[r.Header.Get("X-Token")]
		a.mu.Unlock()
		if !kicked {
			msg = "not in lobby"
		}
		http.Error(w, msg, http.StatusUnauthorized)
		return
	}
	var since int
	fmt.Sscan(r.URL.Query().Get("since"), &since)

	localReady := a.sync.ReadyGameIDs()
	localSyncing := a.sync.SyncingGameID()
	peers := a.lobby.Peers()

	isHost := a.isHost()
	var players []playerView
	localSlot := 0
	for _, p := range a.localPlayers() {
		v := playerView{Name: p.Name, Status: p.Status, Web: p.Web, Up: p.Up, Dev: p.Dev}
		if !p.Web {
			v.Local = s.native
			slot := localSlot
			v.Slot = &slot
			localSlot++
		}
		if p.Web {
			v.Where = "browser"
			v.KickKey = "local\x00" + p.Name
		} else {
			v.Role = a.role
			v.ReadyGames = localReady
			v.Syncing = localSyncing
		}
		players = append(players, v)
	}
	a.mu.Lock()
	for i := range players { // mark the caller
		if players[i].Name == s.name && players[i].Web != s.native {
			players[i].You = true
			break
		}
	}
	a.mu.Unlock()
	for _, peer := range peers {
		for i, p := range peer.Players {
			v := playerView{Name: p.Name, Status: p.Status, Web: p.Web, Up: p.Up, Dev: p.Dev}
			if p.Web {
				v.Where = "browser"
				v.KickKey = "peer\x00" + peer.ID + "\x00" + p.Name
			} else {
				v.Role = peer.Role
				if i == 0 {
					v.KickKey = "peer\x00" + peer.ID + "\x00"
				}
				v.ReadyGames = peer.ReadyGames
				v.Syncing = peer.Syncing
			}
			if i == 0 && !p.Web && peer.Hosting != "" {
				v.HostID, v.HostGame, v.HostMap = peer.ID, peer.Hosting, peer.HostMap
			}
			players = append(players, v)
		}
	}

	games := make([]gameView, len(a.cfg.Games))
	for i := range a.cfg.Games {
		g := &a.cfg.Games[i]
		st := a.sync.Status(g.ID)
		gv := gameView{
			ID:        g.ID,
			Name:      g.Name,
			Installed: st.State == "ready",
			Sync:      st,
			Browser:   g.Browser(),
		}
		if !g.Browser() {
			gv.Found = len(g.MissingFiles(false)) == 0
			gv.Exe = detectGame(g).exe
			gv.FolderName = filepath.Base(g.dir())
		}
		if isHost && s.native && g.SupportsMaps() {
			gv.Maps = g.Maps()
			gv.DefaultMap = g.defaultMap()
			if g.isHalo() {
				gv.Gametypes = haloGametypes()
				gv.DefaultGametype = haloDefaultGametype
				gv.DedicatedMissing = haloInstalled(g.dir()) && g.haloDedicatedExe() == ""
			}
			if g.isCOD4() {
				gv.Gametypes = cod4Modes
				gv.DefaultGametype = cod4Modes[0].ID
			}
		}
		if isHost {
			gv.SetupHelp = g.SetupHelp
			gv.CanLocate = g.Steam != nil && len(g.DataFiles) > 0
			if s.native && !g.Browser() {
				gv.Folder = g.dir()
				def := Game{Dir: defaultGameDir(g.ID)}
				gv.CustomFolder = !sameFolder(g.dir(), def.dir())
			}
		} else {
			gv.PeerAvailable = HasReadyHost(peers, g.ID)
		}
		games[i] = gv
	}
	if isHost {
		a.mu.Lock()
		for i := range games {
			games[i].Locating = a.locating[games[i].ID]
		}
		a.mu.Unlock()
	}

	// a browser game being hosted here or by another launcher: anyone in the
	// lobby can open it, including browser players
	play := ""
	if a.arena.Running() {
		// the address this page was opened at, on the game's port
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		play = gameURL(strings.Trim(host, "[]"), a.cfg.ArenaPort, s.name)
		if s.native {
			play = a.gameURLWithLocals(strings.Trim(host, "[]"), a.cfg.ArenaPort, s.name)
		}
	} else {
		for _, peer := range peers {
			if g := a.cfg.game(peer.Hosting); g != nil && g.Browser() {
				play = gameURL(peer.IP, a.cfg.ArenaPort, s.name)
				break
			}
		}
	}

	hostInfo := map[string]any{"connected": isHost, "name": "", "ip": ""}
	if isHost {
		hostInfo["name"] = s.name
		if ips := lanIPs(); len(ips) > 0 {
			hostInfo["ip"] = ips[0]
		}
	} else if hp := findHostPeer(peers); hp != nil {
		hostInfo["connected"] = true
		hostInfo["name"] = hp.Name
		hostInfo["ip"] = hp.IP
	}

	canKick := s.native && isHost
	canHost := s.native && isHost
	a.mu.Lock()
	var chat []chatLine
	for _, c := range a.chat {
		if c.Seq > since {
			chat = append(chat, c)
		}
	}
	urls := []string{}
	ips := []string{}
	if isHost {
		urls = lobbyURLs(a.port)
		ips = lanIPs()
	}
	locals := make([]localPlayer, 0, len(a.locals))
	if s.native {
		locals = append(locals, a.locals...)
	}
	scan := ""
	if t := lastGameScan(); !t.IsZero() {
		scan = t.Format("3:04:05 PM")
	}
	state := map[string]any{
		"role":        a.role,
		"version":     version,
		"host":        hostInfo,
		"me":          map[string]any{"name": s.name, "native": s.native, "role": a.role, "canKick": canKick, "canHost": canHost},
		"players":     players,
		"chat":        chat,
		"chatCleared": a.chatCleared,
		"games":       games,
		"inGame":      a.inGame,
		"starting":    a.starting,
		"status":      a.status,
		"linked":      a.cfg.LobbyAddress,
		"urls":        urls,
		"ips":         ips,
		"publicIP":    map[bool]string{true: a.publicIP}[isHost],
		"publicTried": isHost && a.publicTried,
		"play":        play,
		"locals":      locals,
		"maxLocals":   maxLocalPlayers,
		"canScore":    canHost,
		"lastScan":    scan,
	}
	a.mu.Unlock()
	if canHost {
		rules := a.arena.Rules()
		state["overchargeMode"] = rules.Mode
		state["overchargeSize"] = rules.MapSize
	}
	if s.native {
		a.mu.Lock()
		d := a.cfg.display()
		a.mu.Unlock()
		state["display"] = d
		state["monitors"] = listMonitors()
	}
	state["board"] = a.boardRows(peers)
	state["music"] = a.hostMusic(peers)
	if canHost {
		a.music.mu.Lock()
		state["musicSetup"] = map[string]any{"clientId": a.music.clientID, "linked": a.music.refresh != "",
			"redirect": a.spotifyRedirect(), "error": a.music.lastErr}
		a.music.mu.Unlock()
	}
	writeJSON(w, state)
}

func (a *App) handleChat(w http.ResponseWriter, r *http.Request) {
	s := a.session(r)
	if s == nil {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return
	}
	var req struct{ Text string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	text := truncateRunes(strings.TrimSpace(req.Text), 300)
	if text == "" {
		return
	}
	a.lobby.Chat(s.name, text)
	a.addChat(s.name + ": " + text)
	writeJSON(w, map[string]any{"ok": true})
}

// apiError replies with a message the lobby page shows to the player.
func apiError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (a *App) nativeSession(w http.ResponseWriter, r *http.Request) *session {
	s := a.session(r)
	if s == nil {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return nil
	}
	if !s.native {
		apiError(w, "Games can only be started from a PC running the launcher. "+
			"Browser players can chat and watch the lobby.")
		return nil
	}
	return s
}

func (a *App) missingMessage(g *Game, hosting bool) string {
	missing := g.MissingFiles(hosting)
	if len(missing) == 0 {
		return ""
	}
	if !isHostRole(a.role) {
		return fmt.Sprintf("%s hasn't finished syncing from the host to %s yet. Missing: %s. "+
			"Wait for the sync to finish (or press Retry sync), then try again.",
			g.Name, "this PC", strings.Join(missing, ", "))
	}
	return fmt.Sprintf("%s is not set up on %s. Missing: %s. %s",
		g.Name, "this PC", strings.Join(missing, ", "), g.SetupHelp)
}

// gameRunning reports whether the game with this ID is running on this PC.
func (a *App) gameRunning(id string) bool {
	g := a.cfg.game(id)
	if g == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inGame && a.gameName == g.Name
}

// preparingStatus is the status shown while a game is being prepared before
// it starts (extracting Half-Life.zip or quake3.zip), or "" when there is
// nothing slow to prepare.
func (a *App) preparingStatus(g *Game) string {
	if g.isTFC() {
		return "Preparing Team Fortress Classic..."
	}
	if g.isQuake3() && quake3NeedsPrepare(g.dir()) {
		return "Preparing Quake III Arena..."
	}
	if g.isHalo() && haloNeedsPrepare(g.dir()) {
		return "Preparing " + g.Name + "..."
	}
	if g.isCOD4() && cod4NeedsPrepare(g.dir()) {
		return "Preparing Call of Duty 4..."
	}
	return ""
}

func (a *App) handleStart(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host starts the games. "+
			"Wait for the host to press Start for everyone and your game will join theirs.")
		return
	}
	var req struct {
		Game     string
		Map      string
		Gametype string
	}
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	g := a.cfg.game(req.Game)
	if g == nil {
		apiError(w, "Unknown game.")
		return
	}
	gameMap := ""
	gametype := ""
	if g.SupportsMaps() {
		var err error
		if gameMap, err = g.resolveMap(req.Map); err != nil {
			apiError(w, err.Error())
			return
		}
	}
	if g.isHalo() || g.isCOD4() {
		var err error
		if gametype, err = g.resolveGametype(req.Gametype); err != nil {
			apiError(w, err.Error())
			return
		}
	}
	if msg := a.missingMessage(g, true); msg != "" {
		apiError(w, msg)
		return
	}
	// Checked before taking a.mu: sync calls back into the App.
	syncing := a.sync.SyncingGameID() == g.ID
	a.mu.Lock()
	busy := a.inGame
	starting := a.starting
	if !busy && !syncing && !starting {
		a.starting = true
		if prep := a.preparingStatus(g); prep != "" {
			// Preparing can take a while (extracting Half-Life.zip or quake3.zip), so say so.
			a.prevStatus = a.status
			a.status, a.prepStatus = prep, prep
		}
	}
	a.mu.Unlock()
	if busy {
		apiError(w, "A game is already running on this PC.")
		return
	}
	if syncing {
		apiError(w, g.Name+" is syncing right now. Start it when the sync is done.")
		return
	}
	if starting {
		apiError(w, "A game is already starting on this PC. Please wait.")
		return
	}
	defer func() {
		a.mu.Lock()
		a.starting = false
		a.mu.Unlock()
	}()
	locals := a.snapshotLocals(s.name)
	split := !g.Browser() && len(locals) > 1 && supportsSplitScreen(g)
	var sess *gameSession
	var splitHint string
	var startErr error
	if g.Browser() {
		a.hostBrowserGame(s.name)
	} else if g.isCOD4() {
		sess, startErr = g.hostCOD4(locals, gameMap, gametype, a.gameEnded)
	} else if split {
		sess, splitHint, startErr = g.LaunchSplit(locals, true, "127.0.0.1", g.tfcPort(), gameMap, a.gameEnded)
	} else {
		sess, startErr = g.HostMatchSession(s.name, gameMap, gametype, a.gameEnded)
	}
	if startErr != nil {
		a.mu.Lock()
		if a.prepStatus != "" && a.status == a.prepStatus {
			a.status = a.prevStatus
		}
		a.prepStatus = ""
		a.mu.Unlock()
		apiError(w, startErr.Error())
		return
	}
	if sess != nil {
		a.mu.Lock()
		a.activeGame = sess
		a.mu.Unlock()
	}
	if splitHint != "" {
		a.addChat("* " + splitHint)
	}
	a.mu.Lock()
	a.prepStatus = ""
	a.mu.Unlock()
	status := "Hosting " + g.Name + ". Everyone in the lobby is joining you."
	if gameMap != "" && !g.isTFC() {
		status = fmt.Sprintf("Hosting %s (%s). Everyone in the lobby is joining you.", g.Name, g.matchLabel(gameMap, gametype))
	}
	if g.isTFC() {
		a.sync.InvalidateGameHashes(g)
		label := gameMap
		if strings.EqualFold(gameMap, "2fort") {
			label = "2fort CTF"
		}
		status = fmt.Sprintf("Hosting %s (%s on port %d). Everyone in the lobby is joining you.", g.Name, label, g.tfcPort())
	}
	a.setInGame(g.Name, status)
	hostPort := 0
	if g.isTFC() {
		hostPort = g.tfcPort()
	}
	hostSession := a.lobby.SetHostingDetails(g.ID, hostPort, gameMap)
	a.lobby.LaunchDetails(g.ID, hostPort, gameMap, hostSession)
	if gameMap != "" {
		a.addChat(fmt.Sprintf("* You started %s (%s) for everyone", g.Name, g.matchLabel(gameMap, gametype)))
	} else {
		a.addChat(fmt.Sprintf("* You started %s for everyone", g.Name))
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *App) handleJoinGame(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	var req struct{ HostID string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	for _, p := range a.lobby.Peers() {
		if p.ID != req.HostID || p.Hosting == "" {
			continue
		}
		g := a.cfg.game(p.Hosting)
		if g == nil {
			apiError(w, "This launcher doesn't have that game in launcher.json.")
			return
		}
		if msg := a.missingMessage(g, false); msg != "" {
			apiError(w, msg)
			return
		}
		port := a.cfg.ArenaPort
		if !g.Browser() {
			port = p.HostPort
		}
		sessKey := hostSessionKey(p.ID, g.ID, p.HostMap, p.HostSession)
		if err := a.joinGame(g, p.Name, p.IP, port, p.HostMap, 0); err != "" {
			apiError(w, err)
			return
		}
		a.markJoinedSession(sessKey)
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	apiError(w, "That game has ended.")
}

func hostSessionKey(peerID, gameID, gameMap, hostSession string) string {
	if hostSession != "" {
		return peerID + "|" + hostSession
	}
	return peerID + "|" + gameID + "|" + gameMap
}

func (a *App) markJoinedSession(key string) {
	if key == "" {
		return
	}
	a.mu.Lock()
	if len(a.joinedSessions) > 64 {
		a.joinedSessions = map[string]bool{}
	}
	a.joinedSessions[key] = true
	a.mu.Unlock()
}

// maybeAutoJoinLate automatically joins a host's active game once this client
// has a native player in the lobby and the game's files are ready, at most
// once per host launch session.
func (a *App) maybeAutoJoinLate() {
	if a.isHost() || !a.hasNativePlayer() {
		return
	}
	a.mu.Lock()
	busy := a.inGame || a.starting
	a.mu.Unlock()
	if busy {
		return
	}
	for _, p := range a.lobby.Peers() {
		if !p.IsHost() || p.Hosting == "" {
			continue
		}
		g := a.cfg.game(p.Hosting)
		if g == nil {
			continue
		}
		sessKey := hostSessionKey(p.ID, g.ID, p.HostMap, p.HostSession)
		a.mu.Lock()
		already := a.joinedSessions[sessKey]
		a.mu.Unlock()
		if already {
			continue
		}
		if a.sync.SyncingGameID() == g.ID || a.missingMessage(g, false) != "" {
			continue
		}
		a.markJoinedSession(sessKey)
		port := a.cfg.ArenaPort
		if !g.Browser() {
			port = p.HostPort
		}
		label := g.Name
		if p.HostMap != "" {
			label = fmt.Sprintf("%s (%s)", g.Name, p.HostMap)
		}
		a.addChat(fmt.Sprintf("* Joining %s's %s in progress", p.Name, label))
		if err := a.joinGame(g, p.Name, p.IP, port, p.HostMap, 0); err != "" {
			a.addChat("* " + err)
		}
		return
	}
}

// onLaunch runs when another launcher starts a game for everyone.
func (a *App) onLaunch(p Packet, hostIP string) {
	g := a.cfg.game(p.Game)
	if g == nil {
		a.addChat(fmt.Sprintf("* %s started a game this PC doesn't know (%s)", p.Name, p.Game))
		return
	}
	a.mu.Lock()
	busy := a.inGame || a.starting
	a.mu.Unlock()
	if busy {
		return
	}
	if p.GameMap != "" {
		a.addChat(fmt.Sprintf("* %s started %s (%s) for everyone", p.Name, g.Name, p.GameMap))
	} else {
		a.addChat(fmt.Sprintf("* %s started %s for everyone", p.Name, g.Name))
	}
	if !a.hasNativePlayer() {
		return
	}
	if msg := a.missingMessage(g, false); msg != "" {
		a.addChat("* " + msg)
		return
	}
	port := a.cfg.ArenaPort
	if !g.Browser() {
		port = p.GamePort
	}
	sessKey := hostSessionKey(p.From, g.ID, p.GameMap, p.HostSession)
	if err := a.joinGame(g, p.Name, hostIP, port, p.GameMap, g.JoinDelay); err != "" {
		a.addChat("* " + err)
		return
	}
	a.markJoinedSession(sessKey)
}

// ServeArena serves Overcharge on its own port (cfg.ArenaPort), apart from
// the lobby port and its game-file sync. It returns when the port can't be
// opened.
func (a *App) ServeArena() {
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", a.cfg.ArenaPort))
	if err != nil {
		a.addChat(fmt.Sprintf("* Overcharge can't be hosted: port %d is in use (%v)", a.cfg.ArenaPort, err))
		return
	}
	srv := &http.Server{Handler: a.arena.Handler(), ReadHeaderTimeout: 10 * time.Second}
	srv.Serve(ln)
}

// openGame opens a browser game window; tests replace it.
var openGame = openGameWindow

// gameURL is the address of a browser game served by the launcher at host.
func gameURL(host string, port int, name string) string {
	return fmt.Sprintf("http://%s/?name=%s", net.JoinHostPort(host, fmt.Sprint(port)), url.QueryEscape(name))
}

// hostBrowserGame starts an Overcharge match on this PC and opens it in a
// game window. The match ends when the host closes that window or, if the
// window can't be watched, once nobody has been playing for a while.
func (a *App) hostBrowserGame(name string) {
	a.arena.Start()
	a.mu.Lock()
	a.arenaGen++
	gen := a.arenaGen
	a.mu.Unlock()
	window := openGame(a.gameURLWithLocals("127.0.0.1", a.cfg.ArenaPort, name))
	placeBrowserGameWindow(window)
	// still is whether this match is the one this window belongs to
	still := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.arenaGen == gen
	}
	go func() {
		if window != nil {
			opened := time.Now()
			window.Wait()
			// An instant exit means the browser handed the window to a copy
			// already running, so it can't be watched.
			if time.Since(opened) > 5*time.Second {
				if still() {
					a.endBrowserGame("The host closed the game.")
				}
				return
			}
		}
		for range time.Tick(5 * time.Second) {
			if !a.arena.Running() || !still() {
				return
			}
			if n, last := a.arena.Humans(); n == 0 && !last.IsZero() && time.Since(last) > 90*time.Second {
				a.endBrowserGame("Everyone left, so the match ended.")
				return
			}
		}
	}()
}

// endBrowserGame ends the Overcharge match hosted here: every player is
// sent out of the match with msg.
func (a *App) endBrowserGame(msg string) {
	if !a.arena.Running() {
		return
	}
	a.arena.StopWithMessage(msg)
	a.mu.Lock()
	a.arenaGen++
	a.mu.Unlock()
	a.announce("* The Overcharge match has ended. " + msg)
	a.gameEnded(nil)
}

func (a *App) joinGame(g *Game, hostName, hostIP string, hostPort int, gameMap string, delay int) string {
	if a.sync.SyncingGameID() == g.ID {
		return g.Name + " is syncing right now. Join when the sync is done."
	}
	label := g.Name
	if gameMap != "" {
		label = fmt.Sprintf("%s (%s)", g.Name, gameMap)
	}
	a.mu.Lock()
	if a.inGame || a.starting {
		a.mu.Unlock()
		return "You're already in a game. Quit it, then use Join next to the host's name."
	}
	a.inGame, a.gameName = true, g.Name
	if delay > 0 {
		a.status = fmt.Sprintf("Joining %s's %s in %d seconds...", hostName, label, delay)
	} else {
		a.status = fmt.Sprintf("Joining %s's %s...", hostName, label)
	}
	a.mu.Unlock()
	go func() {
		if delay > 0 {
			time.Sleep(time.Duration(delay) * time.Second) // give the host's server time to load
		}
		if g.isQuake3() && quake3NeedsPrepare(g.dir()) {
			a.mu.Lock()
			if a.inGame && a.gameName == g.Name {
				a.status = "Preparing Quake III Arena..."
			}
			a.mu.Unlock()
		}
		if g.isHalo() && haloNeedsPrepare(g.dir()) {
			a.mu.Lock()
			if a.inGame && a.gameName == g.Name {
				a.status = "Preparing " + g.Name + "..."
			}
			a.mu.Unlock()
		}
		if g.isCOD4() && cod4NeedsPrepare(g.dir()) {
			a.mu.Lock()
			if a.inGame && a.gameName == g.Name {
				a.status = "Preparing Call of Duty 4..."
			}
			a.mu.Unlock()
		}
		if g.Browser() {
			port := hostPort
			if port <= 0 {
				port = a.cfg.ArenaPort
			}
			target := a.gameURLWithLocals(hostIP, port, a.lobby.Name())
			if !reachCheck(hostIP, port, 8*time.Second) {
				a.addChat(fmt.Sprintf("* Can't reach %s's game on port %d. The host needs to allow it through the firewall (or forward TCP %d for players outside the network).", hostName, port, port))
				target = a.unreachableURL(hostIP, port, target)
			}
			window := openGame(target)
			placeBrowserGameWindow(window)
			a.setInGame(g.Name, fmt.Sprintf("Playing %s on %s's PC (%s).", label, hostName, hostIP))
			opened := time.Now()
			if window != nil {
				window.Wait()
			}
			if window == nil || time.Since(opened) < 5*time.Second {
				// can't tell when the browser closes: free the lobby after a moment
				time.Sleep(10 * time.Second)
			}
			a.gameEnded(nil)
			return
		}
		locals := a.snapshotLocals(a.lobby.Name())
		var sess *gameSession
		var splitHint string
		var joinErr error
		if g.isCOD4() {
			sess, joinErr = g.joinCOD4(locals, hostIP, a.gameEnded)
		} else if len(locals) > 1 && supportsSplitScreen(g) {
			sess, splitHint, joinErr = g.LaunchSplit(locals, false, hostIP, hostPort, gameMap, a.gameEnded)
		} else {
			sess, joinErr = g.JoinPortSession(a.lobby.Name(), hostIP, hostPort, a.gameEnded)
		}
		if joinErr != nil {
			a.addChat("* Could not start " + g.Name + ": " + joinErr.Error())
			a.gameEnded(nil)
			return
		}
		if sess != nil {
			a.mu.Lock()
			a.activeGame = sess
			a.mu.Unlock()
		}
		if splitHint != "" {
			a.addChat("* " + splitHint)
		}
		if len(locals) > 1 && supportsSplitScreen(g) {
			a.setInGame(g.Name, fmt.Sprintf("Playing %s (%d-player split screen) on %s's server (%s).", label, len(locals), hostName, hostIP))
		} else {
			a.setInGame(g.Name, fmt.Sprintf("Playing %s on %s's server (%s).", label, hostName, hostIP))
		}
	}()
	return ""
}

func (a *App) setInGame(game, status string) {
	a.mu.Lock()
	a.inGame, a.gameName, a.status = true, game, status
	a.mu.Unlock()
	a.lobby.sendHello()
}

func (a *App) snapshotLocals(fallbackName string) []localPlayer {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.locals) == 0 {
		return []localPlayer{{Name: fallbackName, Dev: "kbm", Pad: -1}}
	}
	out := make([]localPlayer, len(a.locals))
	copy(out, a.locals)
	return out
}

// handleStop closes any running local game windows (including all tiled
// split-screen instances) or ends an Overcharge match hosted here.
func (a *App) handleStop(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	a.mu.Lock()
	inGame := a.inGame
	sess := a.activeGame
	a.mu.Unlock()
	if !inGame {
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if a.arena.Running() {
		a.endBrowserGame("Stopped from the lobby.")
	}
	if sess != nil {
		sess.killAll()
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *App) gameEnded(error) {
	a.mu.Lock()
	a.inGame, a.gameName, a.activeGame, a.status = false, "", nil, "Back in the lobby."
	a.mu.Unlock()
	a.lobby.SetHosting("")
}

func (a *App) hasNativePlayer() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s.native {
			return true
		}
	}
	return false
}

// localPlayers lists everyone in the lobby through this launcher,
// the PC's own player first.
func (a *App) localPlayers() []PlayerInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	var native, web []PlayerInfo
	seen := map[string]bool{}
	for _, s := range a.sessions {
		if s.native {
			if seen[s.name] {
				continue
			}
			seen[s.name] = true
			status := "In lobby"
			if a.inGame {
				status = "Playing " + a.gameName
			}
			if len(a.locals) == 0 {
				native = append(native, PlayerInfo{Name: s.name, Status: status, Up: int(time.Since(s.joined).Seconds()), Dev: "kbm"})
				continue
			}
			for _, lp := range a.locals {
				native = append(native, PlayerInfo{Name: lp.Name, Status: status, Up: int(time.Since(lp.joined).Seconds()), Dev: lp.Dev})
			}
		} else {
			web = append(web, PlayerInfo{Name: s.name, Status: "In lobby (browser)", Web: true, Up: int(time.Since(s.joined).Seconds())})
		}
	}
	sort.Slice(web, func(i, j int) bool { return web[i].Name < web[j].Name })
	return append(native, web...)
}

func (a *App) addChat(text string) {
	a.mu.Lock()
	a.chatSeq++
	a.chat = append(a.chat, chatLine{Seq: a.chatSeq, Time: time.Now().Format("15:04"), Text: text})
	if len(a.chat) > 500 {
		a.chat = a.chat[len(a.chat)-500:]
	}
	a.mu.Unlock()
}

// announce shows a line here and on every other launcher.
func (a *App) announce(text string) {
	a.addChat(text)
	id := newID()
	a.lobby.markSeen(id)
	a.lobby.send(Packet{Kind: "chat", Text: text, MsgID: id})
}

// Reap drops browser players who closed the page without pressing Leave.
// Background tabs poll slowly, so the timeout is generous.
func (a *App) Reap() {
	var gone []string
	a.mu.Lock()
	for t, s := range a.sessions {
		if !s.native && time.Since(s.lastSeen) > 90*time.Second {
			delete(a.sessions, t)
			gone = append(gone, s.name)
		}
	}
	a.mu.Unlock()
	for _, n := range gone {
		a.announce("* " + n + " left the lobby")
	}
}

func hostname() string {
	h, _ := os.Hostname()
	if h == "" {
		return "this PC"
	}
	return h
}

// lobbyURLs lists the addresses browser players can open to join.
func lobbyURLs(port int) []string {
	var urls []string
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, ad := range addrs {
			if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() {
				urls = append(urls, fmt.Sprintf("http://%s:%d", ipn.IP, port))
			}
		}
	}
	return urls
}

// ImportSteamData copies game files from the player's own installed copies
// (Steam, GOG or a usual install folder) for any game missing them, and
// posts what happened in the chat.
func (a *App) ImportSteamData() {
	copied := false
	for i := range a.cfg.Games {
		g := &a.cfg.Games[i]
		if g.Steam == nil || len(g.MissingFiles(false)) == 0 || !a.startLocating(g.ID) {
			continue
		}
		src, err := g.ImportInstalled()
		a.doneLocating(g.ID)
		switch {
		case err != nil:
			a.addChat("* Could not copy your " + g.Name + " files: " + err.Error())
		case src != "":
			copied = true
			a.addChat("* Found your " + g.Name + " in " + src + " and copied its game files")
		}
	}
	if copied {
		a.lobby.sendHello()
	}
}

func (a *App) startLocating(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.locating[id] {
		return false
	}
	a.locating[id] = true
	return true
}

func (a *App) doneLocating(id string) {
	a.mu.Lock()
	delete(a.locating, id)
	a.mu.Unlock()
}

// handleGameFolder changes which folder on this PC a game runs from: one the
// player picks (it must hold the game), or back to the default folder next
// to the launcher. The choice is saved in launcher.json.
func (a *App) handleGameFolder(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host sets game folders. Clients sync automatically from the host.")
		return
	}
	var req struct {
		Game, Path string
		Reset      bool
	}
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	g := a.cfg.game(req.Game)
	if g == nil {
		apiError(w, "Unknown game.")
		return
	}
	a.mu.Lock()
	busy := a.inGame && a.gameName == g.Name
	a.mu.Unlock()
	if busy {
		apiError(w, "Quit "+g.Name+" before changing its folder.")
		return
	}
	if !a.startLocating(g.ID) {
		apiError(w, "Already copying "+g.Name+" files. Try again when it's done.")
		return
	}
	defer a.doneLocating(g.ID)

	var newDir string
	if req.Reset {
		newDir = defaultGameDir(g.ID)
	} else {
		dir := strings.TrimSpace(req.Path)
		if dir == "" {
			var err error
			if dir, err = pickFolder("Pick the folder " + g.Name + " should run from"); err != nil {
				apiError(w, err.Error())
				return
			}
			if dir == "" {
				writeJSON(w, map[string]any{"ok": true, "cancelled": true})
				return
			}
		}
		newDir = dir
		if len(g.DataFiles) > 0 {
			root, err := g.findGameRoot(dir)
			if err != nil {
				apiError(w, fmt.Sprintf("Couldn't find %s in %s. Pick a folder that has %s in it.",
					g.Name, dir, normPath(g.DataFiles[0])))
				return
			}
			newDir = root
		}
	}
	if err := a.sync.SetGameDir(g.ID, newDir); err != nil {
		apiError(w, err.Error())
		return
	}
	rescanGames()
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	if a.saveCfg != nil {
		if err := a.saveCfg(cfg); err != nil {
			a.addChat("* Could not save launcher.json: " + err.Error())
		}
	}
	if req.Reset {
		os.MkdirAll(g.dir(), 0o755)
		a.addChat(fmt.Sprintf("* %s runs from the launcher's games folder again (%s)", g.Name, g.dir()))
	} else {
		a.addChat(fmt.Sprintf("* %s now runs from %s", g.Name, g.dir()))
	}
	if missing := g.MissingFiles(false); len(missing) > 0 {
		a.addChat("* That folder is missing: " + strings.Join(missing, ", "))
	}
	a.lobby.sendHello()
	a.sync.Notify()
	writeJSON(w, map[string]any{"ok": true, "folder": g.dir()})
}

// defaultGameDir is the folder next to the launcher a built-in game uses.
func defaultGameDir(id string) string {
	defaults := defaultConfig()
	if d := defaults.game(id); d != nil {
		return d.Dir
	}
	return `games\` + id
}

// handleLocate lets the player at this PC pick the folder where they
// installed a game. The launcher finds the game there and copies its files.
func (a *App) handleLocate(w http.ResponseWriter, r *http.Request) {
	s := a.nativeSession(w, r)
	if s == nil {
		return
	}
	if !a.isHost() {
		apiError(w, "Only the host locates game folders. Clients sync automatically from the host.")
		return
	}
	var req struct{ Game, Path string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	g := a.cfg.game(req.Game)
	if g == nil {
		apiError(w, "Unknown game.")
		return
	}
	if !a.startLocating(g.ID) {
		apiError(w, "Already copying "+g.Name+" files.")
		return
	}
	dir := strings.TrimSpace(req.Path)
	if dir == "" {
		var err error
		if dir, err = pickFolder("Pick the folder where " + g.Name + " is installed"); err != nil {
			a.doneLocating(g.ID)
			apiError(w, err.Error())
			return
		}
		if dir == "" {
			a.doneLocating(g.ID)
			writeJSON(w, map[string]any{"ok": true, "cancelled": true})
			return
		}
	}
	root, err := g.findGameRoot(dir)
	if err != nil || sameFolder(root, g.dir()) {
		a.doneLocating(g.ID)
		apiError(w, fmt.Sprintf("Couldn't find %s in %s. Pick the folder you installed it to (it has %s in it).",
			g.Name, dir, normPath(g.DataFiles[0])))
		return
	}
	a.addChat(fmt.Sprintf("* Copying %s game files from %s...", g.Name, root))
	go func() {
		defer a.doneLocating(g.ID)
		defer rescanGames()
		if _, err := g.ImportFromFolder(root); err != nil {
			a.addChat("* Could not copy " + g.Name + " files: " + err.Error())
			return
		}
		if missing := g.MissingFiles(false); len(missing) > 0 {
			a.addChat(fmt.Sprintf("* Copied what %s had. Still missing: %s. Another launcher on the LAN can fill in the rest.",
				root, strings.Join(missing, ", ")))
		} else {
			a.addChat("* " + g.Name + " is ready on this PC")
		}
		a.lobby.sendHello()
		a.sync.Notify()
	}()
	writeJSON(w, map[string]any{"ok": true, "root": root})
}
