package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Music in the lobby, kept by the host:
//
//   - a Spotify playlist (or album) link the host pastes, which every lobby
//     page shows as an embedded Spotify player;
//   - song requests: players search Spotify and request songs, which go
//     into the host's Spotify queue (the host links their Spotify Premium
//     account once). The lobby shows who requested each song, and who
//     requested the one playing now. Players can vote to skip the song
//     (it skips at more than half the lobby); the host can skip any time.
//
// Clients ask the host's launcher over the LAN, so only the host talks to
// Spotify.

// Track is a Spotify song.
type Track struct {
	URI    string `json:"uri"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Art    string `json:"art,omitempty"` // album cover URL
	Ms     int    `json:"ms,omitempty"`  // length
}

// SongRequest is a song someone asked for, waiting in the host's queue.
type SongRequest struct {
	Track
	By string `json:"by"`
}

// MusicInfo is what every lobby page shows, sent from the host to its
// clients in hello packets.
type MusicInfo struct {
	Playlist string        `json:"pl,omitempty"`  // embed URL of the host's playlist
	Linked   bool          `json:"ok,omitempty"`  // the host's Spotify account is linked
	Now      *Track        `json:"now,omitempty"` // playing on the host's Spotify
	NowBy    string        `json:"by,omitempty"`  // who requested the song playing now
	Playing  bool          `json:"on,omitempty"`
	Queue    []SongRequest `json:"q,omitempty"`  // requested songs still to play
	Votes    int           `json:"v,omitempty"`  // votes to skip the song playing now
	Need     int           `json:"n,omitempty"`  // votes it takes to skip
	Stream   bool          `json:"st,omitempty"` // players can hear the host's Spotify streamed from the host's PC
}

type music struct {
	mu       sync.Mutex
	clientID string
	refresh  string
	access   string
	expires  time.Time
	verifier string // PKCE, while the host signs in
	state    string
	playlist string
	queue    []SongRequest
	now      *Track
	nowBy    string
	playing  bool
	votes    map[string]bool // voter -> voted to skip now
	lastErr  string
}

const (
	spotifyAuthURL = "https://accounts.spotify.com/authorize"
	spotifyScopes  = "user-modify-playback-state user-read-playback-state user-read-currently-playing"
)

// Spotify endpoints, replaced in tests.
var (
	spotifyTokenURL = "https://accounts.spotify.com/api/token"
	spotifyAPI      = "https://api.spotify.com/v1"
)

var spotifyClient = &http.Client{Timeout: 10 * time.Second}

func newMusic(cfg Config) *music {
	m := &music{clientID: cfg.SpotifyClientID, refresh: cfg.SpotifyRefresh, votes: map[string]bool{}}
	m.playlist = cfg.SpotifyPlaylist
	return m
}

var (
	spotifyLinkRe = regexp.MustCompile(`(?:open\.spotify\.com/(?:intl-[a-z-]+/)?(?:embed/)?|spotify:)(playlist|album|track|artist|show)[/:]([A-Za-z0-9]{10,40})`)
	trackURIRe    = regexp.MustCompile(`^spotify:track:[A-Za-z0-9]{10,40}$`)
)

// playlistEmbed turns a Spotify link (or URI) into the address of its
// embedded player. It returns "" for anything that isn't a Spotify link.
func playlistEmbed(link string) string {
	m := spotifyLinkRe.FindStringSubmatch(strings.TrimSpace(link))
	if m == nil {
		return ""
	}
	return "https://open.spotify.com/embed/" + m[1] + "/" + m[2]
}

func (a *App) musicInfo(players int) *MusicInfo {
	m := a.music
	m.mu.Lock()
	defer m.mu.Unlock()
	info := &MusicInfo{Playlist: m.playlist, Linked: m.refresh != "", Playing: m.playing, NowBy: m.nowBy, Votes: len(m.votes)}
	if m.now != nil {
		t := *m.now
		info.Now = &t
	}
	info.Queue = append([]SongRequest(nil), m.queue...)
	if len(info.Queue) > 12 {
		info.Queue = info.Queue[:12]
	}
	info.Need = players/2 + 1
	info.Stream = streamSupported()
	return info
}

// lobbySize counts everyone in the lobby, for skip votes.
func (a *App) lobbySize() int {
	n := len(a.localPlayers())
	for _, p := range a.lobby.Peers() {
		n += len(p.Players)
	}
	return max(n, 1)
}

// hostMusic is the music to show: this host's, or the host's this client
// is connected to.
func (a *App) hostMusic(peers []Peer) *MusicInfo {
	if a.isHost() {
		return a.musicInfo(a.lobbySize())
	}
	if hp := findHostPeer(peers); hp != nil && hp.Music != nil {
		return hp.Music
	}
	return &MusicInfo{}
}

func (a *App) saveMusicConfig() {
	m := a.music
	m.mu.Lock()
	id, refresh, pl := m.clientID, m.refresh, m.playlist
	m.mu.Unlock()
	a.mu.Lock()
	a.cfg.SpotifyClientID, a.cfg.SpotifyRefresh, a.cfg.SpotifyPlaylist = id, refresh, pl
	cfg := a.cfg
	a.mu.Unlock()
	if a.saveCfg != nil {
		a.saveCfg(cfg)
	}
}

// ---------- Spotify Web API ----------

var errNotLinked = errors.New("the host hasn't linked Spotify yet")

func (m *music) token() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refresh == "" || m.clientID == "" {
		return "", errNotLinked
	}
	if m.access != "" && time.Now().Before(m.expires) {
		return m.access, nil
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {m.refresh}, "client_id": {m.clientID}}
	tok, err := postToken(form)
	if err != nil {
		return "", err
	}
	m.access = tok.Access
	m.expires = time.Now().Add(time.Duration(tok.Expires-60) * time.Second)
	if tok.Refresh != "" {
		m.refresh = tok.Refresh
	}
	return m.access, nil
}

type tokenReply struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Error   string `json:"error_description"`
}

func postToken(form url.Values) (tokenReply, error) {
	var tok tokenReply
	resp, err := spotifyClient.PostForm(spotifyTokenURL, form)
	if err != nil {
		return tok, fmt.Errorf("couldn't reach Spotify: %w", err)
	}
	defer resp.Body.Close()
	json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&tok)
	if resp.StatusCode != http.StatusOK || tok.Access == "" {
		if tok.Error == "" {
			tok.Error = resp.Status
		}
		return tok, fmt.Errorf("Spotify sign-in failed: %s", tok.Error)
	}
	return tok, nil
}

// api calls the Spotify Web API as the host. out may be nil.
func (m *music) api(method, path string, out any) (int, error) {
	return m.apiJSON(method, path, nil, out)
}

// apiJSON calls the Spotify Web API with an optional JSON body.
func (m *music) apiJSON(method, path string, body, out any) (int, error) {
	tok, err := m.token()
	if err != nil {
		return 0, err
	}
	req, _ := http.NewRequest(method, spotifyAPI+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	if method != http.MethodGet {
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
			req.Header.Set("Content-Type", "application/json")
		}
		req.Body = io.NopCloser(bytes.NewReader(data))
		req.ContentLength = int64(len(data))
	}
	resp, err := spotifyClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("couldn't reach Spotify: %w", err)
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Message string `json:"message"`
				Reason  string `json:"reason"`
			} `json:"error"`
		}
		json.Unmarshal(reply, &e)
		switch {
		case e.Error.Reason == "NO_ACTIVE_DEVICE" || resp.StatusCode == http.StatusNotFound:
			return resp.StatusCode, errors.New("Spotify isn't playing on the host's PC. The host opens Spotify and starts playing something, then try again")
		case e.Error.Reason == "PREMIUM_REQUIRED" || resp.StatusCode == http.StatusForbidden:
			return resp.StatusCode, errors.New("Spotify only lets Premium accounts control playback")
		case e.Error.Message != "":
			return resp.StatusCode, errors.New("Spotify: " + e.Error.Message)
		}
		return resp.StatusCode, errors.New("Spotify: " + resp.Status)
	}
	if out != nil && len(reply) > 0 {
		json.Unmarshal(reply, out)
	}
	return resp.StatusCode, nil
}

type apiTrack struct {
	URI     string `json:"uri"`
	Name    string `json:"name"`
	Ms      int    `json:"duration_ms"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Images []struct {
			URL   string `json:"url"`
			Width int    `json:"width"`
		} `json:"images"`
	} `json:"album"`
}

