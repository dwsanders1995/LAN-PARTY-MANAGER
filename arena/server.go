// Package arena is Overcharge, an original free-for-all arena shooter that
// runs in the browser. The Go side is the authoritative match server (items,
// damage, frags, projectiles, bots); web/ is the three.js client. Players
// move on their own PC and report where they are; the server decides hits.
package arena

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"math/rand"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web
var webFiles embed.FS

const (
	tickRate  = 60
	snapEvery = 2 // ticks between snapshots (30 per second)
	histLen   = 64
)

// Config sets the match rules.
type Config struct {
	FragLimit  int
	TimeLimit  time.Duration
	MinPlayers int // bots fill the match up to this many players
	MaxPlayers int
	Rules      Rules
}

func DefaultConfig() Config {
	return Config{FragLimit: 20, TimeLimit: 10 * time.Minute, MinPlayers: 4, MaxPlayers: 16, Rules: DefaultRules()}
}

type histEntry struct {
	t   float64
	pos Vec
}

// Player is a person or a bot in the match.
type Player struct {
	ID   int
	Name string
	Hue  float64
	// Hat (0 none, 1-5) and Model (the character's body, 0-4) are the
	// player's look, picked in the Esc menu.
	Hat   int
	Model int
	Chest float64 // the female body's chest slider, 0-MaxChest
	bot   *bot
	c     *client
	Body
	Yaw, Pitch float64

	HP, Armor       float64
	Has             [NumWeapons]bool
	Ammo            [NumWeapons]int
	W               int
	Alive           bool
	diedAt          float64
	unstickAt       float64
	autoHue         float64
	team            int     // TeamRed or TeamBlue in team modes, else 0
	zombie          bool    // a zombie in zombies mode
	nukes           int     // Drone Nukes ready to call in
	shieldUntil     float64 // spawn protection: others can't hurt the player until then
	paused          bool    // the player has the Esc menu open
	pauseGraceUntil float64 // pause protection lasts until then after unpausing
	pauseAnchor     Vec     // where p was when the pause started
	pauseRadius     float64 // how far p may drift horizontally from pauseAnchor while paused
	lock            bool    // the host is holding lock-on (see Rules.HostLockOn)
	respawnAt       float64
	Frags           int
	Deaths          int
	nextFire        float64
	Fire            bool
	arcUntil        float64
	viewTime        float64
	spawnSeq        int
	vote            string  // arena this player wants next, "" for none
	assistReq       bool    // asked the host for aim assist
	assist          bool    // the host approved aim assist
	streak          int     // kills since this player last died
	boostUntil      float64 // Overdrive: double damage until then
	hist            [histLen]histEntry
	histN           int
	fx              status // what the newer weapons do to p, see arsenal.go
}

// While paused a player sends no movement input, so horizontally they only
// coast with the speed they had when the pause started (slowed by friction
// and walls). pauseDrift is free horizontal slack; a position farther from
// where the pause started than coasting could carry them comes from a
// modified client walking around while claiming to be paused, and its
// horizontal position is held back. Falling (vertical movement) is never
// limited. The speed is the server's record, not what the client reports,
// so it can't be inflated.
const (
	pauseDrift     = 1.0  // units of free horizontal slack while paused
	pauseMaxSpeed  = 60.0 // cap on the horizontal drift speed credited
	pauseCoastTime = 3.0  // seconds over which the speed at pause is credited
)

// limitPausedMove returns np with its horizontal position kept within what a
// coasting player could have reached from where the pause started.
func (s *Server) limitPausedMove(p *Player, np Vec) Vec {
	dx, dz := np.X-p.pauseAnchor.X, np.Z-p.pauseAnchor.Z
	if d := math.Hypot(dx, dz); d > p.pauseRadius {
		k := p.pauseRadius / d
		np.X = p.pauseAnchor.X + dx*k
		np.Z = p.pauseAnchor.Z + dz*k
	}
	return np
}

// pauseGrace is how long a player stays protected after unpausing.
const pauseGrace = 1.0

// pauseProtected reports whether p can't be hurt because they are paused
// (Esc menu open) or unpaused less than pauseGrace seconds ago.
func (p *Player) pauseProtected(now float64) bool {
	return p.paused || now < p.pauseGraceUntil
}

// setPaused records whether p has the Esc menu open. Unpausing keeps p
// protected for pauseGrace.
func (s *Server) setPaused(p *Player, on bool) {
	if p.paused == on {
		return
	}
	p.paused = on
	if on {
		p.Fire = false
		p.fx.chargeAt = 0
		p.pauseAnchor = p.Pos
		speed := math.Min(math.Hypot(p.Vel.X, p.Vel.Z), pauseMaxSpeed)
		p.pauseRadius = pauseDrift + speed*pauseCoastTime
	} else {
		p.pauseGraceUntil = s.now() + pauseGrace
	}
}

func (p *Player) eye() Vec { return p.Pos.Add(Vec{0, EyeHeight, 0}) }

// posAt returns where p was at server time t, from its recent history.
func (p *Player) posAt(t float64) Vec {
	n := p.histN
	if n > histLen {
		n = histLen
	}
	if n == 0 {
		return p.Pos
	}
	newer := p.hist[(p.histN-1)%histLen]
	if t >= newer.t {
		return p.Pos
	}
	for i := 2; i <= n; i++ {
		older := p.hist[(p.histN-i)%histLen]
		if older.t <= t {
			f := (t - older.t) / math.Max(newer.t-older.t, 1e-6)
			return older.pos.Add(newer.pos.Sub(older.pos).Mul(f))
		}
		newer = older
	}
	return newer.pos
}

func aimDir(yaw, pitch float64) Vec {
	cp := math.Cos(pitch)
	return Vec{-math.Sin(yaw) * cp, math.Sin(pitch), -math.Cos(yaw) * cp}
}

type item struct {
	ItemSpot
	avail     bool
	respawnAt float64
}

type proj struct {
	id      int
	w       int
	owner   *Player
	pos     Vec
	vel     Vec
	born    float64
	boingAt float64 // grenades: when the next bounce may be heard
	ghost   bool    // fired by the host's lock-on: passes through walls
	blast   float64 // an arrow's splash radius, set when it's shot
	blastD  float64 // and its splash damage
}

// strike is one blast of an Orbital Strike, landing at time at.
type strike struct {
	owner *Player
	pos   Vec
	at    float64
}

type client struct {
	conn *websocket.Conn
	send chan []byte
	p    *Player
	host bool // playing on the PC that runs the match, so it can change settings
	once sync.Once
}

func (c *client) close() {
	c.once.Do(func() { close(c.send) })
}

// Server runs one match at a time.
type Server struct {
	cfg   Config
	level *Level
	nav   *navGraph

	mu      sync.Mutex
	running bool
	stop    chan struct{}
	epoch   time.Time
	tick    int
	players map[int]*Player
	// game modes (see modes.go)
	flags      []*flag
	drones     []*drone
	nextDrone  int
	caps       [3]int
	bases      [3]Vec
	wave       int // zombies: the current wave (negative during the break after it)
	waveLeft   int
	waveAt     float64
	nextZombie float64
	clients    map[*client]bool
	nextID     int
	items      []*item
	projs      []*proj
	nextProj   int
	strikes    []strike
	paint      []*splat // Paint Gun splats, oldest first
	nextSplat  int
	matchStart float64
	matchOver  bool
	voting     bool // the vote screen is up: before a match and in the break after one
	restartAt  float64
	winner     string
	lastHuman  time.Time
	rng        *rand.Rand
	scoreDirty bool
	botNames   []string

	// OnBotsChange is called (without the lock held) when the host changes
	// how many players bots fill the match up to.
	OnBotsChange func(n int)
	// OnRulesChange is called (without the lock held) when the host changes
	// the match settings.
	OnRulesChange func(r Rules)
	// OnMatchEnd is called (without the lock held) when a match is won;
	// human is false when a bot won.
	OnMatchEnd func(winner string, human bool)
	// OnEndRequested is called (without the lock held) when the host picks
	// End game in the menu. by is the host's name. Without it the server
	// stops the match itself.
	OnEndRequested func(by string)
}

// SetRules changes the match settings for everyone.
func (s *Server) SetRules(r Rules) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setRules(r)
}

