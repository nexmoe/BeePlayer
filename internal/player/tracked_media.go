package player

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/hls"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

const (
	trackedPlaylistHook   = "beeplayer:tracked-playlist"
	trackedResolveTimeout = 45 * time.Second
)

type TrackedSubtitle struct {
	URL, Title, Language string
	Default              bool
}

// TrackedMedia associates a transient playback URL with an application-owned
// progress sink and optional scraped library metadata. Callbacks run on the
// player event path and must return promptly.
type TrackedMedia struct {
	Routes      *SourceRoutes
	routePaused *bool // a source change continues the current playback state, ignoring pause-on-open
	URL         string
	// MediaKey is the stable identity for this media across route switches,
	// signed URL refreshes, loopback proxy restarts, and offline copies.
	MediaKey string
	// FileVersion identifies a gateway-backed file independently of its session URL.
	FileVersion string
	PlaylistKey string
	// HistoryURL is the stable source location to reopen after this stream expires.
	HistoryURL         string
	HistoryName        string
	HistorySource      string
	HistoryAliases     []string
	Title              string
	SubtitleTitleAlias string
	ReleaseYear        int
	Subtitle           string
	ArtworkKey         string
	SeriesID           string
	EpisodeID          string
	ScopeKey           string
	Loopback           bool
	DirectStream       bool
	SourcePinned       bool
	HLS                bool
	PreserveReferer    bool
	AdFilter           *hls.AdFilter
	ExpiresAt          int64
	preparedHLS        *hls.Session
	AllowsStreamURL    func(string) bool
	Live               bool
	HTTPHeaders        http.Header
	OfflineCopy        bool
	Resume             float64
	Subtitles          []TrackedSubtitle
	Segments           []model.MediaSegment
	// LoadSegments runs once in the background after the file has loaded.
	LoadSegments func() []model.MediaSegment
	Progress     func(TrackedProgress)
	Release      func()
}

// TrackedPlaylistItem describes one entry in a scraped or library playlist.
// Remote items resolve lazily in mpv's on_load hook so large series never open
// network streams ahead of time while still supporting next/prev/random jumps.
type TrackedPlaylistItem struct {
	PlaylistKey  string
	Title        string
	Subtitle     string
	ArtworkKey   string
	SeriesID     string
	EpisodeID    string
	ScopeKey     string
	Duration     float64
	Progress     float64
	Watched      bool
	IsNetwork    bool
	SourcePinned func() bool
	Resolve      func(ctx context.Context) (TrackedMedia, error)
}

type TrackedProgress struct {
	Position, Duration     float64
	Paused, Watched, Final bool
	Live                   bool
	Started                bool // First checkpoint for the loaded file.
	RecordedAt             time.Time
}

func (m *TrackedMedia) Close() {
	if m.Release != nil {
		m.Release()
	}
}

func (m *TrackedMedia) stableMediaKey() string {
	if m == nil {
		return ""
	}
	if m.MediaKey != "" {
		return m.MediaKey
	}
	if m.HistoryURL != "" {
		return m.HistoryURL
	}
	return ""
}

type trackedPlaylistState struct {
	mu          sync.Mutex
	items       map[string]TrackedPlaylistItem
	preResolved map[string]*TrackedMedia
	retryID     int64
	cancelLoad  context.CancelFunc
	closed      bool
}

type playbackRetryContextKey struct{}

// IsPlaybackRetry reports whether the resolver is running for the player's Retry button.
func IsPlaybackRetry(ctx context.Context) bool {
	return ctx.Value(playbackRetryContextKey{}) == true
}

func (c *Core) setPendingMedia(media *TrackedMedia) {
	c.pendingMediaMu.Lock()
	old := c.pendingMedia
	c.pendingMedia = media
	c.pendingMediaMu.Unlock()
	if old != nil && old != media {
		old.Close()
	}
}

func (c *Core) takePendingMedia(identity string) *TrackedMedia {
	c.pendingMediaMu.Lock()
	defer c.pendingMediaMu.Unlock()
	if c.pendingMedia != nil && (mediaIdentity(c.pendingMedia.URL) == identity ||
		(c.pendingMedia.PlaylistKey != "" && mediaIdentity(c.pendingMedia.PlaylistKey) == identity)) {
		tracked := c.pendingMedia
		c.pendingMedia = nil
		return tracked
	}
	return nil
}

