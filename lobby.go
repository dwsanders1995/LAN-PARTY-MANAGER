package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"sort"
	"sync"
	"time"
)

const magic = "LANLOBBY1"

// Packet is the single message type broadcast between launchers on the LAN.
type Packet struct {
	Magic   string       `json:"m"`
	Kind    string       `json:"k"` // "hello", "chat", "launch", "bye"
	From    string       `json:"f"` // sender id
	Name    string       `json:"n"`
	Host    string       `json:"h,omitempty"` // hello: id of the game this launcher is hosting, if any
	Players []PlayerInfo `json:"p,omitempty"` // hello: everyone in the lobby through this launcher
	Text    string       `json:"t,omitempty"` // chat text
	Game    string       `json:"g,omitempty"` // launch: game id
	MsgID   string       `json:"i,omitempty"` // chat and launch: id used to drop duplicates
}

// PlayerInfo is one person in the lobby: the person at a launcher PC,
// or someone who joined that launcher's lobby page from a browser.
type PlayerInfo struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Web    bool   `json:"web"`
}

// Peer is another launcher on the LAN.
type Peer struct {
	ID       string
	Name     string // name of the person at that PC
	IP       string
	Hosting  string
	Players  []PlayerInfo
	LastSeen time.Time
}

// Lobby finds other launchers with UDP broadcast and relays chat and launch orders.
type Lobby struct {
	ID   string
	port int
	conn *net.UDPConn

	mu      sync.Mutex
	name    string
	hosting string
	peers   map[string]*Peer
	seen    map[string]time.Time

	LocalPlayers func() []PlayerInfo // who is in the lobby through this launcher

	OnChange func()                        // player list changed
	OnChat   func(line string)             // chat line received
	OnLaunch func(p Packet, hostIP string) // someone started a game for everyone
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func NewLobby(name string, port int) (*Lobby, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return nil, fmt.Errorf("could not open lobby port %d (is the launcher already open?): %w", port, err)
	}
	return &Lobby{
		ID: newID(), port: port, conn: conn, name: name,
		peers: map[string]*Peer{}, seen: map[string]time.Time{},
	}, nil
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
	l.conn.Close()
}

// SetHosting records which game this launcher is hosting ("" for none).
func (l *Lobby) SetHosting(gameID string) {
	l.mu.Lock()
	l.hosting = gameID
	l.mu.Unlock()
	l.sendHello()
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
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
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

// Launch tells every launcher in the lobby to join the game this player hosts.
// The order is repeated for a few seconds so nobody misses it.
func (l *Lobby) Launch(gameID string) {
	id := newID()
	l.markSeen(id)
	go func() {
		for i := 0; i < 6; i++ {
			l.send(Packet{Kind: "launch", Game: gameID, MsgID: id})
			time.Sleep(500 * time.Millisecond)
		}
	}()
}

func (l *Lobby) sendHello() {
	l.mu.Lock()
	p := Packet{Kind: "hello", Host: l.hosting}
	l.mu.Unlock()
	if l.LocalPlayers != nil {
		p.Players = l.LocalPlayers()
	}
	l.send(p)
}

func (l *Lobby) send(p Packet) {
	p.Magic, p.From = magic, l.ID
	if p.Name == "" {
		p.Name = l.Name()
	}
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	for _, addr := range broadcastAddrs() {
		l.conn.WriteToUDP(data, &net.UDPAddr{IP: addr, Port: l.port})
	}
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

func (l *Lobby) readLoop() {
	buf := make([]byte, 65536)
	for {
		n, addr, err := l.conn.ReadFromUDP(buf)
		if err != nil {
			return // socket closed
		}
		var p Packet
		if json.Unmarshal(buf[:n], &p) != nil || p.Magic != magic || p.From == l.ID {
			continue
		}
		ip := addr.IP.String()
		switch p.Kind {
		case "hello":
			l.updatePeer(p, ip)
		case "bye":
			l.mu.Lock()
			delete(l.peers, p.From)
			l.mu.Unlock()
			l.changed()
		case "chat":
			l.updatePeer(p, ip)
			if l.markSeen(p.MsgID) && l.OnChat != nil {
				l.OnChat(p.Text)
			}
		case "launch":
			l.updatePeer(p, ip)
			if l.markSeen(p.MsgID) && l.OnLaunch != nil {
				l.OnLaunch(p, ip)
			}
		}
	}
}

func (l *Lobby) updatePeer(p Packet, ip string) {
	l.mu.Lock()
	peer, ok := l.peers[p.From]
	if !ok {
		peer = &Peer{ID: p.From}
		l.peers[p.From] = peer
	}
	changed := !ok || peer.Name != p.Name || peer.IP != ip ||
		(p.Kind == "hello" && (peer.Hosting != p.Host || !reflect.DeepEqual(peer.Players, p.Players)))
	peer.Name, peer.IP, peer.LastSeen = p.Name, ip, time.Now()
	if p.Kind == "hello" {
		peer.Hosting, peer.Players = p.Host, p.Players
	}
	l.mu.Unlock()
	if changed {
		l.changed()
	}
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