func (s *Server) setRules(r Rules) {
	oldMode := s.cfg.Rules.Mode
	s.cfg.Rules = r.clean()
	newLevel := s.level.Key != s.cfg.Rules.Map || s.level.Size != s.cfg.Rules.MapSize
	if s.cfg.Rules.Mode != oldMode && !newLevel && s.running {
		defer func() {
			s.resetMatch()
			s.broadcast(map[string]any{"t": "match", "k": "start"})
			s.broadcastChat("", "Game mode: "+modeName(s.cfg.Rules.Mode))
		}()
	}
	if newLevel {
		s.clearVotes()
		s.loadLevel()
		s.broadcast(map[string]any{"t": "level", "level": s.level})
		if s.running {
			s.resetMatch()
			s.broadcast(map[string]any{"t": "match", "k": "start"})
		}
	}
	s.level.GravityScale = s.cfg.Rules.Gravity
	for _, it := range s.items {
		if !s.cfg.Rules.itemOn(it.Kind) {
			it.avail = false
		} else if !it.avail && it.respawnAt == 0 {
			it.avail = true
		}
	}
	for _, p := range s.players {
		for w := range p.Has {
			if p.Has[w] && !s.cfg.Rules.weaponOn(w) {
				p.Has[w] = false
				p.Ammo[w] = 0
				if p.W == w {
					p.W = WBlaster
					if p.c != nil {
						s.sendTo(p.c, map[string]any{"t": "wsel", "w": WBlaster})
					}
				}
			}
		}
	}
	if !s.cfg.Rules.weaponOn(WPaint) && s.mode() != "gungame" {
		s.clearPaint()
	}
	s.broadcast(map[string]any{"t": "rules", "rules": s.cfg.Rules})
}

// Rules returns the match settings.
func (s *Server) Rules() Rules {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Rules
}

// SetBots sets how many players bots fill the match up to; 0 means no bots.
func (s *Server) SetBots(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setBots(n)
}

func (s *Server) setBots(n int) {
	n = max(0, min(n, s.cfg.MaxPlayers))
	s.cfg.MinPlayers = n
	if s.running {
		s.rebalanceBots()
		s.broadcast(map[string]any{"t": "bots", "n": n})
	}
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loadLevel builds the arena the rules pick, with its bot routes.
func (s *Server) loadLevel() {
	s.level = NewSizedLevel(s.cfg.Rules.Map, s.cfg.Rules.MapSize)
	s.level.GravityScale = s.cfg.Rules.Gravity
	s.nav = buildNav(s.level)
}

func New(cfg Config) *Server {
	cfg.Rules = cfg.Rules.clean()
	if cfg.Rules.StartHealth == 0 {
		cfg.Rules = DefaultRules()
	}
	s := &Server{
		cfg:     cfg,
		players: map[int]*Player{},
		clients: map[*client]bool{},
		epoch:   time.Now(),
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
		botNames: []string{"Rivet", "Kestrel", "Volt", "Brine", "Ember", "Quill", "Talon",
			"Nyx", "Sable", "Cinder", "Mako", "Juno", "Flint", "Wren", "Onyx"},
	}
	s.loadLevel()
	return s
}

func (s *Server) now() float64 { return time.Since(s.epoch).Seconds() }

// Running reports whether a match is being served.
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Humans returns how many people are connected and when the last one left
// (zero time while someone is connected).
func (s *Server) Humans() (int, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients), s.lastHuman
}

// Start begins a fresh match. It does nothing if one is already running.
func (s *Server) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return
	}
	s.running = true
	s.stop = make(chan struct{})
	s.lastHuman = time.Now()
	s.resetMatch()
	s.rebalanceBots()
	s.openVote(voteSeconds)
	go s.loop(s.stop)
}

// Stop ends the match and disconnects everyone.
func (s *Server) Stop() { s.StopWithMessage("The host ended the game.") }

// StopWithMessage ends the match and sends everyone out of it with msg.
func (s *Server) StopWithMessage(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return
	}
	s.running = false
	close(s.stop)
	for c := range s.clients {
		s.sendTo(c, map[string]any{"t": "closed", "msg": msg, "ended": true})
		c.close()
	}
	s.clients = map[*client]bool{}
	s.players = map[int]*Player{}
	s.projs = nil
}

// Handler serves the game page at its root and the game socket at ws.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	files := http.FileServer(http.FS(static))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	}))
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/level.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"level": s.level, "weapons": Weapons, "phys": Physics()})
	})
	return mux
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 16384,
	// Players open the game from the host's address, or from a launcher
	// window pointing at it; anyone who can reach the port may play.
	CheckOrigin: func(*http.Request) bool { return true },
}

type inMsg struct {
	T     string     `json:"t"`
	Name  string     `json:"name"`
	Text  string     `json:"text"`
	P     [3]float64 `json:"p"`
	V     [3]float64 `json:"v"`
	Yaw   float64    `json:"yaw"`
	Pitch float64    `json:"pitch"`
	G     bool       `json:"g"`
	W     int        `json:"w"`
	F     bool       `json:"f"`
	VT    float64    `json:"vt"`
	SN    int        `json:"sn"`
	N     int        `json:"n"`
	Rules *Rules     `json:"rules"`
	Map   string     `json:"map"`
	L     bool       `json:"l"`
	Look  *Look      `json:"look"`
	PZ    *bool      `json:"pz"` // paused (Esc menu open); absent from older clients
	On    bool       `json:"on"` // "pause" message: menu opened or closed
}

// Look is a player's character color, hat and body, from the Esc menu.
// A hue below 0 keeps the color the server picked.
type Look struct {
	H     float64 `json:"h"`
	Hat   int     `json:"hat"`
	Model int     `json:"body"`
	Chest float64 `json:"chest"`
}

// NumHats and NumModels are how many hats (besides none) and bodies
// players can pick from.
const (
	NumHats   = 5
	NumModels = 6
	// MaxChest is the top of the female body's chest slider. 0-1 is the
	// original range; above 1 the chest is scaled by the slider value, so
	// 10 makes it 10x the size it is at 1.
	MaxChest = 10
)

func (s *Server) setLook(p *Player, lk *Look) {
	if lk == nil {
		return
	}
	if lk.H >= 0 && lk.H <= 1 {
		p.Hue = lk.H
	} else {
		p.Hue = p.autoHue
	}
	p.Hat = max(0, min(NumHats, lk.Hat))
	p.Model = max(0, min(NumModels-1, lk.Model))
	if math.IsNaN(lk.Chest) {
		lk.Chest = 0
	}
	p.Chest = math.Round(max(0, min(MaxChest, lk.Chest))*20) / 20
	s.scoreDirty = true
}

func cleanName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, n)
	n = strings.TrimSpace(n)
	if r := []rune(n); len(r) > 15 {
		n = string(r[:15])
	}
	if n == "" {
		n = "Player"
	}
	return n
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(8192)
	c := &client{conn: conn, send: make(chan []byte, 256), host: isLoopbackAddr(r.RemoteAddr)}
	go func() {
		for msg := range c.send {
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteMessage(websocket.TextMessage, msg) != nil {
				break
			}
		}
		conn.Close()
	}()

	var hello inMsg
	conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	if conn.ReadJSON(&hello) != nil || hello.T != "join" {
		c.close()
		return
	}
	conn.SetReadDeadline(time.Time{})

	s.mu.Lock()
	switch {
	case !s.running:
		s.sendTo(c, map[string]any{"t": "closed", "msg": "No match is running. The host starts Overcharge from the lobby with Start for everyone."})
		s.mu.Unlock()
		c.close()
		return
	case len(s.clients) >= s.cfg.MaxPlayers:
		s.sendTo(c, map[string]any{"t": "closed", "msg": "The match is full."})
		s.mu.Unlock()
		c.close()
		return
	}
	p := s.addPlayer(s.uniqueName(cleanName(hello.Name)), nil)
	p.c = c
	c.p = p
	s.setLook(p, hello.Look)
	s.clients[c] = true
	s.lastHuman = time.Time{}
	s.sendTo(c, s.welcome(p))
	s.respawn(p)
	s.rebalanceBots()
	s.broadcastChat("", p.Name+" entered the arena")
	s.mu.Unlock()

	for {
		var m inMsg
		if conn.ReadJSON(&m) != nil {
			break
		}
		s.mu.Lock()
		s.handleMsg(p, &m)
		s.mu.Unlock()
	}

	s.mu.Lock()
	if s.clients[c] {
		delete(s.clients, c)
		delete(s.players, p.ID)
		if p.vote != "" {
			s.broadcastVotes()
		}
		if p.assist || p.assistReq {
			s.sendAssistList()
		}
		if len(s.clients) == 0 {
			s.lastHuman = time.Now()
		}
		s.broadcastChat("", p.Name+" left the arena")
		s.rebalanceBots()
		s.scoreDirty = true
	}
	s.mu.Unlock()
	c.close()
}

