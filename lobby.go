package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

const magic = "LANLOBBY1"

// Packet is the single message type broadcast between launchers on the LAN.
type Packet struct {
	Magic       string       `json:"m"`
	Kind        string       `json:"k"` // "hello", "chat", "launch", "kick", "clearchat", "bye"
	From        string       `json:"f"` // sender id
	Name        string       `json:"n"`
	Role        string       `json:"ro,omitempty"` // hello: "host" or "client"
	Host        string       `json:"h,omitempty"`  // hello: id of the game this launcher is hosting, if any
	WebPort     int          `json:"w,omitempty"`  // hello: TCP port serving the lobby page and game sync API
	ReadyGames  []string     `json:"r,omitempty"`  // hello: game IDs ready on this launcher
	Syncing     string       `json:"s,omitempty"`  // hello: game ID currently syncing on this launcher, if any
	Players     []PlayerInfo `json:"p,omitempty"`  // hello: everyone in the lobby through this launcher
	Linked      bool         `json:"l,omitempty"`  // hello: this launcher joined another lobby by address, so it is not a host
	Target      string       `json:"x,omitempty"`  // kick: id of the launcher whose player is removed
	Player      string       `json:"y,omitempty"`  // kick: name of a browser player on Target; empty removes the PC's player
	Text        string       `json:"t,omitempty"`  // chat text
	Game        string       `json:"g,omitempty"`  // launch: game id
	GamePort    int          `json:"gp,omitempty"` // hello, launch: game server port (e.g. TFC +port)
	GameMap     string       `json:"gm,omitempty"` // hello, launch: map name being hosted
	HostSession string       `json:"hs,omitempty"` // hello, launch: unique id for this hosted match
	MsgID       string       `json:"i,omitempty"`  // chat, launch, kick, clearchat: id used to drop duplicates
	Origin      string       `json:"a,omitempty"`  // set when relayed: the original sender's IP
	Board       []BoardRow   `json:"sb,omitempty"` // hello from a host: the lobby scoreboard
	Music       *MusicInfo   `json:"mu,omitempty"` // hello from a host: playlist, song playing and requests
}

// BoardRow is one player on the lobby scoreboard: matches won, overall
// and per game.
type BoardRow struct {
	Name  string         `json:"n"`
	Wins  int            `json:"w"`
	Games map[string]int `json:"g,omitempty"`
}

// PlayerInfo is one person in the lobby: the person at a launcher PC,
// or someone who joined that launcher's lobby page from a browser.
type PlayerInfo struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Web    bool   `json:"web"`
	Up     int    `json:"up,omitempty"` // seconds since they joined the lobby
	Dev    string `json:"d,omitempty"`  // a local player's device: "kbm" or "pad"
}

// Peer is another launcher on the LAN.
type Peer struct {
	ID          string
	Name        string // name of the person at that PC
	Role        string // "host" or "client"
	IP          string
	WebPort     int
	Hosting     string
	HostPort    int
	HostMap     string
	HostSession string
	ReadyGames  []string
	Syncing     string
	Players     []PlayerInfo
	Linked      bool // joined this lobby by address from outside the LAN
	Board       []BoardRow
	Music       *MusicInfo
	LastSeen    time.Time
}

// IsHost reports whether this peer is an authoritative LAN host launcher.
func (p Peer) IsHost() bool {
	return p.Role == RoleHost && !p.Linked
}

// HasReadyGame reports whether this peer advertises gameID as ready.
func (p Peer) HasReadyGame(gameID string) bool {
	for _, id := range p.ReadyGames {
		if id == gameID {
			return true
		}
	}
	return false
}