func (c *Core) bindTrackedPlaylist() {
	if c.MPV == nil {
		return
	}
	if id := c.MPV.AddHook(trackedPlaylistHook, "on_load", 0, func(done func()) {
		defer done()
		media := c.resolveTrackedPlaylistOnLoad()
		// The resolved path can differ from a library playlist key.
		path, _ := c.MPV.GetString("stream-open-filename")
		if path != "" && localPath(path) != "" {
			c.applyShortBuffer()
		} else {
			c.beginQuickStart(path)
			c.prepareHLS(path)
			if media != nil && media.DirectStream {
				// The app's HLS gateway handles its own headers. Do not send
				// them to loopback or to a rejected manifest.
				if target, err := c.MPV.GetString("stream-open-filename"); err == nil && target == media.URL {
					c.applyPlaylistStreamOptions(media)
				}
			}
		}
	}); id == 0 {
		logger.Logf(logger.General, logger.LevelWarning, "register tracked playlist on_load hook failed")
	}
	c.MPV.AddHook(trackedPlaylistHook, "on_unload", 0, func(done func()) {
		defer done()
		c.quickStart.Store(false)
		c.hls.close(false)
	})
}

func (c *Core) closeTrackedPlaylist() {
	c.hls.close(true)
	if c.MPV != nil {
		c.MPV.RemoveHooks(trackedPlaylistHook)
	}
	c.trackedPlaylist.mu.Lock()
	c.trackedPlaylist.closed = true
	cancel := c.trackedPlaylist.cancelLoad
	c.trackedPlaylist.cancelLoad = nil
	pre := c.trackedPlaylist.preResolved
	c.trackedPlaylist.preResolved = nil
	c.trackedPlaylist.items = nil
	c.trackedPlaylist.retryID = 0
	c.trackedPlaylist.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, media := range pre {
		if media != nil {
			media.Close()
		}
	}
}

func (c *Core) clearTrackedPlaylist() {
	c.cancelEpisodePreload()
	c.trackedPlaylist.mu.Lock()
	cancel := c.trackedPlaylist.cancelLoad
	c.trackedPlaylist.cancelLoad = nil
	pre := c.trackedPlaylist.preResolved
	c.trackedPlaylist.preResolved = nil
	c.trackedPlaylist.items = nil
	c.trackedPlaylist.retryID = 0
	c.trackedPlaylist.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, media := range pre {
		if media != nil {
			media.Close()
		}
	}
}

func (c *Core) trackedItemForKey(location string) (TrackedPlaylistItem, bool) {
	if location == "" {
		return TrackedPlaylistItem{}, false
	}
	id := mediaIdentity(location)
	c.trackedPlaylist.mu.Lock()
	defer c.trackedPlaylist.mu.Unlock()
	item, ok := c.trackedPlaylist.items[id]
	return item, ok
}

func (c *Core) trackedTitle(location string) string {
	if item, ok := c.trackedItemForKey(location); ok && strings.TrimSpace(item.Title) != "" {
		return item.Title
	}
	return ""
}

func (c *Core) hasTrackedPlaylist() bool {
	c.trackedPlaylist.mu.Lock()
	has := len(c.trackedPlaylist.items) > 0 && !c.trackedPlaylist.closed
	c.trackedPlaylist.mu.Unlock()
	return has
}

func stripWorkingDir(p, wd string) string {
	if p == "" || wd == "" || !strings.HasPrefix(p, wd) {
		return ""
	}
	rest := p[len(wd):]
	if rest != "" && (rest[0] == '/' || rest[0] == '\\') {
		return rest[1:]
	}
	if strings.HasSuffix(wd, "/") || strings.HasSuffix(wd, "\\") {
		return rest
	}
	return ""
}

func (c *Core) matchTrackedKey(candidate, wd string) string {
	if candidate == "" {
		return ""
	}
	if _, ok := c.trackedItemForKey(candidate); ok {
		return candidate
	}
	if rel := stripWorkingDir(candidate, wd); rel != "" {
		if _, ok := c.trackedItemForKey(rel); ok {
			return rel
		}
	}
	return ""
}

