package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxAutoRetries = 4

const diskSpaceSafetyMargin int64 = 64 << 20 // 64 MiB headroom

// freeSpaceFn returns free bytes on the volume containing dir; tests may override it.
var freeSpaceFn = freeDiskSpace

var backoffDurations = []time.Duration{
	30 * time.Second,
	1 * time.Minute,
	2 * time.Minute,
	5 * time.Minute,
}

// GameManifestFile describes one regular file inside a game's folder.
type GameManifestFile struct {
	Path   string `json:"path"` // relative path using forward slashes
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// GameManifest describes a configured game and its files when ready locally.
type GameManifest struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Dir       string             `json:"dir"`
	Ready     bool               `json:"ready"`
	TotalSize int64              `json:"totalSize"`
	Files     []GameManifestFile `json:"files,omitempty"`
}

// ManifestResponse is returned by GET /api/games/manifest on the host.
type ManifestResponse struct {
	Games []GameManifest `json:"games"`
}

// GameSyncStatus tracks local readiness and live LAN sync progress for one game.
type GameSyncStatus struct {
	State            string `json:"state"` // "ready" | "syncing" | "missing" | "error"
	FilesDone        int    `json:"filesDone"`
	FilesTotal       int    `json:"filesTotal"`
	BytesDone        int64  `json:"bytesDone"`
	BytesTotal       int64  `json:"bytesTotal"`
	SourcePeer       string `json:"sourcePeer,omitempty"`
	Error            string `json:"error,omitempty"`
	RetriesExhausted bool   `json:"retriesExhausted,omitempty"`
}

type cachedHash struct {
	size    int64
	modTime int64
	sha256  string
}

// SyncManager serves game manifests/files on the Host and pulls missing
// game files strictly from the Host on Clients with SHA-256 verification.
type SyncManager struct {
	role       string
	games      []Game
	httpClient *http.Client
	onUpdate   func(gameID string, finishedReady bool, sourcePeer string)
	// gameRunning reports whether the game with this ID is running on this
	// PC (set by the App). Syncing never replaces files of a running game.
	gameRunning func(gameID string) bool

	mu         sync.Mutex
	statuses   map[string]*GameSyncStatus
	active     map[string]bool
	cooldown   map[string]time.Time
	failures   map[string]int
	syncedFP   map[string]string
	hashCache  map[string]cachedHash
	notifyCh   chan struct{}
	stopCh     chan struct{}
	stopOnce   sync.Once
	manifestMu sync.Mutex
}

const (
	manifestTimeout = 15 * time.Second // manifest fetches should fail fast
	stallTimeout    = 60 * time.Second // abort a file download only if no data arrives for this long
)

// stallReader closes the response body if no bytes arrive within timeout,
// so a dead connection fails instead of hanging forever, while slow but
// progressing large downloads are never cut off by a total timeout.
type stallReader struct {
	rc      io.ReadCloser
	timeout time.Duration
	timer   *time.Timer
	stalled atomic.Bool
}

func newStallReader(rc io.ReadCloser, timeout time.Duration) *stallReader {
	s := &stallReader{rc: rc, timeout: timeout}
	s.timer = time.AfterFunc(timeout, func() {
		s.stalled.Store(true)
		rc.Close()
	})
	return s
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.rc.Read(p)
	if n > 0 {
		s.timer.Reset(s.timeout)
	}
	if err != nil && s.stalled.Load() {
		return n, fmt.Errorf("download stalled: no data received for %s", s.timeout)
	}
	return n, err
}

func (s *stallReader) Stop() { s.timer.Stop() }

func NewSyncManager(games []Game, onUpdate func(gameID string, finishedReady bool, sourcePeer string)) *SyncManager {
	return NewSyncManagerWithRole(games, role, onUpdate)
}

func NewSyncManagerWithRole(games []Game, r string, onUpdate func(gameID string, finishedReady bool, sourcePeer string)) *SyncManager {
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
	return &SyncManager{
		role:       normalizeRole(r),
		games:      games,
		httpClient: &http.Client{Transport: tr},
		onUpdate:   onUpdate,
		statuses:   map[string]*GameSyncStatus{},
		active:     map[string]bool{},
		cooldown:   map[string]time.Time{},
		failures:   map[string]int{},
		syncedFP:   map[string]string{},
		hashCache:  map[string]cachedHash{},
		notifyCh:   make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
	}
}

func (sm *SyncManager) isHost() bool {
	return isHostRole(sm.role)
}