func (s *Server) uniqueName(n string) string {
	taken := func(n string) bool {
		for _, p := range s.players {
			if strings.EqualFold(p.Name, n) {
				return true
			}
		}
		return false
	}
	if !taken(n) {
		return n
	}
	for i := 2; ; i++ {
		c := n
		if r := []rune(c); len(r) > 12 {
			c = string(r[:12])
		}
		c = c + "#" + itoa(i)
		if !taken(c) {
			return c
		}
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func (s *Server) handleMsg(p *Player, m *inMsg) {
	switch m.T {
	case "pause":
		s.setPaused(p, m.On)
	case "in":
		if m.PZ != nil {
			s.setPaused(p, *m.PZ)
		}
		if m.W >= 0 && m.W < NumWeapons && p.Has[m.W] {
			p.W = m.W
		}
		p.Fire = m.F && !p.paused
		p.lock = m.L && p.c != nil && p.c.host && s.cfg.Rules.HostLockOn
		p.Yaw, p.Pitch = m.Yaw, math.Max(-1.55, math.Min(1.55, m.Pitch))
		p.viewTime = m.VT
		if !p.Alive || m.SN != p.spawnSeq {
			return
		}
		np := Vec{m.P[0], m.P[1], m.P[2]}
		if math.IsNaN(np.X+np.Y+np.Z) || np.Y > 60 {
			return
		}
		reachX, reachZ := s.level.reach()
		if math.Abs(np.X) > reachX || math.Abs(np.Z) > reachZ || np.Y < -30 || np.Y < s.fallLimit() {
			if np.Y < -30 || np.Y < s.fallLimit() {
				s.fellOff(p)
			} else {
				s.leftArena(p) // flew far out past the walls
			}
			return
		}
		if p.paused {
			np = s.limitPausedMove(p, np)
		}
		p.Pos = np
		p.Vel = Vec{m.V[0], m.V[1], m.V[2]}
		p.OnGround = m.G
	case "respawn":
		if !p.Alive && s.now() >= p.diedAt+s.cfg.Rules.RespawnDelay && !s.matchOver {
			s.respawn(p)
		}
	case "nuke":
		s.callNuke(p)
	case "look":
		s.setLook(p, m.Look)
	case "unstick":
		// Any player can respawn themselves from the Esc menu, for when
		// they're stuck. It isn't a death, and works once every 10 seconds.
		now := s.now()
		if !p.Alive || s.matchOver || now < p.unstickAt {
			return
		}
		p.unstickAt = now + unstickCooldown
		s.respawn(p)
	case "rules":
		if p.c == nil || !p.c.host || m.Rules == nil {
			return
		}
		s.setRules(*m.Rules)
		s.broadcastChat("", p.Name+" changed the match settings")
		if fn := s.OnRulesChange; fn != nil {
			r := s.cfg.Rules
			go fn(r)
		}
	case "end":
		if p.c == nil || !p.c.host {
			return
		}
		if fn := s.OnEndRequested; fn != nil {
			go fn(p.Name)
		} else {
			go s.StopWithMessage(p.Name + " (the host) ended the game.")
		}
	case "bots":
		if p.c == nil || !p.c.host {
			return
		}
		s.setBots(m.N)
		if m.N <= 0 {
			s.broadcastChat("", p.Name+" removed the bots")
		} else {
			s.broadcastChat("", fmt.Sprintf("%s set bots to fill up to %d players", p.Name, s.cfg.MinPlayers))
		}
		if fn := s.OnBotsChange; fn != nil {
			n := s.cfg.MinPlayers
			go fn(n)
		}
	case "vote":
		if p.c == nil || (m.Map != "" && !contains(LevelKeys, m.Map)) || p.vote == m.Map {
			return
		}
		p.vote = m.Map
		s.broadcastVotes()
		if m.Map != "" {
			s.broadcastChat("", p.Name+" voted for "+NewLevel(m.Map).Name+" next")
		}
	case "assist": // a controller player asks for aim assist (F) or turns it off
		if p.c == nil {
			return
		}
		switch {
		case !m.F:
			p.assist, p.assistReq = false, false
			s.scoreDirty = true
		case p.c.host:
			p.assist, p.assistReq = true, false // the host needs no one's approval
			s.scoreDirty = true
		case !p.assist && !p.assistReq:
			p.assistReq = true
			s.broadcastChat("", p.Name+" asked for aim assist. The host can approve it in the Esc menu.")
		}
		s.sendAssist(p)
	case "assistok": // the host approves (F) or refuses aim assist for player N
		q := s.players[m.N]
		if p.c == nil || !p.c.host || q == nil || q.c == nil {
			return
		}
		q.assist, q.assistReq = m.F, false
		s.scoreDirty = true // everyone sees who uses aim assist
		if m.F {
			s.broadcastChat("", "The host turned on aim assist for "+q.Name)
		} else {
			s.broadcastChat("", "The host turned off aim assist for "+q.Name)
		}
		s.sendAssist(q)
	case "startnow":
		if p.c != nil && p.c.host && s.voting {
			s.restartAt = s.now()
		}
	case "chat":
		t := strings.TrimSpace(m.Text)
		if r := []rune(t); len(r) > 120 {
			t = string(r[:120])
		}
		if t != "" {
			s.broadcastChat(p.Name, t)
		}
	}
}

// votes counts the players' votes for the next arena.
func (s *Server) votes() map[string]int {
	v := map[string]int{}
	for _, k := range LevelKeys {
		v[k] = 0
	}
	for _, p := range s.players {
		if p.vote != "" {
			v[p.vote]++
		}
	}
	return v
}

func (s *Server) broadcastVotes() {
	s.broadcast(map[string]any{"t": "votes", "v": s.votes()})
}

func (s *Server) clearVotes() {
	for _, p := range s.players {
		p.vote = ""
	}
	s.broadcastVotes()
}

// applyVote switches to the arena with the most votes when a new match
// starts. A tie keeps the current arena. The votes are then used up, so a
// host who picks an arena keeps it until players vote again.
func (s *Server) applyVote() bool {
	v := s.votes()
	best, n := s.level.Key, v[s.level.Key]
	for _, k := range LevelKeys {
		if v[k] > n {
			best, n = k, v[k]
		}
	}
	if best == s.level.Key {
		s.clearVotes()
		return false
	}
	r := s.cfg.Rules
	r.Map = best
	s.setRules(r)
	s.broadcastChat("", "The vote picked "+s.level.Name)
	if fn := s.OnRulesChange; fn != nil {
		go fn(s.cfg.Rules)
	}
	return true
}

func (s *Server) welcome(p *Player) map[string]any {
	return map[string]any{
		"votes": s.votes(), "maps": arenaList(),
		"t": "welcome", "id": p.ID, "name": p.Name, "level": s.level, "weapons": Weapons,
		"phys": Physics(), "time": s.now(), "fragLimit": s.fragLimit(),
		"host": p.c != nil && p.c.host, "bots": s.cfg.MinPlayers, "rules": s.cfg.Rules,
		"ladder": gunLadder, "paint": s.paintJSON(),
	}
}

func (s *Server) addPlayer(name string, b *bot) *Player {
	s.nextID++
	p := &Player{ID: s.nextID, Name: name, bot: b, Hue: math.Mod(float64(s.nextID)*0.618034, 1)}
	p.autoHue = p.Hue
	s.joinTeam(p)
	if b != nil {
		p.Hat, p.Model = s.rng.Intn(NumHats+1), s.rng.Intn(NumModels)
	}
	s.players[p.ID] = p
	s.scoreDirty = true
	return p
}

// rebalanceBots adds or removes bots so the match has MinPlayers players.
func (s *Server) rebalanceBots() {
	humans := len(s.clients)
	want := s.cfg.MinPlayers - humans
	if want < 0 {
		want = 0
	}
	var bots []*Player
	for _, p := range s.players {
		if p.bot != nil && !p.zombie {
			bots = append(bots, p)
		}
	}
	sort.Slice(bots, func(i, j int) bool { return bots[i].ID < bots[j].ID })
	for len(bots) > want {
		last := bots[len(bots)-1]
		delete(s.players, last.ID)
		bots = bots[:len(bots)-1]
		s.scoreDirty = true
	}
	for len(bots) < want {
		name := s.botNames[s.rng.Intn(len(s.botNames))]
		for i := 0; i < 20; i++ {
			if s.uniqueName(name) == name {
				break
			}
			name = s.botNames[s.rng.Intn(len(s.botNames))]
		}
		p := s.addPlayer(s.uniqueName(name), newBot(s.rng))
		s.respawn(p)
		bots = append(bots, p)
	}
}

// unstickCooldown is how often a player can respawn from the Esc menu.
const unstickCooldown = 10

func (s *Server) resetMatch() {
	now := s.now()
	s.matchStart = now
	s.matchOver = false
	s.voting = false
	s.winner = ""
	s.projs = nil
	s.strikes = nil
	s.clearPaint()
	s.items = s.items[:0]
	for _, sp := range s.level.Items {
		s.items = append(s.items, &item{ItemSpot: sp, avail: s.cfg.Rules.itemOn(sp.Kind)})
	}
	for _, p := range s.players {
		p.Frags, p.Deaths, p.nukes = 0, 0, 0
		p.streak, p.boostUntil = 0, 0
	}
	s.setupMode()
	for _, p := range s.players {
		s.respawn(p)
	}
	s.scoreDirty = true
}

// respawn puts p at the spawn point farthest from everyone else (or, on the
// bigger map sizes, a comfortable distance from the nearest enemy), with a
// little randomness so spawns aren't predictable.
func (s *Server) respawn(p *Player) {
	type cand struct {
		sp    Spawn
		score float64
	}
	// a flag carrier who leaves the arena or respawns sends the flag home
	for _, f := range s.flags {
		if f.carrier == p {
			s.returnFlag(f, "")
		}
	}
	var cs []cand
	for _, sp := range s.teamSpawns(p, s.level.Spawns) {
		d := 1000.0
		for _, q := range s.players {
			if q != p && q.Alive && s.foes(p, q) {
				d = math.Min(d, q.Pos.Dist(sp.Pos))
			}
		}
		cs = append(cs, cand{sp, s.level.spawnScore(d)})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].score > cs[j].score })
	pick := cs[s.rng.Intn(min(3, len(cs)))].sp

	p.Pos, p.Vel, p.OnGround = pick.Pos, Vec{}, true
	p.Yaw, p.Pitch = pick.Yaw, 0
	r := &s.cfg.Rules
	p.HP, p.Armor = float64(r.StartHealth), float64(r.StartArmor)
	p.Has = [NumWeapons]bool{WBlaster: true}
	p.Ammo = [NumWeapons]int{WBlaster: Weapons[WBlaster].Start}
	p.W = WBlaster
	p.Has[WKnife], p.Ammo[WKnife] = true, 1
	if r.weaponOn(WGrenade) {
		p.Has[WGrenade], p.Ammo[WGrenade] = true, Weapons[WGrenade].Start
	}
	if r.StartWeapons == "all" {
		for w := range Weapons {
			if r.weaponOn(w) {
				p.Has[w] = true
				p.Ammo[w] = Weapons[w].Start
			}
		}
		if p.bot != nil {
			p.W = bestWeapon(p)
		}
	}
	switch {
	case p.zombie:
		p.Has, p.Ammo = [NumWeapons]bool{}, [NumWeapons]int{}
		p.HP, p.Armor = 60+12*float64(max(s.wave, -s.wave, 1)), 0
	case r.Mode == "gungame":
		s.gunGameLoadout(p)
	}
	p.Alive = true
	p.Fire = false
	p.fx, p.Slow, p.padding = status{}, 0, false
	p.nextFire = s.now() + 0.3
	p.shieldUntil = 0
	if r.SpawnShield > 0 {
		p.shieldUntil = s.now() + r.SpawnShield
	}
	p.spawnSeq++
	p.histN = 0
	if p.bot != nil {
		p.bot.reset()
	}
	if p.c != nil {
		s.sendTo(p.c, map[string]any{"t": "spawn", "p": vecJSON(p.Pos), "yaw": p.Yaw, "sn": p.spawnSeq})
	}
	s.broadcast(map[string]any{"t": "fx", "k": "spawn", "a": vecJSON(p.Pos)})
}

