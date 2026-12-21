package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPlaylistEmbed(t *testing.T) {
	for in, want := range map[string]string{
		"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M?si=abc": "https://open.spotify.com/embed/playlist/37i9dQZF1DXcBWIGoYBM5M",
		"https://open.spotify.com/intl-de/album/4aawyAB9vmqN3uQ7FjRGTy":   "https://open.spotify.com/embed/album/4aawyAB9vmqN3uQ7FjRGTy",
		"spotify:playlist:37i9dQZF1DXcBWIGoYBM5M":                         "https://open.spotify.com/embed/playlist/37i9dQZF1DXcBWIGoYBM5M",
		"https://example.com/playlist/37i9dQZF1DXcBWIGoYBM5M":             "",
	} {
		if got := playlistEmbed(in); got != want {
			t.Errorf("%s -> %q, want %q", in, got, want)
		}
	}
}

// fakeSpotify answers the few Web API calls the launcher makes.
type fakeSpotify struct {
	mu      sync.Mutex
	queued  []string
	playing string
	skips   int
	calls   []string
	bodies  []string
}

func (f *fakeSpotify) handler() http.Handler {
	track := func(uri string) map[string]any {
		return map[string]any{"uri": uri, "name": "Song " + uri[len(uri)-4:], "duration_ms": 1000,
			"artists": []map[string]any{{"name": "Band"}}, "album": map[string]any{"images": []map[string]any{{"url": "https://i.scdn.co/x", "width": 300}}}}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
	})
	mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{"tracks": map[string]any{"items": []any{track("spotify:track:aaaaaaaaaaaaaaaaaaaaaa")}}}
		if strings.Contains(r.URL.Query().Get("type"), "playlist") {
			out["playlists"] = map[string]any{"items": []any{nil, map[string]any{"uri": "spotify:playlist:pppppppppppppppppppppp", "name": "Party",
				"owner": map[string]any{"display_name": "Dalton"}, "tracks": map[string]any{"total": 40}, "images": []any{}}}}
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/v1/tracks/", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(track("spotify:track:" + strings.TrimPrefix(r.URL.Path, "/v1/tracks/")))
	})
	mux.HandleFunc("/v1/me/player/queue", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.queued = append(f.queued, r.URL.Query().Get("uri"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/v1/me/player/next", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.skips++
		if len(f.queued) > 0 {
			f.playing, f.queued = f.queued[0], f.queued[1:]
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	for _, path := range []string{"/v1/me/player/play", "/v1/me/player/pause", "/v1/me/player/previous"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.calls = append(f.calls, r.Method+" "+r.URL.Path)
			b, _ := io.ReadAll(r.Body)
			f.bodies = append(f.bodies, string(b))
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		})
	}
	mux.HandleFunc("/v1/me/player/currently-playing", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		p := f.playing
		f.mu.Unlock()
		if p == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"is_playing": true, "item": track(p)})
	})
	return mux
}