// SetGameDir changes the folder a game runs from (host only). It refuses while
// that game is syncing. The game list is shared with the App's config, so the
// change shows there too.
func (sm *SyncManager) SetGameDir(id, dir string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if sm.active[id] {
		return errors.New("That game is syncing right now. Try again when it's done.")
	}
	for i := range sm.games {
		if sm.games[i].ID == id {
			sm.games[i].Dir = dir
			delete(sm.statuses, id)
			delete(sm.syncedFP, id)
			return nil
		}
	}
	return errors.New("Unknown game.")
}

func (sm *SyncManager) gameByID(id string) *Game {
	for i := range sm.games {
		if sm.games[i].ID == id {
			return &sm.games[i]
		}
	}
	return nil
}

// Start launches the background auto-sync loop on Client launchers.
// Host launchers own the source game files and never sync from peers.
func (sm *SyncManager) Start(peersFn func() []Peer) {
	if sm.isHost() {
		return
	}
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		sm.autoSync(peersFn())
		for {
			select {
			case <-sm.stopCh:
				return
			case <-sm.notifyCh:
				sm.autoSync(peersFn())
			case <-ticker.C:
				sm.autoSync(peersFn())
			}
		}
	}()
}

// Stop stops the background sync loop.
func (sm *SyncManager) Stop() {
	sm.stopOnce.Do(func() {
		close(sm.stopCh)
	})
}

// Notify nudges the background sync loop (for example when the peer list changes).
func (sm *SyncManager) Notify() {
	if sm.isHost() {
		return
	}
	select {
	case sm.notifyCh <- struct{}{}:
	default:
	}
}