func (c *Core) currentPlaylistEntryFilename() string {
	if c.MPV == nil {
		return ""
	}
	if node, err := c.MPV.GetNode("playlist"); err == nil {
		if items, err := mpv.DecodePlaylist(node); err == nil {
			for _, it := range items {
				if it.IsPlaying && it.Filename != "" {
					return it.Filename
				}
			}
			for _, it := range items {
				if it.IsCurrent && it.Filename != "" {
					return it.Filename
				}
			}
		}
	}
	if pos, err := c.MPV.GetInt("playlist-pos"); err == nil && pos >= 0 {
		if name, err := c.MPV.GetString("playlist/" + stringInt(int(pos)) + "/filename"); err == nil && name != "" {
			return name
		}
	}
	return ""
}

// currentTrackedPlaylistKey resolves the tracked playlist key for the file mpv
// is currently loading or playing without racing concurrent playlist-move calls.
// mpv resolves scheme-only keys like "beeplayer-file:..." against working-directory
// when populating path/stream-open-filename, so strip working-directory before
// falling back to an atomic playlist snapshot.
func (c *Core) currentTrackedPlaylistKey() string {
	if c.MPV == nil || !c.hasTrackedPlaylist() {
		return ""
	}
	wd, _ := c.MPV.GetString("working-directory")
	if p, err := c.MPV.GetString("path"); err == nil {
		if key := c.matchTrackedKey(p, wd); key != "" {
			return key
		}
	}
	if s, err := c.MPV.GetString("stream-open-filename"); err == nil {
		if key := c.matchTrackedKey(s, wd); key != "" {
			return key
		}
	}
	if entry := c.currentPlaylistEntryFilename(); entry != "" {
		if key := c.matchTrackedKey(entry, wd); key != "" {
			return key
		}
	}
	return ""
}

func (c *Core) resolveTrackedPlaylistOnLoad() *TrackedMedia {
	path := c.currentTrackedPlaylistKey()
	if path == "" {
		return nil
	}
	id := mediaIdentity(path)

	c.trackedPlaylist.mu.Lock()
	if c.trackedPlaylist.closed {
		c.trackedPlaylist.mu.Unlock()
		return nil
	}
	item, ok := c.trackedPlaylist.items[id]
	if !ok {
		c.trackedPlaylist.mu.Unlock()
		return nil
	}
	retryID := c.trackedPlaylist.retryID
	c.trackedPlaylist.retryID = 0
	var pre *TrackedMedia
	if c.trackedPlaylist.preResolved != nil {
		pre = c.trackedPlaylist.preResolved[id]
		delete(c.trackedPlaylist.preResolved, id)
	}
	if prevCancel := c.trackedPlaylist.cancelLoad; prevCancel != nil {
		prevCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), trackedResolveTimeout)
	c.trackedPlaylist.cancelLoad = cancel
	c.trackedPlaylist.mu.Unlock()
	defer func() {
		cancel()
		c.trackedPlaylist.mu.Lock()
		c.trackedPlaylist.cancelLoad = nil
		c.trackedPlaylist.mu.Unlock()
	}()

	retrying := false
	if retryID != 0 {
		if pos, err := c.MPV.GetInt("playlist-pos"); err == nil && pos >= 0 {
			entryID, _ := c.MPV.GetInt("playlist/" + stringInt(int(pos)) + "/id")
			retrying = entryID == retryID
		}
	}
	if retrying {
		ctx = context.WithValue(ctx, playbackRetryContextKey{}, true)
		if pre != nil {
			pre.Close()
			pre = nil
		}
	}
	if pre == nil && !retrying {
		pre = c.takeEpisodePreload(id)
	} else {
		c.cancelEpisodePreload()
	}
	var media TrackedMedia
	if pre != nil {
		media = *pre
	} else {
		if item.Resolve == nil {
			return nil
		}
		resolved, err := item.Resolve(ctx)
		if err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "resolve playlist episode %q: %v", item.Title, err)
			return nil
		}
		media = resolved
	}
	if ctx.Err() != nil {
		media.Close()
		return nil
	}
	mergeTrackedItemMetadata(&media, item)

	if media.Loopback {
		_ = c.MPV.SetString("file-local-options/http-proxy", "")
		_ = c.MPV.SetString("file-local-options/ytdl", "no")
	}
	if media.URL != "" && media.URL != path {
		if err := c.MPV.SetString("stream-open-filename", media.URL); err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "redirect playlist episode %q: %v", item.Title, err)
			media.Close()
			return nil
		}
	}
	if media.routePaused != nil && media.Routes != nil && media.Routes.onSelected != nil {
		media.Routes.onSelected()
		c.cancelEpisodePreload()
	}

	c.setPendingMedia(&media)
	return &media
}