func TestSongRequestsAndSkipVotes(t *testing.T) {
	f := &fakeSpotify{}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	oldTok, oldAPI := spotifyTokenURL, spotifyAPI
	spotifyTokenURL, spotifyAPI = srv.URL+"/token", srv.URL+"/v1"
	defer func() { spotifyTokenURL, spotifyAPI = oldTok, oldAPI }()

	app := newTestApp(t, nil)
	app.music.clientID, app.music.refresh = "abc", "refresh"
	h := app.Handler()
	tok := joinNative(t, h, "Dalton")

	req := httptest.NewRequest(http.MethodGet, "/api/music/search?q=song", nil)
	req.Header.Set("X-Token", tok)
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "spotify:track:aaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatalf("search = %s", rec.Body.String())
	}
	// a player on a client launcher requests a song through the host
	app.lobby.peers["c1"] = &Peer{ID: "c1", Name: "Brody", IP: "10.0.0.7", Role: RoleClient, LastSeen: time.Now(),
		Players: []PlayerInfo{{Name: "Brody"}}}
	rec = postJSON(t, h, "/api/music/request", "", `{"URI":"spotify:track:bbbbbbbbbbbbbbbbbbbbbb","Name":"Brody"}`, "10.0.0.7:4000")
	if rec.Code != 200 {
		t.Fatalf("request = %d %s", rec.Code, rec.Body.String())
	}
	// someone not in the lobby can't
	if rec := postJSON(t, h, "/api/music/request", "", `{"URI":"spotify:track:bbbbbbbbbbbbbbbbbbbbbb"}`, "10.9.9.9:4000"); rec.Code == 200 {
		t.Fatal("a stranger queued a song")
	}
	info := app.musicInfo(2)
	if len(info.Queue) != 1 || info.Queue[0].By != "Brody" {
		t.Fatalf("queue = %+v", info.Queue)
	}
	// the request starts playing: the lobby shows who asked for it
	f.mu.Lock()
	f.playing = "spotify:track:bbbbbbbbbbbbbbbbbbbbbb"
	f.mu.Unlock()
	started, err := app.music.poll()
	if err != nil || started == nil || started.By != "Brody" {
		t.Fatalf("started = %+v, %v", started, err)
	}
	if info := app.musicInfo(2); info.NowBy != "Brody" || len(info.Queue) != 0 {
		t.Fatalf("now = %+v", info)
	}
	// 2 players in the lobby: one vote isn't more than half, two are
	if rec := postJSON(t, h, "/api/music/vote", "", `{"Name":"Brody"}`, "10.0.0.7:4000"); !strings.Contains(rec.Body.String(), `"skipped":false`) {
		t.Fatalf("vote = %s", rec.Body.String())
	}
	if rec := postJSON(t, h, "/api/music/vote", "", `{"Name":"Brody"}`, "10.0.0.7:4000"); !strings.Contains(rec.Body.String(), `"votes":1`) {
		t.Fatalf("a second vote from the same player counted: %s", rec.Body.String())
	}
	if rec := postJSON(t, h, "/api/music/vote", tok, `{}`, "127.0.0.1:5000"); !strings.Contains(rec.Body.String(), `"skipped":true`) {
		t.Fatalf("vote = %s", rec.Body.String())
	}
	// the host skips without a vote; others can't use the host's skip
	if rec := postJSON(t, h, "/api/music/skip", tok, `{}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatalf("skip = %s", rec.Body.String())
	}
	f.mu.Lock()
	skips := f.skips
	f.mu.Unlock()
	if skips != 2 {
		t.Fatalf("%d skips", skips)
	}
	// the host's play, pause and previous buttons; clients can't use them
	for _, act := range []string{"pause", "play", "prev"} {
		if rec := postJSON(t, h, "/api/music/control", tok, `{"Action":"`+act+`"}`, "127.0.0.1:5000"); rec.Code != 200 {
			t.Fatalf("%s = %s", act, rec.Body.String())
		}
	}
	if rec := postJSON(t, h, "/api/music/control", "", `{"Action":"pause"}`, "10.0.0.7:4000"); rec.Code == 200 {
		t.Fatal("a client paused the host's music")
	}
	// the host's search finds playlists too, and plays one right away
	req = httptest.NewRequest(http.MethodGet, "/api/music/search?q=party", nil)
	req.Header.Set("X-Token", tok)
	req.RemoteAddr = "127.0.0.1:5000"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "spotify:playlist:pppppppppppppppppppppp") {
		t.Fatalf("host search = %s", rec.Body.String())
	}
	if rec := postJSON(t, h, "/api/music/play", tok, `{"URI":"spotify:playlist:pppppppppppppppppppppp","Name":"Party"}`, "127.0.0.1:5000"); rec.Code != 200 {
		t.Fatalf("play = %s", rec.Body.String())
	}
	if rec := postJSON(t, h, "/api/music/play", "", `{"URI":"spotify:track:aaaaaaaaaaaaaaaaaaaaaa"}`, "10.0.0.7:4000"); rec.Code == 200 {
		t.Fatal("a client played a song on the host's Spotify")
	}
	time.Sleep(time.Second) // let the follow-up checks finish against the fake
	f.mu.Lock()
	calls := strings.Join(f.calls, ",")
	last := f.bodies[len(f.bodies)-1]
	f.mu.Unlock()
	if calls != "PUT /v1/me/player/pause,PUT /v1/me/player/play,POST /v1/me/player/previous,PUT /v1/me/player/play" {
		t.Fatalf("calls = %s", calls)
	}
	if !strings.Contains(last, `"context_uri":"spotify:playlist:pppppppppppppppppppppp"`) {
		t.Fatalf("play body = %s", last)
	}
}

func TestHelloCarriesMusic(t *testing.T) {
	p := Packet{Kind: "hello", Role: RoleHost, Music: &MusicInfo{Playlist: "https://evil.example/x", Now: &Track{Name: "A", Art: "javascript:x"}, NowBy: "Dalton"}}
	sanitizePacket(&p)
	if p.Music.Playlist != "" || p.Music.Now.Art != "" || p.Music.NowBy != "Dalton" {
		t.Fatalf("%+v", p.Music)
	}
}

// A player on a client launcher searches and votes through the host, even
// when the host sees their launcher at another address than its lobby
// packets (a router rewriting forwarded connections, a VPN).
func TestClientMusicThroughHostAtAnotherAddress(t *testing.T) {
	f := &fakeSpotify{}
	spot := httptest.NewServer(f.handler())
	defer spot.Close()
	oldTok, oldAPI := spotifyTokenURL, spotifyAPI
	spotifyTokenURL, spotifyAPI = spot.URL+"/token", spot.URL+"/v1"
	defer func() { spotifyTokenURL, spotifyAPI = oldTok, oldAPI }()

	host := newTestApp(t, nil)
	host.music.clientID, host.music.refresh = "abc", "refresh"
	hostSrv := httptest.NewServer(host.Handler())
	defer hostSrv.Close()
	port := hostSrv.Listener.Addr().(*net.TCPAddr).Port

	client := newTestAppWithRole(t, nil, RoleClient)
	client.lobby.peers["h1"] = &Peer{ID: "h1", Name: "Dalton", IP: "127.0.0.1", Role: RoleHost, WebPort: port, LastSeen: time.Now()}
	// the host knows the client by its public address, not 127.0.0.1
	host.lobby.peers[client.lobby.ID] = &Peer{ID: client.lobby.ID, Name: "Brody", IP: "203.0.113.9", Role: RoleClient,
		LastSeen: time.Now(), Players: []PlayerInfo{{Name: "Brody"}}}

	ch := client.Handler()
	tok := joinNative(t, ch, "Brody")
	req := httptest.NewRequest(http.MethodGet, "/api/music/search?q=song", nil)
	req.Header.Set("X-Token", tok)
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	ch.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "spotify:track:aaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}

	f.mu.Lock()
	f.playing = "spotify:track:bbbbbbbbbbbbbbbbbbbbbb"
	f.mu.Unlock()
	if _, err := host.music.poll(); err != nil {
		t.Fatal(err)
	}
	rec = postJSON(t, ch, "/api/music/vote", tok, `{}`, "127.0.0.1:5000")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"votes":1`) {
		t.Fatalf("vote = %d %s", rec.Code, rec.Body.String())
	}

	// a stranger with a made-up id still can't
	rec = postJSON(t, host.Handler(), "/api/music/vote", "", `{"Name":"Brody"}`, "198.51.100.1:4000")
	if rec.Code == 200 {
		t.Fatal("a stranger voted")
	}
}