func (t apiTrack) track() Track {
	var artists []string
	for _, a := range t.Artists {
		artists = append(artists, a.Name)
	}
	out := Track{URI: t.URI, Name: truncateRunes(t.Name, 120), Artist: truncateRunes(strings.Join(artists, ", "), 120), Ms: t.Ms}
	// the smallest cover that's still sharp in the lobby
	for _, im := range t.Album.Images {
		if out.Art == "" || (im.Width >= 64 && im.Width < 400) {
			out.Art = im.URL
		}
	}
	return out
}

// Playlist is a Spotify playlist from the host's search.
type Playlist struct {
	URI    string `json:"uri"`
	Name   string `json:"name"`
	Owner  string `json:"owner"`
	Art    string `json:"art,omitempty"`
	Tracks int    `json:"tracks"`
}

// search finds songs, and playlists too when withPlaylists is set (the
// host's search, to play right away).
func (m *music) search(q string, withPlaylists bool) ([]Track, []Playlist, error) {
	var res struct {
		Tracks struct {
			Items []apiTrack `json:"items"`
		} `json:"tracks"`
		Playlists struct {
			Items []*struct {
				URI   string `json:"uri"`
				Name  string `json:"name"`
				Owner struct {
					Name string `json:"display_name"`
				} `json:"owner"`
				Images []struct {
					URL string `json:"url"`
				} `json:"images"`
				Tracks struct {
					Total int `json:"total"`
				} `json:"tracks"`
			} `json:"items"`
		} `json:"playlists"`
	}
	types := "track"
	if withPlaylists {
		types = "track,playlist"
	}
	if _, err := m.api(http.MethodGet, "/search?type="+types+"&limit=8&q="+url.QueryEscape(q), &res); err != nil {
		return nil, nil, err
	}
	tracks, lists := []Track{}, []Playlist{}
	for _, it := range res.Tracks.Items {
		tracks = append(tracks, it.track())
	}
	for _, it := range res.Playlists.Items {
		if it == nil || !spotifyURI.MatchString(it.URI) { // Spotify leaves holes in playlist results
			continue
		}
		p := Playlist{URI: it.URI, Name: it.Name, Owner: it.Owner.Name, Tracks: it.Tracks.Total}
		if len(it.Images) > 0 && strings.HasPrefix(it.Images[0].URL, "https://") {
			p.Art = it.Images[0].URL
		}
		lists = append(lists, p)
	}
	return tracks, lists, nil
}