// A tracked playlist is loaded by its stable key. The direct target and
// request headers are available only inside on_load, including after a jump.
// File-local settings expire on unload and cannot follow us to another site.
func (c *Core) applyPlaylistStreamOptions(media *TrackedMedia) {
	set := func(name, value string) { _ = c.MPV.SetString("file-local-options/"+name, value) }
	set("ytdl", "no")
	set("network-timeout", "15")
	if media.Live {
		set("resume-playback", "no")
	}
	fields := trackedHeaderFields(media.HTTPHeaders, set)
	if len(fields) != 0 {
		list := make([]any, len(fields))
		for i, field := range fields {
			list[i] = field
		}
		_ = c.MPV.SetNode("file-local-options/http-header-fields", list)
	}
}

func mergeTrackedItemMetadata(media *TrackedMedia, item TrackedPlaylistItem) {
	if media.PlaylistKey == "" {
		media.PlaylistKey = item.PlaylistKey
	}
	if media.Title == "" {
		media.Title = item.Title
	}
	if media.Subtitle == "" {
		media.Subtitle = item.Subtitle
	}
	if media.ArtworkKey == "" {
		media.ArtworkKey = item.ArtworkKey
	}
	if media.SeriesID == "" {
		media.SeriesID = item.SeriesID
	}
	if media.EpisodeID == "" {
		media.EpisodeID = item.EpisodeID
	}
	if media.ScopeKey == "" {
		media.ScopeKey = item.ScopeKey
	}
}

// OpenTrackedMedia transfers ownership of the media only on success.
func (c *Core) OpenTrackedMedia(media TrackedMedia) error {
	if err := c.Start(); err != nil {
		return err
	}
	c.clearTrackedPlaylist()
	if c.openURLs([]string{media.URL}, &media) != 1 {
		return errors.New("could not open library media")
	}
	return nil
}