// Lobby finds other launchers with UDP broadcast and relays chat and launch orders.
//
// Players outside the LAN link to a host's public address. Packets then go
// directly between the two launchers, and the host relays them between its
// LAN and its linked launchers, so everyone ends up in one lobby.
type Lobby struct {
	ID   string
	role string
	port int
	conn *net.UDPConn

	mu          sync.Mutex
	name        string
	hosting     string
	hostPort    int
	hostMap     string
	hostSession string
	peers       map[string]*Peer
	seen        map[string]time.Time
	remote      *net.UDPAddr         // lobby address this player linked to, if any
	links       map[string]time.Time // launchers outside the LAN that talk to us, by "ip:port"

	LocalPlayers  func() []PlayerInfo                                       // who is in the lobby through this launcher
	LocalSyncInfo func() (webPort int, readyGames []string, syncing string) // sync status advertised in hello packets
	LocalBoard    func() []BoardRow                                         // host's scoreboard, advertised in hello packets
	LocalMusic    func() *MusicInfo                                         // host's music, advertised in hello packets

	OnChange     func()                        // player list changed
	OnChat       func(line string)             // chat line received
	OnLaunch     func(p Packet, hostIP string) // host started a game for everyone
	OnKicked     func(player, by string)       // host removed this PC's player (player "") or a browser player here
	OnClearChat  func(by string)               // host cleared the lobby chat
	OnSecondHost func(peer Peer)               // another host launcher appeared on the LAN
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func NewLobby(name string, port int) (*Lobby, error) {
	return NewLobbyWithRole(name, port, role)
}

func NewLobbyWithRole(name string, port int, r string) (*Lobby, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return nil, fmt.Errorf("could not open lobby port %d (is the launcher already open?): %w", port, err)
	}
	return &Lobby{
		ID: newID(), role: normalizeRole(r), port: port, conn: conn, name: name,
		peers: map[string]*Peer{}, seen: map[string]time.Time{}, links: map[string]time.Time{},
	}, nil
}

func (l *Lobby) Role() string {
	if l.role == "" {
		return normalizeRole(role)
	}
	return l.role
}

// IsHost reports whether this launcher is an authoritative host (built as host and not linked remotely).
func (l *Lobby) IsHost() bool {
	return l.Role() == RoleHost && !l.Linked()
}

func (l *Lobby) Start() {
	go l.readLoop()
	go func() {
		for {
			l.sendHello()
			l.expirePeers()
			time.Sleep(time.Second)
		}
	}()
}

func (l *Lobby) Close() {
	l.send(Packet{Kind: "bye"})
	if l.conn != nil {
		l.conn.Close()
	}
}

// SetRemote links this launcher to a lobby over the internet. address is an
// IP or host name, optionally with :port. An empty address removes the link.
func (l *Lobby) SetRemote(address string) error {
	var addr *net.UDPAddr
	if address != "" {
		if _, _, err := net.SplitHostPort(address); err != nil {
			address = net.JoinHostPort(address, fmt.Sprint(l.port))
		}
		var err error
		if addr, err = net.ResolveUDPAddr("udp4", address); err != nil {
			return fmt.Errorf("could not find lobby address %q: %w", address, err)
		}
	}
	l.mu.Lock()
	l.remote = addr
	l.mu.Unlock()
	l.sendHello()
	return nil
}

// SetHosting records which game this launcher is hosting ("" for none).
func (l *Lobby) SetHosting(gameID string) {
	l.SetHostingDetails(gameID, 0, "")
}

// SetHostingDetails records which game, server port, and map this launcher is
// hosting ("" clears hosting state) and returns the new host session ID.
func (l *Lobby) SetHostingDetails(gameID string, gamePort int, gameMap string) string {
	l.mu.Lock()
	l.hosting = gameID
	if gameID == "" {
		l.hostPort = 0
		l.hostMap = ""
		l.hostSession = ""
	} else {
		l.hostPort = gamePort
		l.hostMap = gameMap
		l.hostSession = newID()
	}
	sess := l.hostSession
	l.mu.Unlock()
	l.sendHello()
	return sess
}

func (l *Lobby) SetName(name string) {
	l.mu.Lock()
	l.name = name
	l.mu.Unlock()
}

func (l *Lobby) Name() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.name
}