// Status returns the current sync/readiness status for one game.
func (sm *SyncManager) Status(gameID string) GameSyncStatus {
	g := sm.gameByID(gameID)
	if g == nil {
		return GameSyncStatus{State: "missing"}
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return sm.statusLocked(g)
}

func (sm *SyncManager) statusLocked(g *Game) GameSyncStatus {
	if sm.active[g.ID] {
		if st, ok := sm.statuses[g.ID]; ok {
			return *st
		}
		return GameSyncStatus{State: "syncing"}
	}
	if len(g.MissingFiles(false)) == 0 {
		if st, ok := sm.statuses[g.ID]; ok && (st.State == "ready" || st.State == "error") {
			return *st
		}
		return GameSyncStatus{State: "ready"}
	}
	if st, ok := sm.statuses[g.ID]; ok && st.State == "error" {
		return *st
	}
	return GameSyncStatus{State: "missing"}
}

// ReadyGameIDs returns the IDs of all configured games currently ready on this PC.
func (sm *SyncManager) ReadyGameIDs() []string {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	var ready []string
	for i := range sm.games {
		g := &sm.games[i]
		if !sm.active[g.ID] && len(g.MissingFiles(false)) == 0 {
			ready = append(ready, g.ID)
		}
	}
	return ready
}

// SyncingGameID returns the ID of a game currently syncing, or "".
func (sm *SyncManager) SyncingGameID() string {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for i := range sm.games {
		if sm.active[sm.games[i].ID] {
			return sm.games[i].ID
		}
	}
	return ""
}

// HasReadyHost reports whether an authoritative Host currently advertises gameID as ready.
func HasReadyHost(peers []Peer, gameID string) bool {
	return findReadyHost(peers, gameID) != nil
}

func parseValidIP(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || !a.IsValid() || a.IsUnspecified() {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// compareIP orders valid non-unspecified IP addresses numerically (so 10.0.0.2
// sorts before 10.0.0.10) and always ranks invalid or unspecified (0.0.0.0/::)
// addresses last.
func compareIP(a, b string) int {
	ipA, okA := parseValidIP(a)
	ipB, okB := parseValidIP(b)
	switch {
	case okA && okB:
		return ipA.Compare(ipB)
	case okA != okB:
		if okA {
			return -1
		}
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func peerLess(a, b *Peer) bool {
	if c := compareIP(a.IP, b.IP); c != 0 {
		return c < 0
	}
	return a.ID < b.ID
}

// findHostPeer returns the lowest-IP authoritative Host peer (used for client status display).
func findHostPeer(peers []Peer) *Peer {
	var best *Peer
	for i := range peers {
		p := &peers[i]
		if !p.IsHost() {
			continue
		}
		if best == nil || peerLess(p, best) {
			best = p
		}
	}
	return best
}

// findReadyHost returns the lowest-IP Host peer advertising gameID as ready.
// The Host may be on the LAN, a VPN, or linked over the internet. Clients never
// sync from other clients.
func findReadyHost(peers []Peer, gameID string) *Peer {
	var best *Peer
	for i := range peers {
		p := &peers[i]
		_, validIP := parseValidIP(p.IP)
		if p.IsHost() && p.WebPort > 0 && validIP && p.HasReadyGame(gameID) {
			if best == nil || peerLess(p, best) {
				best = p
			}
		}
	}
	return best
}

// isRunning reports whether g is running on this PC.
func (sm *SyncManager) isRunning(g Game) bool {
	return sm.gameRunning != nil && sm.gameRunning(g.ID)
}

func runningSyncMessage(g Game) string {
	return "Close " + g.Name + " before syncing its files."
}

func (sm *SyncManager) autoSync(peers []Peer) {
	if sm.isHost() {
		return
	}
	now := time.Now()
	for i := range sm.games {
		g := sm.games[i]
		if g.Browser() {
			continue
		}
		if sm.isRunning(g) {
			continue
		}
		sm.mu.Lock()
		busy := sm.active[g.ID]
		cooling := now.Before(sm.cooldown[g.ID])
		exhausted := sm.failures[g.ID] >= maxAutoRetries
		sm.mu.Unlock()
		if busy || cooling || exhausted {
			continue
		}
		host := findReadyHost(peers, g.ID)
		if host == nil {
			continue
		}
		sm.startSyncGame(g, *host, false)
	}
}

// TriggerSync manually starts (or retries) syncing/verifying a specific game,
// or all games if gameID == "", strictly from the Host.
// Unlike background auto-sync, a manual sync resets retry backoff and re-hashes
// every local file against the host's manifest SHA-256 (repairing same-size corruption).
func (sm *SyncManager) TriggerSync(gameID string, peers []Peer) (int, error) {
	if sm.isHost() {
		return 0, errors.New("The host owns the game files and does not sync from other PCs.")
	}
	if gameID != "" {
		g := sm.gameByID(gameID)
		if g == nil {
			return 0, errors.New("Unknown game.")
		}
		if g.Browser() {
			return 0, nil // built into the launcher: nothing to sync
		}
		if sm.isRunning(*g) {
			return 0, errors.New(runningSyncMessage(*g))
		}
		ready := len(g.MissingFiles(false)) == 0
		sm.mu.Lock()
		busy := sm.active[g.ID]
		delete(sm.cooldown, g.ID)
		sm.failures[g.ID] = 0
		sm.mu.Unlock()
		if busy {
			return 0, nil
		}
		host := findReadyHost(peers, g.ID)
		if host == nil {
			if ready {
				return 0, fmt.Errorf("The host does not currently have %s ready to verify against.", g.Name)
			}
			return 0, fmt.Errorf("Waiting for the host to share %s.", g.Name)
		}
		sm.startSyncGame(*g, *host, true)
		return 1, nil
	}

	started := 0
	var skippedRunning []string
	for i := range sm.games {
		g := sm.games[i]
		if g.Browser() {
			continue
		}
		if sm.isRunning(g) {
			skippedRunning = append(skippedRunning, g.Name)
			continue
		}
		sm.mu.Lock()
		busy := sm.active[g.ID]
		delete(sm.cooldown, g.ID)
		sm.failures[g.ID] = 0
		sm.mu.Unlock()
		if busy {
			continue
		}
		host := findReadyHost(peers, g.ID)
		if host == nil {
			continue
		}
		sm.startSyncGame(g, *host, true)
		started++
	}
	if started == 0 {
		if len(skippedRunning) > 0 {
			return 0, errors.New("Close " + strings.Join(skippedRunning, ", ") + " before syncing its files.")
		}
		return 0, errors.New("No games are currently ready on the host to sync or verify.")
	}
	return started, nil
}

func (sm *SyncManager) startSyncGame(g Game, host Peer, verify bool) {
	sm.mu.Lock()
	if sm.active[g.ID] {
		sm.mu.Unlock()
		return
	}
	label := host.Name
	if label == "" {
		label = host.IP
	}
	sm.active[g.ID] = true
	sm.statuses[g.ID] = &GameSyncStatus{
		State:      "syncing",
		SourcePeer: label,
	}
	sm.mu.Unlock()

	if sm.onUpdate != nil {
		sm.onUpdate(g.ID, false, label)
	}

	baseURL := fmt.Sprintf("http://%s", net.JoinHostPort(host.IP, fmt.Sprint(host.WebPort)))
	go func() {
		_ = sm.syncGameFromURLAlreadyActive(g, baseURL, label, verify)
	}()
}

// SyncGameFromURL synchronously downloads and verifies all files for g from baseURL.
func (sm *SyncManager) SyncGameFromURL(g Game, baseURL, sourceLabel string) error {
	if sm.isHost() {
		return errors.New("host does not sync from peers")
	}
	sm.mu.Lock()
	if sm.active[g.ID] {
		sm.mu.Unlock()
		return errors.New("sync already in progress")
	}
	sm.active[g.ID] = true
	sm.statuses[g.ID] = &GameSyncStatus{
		State:      "syncing",
		SourcePeer: sourceLabel,
	}
	sm.mu.Unlock()
	if sm.onUpdate != nil {
		sm.onUpdate(g.ID, false, sourceLabel)
	}
	return sm.syncGameFromURLAlreadyActive(g, baseURL, sourceLabel, false)
}

// InvalidateGameHashes drops cached SHA-256 values for every file under the
// game's folder so the next manifest rebuild re-hashes them from disk.
func (sm *SyncManager) InvalidateGameHashes(g *Game) {
	root, err := filepath.Abs(g.dir())
	if err != nil {
		return
	}
	prefix := root + string(os.PathSeparator)
	sm.mu.Lock()
	for path := range sm.hashCache {
		if strings.HasPrefix(path, prefix) {
			delete(sm.hashCache, path)
		}
	}
	sm.mu.Unlock()
}

func manifestFingerprint(files []GameManifestFile) string {
	sorted := append([]GameManifestFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	for _, f := range sorted {
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
		h.Write([]byte(strings.ToLower(f.SHA256)))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// localMatches reports whether every file in files exists locally with the
// same size and SHA-256.
func (sm *SyncManager) localMatches(g Game, files []GameManifestFile) bool {
	for _, f := range files {
		dst, err := resolveDestFile(g.dir(), f.Path)
		if err != nil {
			return false
		}
		info, err := os.Lstat(dst)
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			return false
		}
		sum, err := sm.hashFile(dst, info, false)
		if err != nil || !strings.EqualFold(sum, f.SHA256) {
			return false
		}
	}
	return true
}

func (sm *SyncManager) syncGameFromURLAlreadyActive(g Game, baseURL, sourceLabel string, verify bool) error {
	failWith := func(err error, exhaust bool) error {
		sm.mu.Lock()
		sm.active[g.ID] = false
		if exhaust {
			sm.failures[g.ID] = maxAutoRetries
		} else {
			sm.failures[g.ID]++
		}
		n := sm.failures[g.ID]
		idx := n - 1
		if idx >= len(backoffDurations) {
			idx = len(backoffDurations) - 1
		}
		sm.cooldown[g.ID] = time.Now().Add(backoffDurations[idx])
		exhausted := n >= maxAutoRetries
		st := sm.statuses[g.ID]
		if st == nil {
			st = &GameSyncStatus{}
			sm.statuses[g.ID] = st
		}
		st.State = "error"
		st.SourcePeer = sourceLabel
		st.Error = err.Error()
		st.RetriesExhausted = exhausted
		sm.mu.Unlock()
		if sm.onUpdate != nil {
			sm.onUpdate(g.ID, false, sourceLabel)
		}
		return err
	}
	fail := func(err error) error { return failWith(err, false) }

	if sm.isRunning(g) {
		return fail(errors.New(runningSyncMessage(g)))
	}

	manifest, err := sm.fetchManifest(baseURL)
	if err != nil {
		return fail(fmt.Errorf("fetching manifest from %s: %w", sourceLabel, err))
	}
	var gm *GameManifest
	for i := range manifest.Games {
		if manifest.Games[i].ID == g.ID {
			gm = &manifest.Games[i]
			break
		}
	}
	if gm == nil || !gm.Ready || len(gm.Files) == 0 {
		return fail(fmt.Errorf("%s does not have %s ready", sourceLabel, g.Name))
	}

	// Validate all relative paths up front before writing anything.
	// Skip runtime/user config files so local player settings are never overwritten.
	var syncFiles []GameManifestFile
	var totalBytes int64
	for _, f := range gm.Files {
		if isSkippedSyncPath(f.Path) {
			continue
		}
		if _, err := validateRelPath(f.Path); err != nil {
			return fail(fmt.Errorf("invalid file path %q in manifest: %w", f.Path, err))
		}
		if f.Size < 0 {
			return fail(fmt.Errorf("invalid file size for %q", f.Path))
		}
		syncFiles = append(syncFiles, f)
		totalBytes += f.Size
	}
	if len(syncFiles) == 0 {
		return fail(fmt.Errorf("%s manifest for %s has no syncable files", sourceLabel, g.Name))
	}

	fp := manifestFingerprint(syncFiles)
	installed := len(g.MissingFiles(false)) == 0
	sm.mu.Lock()
	prevFP := sm.syncedFP[g.ID]
	sm.mu.Unlock()
	if prevFP == "" && installed && sm.localMatches(g, syncFiles) {
		// First fingerprint check of a copy that was already installed:
		// it matches the host, so remember that instead of re-checking files.
		prevFP = fp
		sm.mu.Lock()
		sm.syncedFP[g.ID] = fp
		sm.mu.Unlock()
	}
	if !verify {
		if prevFP != "" && prevFP == fp && installed {
			sm.mu.Lock()
			sm.active[g.ID] = false
			sm.failures[g.ID] = 0
			delete(sm.cooldown, g.ID)
			sm.statuses[g.ID] = &GameSyncStatus{
				State:      "ready",
				FilesDone:  len(syncFiles),
				FilesTotal: len(syncFiles),
				BytesDone:  totalBytes,
				BytesTotal: totalBytes,
				SourcePeer: sourceLabel,
			}
			sm.mu.Unlock()
			return nil
		}
	}

	// Check available disk space before starting downloads so a full drive
	// surfaces a clear error immediately instead of burning retries.
	var remainingBytes int64
	for _, f := range syncFiles {
		dst, err := resolveDestFile(g.dir(), f.Path)
		if err != nil {
			return fail(fmt.Errorf("unsafe path %q: %w", f.Path, err))
		}
		if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() && info.Size() == f.Size {
			continue
		}
		need := f.Size
		if pinfo, perr := os.Lstat(dst + ".part"); perr == nil && pinfo.Mode().IsRegular() && pinfo.Size() > 0 && pinfo.Size() < f.Size {
			need -= pinfo.Size()
		}
		remainingBytes += need
	}
	if remainingBytes > 0 && freeSpaceFn != nil {
		if avail, err := freeSpaceFn(g.dir()); err == nil {
			required := uint64(remainingBytes + diskSpaceSafetyMargin)
			if avail < required {
				return failWith(fmt.Errorf("Not enough disk space for %s (need %s, available %s)",
					g.Name, formatSyncBytes(int64(required)), formatSyncBytes(int64(avail))), true)
			}
		}
	}

	sm.mu.Lock()
	sm.statuses[g.ID] = &GameSyncStatus{
		State:      "syncing",
		FilesTotal: len(syncFiles),
		BytesTotal: totalBytes,
		SourcePeer: sourceLabel,
	}
	sm.mu.Unlock()

	var filesDone int
	var bytesDone int64

	for _, f := range syncFiles {
		if sm.isRunning(g) {
			return fail(errors.New(runningSyncMessage(g)))
		}
		dst, err := resolveDestFile(g.dir(), f.Path)
		if err != nil {
			return fail(fmt.Errorf("unsafe path %q: %w", f.Path, err))
		}

		// Skip files that already exist with matching size and SHA-256.
		if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() && info.Size() == f.Size {
			if sum, herr := sm.hashFile(dst, info, verify); herr == nil && strings.EqualFold(sum, f.SHA256) {
				filesDone++
				bytesDone += f.Size
				sm.updateProgress(g.ID, filesDone, len(syncFiles), bytesDone, totalBytes, sourceLabel)
				continue
			}
		}

		baseBytes := bytesDone
		if err := sm.downloadAndVerify(baseURL, g.ID, f, dst, func(n int64) {
			sm.updateProgress(g.ID, filesDone, len(syncFiles), baseBytes+n, totalBytes, sourceLabel)
		}); err != nil {
			return fail(fmt.Errorf("downloading %s: %w", f.Path, err))
		}

		filesDone++
		bytesDone += f.Size
		sm.updateProgress(g.ID, filesDone, len(syncFiles), bytesDone, totalBytes, sourceLabel)
	}

	if missing := g.MissingFiles(false); len(missing) > 0 {
		return fail(fmt.Errorf("sync finished but required files are still missing"))
	}

	if verify {
		sm.InvalidateGameHashes(&g)
		if _, _, err := sm.scanGameDir(g.dir()); err != nil {
			return fail(fmt.Errorf("refreshing manifest cache: %w", err))
		}
	}

	sm.mu.Lock()
	sm.active[g.ID] = false
	sm.failures[g.ID] = 0
	delete(sm.cooldown, g.ID)
	sm.syncedFP[g.ID] = fp
	sm.statuses[g.ID] = &GameSyncStatus{
		State:      "ready",
		FilesDone:  filesDone,
		FilesTotal: len(syncFiles),
		BytesDone:  bytesDone,
		BytesTotal: totalBytes,
		SourcePeer: sourceLabel,
	}
	sm.mu.Unlock()

	if sm.onUpdate != nil {
		sm.onUpdate(g.ID, true, sourceLabel)
	}
	return nil
}

func (sm *SyncManager) updateProgress(gameID string, filesDone, filesTotal int, bytesDone, bytesTotal int64, sourceLabel string) {
	sm.mu.Lock()
	st := sm.statuses[gameID]
	if st == nil {
		st = &GameSyncStatus{}
		sm.statuses[gameID] = st
	}
	st.State = "syncing"
	st.FilesDone = filesDone
	st.FilesTotal = filesTotal
	st.BytesDone = bytesDone
	st.BytesTotal = bytesTotal
	st.SourcePeer = sourceLabel
	st.Error = ""
	st.RetriesExhausted = false
	sm.mu.Unlock()
}

func (sm *SyncManager) fetchManifest(baseURL string) (ManifestResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), manifestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/games/manifest", nil)
	if err != nil {
		return ManifestResponse{}, err
	}
	resp, err := sm.httpClient.Do(req)
	if err != nil {
		return ManifestResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ManifestResponse{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out ManifestResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return ManifestResponse{}, err
	}
	return out, nil
}

func formatSyncBytes(b int64) string {
	const (
		kiB = 1024
		miB = 1024 * kiB
		giB = 1024 * miB
	)
	switch {
	case b >= giB:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(giB))
	case b >= miB:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(miB))
	case b >= kiB:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kiB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func (sm *SyncManager) downloadAndVerify(baseURL, gameID string, f GameManifestFile, dst string, onBytes func(written int64)) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".part"
	var existingSize int64
	if info, err := os.Lstat(tmp); err == nil && info.Mode().IsRegular() {
		switch {
		case info.Size() == f.Size:
			if sum, herr := sm.hashFile(tmp, info, true); herr == nil && strings.EqualFold(sum, f.SHA256) {
				return sm.finalizeDownloadedFile(tmp, dst, sum)
			}
			os.Remove(tmp)
		case info.Size() > f.Size:
			os.Remove(tmp)
		case info.Size() > 0:
			existingSize = info.Size()
		}
	}

	u := fmt.Sprintf("%s/api/games/file?game=%s&path=%s",
		strings.TrimRight(baseURL, "/"),
		url.QueryEscape(gameID),
		url.QueryEscape(f.Path))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if existingSize > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingSize))
	}
	resp, err := sm.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		os.Remove(tmp)
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var out *os.File
	h := sha256.New()
	var written int64

	switch {
	case existingSize > 0 && resp.StatusCode == http.StatusPartialContent:
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			wantPrefix := fmt.Sprintf("bytes %d-", existingSize)
			if !strings.HasPrefix(cr, wantPrefix) {
				os.Remove(tmp)
				return fmt.Errorf("unexpected Content-Range %q (want %s...)", cr, wantPrefix)
			}
		}
		existing, err := os.Open(tmp)
		if err != nil {
			return err
		}
		n, cerr := io.Copy(h, existing)
		existing.Close()
		if cerr != nil || n != existingSize {
			os.Remove(tmp)
			return fmt.Errorf("reading partial file: %w", cerr)
		}
		out, err = os.OpenFile(tmp, os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		written = existingSize
		if onBytes != nil {
			onBytes(written)
		}
	case resp.StatusCode == http.StatusOK:
		out, err = os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	// No total timeout: large files over the internet can take many minutes.
	// Instead abort only if the transfer stalls (no bytes received) for too long.
	body := newStallReader(resp.Body, stallTimeout)
	defer body.Stop()

	buf := make([]byte, 64*1024)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return werr
			}
			h.Write(buf[:n])
			written += int64(n)
			if written > f.Size {
				out.Close()
				os.Remove(tmp)
				return fmt.Errorf("file larger than manifest size (%d)", f.Size)
			}
			if onBytes != nil {
				onBytes(written)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			// Keep tmp so the next attempt resumes from written bytes.
			out.Close()
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if written < f.Size {
		// Keep tmp so the next attempt resumes from written bytes.
		return fmt.Errorf("incomplete download: got %d, want %d", written, f.Size)
	}
	if written != f.Size {
		os.Remove(tmp)
		return fmt.Errorf("size mismatch: got %d, want %d", written, f.Size)
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHash, f.SHA256) {
		os.Remove(tmp)
		return fmt.Errorf("SHA-256 mismatch for %s", f.Path)
	}
	return sm.finalizeDownloadedFile(tmp, dst, gotHash)
}

func (sm *SyncManager) finalizeDownloadedFile(tmp, dst, gotHash string) error {
	// On Windows os.Rename fails if dst already exists, so remove any stale file first.
	if err := os.Rename(tmp, dst); err != nil {
		if rmErr := os.Remove(dst); rmErr == nil {
			if err2 := os.Rename(tmp, dst); err2 == nil {
				goto done
			}
		}
		os.Remove(tmp)
		return err
	}

done:
	if info, err := os.Lstat(dst); err == nil {
		sm.mu.Lock()
		sm.hashCache[dst] = cachedHash{size: info.Size(), modTime: info.ModTime().UnixNano(), sha256: gotHash}
		sm.mu.Unlock()
	}
	return nil
}

// BuildManifest returns the manifest for every configured game on the Host.
// Clients do not serve manifests.
func (sm *SyncManager) BuildManifest() ManifestResponse {
	if !sm.isHost() {
		return ManifestResponse{}
	}
	sm.manifestMu.Lock()
	defer sm.manifestMu.Unlock()

	out := ManifestResponse{Games: make([]GameManifest, 0, len(sm.games))}
	for i := range sm.games {
		g := &sm.games[i]
		gm := GameManifest{
			ID:   g.ID,
			Name: g.Name,
			Dir:  filepath.ToSlash(normPath(g.Dir)),
		}
		if !g.Browser() && len(g.MissingFiles(false)) == 0 {
			files, total, err := sm.scanGameDir(g.dir())
			if err == nil && len(files) > 0 {
				gm.Ready = true
				gm.TotalSize = total
				gm.Files = files
			}
		}
		out.Games = append(out.Games, gm)
	}
	return out
}

func (sm *SyncManager) scanGameDir(root string) ([]GameManifestFile, int64, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, 0, err
	}
	var files []GameManifestFile
	var total int64
	// Team Fortress Classic: once Half-Life.zip has been extracted, the
	// extracted install is what gets synced, not the zip as well.
	skipTFCZip := locateTFCRoot(rootAbs) != ""
	// Quake III Arena: once quake3.zip has been extracted, sync the extracted
	// game only, not the zip as well.
	skipQuake3Zips := quake3Installed(rootAbs)
	// Halo: once Halo.zip has been extracted, sync the extracted game only,
	// not the zip as well.
	skipHaloZips := haloInstalled(rootAbs)
	// Call of Duty 4: once COD_4.zip has been extracted, sync the extracted
	// game only, not the zip as well.
	skipCOD4Zips := cod4Installed(rootAbs)

	err = filepath.WalkDir(rootAbs, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if path == rootAbs {
			return nil
		}
		name := d.Name()
		// Skip symlinks (both files and directories).
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Skip hidden files/folders, temp/partial files, and runtime/user config files.
		if strings.HasPrefix(name, ".") || isTempName(name) || (!d.IsDir() && isSkippedSyncName(name)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if isCOD4PlayersDir(path) || isCOD4SplitDir(path) {
				return filepath.SkipDir // each PC keeps its own profiles and stats
			}
			// Steam engine DLLs backed up when Xash3D was installed are local only.
			if strings.EqualFold(name, xashBackupFolder) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if isCOD4RuntimeFile(path) {
			return nil
		}
		if strings.EqualFold(name, xashEngineManifest) {
			return nil // local Xash3D install record
		}
		if skipTFCZip && strings.EqualFold(name, tfcDefaultZipName) && filepath.Dir(path) == rootAbs {
			return nil // already extracted: don't send the archive a second time
		}
		if skipQuake3Zips && isQuake3Archive(path) {
			return nil // already extracted: don't send the archive a second time
		}
		if skipHaloZips && isHaloArchive(path) {
			return nil // already extracted: don't send the archive a second time
		}
		if skipCOD4Zips && isCoD4Archive(path) {
			return nil // already extracted: don't send the archive a second time
		}
		if strings.EqualFold(name, haloClientInitFile) && haloInitManaged(path) {
			return nil // the launcher's temporary Halo init.txt, only while hosting
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(rootAbs, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if _, err := validateRelPath(relSlash); err != nil {
			return nil
		}
		sum, err := sm.hashFileCached(path, info)
		if err != nil {
			return err
		}
		files = append(files, GameManifestFile{
			Path:   relSlash,
			Size:   info.Size(),
			SHA256: sum,
		})
		total += info.Size()
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, total, nil
}

func (sm *SyncManager) hashFileCached(absPath string, info os.FileInfo) (string, error) {
	return sm.hashFile(absPath, info, false)
}

// hashFile returns the SHA-256 of absPath. Unless fresh is set, a cached value
// is reused when the file's size and modification time are unchanged.
func (sm *SyncManager) hashFile(absPath string, info os.FileInfo, fresh bool) (string, error) {
	mtime := info.ModTime().UnixNano()
	if !fresh {
		sm.mu.Lock()
		if c, ok := sm.hashCache[absPath]; ok && c.size == info.Size() && c.modTime == mtime {
			sm.mu.Unlock()
			return c.sha256, nil
		}
		sm.mu.Unlock()
	}

	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))

	sm.mu.Lock()
	sm.hashCache[absPath] = cachedHash{size: info.Size(), modTime: mtime, sha256: sum}
	sm.mu.Unlock()
	return sum, nil
}

// ResolveGameFile validates gameID and relPath and returns the safe absolute file path (Host only).
func (sm *SyncManager) ResolveGameFile(gameID, relPath string) (string, os.FileInfo, error) {
	if !sm.isHost() {
		return "", nil, os.ErrNotExist
	}
	g := sm.gameByID(gameID)
	if g == nil || g.Browser() {
		return "", nil, os.ErrNotExist
	}
	return resolveGameFile(g.dir(), relPath)
}

func isTempName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".part") || strings.HasSuffix(lower, ".tmp")
}

// isSkippedSyncName reports whether a file name is a runtime, user-settings,
// log, or placeholder file that should never be synced between host and clients.
func isSkippedSyncName(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".ini") ||
		strings.HasSuffix(lower, ".cfg") ||
		strings.HasSuffix(lower, ".log") ||
		strings.HasPrefix(lower, "q3config") ||
		(strings.HasPrefix(lower, "put_") && strings.HasSuffix(lower, "_here.txt")) ||
		// Halo init files the launcher writes on the host for each match.
		lower == haloInitFile || lower == haloHostInitFile || lower == haloClientInitBackup {
		return true
	}
	return false
}

func isSkippedSyncPath(rel string) bool {
	if rel == "" {
		return false
	}
	idx := strings.LastIndexAny(rel, "/\\")
	base := rel
	if idx >= 0 {
		base = rel[idx+1:]
	}
	return isSkippedSyncName(base)
}

// validateRelPath enforces a strict forward-slash relative path without traversal,
// backslashes, drive prefixes, hidden files, temp files, or skipped runtime files.
func validateRelPath(rel string) (string, error) {
	if rel == "" {
		return "", errors.New("empty path")
	}
	if strings.ContainsRune(rel, 0) || strings.ContainsRune(rel, '\\') {
		return "", errors.New("invalid path separator")
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", errors.New("absolute path not allowed")
	}
	parts := strings.Split(rel, "/")
	for i, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("path traversal not allowed")
		}
		if i == 0 && len(seg) >= 2 && seg[1] == ':' {
			return "", errors.New("drive prefix not allowed")
		}
		if strings.HasPrefix(seg, ".") || isTempName(seg) {
			return "", errors.New("hidden or temp file not allowed")
		}
	}
	if isSkippedSyncName(parts[len(parts)-1]) {
		return "", errors.New("runtime or config file not synced")
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", errors.New("path escapes root")
	}
	return cleaned, nil
}