// OpenTrackedPlaylist opens a curated series/library playlist starting at startIndex.
// Ownership of initial transfers to Core only on success.
func (c *Core) OpenTrackedPlaylist(items []TrackedPlaylistItem, startIndex int, initial TrackedMedia) error {
	if len(items) == 0 || startIndex < 0 || startIndex >= len(items) {
		return errors.New("invalid tracked playlist")
	}
	if err := c.Start(); err != nil {
		return err
	}
	_ = c.AttachRender()

	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()

	c.cancelEpisodePreload()
	startItem := items[startIndex]
	if startItem.PlaylistKey == "" {
		return errors.New("empty playlist key")
	}
	mergeTrackedItemMetadata(&initial, startItem)

	itemMap := make(map[string]TrackedPlaylistItem, len(items))
	manual := make(map[string]bool, len(items))
	for _, it := range items {
		if it.PlaylistKey == "" {
			continue
		}
		id := mediaIdentity(it.PlaylistKey)
		itemMap[id] = it
		manual[id] = true
	}

	// Install the new tracked playlist and pre-resolved initial episode before loadfile
	// so mpv's on_load hook can consume initial without a redundant resolve.
	c.trackedPlaylist.mu.Lock()
	if c.trackedPlaylist.closed {
		c.trackedPlaylist.mu.Unlock()
		return errors.New("player is shutting down")
	}
	oldCancel := c.trackedPlaylist.cancelLoad
	oldPre := c.trackedPlaylist.preResolved
	initialCopy := initial
	c.trackedPlaylist.cancelLoad = nil
	c.trackedPlaylist.retryID = 0
	c.trackedPlaylist.items = itemMap
	c.trackedPlaylist.preResolved = map[string]*TrackedMedia{
		mediaIdentity(startItem.PlaylistKey): &initialCopy,
	}
	c.trackedPlaylist.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	for _, old := range oldPre {
		if old != nil {
			old.Close()
		}
	}

	c.seedTrackedPlaylistMeta(items)
	c.saveResumePosition()
	previousManual, previousAutoAdd := c.behavior.manual, c.behavior.autoAddPath
	c.behavior.manual = manual
	c.behavior.autoAddPath = ""

	previous := c.Info.published()
	c.cancelWorkers(false)
	c.Info.SetThumbnails(nil, 0)
	c.Info.updateScalars(true, func(s *Snapshot) {
		s.CurrentURL = initial.URL
		s.MediaKey = initial.stableMediaKey()
		s.SeriesID, s.EpisodeID = initial.SeriesID, initial.EpisodeID
		s.State = model.StateLoading
		s.PlaybackFailure = nil
		s.ActiveSegment = nil
		s.resetNetworkStats()
		s.IsNetworkResource = localPath(initial.URL) == ""
		s.setPlaybackTitle(initial.URL, &initial)
		s.MediaTitle = ""
	})

	startCmd := []string{"loadfile", startItem.PlaylistKey, "replace"}
	if initial.Loopback {
		startCmd = append(startCmd, "-1", "http-proxy=,ytdl=no")
	}
	if err := c.MPV.Command(startCmd...); err != nil {
		c.trackedPlaylist.mu.Lock()
		delete(c.trackedPlaylist.preResolved, mediaIdentity(startItem.PlaylistKey))
		c.trackedPlaylist.items = nil
		c.trackedPlaylist.mu.Unlock()
		c.behavior.manual, c.behavior.autoAddPath = previousManual, previousAutoAdd
		if previous.State == model.StateIdle {
			c.Info.SetState(model.StateStopping)
			c.Info.SetState(model.StateIdle)
		} else {
			c.Info.SetState(previous.State)
		}
		c.Info.updateScalars(true, func(s *Snapshot) {
			s.CurrentURL = previous.CurrentURL
			s.MediaKey = previous.MediaKey
			s.SeriesID, s.EpisodeID = previous.SeriesID, previous.EpisodeID
			s.PlaybackFailure = previous.PlaybackFailure
			s.Title, s.catalogTitle, s.catalogShow = previous.Title, previous.catalogTitle, previous.catalogShow
			s.MediaTitle = previous.MediaTitle
			s.IsNetworkResource = previous.IsNetworkResource
			s.ActiveSegment = previous.ActiveSegment
		})
		return err
	}

	// Load the selected entry first. Starting from a whole playlist would
	// briefly request episode 1 even when resuming a later episode.
	count := 1 + c.addTrackedEntries(items[startIndex+1:], 0)
	c.addTrackedEntries(items[:startIndex], count)

	c.behavior.shuffleMu.Lock()
	c.behavior.shuffleCount = 0
	c.Info.updateScalars(true, func(s *Snapshot) { s.Shuffle = false })
	c.behavior.shuffleMu.Unlock()
	return nil
}

// AppendTrackedPlaylist adds lazily resolved items to the current queue.
// The returned count lets a caller report a partially completed append.
func (c *Core) AppendTrackedPlaylist(items []TrackedPlaylistItem) (int, error) {
	if err := c.requireMPV(); err != nil {
		return 0, err
	}
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	added := 0
	for _, item := range items {
		key := mediaIdentity(item.PlaylistKey)
		c.trackedPlaylist.mu.Lock()
		if c.trackedPlaylist.closed {
			c.trackedPlaylist.mu.Unlock()
			return added, errors.New("player is shutting down")
		}
		if c.trackedPlaylist.items == nil {
			c.trackedPlaylist.items = make(map[string]TrackedPlaylistItem)
		}
		old, existed := c.trackedPlaylist.items[key]
		c.trackedPlaylist.items[key] = item
		c.trackedPlaylist.mu.Unlock()
		if err := c.MPV.Command("loadfile", item.PlaylistKey, "append"); err != nil {
			c.trackedPlaylist.mu.Lock()
			if existed {
				c.trackedPlaylist.items[key] = old
			} else {
				delete(c.trackedPlaylist.items, key)
			}
			c.trackedPlaylist.mu.Unlock()
			return added, err
		}
		if c.behavior.manual == nil {
			c.behavior.manual = make(map[string]bool)
		}
		c.behavior.manual[key] = true
		c.seedTrackedPlaylistMeta([]TrackedPlaylistItem{item})
		added++
	}
	return added, nil
}