var spotifyURI = regexp.MustCompile(`^spotify:(track|playlist|album):[A-Za-z0-9]{10,40}$`)

// playNow starts a song or a playlist on the host's Spotify right away.
func (a *App) playNow(uri string) error {
	var body any
	if strings.HasPrefix(uri, "spotify:track:") {
		body = map[string]any{"uris": []string{uri}}
	} else {
		body = map[string]any{"context_uri": uri}
	}
	if _, err := a.music.apiJSON(http.MethodPut, "/me/player/play", body, nil); err != nil {
		return err
	}
	a.music.mu.Lock()
	a.music.playing = true
	a.music.votes = map[string]bool{}
	a.music.mu.Unlock()
	go func() {
		time.Sleep(700 * time.Millisecond)
		a.music.poll()
		a.lobby.sendHello()
	}()
	return nil
}

// poll checks what the host's Spotify is playing. It reports a requested
// song that just started, if any.
func (m *music) poll() (started *SongRequest, err error) {
	var cur struct {
		Playing bool      `json:"is_playing"`
		Item    *apiTrack `json:"item"`
	}
	code, err := m.api(http.MethodGet, "/me/player/currently-playing", &cur)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if code == http.StatusNoContent || cur.Item == nil {
		m.playing = false
		return nil, nil
	}
	m.playing = cur.Playing
	t := cur.Item.track()
	if m.now != nil && m.now.URI == t.URI {
		return nil, nil
	}
	m.now, m.nowBy = &t, ""
	m.votes = map[string]bool{}
	for i, r := range m.queue {
		if r.URI == t.URI {
			req := r
			m.nowBy = r.By
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			return &req, nil
		}
	}
	return nil, nil
}

