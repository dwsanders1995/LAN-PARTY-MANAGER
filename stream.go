package main

import (
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

// Players on other PCs hear the host's music: the host's launcher captures
// Spotify's sound and streams it as plain 16-bit stereo PCM. Each player's
// lobby page asks its own launcher, which passes the stream on from the
// host's launcher, and plays it with its own volume.

const (
	streamRate     = 32000 // samples a second: near-CD sound at a quarter of a megabyte a second
	streamChannels = 2
)

// streamSupported and startCaptureFunc check for and start capturing the
// host's Spotify; replaced in tests.
var streamSupported = captureSupported

var startCaptureFunc = startCapture

// audioHub shares one capture of the host's Spotify with every listener.
type audioHub struct {
	mu      sync.Mutex
	gen     int
	running bool
	subs    map[chan []byte]struct{}
}

func (h *audioHub) subscribe() (chan []byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs = map[chan []byte]struct{}{}
	}
	if !h.running {
		h.gen++
		gen := h.gen
		if err := startCaptureFunc(func(b []byte) bool { return h.publish(gen, b) }); err != nil {
			return nil, err
		}
		h.running = true
	}
	ch := make(chan []byte, 100) // about a second of sound
	h.subs[ch] = struct{}{}
	return ch, nil
}

func (h *audioHub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

// publish passes captured sound to every listener. It reports whether to
// keep capturing: not once everyone has left or Spotify closed (b == nil).
func (h *audioHub) publish(gen int, b []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if gen != h.gen || !h.running {
		return false
	}
	if b == nil || len(h.subs) == 0 {
		h.running = false
		for ch := range h.subs {
			close(ch)
			delete(h.subs, ch)
		}
		return false
	}
	if len(b) == 0 {
		return true
	}
	for ch := range h.subs {
		select {
		case ch <- b:
		default: // a listener that can't keep up misses a little sound
		}
	}
	return true
}

// handleMusicListen streams the host's Spotify sound to a player's page.
func (a *App) handleMusicListen(w http.ResponseWriter, r *http.Request) {
	if !a.isHost() {
		if a.session(r) == nil {
			http.Error(w, "not in lobby", http.StatusUnauthorized)
			return
		}
		a.relayStream(w, r)
		return
	}
	if _, _, ok := a.musicCaller(r, ""); !ok {
		http.Error(w, "not in lobby", http.StatusUnauthorized)
		return
	}
	ch, err := a.audio.subscribe()
	if err != nil {
		apiError(w, err.Error())
		return
	}
	defer a.audio.unsubscribe(ch)
	w.Header().Set("Content-Type", fmt.Sprintf("audio/L16;rate=%d;channels=%d", streamRate, streamChannels))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Audio-Rate", fmt.Sprint(streamRate))
	w.WriteHeader(http.StatusOK)
	flush := func() {}
	if f, ok := w.(http.Flusher); ok {
		flush = f.Flush
	}
	flush()
	for {
		select {
		case b, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(b); err != nil {
				return
			}
			flush()
		case <-r.Context().Done():
			return
		}
	}
}

// relayStream passes the host's stream on to a player on this client launcher.
func (a *App) relayStream(w http.ResponseWriter, r *http.Request) {
	hp := findHostPeer(a.lobby.Peers())
	if hp == nil || hp.WebPort == 0 {
		apiError(w, "Not connected to the host.")
		return
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil, ResponseHeaderTimeout: 15 * time.Second}}
	var resp *http.Response
	var tried string
	for _, ip := range a.hostAddrs(hp) {
		addr := fmt.Sprintf("http://%s/api/music/listen", net.JoinHostPort(ip, fmt.Sprint(hp.WebPort)))
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, addr, nil)
		req.Header.Set(peerHeader, a.lobby.ID)
		var err error
		if resp, err = client.Do(req); err == nil {
			break
		}
		tried = net.JoinHostPort(ip, fmt.Sprint(hp.WebPort))
	}
	if resp == nil {
		apiError(w, "Couldn't reach the host's launcher at "+tried+" for the music.")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		apiError(w, "The host's launcher didn't recognise this PC. Make sure you and the host run the same launcher version.")
		return
	}
	for _, k := range []string{"Content-Type", "X-Audio-Rate"} {
		w.Header().Set(k, resp.Header.Get(k))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	f, _ := w.(http.Flusher)
	buf := make([]byte, 16<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if f != nil {
				f.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}