func (l *Lobby) Peers() []Peer {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Peer, 0, len(l.peers))
	for _, p := range l.peers {
		cp := *p
		if len(p.ReadyGames) > 0 {
			cp.ReadyGames = append([]string(nil), p.ReadyGames...)
		}
		if len(p.Players) > 0 {
			cp.Players = append([]PlayerInfo(nil), p.Players...)
		}
		if len(p.Board) > 0 {
			cp.Board = append([]BoardRow(nil), p.Board...)
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		return peerLess(&out[i], &out[j])
	})
	return out
}

// Chat sends a chat line written by name (the PC's player or a browser player).
func (l *Lobby) Chat(name, text string) {
	id := newID()
	l.markSeen(id)
	for i := 0; i < 2; i++ { // UDP can drop packets; receivers drop the duplicate
		l.send(Packet{Kind: "chat", Text: name + ": " + text, MsgID: id})
	}
}

// Launch tells every launcher in the lobby to join the game this host started.
// The order is repeated for a few seconds so nobody misses it.
func (l *Lobby) Launch(gameID string) {
	l.LaunchDetails(gameID, 0, "", "")
}

// LaunchDetails tells every launcher in the lobby to join the game this host
// started, including its server port, map name, and host session ID.
func (l *Lobby) LaunchDetails(gameID string, gamePort int, gameMap, hostSession string) {
	id := newID()
	l.markSeen(id)
	go func() {
		for i := 0; i < 6; i++ {
			l.send(Packet{
				Kind:        "launch",
				Game:        gameID,
				GamePort:    gamePort,
				GameMap:     gameMap,
				HostSession: hostSession,
				MsgID:       id,
			})
			time.Sleep(500 * time.Millisecond)
		}
	}()
}

// Linked reports whether this launcher joined another lobby by address.
func (l *Lobby) Linked() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.remote != nil
}

// Kick removes a player from the lobby: the PC player of launcher targetID
// (player "") or the browser player called player on that launcher.
func (l *Lobby) Kick(targetID, player string) {
	id := newID()
	l.markSeen(id)
	go func() {
		for i := 0; i < 3; i++ {
			l.send(Packet{Kind: "kick", Target: targetID, Player: player, MsgID: id})
			time.Sleep(300 * time.Millisecond)
		}
	}()
}

// ClearChat tells every launcher in the lobby to empty its chat.
func (l *Lobby) ClearChat() {
	id := newID()
	l.markSeen(id)
	go func() {
		for i := 0; i < 3; i++ {
			l.send(Packet{Kind: "clearchat", MsgID: id})
			time.Sleep(300 * time.Millisecond)
		}
	}()
}

func (l *Lobby) sendHello() {
	l.mu.Lock()
	p := Packet{
		Kind:        "hello",
		Role:        l.Role(),
		Host:        l.hosting,
		GamePort:    l.hostPort,
		GameMap:     l.hostMap,
		HostSession: l.hostSession,
		Linked:      l.remote != nil,
	}
	l.mu.Unlock()
	if l.LocalPlayers != nil {
		p.Players = l.LocalPlayers()
	}
	if l.LocalSyncInfo != nil {
		p.WebPort, p.ReadyGames, p.Syncing = l.LocalSyncInfo()
	}
	if l.LocalBoard != nil && p.Role == RoleHost && !p.Linked {
		p.Board = l.LocalBoard()
	}
	if l.LocalMusic != nil && p.Role == RoleHost && !p.Linked {
		p.Music = l.LocalMusic()
	}
	l.send(p)
}

func (l *Lobby) send(p Packet) {
	if l.conn == nil {
		return
	}
	p.Magic, p.From = magic, l.ID
	if p.Name == "" {
		p.Name = l.Name()
	}
	if p.Role == "" {
		p.Role = l.Role()
	}
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	l.broadcast(data)
	for _, addr := range l.linkAddrs("") {
		l.conn.WriteToUDP(data, addr)
	}
}

