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
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// ManifestResponse is returned by GET /api/games/manifest.
type ManifestResponse struct {
	Games []GameManifest `json:"games"`
}

// GameSyncStatus tracks local readiness and live LAN sync progress for one game.
type GameSyncStatus struct {
	State      string `json:"state"` // "ready" | "syncing" | "missing" | "error"
	FilesDone  int    `json:"filesDone"`
	FilesTotal int    `json:"filesTotal"`
	BytesDone  int64  `json:"bytesDone"`
	BytesTotal int64  `json:"bytesTotal"`
	SourcePeer string `json:"sourcePeer,omitempty"`
	Error      string `json:"error,omitempty"`
}

type cachedHash struct {
	size    int64
	modTime int64
	sha256  string
}

// SyncManager serves game manifests/files and automatically pulls missing
// game files from ready LAN peers over HTTP with SHA-256 verification.
type SyncManager struct {
	games      []Game
	httpClient *http.Client
	onUpdate   func(gameID string, finishedReady bool, sourcePeer string)

	mu         sync.Mutex
	statuses   map[string]*GameSyncStatus
	active     map[string]bool
	cooldown   map[string]time.Time
	hashCache  map[string]cachedHash
	notifyCh   chan struct{}
	stopCh     chan struct{}
	stopOnce   sync.Once
	manifestMu sync.Mutex
}

func NewSyncManager(games []Game, onUpdate func(gameID string, finishedReady bool, sourcePeer string)) *SyncManager {
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
	return &SyncManager{
		games:      games,
		httpClient: &http.Client{Transport: tr},
		onUpdate:   onUpdate,
		statuses:   map[string]*GameSyncStatus{},
		active:     map[string]bool{},
		cooldown:   map[string]time.Time{},
		hashCache:  map[string]cachedHash{},
		notifyCh:   make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
	}
}

// SetGameDir changes the folder a game runs from. It refuses while that game
// is syncing. The game list is shared with the App's config, so the change
// shows there too.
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