func r2(x float64) float64 { return math.Round(x*100) / 100 }

func vecJSON(v Vec) [3]float64 { return [3]float64{r2(v.X), r2(v.Y), r2(v.Z)} }

func (s *Server) sendTo(c *client, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.sendRaw(c, data)
}

func (s *Server) sendRaw(c *client, data []byte) {
	defer func() { recover() }() // the client may have just closed
	select {
	case c.send <- data:
	default: // a stalled client drops messages rather than stalling the match
	}
}

func (s *Server) broadcast(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	for c := range s.clients {
		s.sendRaw(c, data)
	}
}

func (s *Server) broadcastChat(from, text string) {
	s.broadcast(map[string]any{"t": "chat", "n": from, "text": text})
}

func (s *Server) loop(stop chan struct{}) {
	t := time.NewTicker(time.Second / tickRate)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.mu.Lock()
			if s.running {
				s.step(1.0 / tickRate)
			}
			s.mu.Unlock()
		}
	}
}

func (s *Server) step(dt float64) {
	s.tick++
	now := s.now()

	if s.matchOver && now >= s.restartAt {
		if !s.applyVote() { // switching arenas restarts the match itself
			s.resetMatch()
			s.broadcast(map[string]any{"t": "match", "k": "start"})
		}
	}

	for _, p := range s.players {
		if p.bot != nil {
			s.botThink(p, dt, now)
		}
	}
	for _, p := range s.players {
		if !p.Alive {
			auto := s.cfg.Rules.RespawnDelay + 2
			if p.bot != nil {
				auto = s.cfg.Rules.RespawnDelay + 1
			}
			if now >= p.diedAt+auto && !s.matchOver && !s.zombieMode() {
				s.respawn(p) // in zombies the fallen come back with the next wave
			}
			continue
		}
		if p.Pos.Y < s.fallLimit() {
			s.fellOff(p)
			continue
		}
		if s.level.OutOfBounds(p.Pos) {
			s.leftArena(p)
			continue
		}
		if p.W == WLaser && p.Has[WLaser] && p.Ammo[WLaser] > 0 {
			s.stepCharge(p, now)
			continue
		}
		p.fx.chargeAt = 0 // switching weapons drops the charge
		if p.Fire && !p.paused && now >= p.nextFire && !s.matchOver {
			s.fire(p, now)
		}
	}
	s.stepStatus(now)
	s.stepProjectiles(dt, now)
	s.stepStrikes(now)
	s.stepMode(now, dt)
	s.stepItems(now)

	if s.tick%tickRate == 0 {
		for _, p := range s.players {
			if p.Alive && p.HP > 100 {
				p.HP--
			}
			if p.Alive && p.Armor > 100 {
				p.Armor--
			}
		}
		if !s.matchOver && !s.zombieMode() && now-s.matchStart >= s.cfg.TimeLimit.Seconds() {
			s.endMatch()
		}
	}
	for _, p := range s.players {
		p.hist[p.histN%histLen] = histEntry{now, p.Pos}
		p.histN++
	}
	if s.tick%snapEvery == 0 {
		s.sendSnapshots(now)
	}
	if s.scoreDirty || s.tick%(tickRate*2) == 0 {
		s.scoreDirty = false
		s.broadcast(s.scores(now))
	}
}

func (s *Server) scores(now float64) map[string]any {
	type row struct {
		I  int     `json:"i"`
		N  string  `json:"n"`
		F  int     `json:"f"`
		D  int     `json:"d"`
		B  bool    `json:"b"`
		H  float64 `json:"h"`
		Ht int     `json:"ht"`
		Bd int     `json:"bd"`
		Cs float64 `json:"cs"`
		As bool    `json:"as,omitempty"` // using aim assist
		Tm int     `json:"tm,omitempty"` // team
		Z  bool    `json:"z,omitempty"`  // a zombie
	}
	rows := []row{}
	for _, p := range s.players {
		hue := s.displayHue(p) // team colors in team modes
		rows = append(rows, row{p.ID, p.Name, p.Frags, p.Deaths, p.bot != nil, r2(hue), p.Hat, p.Model, p.Chest, p.assist, p.team, p.zombie})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].F != rows[j].F {
			return rows[i].F > rows[j].F
		}
		return rows[i].D < rows[j].D
	})
	left := s.cfg.TimeLimit.Seconds() - (now - s.matchStart)
	if s.matchOver {
		left = s.restartAt - now
	}
	m := map[string]any{"t": "score", "ps": rows, "left": math.Max(0, math.Round(left)),
		"over": s.matchOver, "vote": s.voting, "win": s.winner, "limit": s.fragLimit()}
	if s.zombieMode() && !s.matchOver {
		m["left"] = -1 // no time limit
	}
	s.modeScores(m)
	return m
}