func (l *Lobby) broadcast(data []byte) {
	if l.conn == nil {
		return
	}
	for _, addr := range broadcastAddrs() {
		l.conn.WriteToUDP(data, &net.UDPAddr{IP: addr, Port: l.port})
	}
}

// linkAddrs lists the launchers outside the LAN to send to, except skip.
func (l *Lobby) linkAddrs(skip string) []*net.UDPAddr {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []*net.UDPAddr
	if l.remote != nil && l.remote.String() != skip {
		out = append(out, l.remote)
	}
	for k := range l.links {
		if k == skip || (l.remote != nil && k == l.remote.String()) {
			continue
		}
		if a, err := net.ResolveUDPAddr("udp4", k); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// relay passes a packet between the LAN and linked launchers, one hop only.
func (l *Lobby) relay(p Packet, from *net.UDPAddr, fromLink bool) {
	if l.conn == nil {
		return
	}
	p.Origin = from.IP.String()
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	if fromLink {
		l.broadcast(data)
	}
	for _, addr := range l.linkAddrs(from.String()) {
		l.conn.WriteToUDP(data, addr)
	}
}

func (l *Lobby) wasSeen(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.seen[id]
	return ok
}

func (l *Lobby) hasLinks() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.remote != nil || len(l.links) > 0
}

// markSeen records a message id and reports whether it was new.
func (l *Lobby) markSeen(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seen[id]; ok {
		return false
	}
	l.seen[id] = time.Now()
	return true
}

func sanitizePacket(p *Packet) {
	p.Name = cleanName(p.Name)
	// Older launchers that don't send a role are treated as clients so they
	// cannot act as an authoritative host or file source.
	if p.Role != RoleHost {
		p.Role = RoleClient
	}
	p.Host = truncateRunes(strings.TrimSpace(p.Host), 64)
	p.Game = truncateRunes(strings.TrimSpace(p.Game), 64)
	p.GameMap = truncateRunes(strings.TrimSpace(p.GameMap), 64)
	p.HostSession = truncateRunes(strings.TrimSpace(p.HostSession), 64)
	p.Syncing = truncateRunes(strings.TrimSpace(p.Syncing), 64)
	p.Target = truncateRunes(strings.TrimSpace(p.Target), 64)
	p.Player = cleanName(p.Player)
	if p.WebPort < 0 || p.WebPort > 65535 {
		p.WebPort = 0
	}
	if p.GamePort < 0 || p.GamePort > 65535 {
		p.GamePort = 0
	}
	if len(p.ReadyGames) > 64 {
		p.ReadyGames = p.ReadyGames[:64]
	}
	for i := range p.ReadyGames {
		p.ReadyGames[i] = truncateRunes(strings.TrimSpace(p.ReadyGames[i]), 64)
	}
	if len(p.Players) > 64 {
		p.Players = p.Players[:64]
	}
	cleanPlayers := make([]PlayerInfo, 0, len(p.Players))
	for _, pl := range p.Players {
		name := cleanName(pl.Name)
		if name == "" {
			continue
		}
		dev := ""
		if pl.Dev == "kbm" || pl.Dev == "pad" {
			dev = pl.Dev
		}
		cleanPlayers = append(cleanPlayers, PlayerInfo{
			Name:   name,
			Status: truncateRunes(strings.TrimSpace(pl.Status), 80),
			Web:    pl.Web,
			Up:     max(0, min(pl.Up, 10*365*24*3600)),
			Dev:    dev,
		})
	}
	p.Players = cleanPlayers
	if len(p.Board) > 64 {
		p.Board = p.Board[:64]
	}
	board := make([]BoardRow, 0, len(p.Board))
	for _, r := range p.Board {
		name := cleanName(r.Name)
		if name == "" {
			continue
		}
		games := map[string]int{}
		for id, n := range r.Games {
			if len(games) < 32 {
				games[truncateRunes(strings.TrimSpace(id), 64)] = max(0, n)
			}
		}
		board = append(board, BoardRow{Name: name, Wins: max(0, r.Wins), Games: games})
	}
	p.Board = board
	p.Music = sanitizeMusic(p.Music)
	if p.Kind == "chat" {
		p.Text = truncateRunes(strings.TrimSpace(p.Text), 320)
	}
}

func (l *Lobby) readLoop() {
	buf := make([]byte, 65536)
	for {
		n, addr, err := l.conn.ReadFromUDP(buf)
		if err != nil {
			return // socket closed
		}
		l.handlePacket(buf[:n], addr)
	}
}

func (l *Lobby) handlePacket(raw []byte, addr *net.UDPAddr) {
	var p Packet
	if json.Unmarshal(raw, &p) != nil || p.Magic != magic || p.From == "" || p.From == l.ID {
		return
	}
	sanitizePacket(&p)
	ip := addr.IP.String()
	if p.Origin != "" {
		// Only trust relayed Origin addresses from a local/LAN peer or the
		// remote host this launcher explicitly linked to.
		if l.trustsOrigin(addr.IP) {
			if parsed := net.ParseIP(strings.TrimSpace(p.Origin)); parsed != nil && !parsed.IsUnspecified() {
				ip = parsed.String()
			}
		}
	} else {
		fromLink := !isLocalAddr(addr.IP)
		if fromLink {
			l.mu.Lock()
			l.links[addr.String()] = time.Now()
			l.mu.Unlock()
		}
		once := p.Kind == "chat" || p.Kind == "launch" || p.Kind == "kick" || p.Kind == "clearchat"
		if l.hasLinks() && (!once || !l.wasSeen(p.MsgID)) {
			l.relay(p, addr, fromLink)
		}
	}
	switch p.Kind {
	case "hello":
		l.updatePeer(p, ip)
	case "bye":
		l.mu.Lock()
		peer, ok := l.peers[p.From]
		removed := ok && peer.IP == ip
		if removed {
			delete(l.peers, p.From)
		}
		l.mu.Unlock()
		if removed {
			l.changed()
		}
	case "chat":
		if p.Text == "" {
			return
		}
		l.updatePeer(p, ip)
		if l.markSeen(p.MsgID) && l.OnChat != nil {
			l.OnChat(p.Text)
		}
	case "launch":
		// Only accept launch orders from a known active Host peer matching its registered IP.
		l.mu.Lock()
		peer, ok := l.peers[p.From]
		known := ok && peer.IP == ip && time.Since(peer.LastSeen) <= 5*time.Second && peer.IsHost()
		if known {
			peer.LastSeen = time.Now()
			if p.Name == "" {
				p.Name = peer.Name
			}
			if p.Game != "" {
				peer.Hosting = p.Game
			}
			if p.GamePort > 0 {
				peer.HostPort = p.GamePort
			}
			if p.GameMap != "" {
				peer.HostMap = p.GameMap
			}
			if p.HostSession != "" {
				peer.HostSession = p.HostSession
			}
		}
		l.mu.Unlock()
		if !known {
			return
		}
		if l.markSeen(p.MsgID) && l.OnLaunch != nil {
			l.OnLaunch(p, ip)
		}
	case "kick":
		// Only a known active Host peer can remove players.
		l.mu.Lock()
		peer, ok := l.peers[p.From]
		host := ok && peer.IP == ip && time.Since(peer.LastSeen) <= 5*time.Second && peer.IsHost()
		by := ""
		if host {
			by = peer.Name
		}
		l.mu.Unlock()
		if !host || p.Target == "" || !l.markSeen(p.MsgID) {
			return
		}
		if p.Target == l.ID && l.OnKicked != nil {
			l.OnKicked(p.Player, by)
		}
	case "clearchat":
		// Only a known active Host peer can clear everyone's chat.
		l.mu.Lock()
		peer, ok := l.peers[p.From]
		host := ok && peer.IP == ip && time.Since(peer.LastSeen) <= 5*time.Second && peer.IsHost()
		by := ""
		if host {
			by = peer.Name
		}
		l.mu.Unlock()
		if !host || !l.markSeen(p.MsgID) {
			return
		}
		if l.OnClearChat != nil {
			l.OnClearChat(by)
		}
	}
}

func (l *Lobby) updatePeer(p Packet, ip string) {
	l.mu.Lock()
	peer, ok := l.peers[p.From]
	wasHost := ok && peer.IsHost()
	if !ok {
		peer = &Peer{ID: p.From, Role: RoleClient}
		l.peers[p.From] = peer
	}
	changed := !ok || peer.Name != p.Name || peer.IP != ip ||
		(p.Kind == "hello" && (peer.Role != p.Role ||
			peer.Hosting != p.Host ||
			peer.HostPort != p.GamePort ||
			peer.HostMap != p.GameMap ||
			peer.HostSession != p.HostSession ||
			peer.Linked != p.Linked ||
			peer.WebPort != p.WebPort ||
			peer.Syncing != p.Syncing ||
			!reflect.DeepEqual(peer.ReadyGames, p.ReadyGames) ||
			!reflect.DeepEqual(withoutUptime(peer.Players), withoutUptime(p.Players))))
	peer.Name, peer.IP, peer.LastSeen = p.Name, ip, time.Now()
	if p.Kind == "hello" {
		peer.Role = p.Role
		peer.Hosting = p.Host
		peer.HostPort = p.GamePort
		peer.HostMap = p.GameMap
		peer.HostSession = p.HostSession
		peer.Linked = p.Linked
		peer.WebPort = p.WebPort
		peer.ReadyGames = p.ReadyGames
		peer.Syncing = p.Syncing
		peer.Players = p.Players
		peer.Board = p.Board
		peer.Music = p.Music
	}
	nowHost := peer.IsHost()
	peerCopy := *peer
	l.mu.Unlock()

	if !wasHost && nowHost && l.IsHost() && l.OnSecondHost != nil {
		l.OnSecondHost(peerCopy)
	}
	if changed {
		l.changed()
	}
}

// withoutUptime copies players with their connection time left out, which
// changes every second and isn't a change to the lobby.
func withoutUptime(ps []PlayerInfo) []PlayerInfo {
	out := make([]PlayerInfo, len(ps))
	for i, p := range ps {
		p.Up = 0
		out[i] = p
	}
	return out
}

func (l *Lobby) expirePeers() {
	l.mu.Lock()
	removed := false
	for id, p := range l.peers {
		if time.Since(p.LastSeen) > 5*time.Second {
			delete(l.peers, id)
			removed = true
		}
	}
	for id, t := range l.seen {
		if time.Since(t) > time.Minute {
			delete(l.seen, id)
		}
	}
	for k, t := range l.links {
		if time.Since(t) > 15*time.Second {
			delete(l.links, k)
		}
	}
	l.mu.Unlock()
	if removed {
		l.changed()
	}
}

func (l *Lobby) changed() {
	if l.OnChange != nil {
		l.OnChange()
	}
}

// trustsOrigin reports whether packets from senderIP are allowed to carry a
// relayed Origin IP (local/LAN relays or the remote host we linked to).
func (l *Lobby) trustsOrigin(senderIP net.IP) bool {
	if isLocalAddr(senderIP) {
		return true
	}
	l.mu.Lock()
	remote := l.remote
	l.mu.Unlock()
	return remote != nil && remote.IP != nil && remote.IP.Equal(senderIP)
}

// isLocalAddr reports whether ip is this PC or on one of its networks.
func isLocalAddr(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// broadcastAddrs returns the broadcast address of every active IPv4 network,
// plus 255.255.255.255 as a fallback.
func broadcastAddrs() []net.IP {
	out := []net.IP{net.IPv4bcast}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || ipn.IP.IsLoopback() {
				continue
			}
			ip, mask := ipn.IP.To4(), net.IP(ipn.Mask).To4()
			if mask == nil {
				continue
			}
			b := make(net.IP, 4)
			for i := range b {
				b[i] = ip[i] | ^mask[i]
			}
			out = append(out, b)
		}
	}
	return out
}