// Start launches the background loop that automatically syncs missing games
// whenever a LAN peer advertises them as ready.
func (sm *SyncManager) Start(peersFn func() []Peer) {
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

// HasReadyPeer reports whether any peer currently advertises gameID as ready and reachable.
func HasReadyPeer(peers []Peer, gameID string) bool {
	return findReadyPeer(peers, gameID) != nil
}

func findReadyPeer(peers []Peer, gameID string) *Peer {
	for i := range peers {
		p := &peers[i]
		// Game files only sync between launchers on the same network. Players
		// who joined over the internet use their own copy of the game.
		if p.WebPort > 0 && p.IP != "" && p.HasReadyGame(gameID) && isLocalAddr(net.ParseIP(p.IP)) {
			return p
		}
	}
	return nil
}

func (sm *SyncManager) autoSync(peers []Peer) {
	now := time.Now()
	for i := range sm.games {
		g := sm.games[i]
		if len(g.MissingFiles(false)) == 0 {
			continue
		}
		sm.mu.Lock()
		busy := sm.active[g.ID]
		cooling := now.Before(sm.cooldown[g.ID])
		sm.mu.Unlock()
		if busy || cooling {
			continue
		}
		peer := findReadyPeer(peers, g.ID)
		if peer == nil {
			continue
		}
		sm.startSyncGame(g, *peer, false)
	}
}

// TriggerSync manually starts (or retries) syncing a specific game, or all games if gameID == "".
// Unlike background auto-sync, a manual sync is a verify/repair pass: if the game
// is already marked ready, every local file is still re-hashed (bypassing the
// mtime/size hash cache) and compared with the peer's manifest SHA-256, and any
// mismatching file, including same-size corruption, is re-downloaded and
// atomically replaced.
func (sm *SyncManager) TriggerSync(gameID string, peers []Peer) (int, error) {
	if gameID != "" {
		g := sm.gameByID(gameID)
		if g == nil {
			return 0, errors.New("Unknown game.")
		}
		ready := len(g.MissingFiles(false)) == 0
		sm.mu.Lock()
		busy := sm.active[g.ID]
		delete(sm.cooldown, g.ID)
		sm.mu.Unlock()
		if busy {
			return 0, nil
		}
		peer := findReadyPeer(peers, g.ID)
		if peer == nil {
			if ready {
				return 0, fmt.Errorf("No other launcher on the LAN has %s ready to verify against.", g.Name)
			}
			return 0, fmt.Errorf("No launcher on the LAN has %s ready to sync.", g.Name)
		}
		sm.startSyncGame(*g, *peer, true)
		return 1, nil
	}

	started := 0
	for i := range sm.games {
		g := sm.games[i]
		sm.mu.Lock()
		busy := sm.active[g.ID]
		delete(sm.cooldown, g.ID)
		sm.mu.Unlock()
		if busy {
			continue
		}
		peer := findReadyPeer(peers, g.ID)
		if peer == nil {
			continue
		}
		sm.startSyncGame(g, *peer, true)
		started++
	}
	if started == 0 {
		return 0, errors.New("No games are currently available to sync or verify from LAN peers.")
	}
	return started, nil
}

func (sm *SyncManager) startSyncGame(g Game, peer Peer, verify bool) {
	sm.mu.Lock()
	if sm.active[g.ID] {
		sm.mu.Unlock()
		return
	}
	label := peer.Name
	if label == "" {
		label = peer.IP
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

	baseURL := fmt.Sprintf("http://%s", net.JoinHostPort(peer.IP, fmt.Sprint(peer.WebPort)))
	go func() {
		_ = sm.syncGameFromURLAlreadyActive(g, baseURL, label, verify)
	}()
}

// SyncGameFromURL synchronously downloads and verifies all files for g from baseURL.
func (sm *SyncManager) SyncGameFromURL(g Game, baseURL, sourceLabel string) error {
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

func (sm *SyncManager) syncGameFromURLAlreadyActive(g Game, baseURL, sourceLabel string, verify bool) error {
	fail := func(err error) error {
		sm.mu.Lock()
		sm.active[g.ID] = false
		sm.cooldown[g.ID] = time.Now().Add(30 * time.Second)
		st := sm.statuses[g.ID]
		if st == nil {
			st = &GameSyncStatus{}
			sm.statuses[g.ID] = st
		}
		st.State = "error"
		st.SourcePeer = sourceLabel
		st.Error = err.Error()
		sm.mu.Unlock()
		if sm.onUpdate != nil {
			sm.onUpdate(g.ID, false, sourceLabel)
		}
		return err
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
	var totalBytes int64
	for _, f := range gm.Files {
		if _, err := validateRelPath(f.Path); err != nil {
			return fail(fmt.Errorf("invalid file path %q in manifest: %w", f.Path, err))
		}
		if f.Size < 0 {
			return fail(fmt.Errorf("invalid file size for %q", f.Path))
		}
		totalBytes += f.Size
	}

	sm.mu.Lock()
	sm.statuses[g.ID] = &GameSyncStatus{
		State:      "syncing",
		FilesTotal: len(gm.Files),
		BytesTotal: totalBytes,
		SourcePeer: sourceLabel,
	}
	sm.mu.Unlock()

	var filesDone int
	var bytesDone int64

	for _, f := range gm.Files {
		dst, err := resolveDestFile(g.dir(), f.Path)
		if err != nil {
			return fail(fmt.Errorf("unsafe path %q: %w", f.Path, err))
		}

		// Skip files that already exist with matching size and SHA-256.
		if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() && info.Size() == f.Size {
			if sum, herr := sm.hashFile(dst, info, verify); herr == nil && strings.EqualFold(sum, f.SHA256) {
				filesDone++
				bytesDone += f.Size
				sm.updateProgress(g.ID, filesDone, len(gm.Files), bytesDone, totalBytes, sourceLabel)
				continue
			}
		}

		baseBytes := bytesDone
		if err := sm.downloadAndVerify(baseURL, g.ID, f, dst, func(n int64) {
			sm.updateProgress(g.ID, filesDone, len(gm.Files), baseBytes+n, totalBytes, sourceLabel)
		}); err != nil {
			return fail(fmt.Errorf("downloading %s: %w", f.Path, err))
		}

		filesDone++
		bytesDone += f.Size
		sm.updateProgress(g.ID, filesDone, len(gm.Files), bytesDone, totalBytes, sourceLabel)
	}

	if missing := g.MissingFiles(false); len(missing) > 0 {
		return fail(fmt.Errorf("sync finished but required files are still missing"))
	}

	if verify {
		// Rebuild the manifest cache from disk so peers see the repaired files.
		sm.InvalidateGameHashes(&g)
		if _, _, err := sm.scanGameDir(g.dir()); err != nil {
			return fail(fmt.Errorf("refreshing manifest cache: %w", err))
		}
	}

	sm.mu.Lock()
	sm.active[g.ID] = false
	delete(sm.cooldown, g.ID)
	sm.statuses[g.ID] = &GameSyncStatus{
		State:      "ready",
		FilesDone:  filesDone,
		FilesTotal: len(gm.Files),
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
	sm.mu.Unlock()
}

func (sm *SyncManager) fetchManifest(baseURL string) (ManifestResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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

func (sm *SyncManager) downloadAndVerify(baseURL, gameID string, f GameManifestFile, dst string, onBytes func(written int64)) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	u := fmt.Sprintf("%s/api/games/file?game=%s&path=%s",
		strings.TrimRight(baseURL, "/"),
		url.QueryEscape(gameID),
		url.QueryEscape(f.Path))
	resp, err := sm.httpClient.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	tmp := dst + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	var written int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				os.Remove(tmp)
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
			out.Close()
			os.Remove(tmp)
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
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

// BuildManifest returns the manifest for every configured game, hashing files
// for games that are ready locally (using the mtime/size hash cache).
func (sm *SyncManager) BuildManifest() ManifestResponse {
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
		if len(g.MissingFiles(false)) == 0 {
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
		// Skip hidden files/folders and temp/partial files.
		if strings.HasPrefix(name, ".") || isTempName(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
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

// ResolveGameFile validates gameID and relPath and returns the safe absolute file path.
func (sm *SyncManager) ResolveGameFile(gameID, relPath string) (string, os.FileInfo, error) {
	g := sm.gameByID(gameID)
	if g == nil {
		return "", nil, os.ErrNotExist
	}
	return resolveGameFile(g.dir(), relPath)
}

func isTempName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".part") || strings.HasSuffix(lower, ".tmp")
}

// validateRelPath enforces a strict forward-slash relative path without traversal,
// backslashes, drive prefixes, hidden files, or temp files.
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