// voteSeconds is how long the vote screen stays up before the first match.
const voteSeconds = 20

// openVote holds the match (no shooting, no damage) and shows everyone the
// arena vote for secs seconds.
func (s *Server) openVote(secs float64) {
	s.matchOver = true
	s.voting = true
	s.winner = ""
	s.restartAt = s.now() + secs
	s.scoreDirty = true
	s.broadcastVotes()
}

func (s *Server) endMatch() {
	if s.matchOver {
		return
	}
	name, human := s.winnerName()
	s.matchOver = true
	s.voting = true
	s.restartAt = s.now() + 12
	if name != "" {
		s.winner = name
		if fn := s.OnMatchEnd; fn != nil {
			go fn(name, human)
		}
	}
	s.projs = nil
	s.drones = nil
	s.scoreDirty = true
	s.broadcast(map[string]any{"t": "match", "k": "over", "win": s.winner})
}

func (s *Server) sendSnapshots(now float64) {
	type ps struct {
		I  int        `json:"i"`
		P  [3]float64 `json:"p"`
		Y  float64    `json:"y"`
		X  float64    `json:"x"`
		W  int        `json:"w"`
		A  bool       `json:"a"`
		F  bool       `json:"f,omitempty"`
		O  bool       `json:"o,omitempty"`  // Overdrive
		S  bool       `json:"s,omitempty"`  // spawn protection
		PZ bool       `json:"pz,omitempty"` // pause protection (paused, or just unpaused)
		H  int        `json:"h"`            // health, for the bar over their head
		C  int        `json:"c,omitempty"`  // Ice Gun hits slowing them
		V  bool       `json:"v,omitempty"`  // poisoned by paint
		G  float64    `json:"g,omitempty"`  // Laser Rifle charge, 0-1
	}
	players := make([]ps, 0, len(s.players))
	for _, p := range s.players {
		players = append(players, ps{p.ID, vecJSON(p.Pos), r2(p.Yaw), r2(p.Pitch), p.W, p.Alive, now < p.arcUntil, now < p.boostUntil, now < p.shieldUntil, p.pauseProtected(now), int(math.Ceil(math.Max(0, p.HP))),
			len(p.fx.chills), now < p.fx.poisonTill, r2(p.charge(now))})
	}
	type pj struct {
		I int        `json:"i"`
		P [3]float64 `json:"p"`
		V [3]float64 `json:"v"`
		W int        `json:"w"`
	}
	projs := make([]pj, 0, len(s.projs))
	for _, q := range s.projs {
		projs = append(projs, pj{q.id, vecJSON(q.pos), vecJSON(q.vel), q.w})
	}
	var items strings.Builder
	for _, it := range s.items {
		if it.avail {
			items.WriteByte('1')
		} else {
			items.WriteByte('0')
		}
	}
	snap := map[string]any{"ps": players, "pr": projs, "it": items.String(), "tm": r2(now)}
	s.modeSnapshot(snap)
	shared, _ := json.Marshal(snap)
	for c := range s.clients {
		p := c.p
		var has int
		for i, h := range p.Has {
			if h {
				has |= 1 << i
			}
		}
		me, _ := json.Marshal(map[string]any{"hp": math.Ceil(p.HP), "ar": math.Ceil(p.Armor), "am": p.Ammo,
			"has": has, "w": p.W, "alive": p.Alive, "st": p.streak, "od": math.Ceil(math.Max(0, p.boostUntil-now)), "nk": p.nukes, "tm": p.team,
			"sl": r2(p.speedScale()), "ch": len(p.fx.chills), "po": now < p.fx.poisonTill, "cg": r2(p.charge(now)),
			"rl": r2(math.Max(0, p.fx.reloadAt-now))})
		msg := make([]byte, 0, len(shared)+len(me)+16)
		msg = append(msg, `{"t":"s","me":`...)
		msg = append(msg, me...)
		msg = append(msg, ',')
		msg = append(msg, shared[1:]...)
		s.sendRaw(c, msg)
	}
}

// bestWeapon picks the strongest weapon p has ammo for.
func bestWeapon(p *Player) int {
	for _, w := range []int{WHavoc, WLance, WLongshot, WSMG, WIon, WLaser, WArc, WBow, WIce, WPaint, WScatter, WBazooka, WBlaster} {
		if p.Has[w] && p.Ammo[w] > 0 {
			return w
		}
	}
	return WBlaster
}

func (s *Server) fire(p *Player, now float64) {
	if !p.Has[p.W] || p.Ammo[p.W] <= 0 {
		w := bestWeapon(p)
		if w == p.W || p.Ammo[w] <= 0 {
			return
		}
		p.W = w
		if p.c != nil {
			s.sendTo(p.c, map[string]any{"t": "wsel", "w": w})
		}
		if w == WLaser {
			return // it has to charge first
		}
	}
	w := &Weapons[p.W]
	if w.Reload > 0 {
		if now < p.fx.reloadAt {
			return
		}
		p.fx.reloadAt = now + w.Reload
	}
	p.nextFire = now + w.Refire
	p.shieldUntil = 0 // firing ends spawn protection
	if !s.cfg.Rules.InfiniteAmmo && p.W != WKnife {
		p.Ammo[p.W]--
	}
	eye := p.eye()
	dir := aimDir(p.Yaw, p.Pitch)
	rewind := now
	if p.bot == nil {
		rewind = math.Max(now-0.25, math.Min(now, p.viewTime))
	}

	switch p.W {
	case WHavoc, WIon, WBow, WBazooka, WPaint, WIce:
		s.nextProj++
		start := eye.Add(dir.Mul(0.6)).Add(Vec{0, -0.2, 0})
		if !s.level.Visible(eye, start) {
			start = eye
		}
		q := &proj{id: s.nextProj, w: p.W, owner: p, pos: start, vel: dir.Mul(w.Speed), born: now, ghost: p.lock}
		if p.W == WBow {
			q.blast, q.blastD = arrowBlast(p.streak)
		}
		s.projs = append(s.projs, q)
		s.broadcast(map[string]any{"t": "fx", "k": "shot", "w": p.W, "o": p.ID, "a": vecJSON(eye)})
	case WGrenade:
		s.nextProj++
		start := eye.Add(dir.Mul(0.5))
		if !s.level.Visible(eye, start) {
			start = eye
		}
		vel := dir.Mul(w.Speed).Add(Vec{0, 4, 0}).Add(Vec{p.Vel.X, 0, p.Vel.Z}.Mul(0.5))
		s.projs = append(s.projs, &proj{id: s.nextProj, w: p.W, owner: p, pos: start, vel: vel, born: now, ghost: p.lock})
		s.broadcast(map[string]any{"t": "fx", "k": "shot", "w": p.W, "o": p.ID, "a": vecJSON(eye)})
	case WKnife:
		s.broadcast(map[string]any{"t": "fx", "k": "shot", "w": p.W, "o": p.ID, "a": vecJSON(eye)})
		if v, _ := s.trace(p, eye, dir, w.Range, rewind); v != nil {
			s.damage(v, p, w.Damage, p.W, dir.Mul(3))
		}
	case WArc:
		p.arcUntil = now + 0.12
		if v, _ := s.trace(p, eye, dir, w.Range, rewind); v != nil {
			s.damage(v, p, w.Damage, p.W, dir.Mul(0.25))
		}
	case WLongshot:
		// The sniper round pierces players and some walls: it hits every
		// player in its path until it runs out of range, has gone through
		// longshotMaxWalls walls, or meets a wall too thick to pierce.
		// Each wall it went through cuts the damage.
		hits, pierced, end := s.tracePierce(p, eye, dir, w.Range, rewind)
		s.broadcast(map[string]any{"t": "fx", "k": "shot", "w": p.W, "o": p.ID, "a": vecJSON(eye),
			"b": [][3]float64{vecJSON(end)}, "h": pierced})
		heads := 0
		for _, hit := range hits {
			dmg := w.Damage * longshotWallScale(hit.walls)
			if hit.at.Y-hit.p.posAt(rewind).Y > 1.4 {
				dmg *= 1.5 // headshot, of the damage left after the walls
				heads++
			}
			s.damage(hit.p, p, dmg, p.W, dir.Mul(dmg*0.05))
		}
		if heads > 0 && p.c != nil {
			s.sendTo(p.c, map[string]any{"t": "headshot"})
		}
	default:
		hits := map[*Player]float64{}
		var ends [][3]float64
		for i := 0; i < w.Pellets; i++ {
			d := dir
			if w.Spread > 0 {
				d = spread(dir, w.Spread, s.rng)
			}
			v, end := s.trace(p, eye, d, w.Range, rewind)
			if v != nil {
				dmg := w.Damage
				if p.W == WLongshot && end.Y-v.posAt(rewind).Y > 1.4 {
					dmg *= 1.5 // headshot
					if p.c != nil {
						s.sendTo(p.c, map[string]any{"t": "headshot"})
					}
				}
				hits[v] += dmg
			}
			ends = append(ends, vecJSON(end))
		}
		s.broadcast(map[string]any{"t": "fx", "k": "shot", "w": p.W, "o": p.ID, "a": vecJSON(eye), "b": ends})
		for v, dmg := range hits {
			s.damage(v, p, dmg, p.W, dir.Mul(dmg*0.05))
		}
	}
}