// WatchMusic follows what the host's Spotify plays, so the lobby shows the
// song and who requested it.
func (a *App) WatchMusic() {
	for range time.Tick(3 * time.Second) {
		a.music.mu.Lock()
		linked := a.music.refresh != ""
		a.music.mu.Unlock()
		if !linked || !a.isHost() {
			continue
		}
		started, err := a.music.poll()
		a.music.mu.Lock()
		changed := false
		if err != nil {
			changed = a.music.lastErr != err.Error()
			a.music.lastErr = err.Error()
		} else {
			a.music.lastErr = ""
		}
		a.music.mu.Unlock()
		if started != nil {
			a.announce(fmt.Sprintf("* Now playing: %s by %s (requested by %s)", started.Name, started.Artist, started.By))
		}
		if started != nil || changed {
			a.lobby.sendHello()
		}
	}
}

// ---------- requests and votes ----------

func (a *App) requestSong(uri, by string) (*Track, error) {
	if !trackURIRe.MatchString(uri) {
		return nil, errors.New("pick a song from the search results")
	}
	var t apiTrack
	if _, err := a.music.api(http.MethodGet, "/tracks/"+strings.TrimPrefix(uri, "spotify:track:"), &t); err != nil {
		return nil, err
	}
	if _, err := a.music.api(http.MethodPost, "/me/player/queue?uri="+url.QueryEscape(uri), nil); err != nil {
		return nil, err
	}
	tr := t.track()
	a.music.mu.Lock()
	a.music.queue = append(a.music.queue, SongRequest{Track: tr, By: by})
	if len(a.music.queue) > 50 {
		a.music.queue = a.music.queue[len(a.music.queue)-50:]
	}
	a.music.mu.Unlock()
	a.announce(fmt.Sprintf("* %s requested %s by %s", by, tr.Name, tr.Artist))
	a.lobby.sendHello()
	return &tr, nil
}

// voteSkip records voter's vote to skip the song playing now. It skips
// once more than half the lobby has voted.
func (a *App) voteSkip(voter, name string) (votes, need int, skipped bool, err error) {
	need = a.lobbySize()/2 + 1
	m := a.music
	m.mu.Lock()
	if m.now == nil {
		m.mu.Unlock()
		return 0, need, false, errors.New("nothing is playing")
	}
	first := !m.votes[voter]
	m.votes[voter] = true
	votes = len(m.votes)
	song := m.now.Name
	m.mu.Unlock()
	if first {
		a.announce(fmt.Sprintf("* %s voted to skip %s (%d of %d)", name, song, min(votes, need), need))
	}
	if votes >= need {
		if err := a.skipSong(); err != nil {
			return votes, need, false, err
		}
		a.announce("* Skipped " + song + " by vote")
		return votes, need, true, nil
	}
	a.lobby.sendHello()
	return votes, need, false, nil
}

func (a *App) skipSong() error {
	if _, err := a.music.api(http.MethodPost, "/me/player/next", nil); err != nil {
		return err
	}
	a.music.mu.Lock()
	a.music.votes = map[string]bool{}
	a.music.mu.Unlock()
	go func() { // show the next song soon
		time.Sleep(700 * time.Millisecond)
		if started, err := a.music.poll(); err == nil && started != nil {
			a.announce(fmt.Sprintf("* Now playing: %s by %s (requested by %s)", started.Name, started.Artist, started.By))
		}
		a.lobby.sendHello()
	}()
	return nil
}

// ---------- HTTP ----------