// Add entries to the end (prependBefore == 0) or before the existing queue.
// Internal keys are single opaque URIs. Batching them avoids thousands of
// synchronous loadfile/playlist-move calls on the UI thread for long shows.
func (c *Core) addTrackedEntries(items []TrackedPlaylistItem, prependBefore int) int {
	if len(items) > 1 {
		if list := trackedEntryList(items); list != "" {
			args := []string{"loadlist", list, "append"}
			if prependBefore != 0 {
				args = []string{"loadlist", list, "insert-at", "0"}
			}
			if c.MPV.Command(args...) == nil {
				return len(items)
			}
		}
	}
	// Mixed/local playlists and older mpv versions retain the per-file path.
	added := 0
	for _, item := range items {
		if item.PlaylistKey == "" || c.MPV.Command("loadfile", item.PlaylistKey, "append") != nil {
			continue
		}
		if prependBefore != 0 && c.MPV.PlaylistMove(prependBefore+added, added) != nil {
			break
		}
		added++
	}
	return added
}

func trackedEntryList(items []TrackedPlaylistItem) string {
	var list strings.Builder
	list.WriteString("memory://#EXTM3U\n")
	for _, item := range items {
		key := item.PlaylistKey
		if !strings.HasPrefix(key, "beeplayer-file:") && !strings.HasPrefix(key, "beeplayer-vfs:?") {
			return ""
		}
		// Never interpret a local path, directive or second line as a URI.
		for i := range len(key) {
			if key[i] <= ' ' || key[i] >= 0x7f {
				return ""
			}
		}
		list.WriteString(key)
		list.WriteByte('\n')
	}
	return list.String()
}

func (c *Core) seedTrackedPlaylistMeta(items []TrackedPlaylistItem) {
	c.playlistMeta.mu.Lock()
	if c.playlistMeta.explicitTitles == nil {
		c.playlistMeta.explicitTitles = make(map[string]string)
	}
	if c.playlistMeta.progress == nil {
		c.playlistMeta.progress = make(map[string]playlistProgressRecord)
	}
	for _, it := range items {
		if it.PlaylistKey == "" {
			continue
		}
		id := mediaIdentity(it.PlaylistKey)
		if strings.TrimSpace(it.Title) != "" {
			c.playlistMeta.explicitTitles[id] = it.Title
		}
		if it.Progress > 0 || it.Watched || it.Duration > 0 {
			c.playlistMeta.progress[id] = playlistProgressRecord{
				progress: it.Progress,
				duration: it.Duration,
				watched:  it.Watched,
			}
		}
	}
	c.playlistMeta.mu.Unlock()
}

func (c *Core) attachTrackedMedia(media *TrackedMedia, generation uint64) {
	if media.Resume > 0 {
		if err := c.SeekAbsolute(media.Resume, true); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "resume library media: %v", err)
		}
	}
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	for _, sub := range media.Subtitles {
		if err := c.loadExternalSubtitle(sub.URL, "auto", sub.Title, sub.Language); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "attach library subtitle: %v", err)
		}
	}
	if c.applyRememberedSubtitlesLocked(generation) {
		return
	}
	if len(media.Subtitles) == 0 || c.isPrimarySubtitleExplicitlyDisabledLocked(generation) {
		return
	}
	// No remembered preference matched; preserve default sidecar selection when no
	// embedded subtitle is already selected or when a sidecar is explicitly marked default.
	sid, _ := c.MPV.GetInt("sid")
	node, err := c.MPV.GetNode("track-list")
	if err != nil {
		return
	}
	tracks, err := mpv.DecodeTracks(node)
	if err != nil {
		return
	}
	var externals []model.Track
	for _, tr := range tracks {
		if tr.Type == model.TrackSub && tr.External {
			externals = append(externals, tr)
		}
	}
	if len(externals) == 0 {
		return
	}
	targetID := 0
	if c.deps.Config != nil {
		if langs := splitSubLangs(c.deps.Config.String(config.KeySubLang)); len(langs) > 0 {
			if matched := matchPreferredLangTrack(externals, langs); matched > 0 && sid <= 0 {
				targetID = matched
			}
		}
	}
	if targetID == 0 {
		for i, sub := range media.Subtitles {
			if sub.Default && i < len(externals) {
				targetID = externals[i].ID
				break
			}
		}
	}
	if targetID == 0 && sid <= 0 {
		targetID = externals[0].ID
	}
	if targetID > 0 {
		_ = c.selectSubtitleTrackLocked("sid", "secondary-sid", "sub-visibility", targetID)
		c.syncTrackSelection()
	}
}