func spread(dir Vec, amount float64, rng *rand.Rand) Vec {
	up := Vec{0, 1, 0}
	if math.Abs(dir.Y) > 0.95 {
		up = Vec{1, 0, 0}
	}
	right := Vec{dir.Y*up.Z - dir.Z*up.Y, dir.Z*up.X - dir.X*up.Z, dir.X*up.Y - dir.Y*up.X}.Norm()
	up2 := Vec{right.Y*dir.Z - right.Z*dir.Y, right.Z*dir.X - right.X*dir.Z, right.X*dir.Y - right.Y*dir.X}
	a := rng.Float64() * 2 * math.Pi
	r := math.Sqrt(rng.Float64()) * amount
	return dir.Add(right.Mul(math.Cos(a) * r)).Add(up2.Mul(math.Sin(a) * r)).Norm()
}

// trace finds what a shot from o along d hits: another player (rewound to
// time t, where the shooter saw them) or the level.
func (s *Server) trace(shooter *Player, o, d Vec, maxT, t float64) (*Player, Vec) {
	best := s.level.Ray(o, d, maxT)
	if shooter != nil && shooter.lock {
		best = maxT // the host's lock-on shoots through walls
	}
	var victim *Player
	const slack = 0.08
	for _, q := range s.players {
		if q == shooter || !q.Alive {
			continue
		}
		pos := q.posAt(t)
		mn := Vec{pos.X - PlayerHalf - slack, pos.Y - slack, pos.Z - PlayerHalf - slack}
		mx := Vec{pos.X + PlayerHalf + slack, pos.Y + PlayerHeight + slack, pos.Z + PlayerHalf + slack}
		if hit, ok := rayBox(o, d, mn, mx); ok && hit < best {
			best, victim = hit, q
		}
	}
	return victim, o.Add(d.Mul(best))
}

// Longshot wall penetration. Walls are the level's solid boxes; boxes that
// touch or overlap along the shot (a deck and the hull under it, stacked
// steps) count as one wall. Across the maps, cover, pillars, columns, thin
// walls and deck edges are 0.2 to 6 units through, while outer boundary
// walls are 2 units thick, sheds, stair houses and building blocks 10 to
// 16+, and platform and floor slabs shot along their length are longer
// still.
const (
	longshotMaxWalls     = 2   // walls a round can pierce; it stops in the next one
	longshotMaxThickness = 6.0 // a wall thicker than this (units along the shot) stops the round
)

// longshotWallScale is the share of the Longshot's damage left after
// piercing walls: all of it, 75% after one wall, 50% after two.
func longshotWallScale(walls int) float64 {
	switch walls {
	case 0:
		return 1
	case 1:
		return 0.75
	}
	return 0.5
}

// outerWall reports whether b is an outer boundary wall of a walled arena:
// such walls are 2 units thick and run the length of a side (56 or more).
func outerWall(b Box) bool {
	if b.Mat != "wall" {
		return false
	}
	dx, dz := b.Max.X-b.Min.X, b.Max.Z-b.Min.Z
	return math.Min(dx, dz) <= 2+1e-6 && math.Max(dx, dz) >= 50
}

// raySpan returns where the ray o + t*d enters and leaves box b.
func raySpan(o, d Vec, b Box) (float64, float64, bool) {
	tmin, tmax := math.Inf(-1), math.Inf(1)
	for _, ax := range [3][4]float64{{o.X, d.X, b.Min.X, b.Max.X}, {o.Y, d.Y, b.Min.Y, b.Max.Y}, {o.Z, d.Z, b.Min.Z, b.Max.Z}} {
		if math.Abs(ax[1]) < 1e-12 {
			if ax[0] < ax[2] || ax[0] > ax[3] {
				return 0, 0, false
			}
			continue
		}
		t1, t2 := (ax[2]-ax[0])/ax[1], (ax[3]-ax[0])/ax[1]
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tmin, tmax = math.Max(tmin, t1), math.Min(tmax, t2)
		if tmin > tmax {
			return 0, 0, false
		}
	}
	return tmin, tmax, true
}

// solidSpan is a stretch of the shot's path inside level geometry.
type solidSpan struct {
	in, out float64
	outer   bool // includes an outer boundary wall
}

// pierceHit is one player a piercing shot hit, where, and how many walls
// the shot had gone through before reaching them.
type pierceHit struct {
	p     *Player
	at    Vec
	walls int
}

// tracePierce follows a Longshot round from o along d for up to maxT,
// through players and walls. It returns every player it hits before it
// stops (nearest first, each once, with the walls pierced before them),
// those hit points for the clients' effects, and where the shot ends: at
// maxT, or at the face of the wall that stops it. Players never slow or
// stop it. A wall stops it if it is an outer boundary wall, is thicker
// than longshotMaxThickness along the shot, or would be wall number
// longshotMaxWalls+1.
func (s *Server) tracePierce(shooter *Player, o, d Vec, maxT, t float64) ([]pierceHit, [][3]float64, Vec) {
	const slack = 0.08
	// solid stretches of the path, merged where boxes touch
	var spans []solidSpan
	for _, b := range s.level.Boxes {
		in, out, ok := raySpan(o, d, b)
		if !ok || out <= 0 || in >= maxT {
			continue
		}
		spans = append(spans, solidSpan{math.Max(in, 0), out, outerWall(b)})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].in < spans[j].in })
	merged := spans[:0]
	for _, sp := range spans {
		if n := len(merged); n > 0 && sp.in <= merged[n-1].out+1e-6 {
			merged[n-1].out = math.Max(merged[n-1].out, sp.out)
			merged[n-1].outer = merged[n-1].outer || sp.outer
			continue
		}
		merged = append(merged, sp)
	}
	end, walls := maxT, 0
	piercedOut := []float64{} // exit distances of the walls the shot went through
	for _, sp := range merged {
		if sp.outer || sp.out-sp.in > longshotMaxThickness || walls >= longshotMaxWalls {
			end = sp.in
			break
		}
		walls++
		piercedOut = append(piercedOut, sp.out)
	}

	var hits []pierceHit
	for _, q := range s.players {
		if q == shooter || !q.Alive {
			continue
		}
		pos := q.posAt(t)
		mn := Vec{pos.X - PlayerHalf - slack, pos.Y - slack, pos.Z - PlayerHalf - slack}
		mx := Vec{pos.X + PlayerHalf + slack, pos.Y + PlayerHeight + slack, pos.Z + PlayerHalf + slack}
		if hit, ok := rayBox(o, d, mn, mx); ok && hit < end {
			through := 0
			for _, out := range piercedOut {
				if out <= hit {
					through++
				}
			}
			hits = append(hits, pierceHit{q, o.Add(d.Mul(hit)), through})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return o.Dist(hits[i].at) < o.Dist(hits[j].at) })
	var pts [][3]float64
	for _, h := range hits {
		pts = append(pts, vecJSON(h.at))
	}
	return hits, pts, o.Add(d.Mul(end))
}