// musicCaller works out who is asking: a player on this launcher's lobby
// page (by session), or a client launcher on the LAN asking for one of its
// players. voter identifies them for skip votes.
func (a *App) musicCaller(r *http.Request, claimed string) (name, voter string, ok bool) {
	if s := a.session(r); s != nil {
		return s.name, "page/" + s.name, true
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	for _, p := range a.lobby.Peers() {
		if p.IP != host {
			continue
		}
		name = cleanName(claimed)
		for _, pl := range p.Players {
			if pl.Name == name {
				return name, "peer/" + p.ID + "/" + name, true
			}
		}
		if name == "" && len(p.Players) > 0 {
			name = p.Players[0].Name
		}
		if name != "" {
			return name, "peer/" + p.ID + "/" + name, true
		}
	}
	// The address can differ from the lobby's (a router that rewrites
	// forwarded connections, a VPN, two network cards), so a client
	// launcher also says which lobby member it is.
	if id := r.Header.Get(peerHeader); id != "" {
		for _, p := range a.lobby.Peers() {
			if p.ID != id || len(p.Players) == 0 {
				continue
			}
			name = cleanName(claimed)
			found := false
			for _, pl := range p.Players {
				found = found || pl.Name == name
			}
			if !found {
				name = p.Players[0].Name
			}
			return name, "peer/" + p.ID + "/" + name, true
		}
	}
	return "", "", false
}

// peerHeader carries a client launcher's lobby id when it passes a
// player's music request to the host.
const peerHeader = "X-Lobby-Peer"

// forwardToHost passes a client's music request to the host's launcher.
func (a *App) forwardToHost(w http.ResponseWriter, r *http.Request, method, path string, body any) {
	hp := findHostPeer(a.lobby.Peers())
	if hp == nil || hp.WebPort == 0 {
		apiError(w, "Not connected to the host.")
		return
	}
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	var resp *http.Response
	var tried []string
	for _, ip := range a.hostAddrs(hp) {
		addr := net.JoinHostPort(ip, fmt.Sprint(hp.WebPort))
		req, _ := http.NewRequest(method, "http://"+addr+path, bytes.NewReader(data))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set(peerHeader, a.lobby.ID)
		var err error
		if resp, err = (&http.Client{Timeout: 15 * time.Second}).Do(req); err == nil {
			break
		}
		tried = append(tried, addr)
	}
	if resp == nil {
		apiError(w, fmt.Sprintf("Couldn't reach the host's launcher at %s. The host needs TCP %d open (forwarded on their router for players outside their network, and allowed in Windows Firewall).",
			strings.Join(tried, " or "), hp.WebPort))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		apiError(w, "The host's launcher didn't recognise this PC. Make sure you and the host run the same launcher version.")
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, io.LimitReader(resp.Body, 1<<20))
}

// hostAddrs lists the addresses to try for the host's launcher: where its
// lobby packets come from, then the address this player typed to link up.
func (a *App) hostAddrs(hp *Peer) []string {
	out := []string{hp.IP}
	a.mu.Lock()
	typed := strings.TrimSpace(a.cfg.LobbyAddress)
	a.mu.Unlock()
	if h, _, err := net.SplitHostPort(typed); err == nil {
		typed = h
	}
	if typed != "" && typed != hp.IP {
		out = append(out, typed)
	}
	return out
}

func (a *App) handleMusicSearch(w http.ResponseWriter, r *http.Request) {
	q := truncateRunes(strings.TrimSpace(r.URL.Query().Get("q")), 100)
	if !a.isHost() {
		if a.session(r) == nil {
			http.Error(w, "not in lobby", http.StatusUnauthorized)
			return
		}
		a.forwardToHost(w, r, http.MethodGet, "/api/music/search?q="+url.QueryEscape(q), nil)
		return
	}
	if _, _, ok := a.musicCaller(r, ""); !ok {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return
	}
	if q == "" {
		writeJSON(w, map[string]any{"tracks": []Track{}, "playlists": []Playlist{}})
		return
	}
	s := a.session(r)
	host := s != nil && s.native && isLoopback(r)
	tracks, lists, err := a.music.search(q, host)
	if err != nil {
		apiError(w, err.Error())
		return
	}
	writeJSON(w, map[string]any{"tracks": tracks, "playlists": lists})
}

// handleMusicPlay is the host's Play now: a song or a playlist starts on
// their Spotify straight away.
func (a *App) handleMusicPlay(w http.ResponseWriter, r *http.Request) {
	s := a.hostMusicSession(w, r)
	if s == nil {
		return
	}
	var req struct{ URI, Name string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if !spotifyURI.MatchString(req.URI) {
		apiError(w, "That isn't a Spotify song or playlist.")
		return
	}
	if err := a.playNow(req.URI); err != nil {
		apiError(w, err.Error())
		return
	}
	if name := truncateRunes(strings.TrimSpace(req.Name), 100); name != "" {
		a.announce(fmt.Sprintf("* %s (the host) is playing %s", s.name, name))
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *App) handleMusicRequest(w http.ResponseWriter, r *http.Request) {
	var req struct{ URI, Name string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if !a.isHost() {
		s := a.session(r)
		if s == nil {
			http.Error(w, "not in lobby", http.StatusUnauthorized)
			return
		}
		a.forwardToHost(w, r, http.MethodPost, "/api/music/request", map[string]string{"URI": req.URI, "Name": s.name})
		return
	}
	name, _, ok := a.musicCaller(r, req.Name)
	if !ok {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return
	}
	t, err := a.requestSong(req.URI, name)
	if err != nil {
		apiError(w, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "track": t})
}

func (a *App) handleMusicVote(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	if !a.isHost() {
		s := a.session(r)
		if s == nil {
			http.Error(w, "not in lobby", http.StatusUnauthorized)
			return
		}
		a.forwardToHost(w, r, http.MethodPost, "/api/music/vote", map[string]string{"Name": s.name})
		return
	}
	name, voter, ok := a.musicCaller(r, req.Name)
	if !ok {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return
	}
	votes, need, skipped, err := a.voteSkip(voter, name)
	if err != nil {
		apiError(w, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "votes": votes, "need": need, "skipped": skipped})
}

// hostMusicSession is the host's own player on the host PC; only they set
// up music and skip without a vote.
func (a *App) hostMusicSession(w http.ResponseWriter, r *http.Request) *session {
	s := a.nativeSession(w, r)
	if s == nil {
		return nil
	}
	if !a.isHost() {
		apiError(w, "Only the host does that.")
		return nil
	}
	return s
}

func (a *App) handleMusicSkip(w http.ResponseWriter, r *http.Request) {
	s := a.hostMusicSession(w, r)
	if s == nil {
		return
	}
	a.music.mu.Lock()
	song := ""
	if a.music.now != nil {
		song = a.music.now.Name
	}
	a.music.mu.Unlock()
	if err := a.skipSong(); err != nil {
		apiError(w, err.Error())
		return
	}
	if song != "" {
		a.announce(fmt.Sprintf("* %s (the host) skipped %s", s.name, song))
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleMusicControl is the host's play, pause and previous buttons (next is
// handleMusicSkip). They drive the host's own Spotify.
func (a *App) handleMusicControl(w http.ResponseWriter, r *http.Request) {
	if a.hostMusicSession(w, r) == nil {
		return
	}
	var req struct{ Action string }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	method, path := "", ""
	switch req.Action {
	case "play":
		method, path = http.MethodPut, "/me/player/play"
	case "pause":
		method, path = http.MethodPut, "/me/player/pause"
	case "prev":
		method, path = http.MethodPost, "/me/player/previous"
	default:
		apiError(w, "Unknown music button.")
		return
	}
	if _, err := a.music.api(method, path, nil); err != nil {
		apiError(w, err.Error())
		return
	}
	if req.Action != "prev" {
		a.music.mu.Lock()
		a.music.playing = req.Action == "play"
		a.music.mu.Unlock()
		a.lobby.sendHello()
	}
	go func() { // show the change soon
		time.Sleep(700 * time.Millisecond)
		a.music.poll()
		a.lobby.sendHello()
	}()
	writeJSON(w, map[string]any{"ok": true, "playing": req.Action == "play"})
}

func (a *App) handleMusicVolume(w http.ResponseWriter, r *http.Request) {
	if a.hostMusicSession(w, r) == nil {
		return
	}
	var req struct{ Percent int }
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	p := max(0, min(req.Percent, 100))
	if _, err := a.music.api(http.MethodPut, fmt.Sprintf("/me/player/volume?volume_percent=%d", p), nil); err != nil {
		apiError(w, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleMusicSetup saves the host's playlist link and Spotify app id.
func (a *App) handleMusicSetup(w http.ResponseWriter, r *http.Request) {
	s := a.hostMusicSession(w, r)
	if s == nil {
		return
	}
	var req struct {
		Playlist *string
		ClientID *string
		Unlink   bool
	}
	if err := readJSON(r, &req); err != nil {
		writeJSONReadError(w, err)
		return
	}
	m := a.music
	if req.Playlist != nil {
		embed := ""
		if strings.TrimSpace(*req.Playlist) != "" {
			if embed = playlistEmbed(*req.Playlist); embed == "" {
				apiError(w, "That isn't a Spotify link. In Spotify, use Share, then Copy link to playlist.")
				return
			}
		}
		m.mu.Lock()
		m.playlist = embed
		m.mu.Unlock()
		if embed != "" {
			a.announce("* " + s.name + " shared a Spotify playlist with the lobby")
		}
	}
	if req.ClientID != nil {
		id := strings.TrimSpace(*req.ClientID)
		if id != "" && !regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`).MatchString(id) {
			apiError(w, "That doesn't look like a Spotify Client ID (32 letters and numbers).")
			return
		}
		m.mu.Lock()
		if id != m.clientID {
			m.clientID, m.refresh, m.access = id, "", ""
		}
		m.mu.Unlock()
	}
	if req.Unlink {
		m.mu.Lock()
		m.refresh, m.access, m.now, m.queue = "", "", nil, nil
		m.mu.Unlock()
	}
	a.saveMusicConfig()
	a.lobby.sendHello()
	writeJSON(w, map[string]any{"ok": true})
}

func (a *App) spotifyRedirect() string {
	return fmt.Sprintf("http://127.0.0.1:%d/api/music/callback", a.port)
}

func randomURLSafe(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// handleMusicConnect sends the host to Spotify to link their account.
func (a *App) handleMusicConnect(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) || !a.isHost() {
		http.Error(w, "Only the host links Spotify, on the host PC.", http.StatusForbidden)
		return
	}
	m := a.music
	m.mu.Lock()
	if m.clientID == "" {
		m.mu.Unlock()
		http.Error(w, "Save your Spotify Client ID in the lobby first.", http.StatusBadRequest)
		return
	}
	m.verifier = randomURLSafe(48)
	m.state = randomURLSafe(16)
	sum := sha256.Sum256([]byte(m.verifier))
	q := url.Values{
		"client_id": {m.clientID}, "response_type": {"code"}, "redirect_uri": {a.spotifyRedirect()},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		"scope": {spotifyScopes}, "state": {m.state},
	}
	m.mu.Unlock()
	http.Redirect(w, r, spotifyAuthURL+"?"+q.Encode(), http.StatusFound)
}

// handleMusicCallback is where Spotify sends the host back after they
// approve the link.
func (a *App) handleMusicCallback(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	m := a.music
	m.mu.Lock()
	verifier, state, id := m.verifier, m.state, m.clientID
	m.verifier, m.state = "", ""
	m.mu.Unlock()
	q := r.URL.Query()
	page := func(msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!DOCTYPE html><meta charset="utf-8"><title>Spotify</title><link rel="stylesheet" href="/style.css"><main class="landing"><div class="card join-card"><h1>Spotify</h1><p>%s</p><a class="btn primary" href="/">Back to the lobby</a></div></main>`, msg)
	}
	if state == "" || q.Get("state") != state {
		page("That sign-in link expired. Press Link Spotify in the lobby again.")
		return
	}
	if e := q.Get("error"); e != "" {
		page("Spotify wasn't linked (" + htmlEscape(e) + ").")
		return
	}
	tok, err := postToken(url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"redirect_uri": {a.spotifyRedirect()}, "client_id": {id}, "code_verifier": {verifier}})
	if err != nil {
		page(htmlEscape(err.Error()))
		return
	}
	m.mu.Lock()
	m.access, m.refresh = tok.Access, tok.Refresh
	m.expires = time.Now().Add(time.Duration(tok.Expires-60) * time.Second)
	m.mu.Unlock()
	a.saveMusicConfig()
	a.announce("* The host linked Spotify: everyone can request songs")
	a.lobby.sendHello()
	http.Redirect(w, r, "/", http.StatusFound)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(s)
}

// sanitizeMusic keeps music info from the LAN to sensible sizes.
func sanitizeMusic(mi *MusicInfo) *MusicInfo {
	if mi == nil {
		return nil
	}
	cleanTrack := func(t Track) Track {
		t.URI = truncateRunes(t.URI, 80)
		t.Name = truncateRunes(t.Name, 120)
		t.Artist = truncateRunes(t.Artist, 120)
		if !strings.HasPrefix(t.Art, "https://") {
			t.Art = ""
		}
		t.Art = truncateRunes(t.Art, 300)
		return t
	}
	out := &MusicInfo{Linked: mi.Linked, Playing: mi.Playing, NowBy: cleanName(mi.NowBy),
		Votes: max(0, min(mi.Votes, 999)), Need: max(0, min(mi.Need, 999)), Stream: mi.Stream}
	if strings.HasPrefix(mi.Playlist, "https://open.spotify.com/embed/") {
		out.Playlist = truncateRunes(mi.Playlist, 120)
	}
	if mi.Now != nil {
		t := cleanTrack(*mi.Now)
		out.Now = &t
	}
	for i, q := range mi.Queue {
		if i >= 12 {
			break
		}
		out.Queue = append(out.Queue, SongRequest{Track: cleanTrack(q.Track), By: cleanName(q.By)})
	}
	return out
}