// resolveGameFile resolves an existing regular file strictly inside gameDir, rejecting symlinks.
func resolveGameFile(gameDir, relPath string) (string, os.FileInfo, error) {
	cleanRel, err := validateRelPath(relPath)
	if err != nil {
		return "", nil, err
	}
	rootAbs, err := filepath.Abs(gameDir)
	if err != nil {
		return "", nil, err
	}
	if evalRoot, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = evalRoot
	}
	cur := rootAbs
	var lastInfo os.FileInfo
	for _, seg := range strings.Split(cleanRel, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", nil, errors.New("symlinks not allowed")
		}
		lastInfo = info
	}
	if !isWithinRoot(rootAbs, cur) {
		return "", nil, errors.New("path escapes game directory")
	}
	if lastInfo == nil || !lastInfo.Mode().IsRegular() {
		return "", nil, errors.New("not a regular file")
	}
	return cur, lastInfo, nil
}

// resolveDestFile resolves a destination file path strictly inside gameDir for writing,
// rejecting symlinks on any existing path component.
func resolveDestFile(gameDir, relPath string) (string, error) {
	cleanRel, err := validateRelPath(relPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(gameDir)
	if err != nil {
		return "", err
	}
	if evalRoot, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = evalRoot
	}
	cur := rootAbs
	for _, seg := range strings.Split(cleanRel, "/") {
		cur = filepath.Join(cur, seg)
		if info, err := os.Lstat(cur); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", errors.New("symlinks not allowed")
			}
		}
	}
	if !isWithinRoot(rootAbs, cur) {
		return "", errors.New("path escapes game directory")
	}
	return cur, nil
}

func isWithinRoot(rootAbs, targetAbs string) bool {
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}