func (s *Server) stepProjectiles(dt, now float64) {
	keep := s.projs[:0]
	for _, q := range s.projs {
		if q.w == WGrenade {
			if s.stepGrenade(q, dt, now) {
				keep = append(keep, q)
			}
			continue
		}
		q.vel.Y -= Gravity * s.level.gravity() * Weapons[q.w].Drop * dt
		step := q.vel.Mul(dt)
		dist := step.Len()
		if dist < 1e-9 { // the very top of a straight-up shot
			keep = append(keep, q)
			continue
		}
		dir := step.Mul(1 / dist)
		t := s.level.Ray(q.pos, dir, dist)
		if q.ghost {
			t = dist
		}
		var direct *Player
		for _, p := range s.players {
			if p == q.owner || !p.Alive {
				continue
			}
			mn := Vec{p.Pos.X - PlayerHalf - 0.15, p.Pos.Y - 0.15, p.Pos.Z - PlayerHalf - 0.15}
			mx := Vec{p.Pos.X + PlayerHalf + 0.15, p.Pos.Y + PlayerHeight + 0.15, p.Pos.Z + PlayerHalf + 0.15}
			if hit, ok := rayBox(q.pos, dir, mn, mx); ok && hit <= t {
				t, direct = hit, p
			}
		}
		if t < dist || now-q.born > 6 {
			at := q.pos.Add(dir.Mul(math.Max(0, t-0.05)))
			s.impact(q, at, dir, direct)
			continue
		}
		q.pos = q.pos.Add(step)
		keep = append(keep, q)
	}
	s.projs = keep
}

// stepGrenade bounces a grenade along and blows it up when its fuse runs
// out or it hits an enemy. It returns false once it has blown up.
func (s *Server) stepGrenade(q *proj, dt, now float64) bool {
	before := q.vel
	defer func() {
		// a real knock, not the last little hops before it lies still
		if q.vel.Sub(before).Len() > 3 && now >= q.boingAt {
			q.boingAt = now + 0.12
			s.broadcast(map[string]any{"t": "fx", "k": "bounce", "a": vecJSON(q.pos)})
		}
	}()
	q.vel.Y -= Gravity * s.level.gravity() * dt
	for _, p := range s.players {
		if p == q.owner || !p.Alive || !s.foes(q.owner, p) {
			continue
		}
		c := p.Pos.Add(Vec{0, PlayerHeight / 2, 0})
		if q.pos.FlatDist(c) < PlayerHalf+0.2 && math.Abs(q.pos.Y-c.Y) < PlayerHeight/2+0.2 {
			s.explode(q.owner, q.w, q.pos, nil)
			return false
		}
	}
	// move one axis at a time so it bounces off floors and walls
	for axis := 0; axis < 3; axis++ {
		var d Vec
		switch axis {
		case 0:
			d = Vec{q.vel.X * dt, 0, 0}
		case 1:
			d = Vec{0, q.vel.Y * dt, 0}
		default:
			d = Vec{0, 0, q.vel.Z * dt}
		}
		l := d.Len()
		if l < 1e-6 {
			continue
		}
		if !q.ghost && s.level.Ray(q.pos, d.Mul(1/l), l+0.12) <= l+0.1 {
			switch axis {
			case 0:
				q.vel.X *= -0.45
			case 1:
				q.vel.Y *= -0.35
				q.vel.X *= 0.7
				q.vel.Z *= 0.7
			default:
				q.vel.Z *= -0.45
			}
			continue
		}
		q.pos = q.pos.Add(d)
	}
	if now-q.born >= grenadeFuse || q.pos.Y < -30 {
		s.explode(q.owner, q.w, q.pos.Add(Vec{0, 0.2, 0}), nil)
		return false
	}
	return true
}

func (s *Server) explode(owner *Player, wi int, at Vec, direct *Player) {
	s.blast(owner, wi, at, direct, Weapons[wi].Splash, Weapons[wi].SplashD)
}

// blast is explode with its own splash radius and damage.
func (s *Server) blast(owner *Player, wi int, at Vec, direct *Player, radius, splashD float64) {
	w := &Weapons[wi]
	s.broadcast(map[string]any{"t": "fx", "k": "boom", "w": wi, "a": vecJSON(at), "r": r2(radius)})
	for _, p := range s.players {
		if !p.Alive {
			continue
		}
		center := p.Pos.Add(Vec{0, PlayerHeight / 2, 0})
		closest := Vec{
			math.Max(p.Pos.X-PlayerHalf, math.Min(at.X, p.Pos.X+PlayerHalf)),
			math.Max(p.Pos.Y, math.Min(at.Y, p.Pos.Y+PlayerHeight)),
			math.Max(p.Pos.Z-PlayerHalf, math.Min(at.Z, p.Pos.Z+PlayerHalf)),
		}
		d := closest.Dist(at)
		var dmg float64
		if p == direct {
			dmg = w.Damage
		} else if d < radius && s.level.Visible(at, center) {
			dmg = splashD * (1 - d/radius)
		}
		if dmg <= 0 {
			continue
		}
		push := center.Sub(at)
		if push.Len() < 0.01 {
			push = Vec{0, 1, 0}
		}
		knock := push.Norm().Mul(math.Min(dmg*0.16, maxKnock))
		if wi == WGrenade {
			dmg *= s.cfg.Rules.GrenadeDamage
		}
		if p == owner {
			dmg *= 0.5
		}
		s.damage(p, owner, dmg, wi, knock)
	}
}

// canHurt reports whether attacker (nil or p for p's own doing) can hurt p
// right now.
func (s *Server) canHurt(p, attacker *Player) bool {
	if !p.Alive || s.matchOver {
		return false
	}
	if attacker != nil && attacker != p && !s.foes(attacker, p) {
		return false // no friendly fire
	}
	if p.pauseProtected(s.now()) {
		return false // paused, or within 1 s of unpausing
	}
	if attacker != nil && attacker != p && s.now() < p.shieldUntil {
		return false // spawn protection
	}
	return true
}

// damage hurts p. Armor soaks two thirds of it.
func (s *Server) damage(p, attacker *Player, dmg float64, weapon int, knock Vec) {
	if !s.canHurt(p, attacker) {
		return
	}
	if weapon >= 0 {
		dmg *= s.cfg.Rules.Damage
	}
	if attacker != nil && attacker != p && s.now() < attacker.boostUntil {
		dmg *= 2 // Overdrive
	}
	if knock.Len() > 0.01 {
		if p.bot != nil {
			p.Vel = p.Vel.Add(knock)
			if knock.Y > 0 {
				p.OnGround = false
			}
		} else if p.c != nil {
			s.sendTo(p.c, map[string]any{"t": "kick", "v": vecJSON(knock)})
		}
	}
	save := math.Min(p.Armor, math.Ceil(dmg*0.66))
	p.Armor -= save
	p.HP -= dmg - save
	if p.c != nil {
		from := p.Pos
		if attacker != nil {
			from = attacker.Pos
		}
		s.sendTo(p.c, map[string]any{"t": "hurt", "d": math.Round(dmg), "from": vecJSON(from)})
	}
	if attacker != nil && attacker != p && attacker.c != nil {
		s.sendTo(attacker.c, map[string]any{"t": "hit", "d": math.Round(dmg)})
	}
	if attacker != nil && p.bot != nil && attacker != p {
		p.bot.hurtBy(attacker.ID)
	}
	if p.HP > 0 {
		return
	}
	s.kill(p, attacker, weapon)
	s.scoreKill(p, attacker, weapon)
	if attacker != nil && attacker != p && attacker.Alive && !attacker.zombie && !s.matchOver {
		attacker.streak++
		s.streakReward(attacker)
	}
}

// kill marks p dead and tells everyone. It doesn't touch the score.
func (s *Server) kill(p, attacker *Player, weapon int) {
	p.Alive = false
	p.Fire = false
	p.diedAt = s.now()
	p.Deaths++
	p.streak = 0
	p.boostUntil = 0
	killer := -1
	if attacker != nil && attacker != p {
		killer = attacker.ID
	}
	s.dropFlag(p)
	s.scoreDirty = true
	s.broadcast(map[string]any{"t": "kill", "k": killer, "v": p.ID, "w": weapon})
	if killer >= 0 {
		s.clearPaint() // any kill wipes all the paint
	}
}

func (s *Server) stepItems(now float64) {
	for _, it := range s.items {
		if !it.avail {
			if !s.cfg.Rules.itemOn(it.Kind) {
				continue
			}
			if now >= it.respawnAt {
				it.avail = true
				s.broadcast(map[string]any{"t": "fx", "k": "item", "a": vecJSON(it.Pos)})
			}
			continue
		}
		for _, p := range s.players {
			if !p.Alive || p.Pos.FlatDist(it.Pos) > 1.1 || p.Pos.Y < it.Pos.Y-1 || p.Pos.Y > it.Pos.Y+1.2 {
				continue
			}
			if s.pickup(p, it.Kind) {
				it.avail = false
				it.respawnAt = now + itemRespawn(it.Kind)
				if p.c != nil {
					s.sendTo(p.c, map[string]any{"t": "pick", "kind": it.Kind})
				}
				break
			}
		}
	}
}

func (s *Server) pickup(p *Player, kind string) bool {
	heal := func(amount, limit float64) bool {
		if p.HP >= limit {
			return false
		}
		p.HP = math.Min(limit, p.HP+amount)
		return true
	}
	shield := func(amount, limit float64) bool {
		if p.Armor >= limit {
			return false
		}
		p.Armor = math.Min(limit, p.Armor+amount)
		return true
	}
	switch kind {
	case "health":
		return heal(25, 100)
	case "mega":
		return heal(100, 200)
	case "shard":
		return shield(5, 200)
	case "armor_light":
		return shield(50, 200)
	case "armor_heavy":
		return shield(100, 200)
	}
	if w := weaponForItem(kind); w >= 0 {
		def := Weapons[w]
		first := !p.Has[w]
		if !first && p.Ammo[w] >= def.Max {
			return false
		}
		p.Has[w] = true
		p.Ammo[w] = min(def.Max, max(p.Ammo[w]+def.Pickup, def.Start))
		if first && p.bot != nil {
			p.W = w
		}
		return true
	}
	if w := weaponForAmmo(kind); w >= 0 {
		def := Weapons[w]
		if p.Ammo[w] >= def.Max {
			return false
		}
		p.Ammo[w] = min(def.Max, p.Ammo[w]+def.Pickup)
		return true
	}
	return false
}

// Kill streak rewards, in kills since the player last died.
const (
	streakSupply = 3 // Supply Drop: armor and ammo
	streakNuke   = 5 // Drone Nuke: a drone hunts a player down and blows up
	streakStrike = 7 // Orbital Strike: blasts land on every enemy
)

func (s *Server) streakReward(p *Player) {
	if s.cfg.Rules.StreaksOff || s.matchOver || s.mode() == "gungame" {
		return
	}
	var kind, label string
	switch p.streak {
	case streakSupply:
		kind, label = "supply", "Supply Drop"
		p.Armor = math.Min(200, p.Armor+75)
		for w := range p.Has {
			if p.Has[w] {
				p.Ammo[w] = Weapons[w].Max
			}
		}
	case streakNuke:
		kind, label = "nuke", "Drone Nuke"
		p.nukes++
		if p.bot != nil {
			defer s.callNuke(p)
		} else if p.c != nil {
			s.sendTo(p.c, map[string]any{"t": "note", "text": "Drone Nuke ready! Aim at a player and press N (or D-pad up)."})
		}
	case streakStrike:
		kind, label = "strike", "Orbital Strike"
		now := s.now()
		i := 0
		for _, q := range s.players {
			if q == p || !q.Alive {
				continue
			}
			at := now + 2 + 0.25*float64(i)
			s.strikes = append(s.strikes, strike{owner: p, pos: q.Pos, at: at})
			s.broadcast(map[string]any{"t": "fx", "k": "mark", "a": vecJSON(q.Pos), "d": r2(at - now)})
			i++
		}
	default:
		return
	}
	s.broadcast(map[string]any{"t": "streak", "p": p.ID, "n": p.streak, "k": kind})
	s.broadcastChat("", fmt.Sprintf("%s is on a %d kill streak: %s!", p.Name, p.streak, label))
}

// stepStrikes lands Orbital Strike blasts that are due. Each hits hard in a
// wide circle round the spot its target stood on when it was called in.
func (s *Server) stepStrikes(now float64) {
	keep := s.strikes[:0]
	for _, st := range s.strikes {
		if now < st.at {
			keep = append(keep, st)
			continue
		}
		s.broadcast(map[string]any{"t": "fx", "k": "boom", "w": WStrike, "a": vecJSON(st.pos)})
		const radius, dmgMax = 5.0, 150.0
		for _, p := range s.players {
			if !p.Alive || p == st.owner {
				continue
			}
			center := p.Pos.Add(Vec{0, PlayerHeight / 2, 0})
			d := center.FlatDist(st.pos)
			if d > radius || math.Abs(center.Y-st.pos.Y) > 4 {
				continue
			}
			s.damage(p, st.owner, dmgMax*(1-d/radius*0.6), WStrike, Vec{0, 6, 0})
		}
	}
	s.strikes = keep
}

// sendAssist tells p whether it has aim assist, and tells every host who
// has asked for it and who has it.
func (s *Server) sendAssist(p *Player) {
	if p.c != nil {
		s.sendTo(p.c, map[string]any{"t": "assist", "on": p.assist, "req": p.assistReq})
	}
	s.sendAssistList()
}

func (s *Server) sendAssistList() {
	type row struct {
		I   int    `json:"i"`
		N   string `json:"n"`
		On  bool   `json:"on"`
		Req bool   `json:"req"`
	}
	rows := []row{}
	for _, q := range s.players {
		if q.c != nil && (q.assist || q.assistReq) {
			rows = append(rows, row{q.ID, q.Name, q.assist, q.assistReq})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].I < rows[j].I })
	for c := range s.clients {
		if c.host {
			s.sendTo(c, map[string]any{"t": "assists", "ps": rows})
		}
	}
}

// modeName is a mode's name for chat.
func modeName(m string) string {
	switch m {
	case "gungame":
		return "Gun Game"
	case "tdm":
		return "Team Deathmatch"
	case "ctf":
		return "Capture the Flag"
	case "zombies":
		return "Zombies (co-op)"
	}
	return "Free-for-all"
}

// fellOff handles a player who fell off the map: they lose a frag (not in
// Gun Game, where frags are weapon levels and the host can make a fall cost
// one of those) and go back to a spawn point.
func (s *Server) fellOff(p *Player) {
	if !s.matchOver && s.mode() == "gungame" && s.cfg.Rules.FallDropsGun && p.Frags > 0 {
		p.Frags--
		s.scoreDirty = true
		if p.c != nil {
			s.sendTo(p.c, map[string]any{"t": "note", "text": "You fell off the map and dropped a weapon."})
		}
		s.broadcastChat("", p.Name+" fell off the map (down a weapon)")
	}
	if !s.matchOver && !p.zombie && s.mode() != "gungame" && !s.cfg.Rules.FallNoPenalty {
		p.Frags--
		s.scoreDirty = true
		if p.c != nil {
			s.sendTo(p.c, map[string]any{"t": "note", "text": "You fell off the map: -1 frag"})
		}
		s.broadcastChat("", p.Name+" fell off the map (-1 frag)")
	}
	s.leftArena(p)
}

// leftArena puts a player who fell off the map or got past its walls back
// at a spawn point right away, without a death. If the host set fall
// damage, they keep the health they had minus that much, and die if it
// leaves them none. That counts with the Esc menu open too, or opening it on
// the way down would dodge the damage.
func (s *Server) leftArena(p *Player) {
	hurt := float64(s.cfg.Rules.FallDamage)
	if hurt <= 0 || s.matchOver || p.zombie {
		s.respawn(p)
		return
	}
	left := p.HP - hurt
	if left <= 0 {
		for _, f := range s.flags {
			if f.carrier == p {
				s.returnFlag(f, "") // not dropped where nobody can reach it
			}
		}
		p.HP = 0
		s.kill(p, nil, -1)
		if s.zombieMode() {
			s.checkZombiesWon()
		}
		return
	}
	s.respawn(p)
	p.HP = left
	if p.c != nil {
		s.sendTo(p.c, map[string]any{"t": "hurt", "d": hurt, "from": vecJSON(p.Pos)})
	}
}
