package player

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

const (
	trackedPlaylistHook    = "beeplayer:tracked-playlist"
	trackedResolveTimeout  = 45 * time.Second
)

type TrackedSubtitle struct {
	URL, Title, Language string
	Default              bool
}

// TrackedMedia associates a transient playback URL with an application-owned
// progress sink and optional scraped library metadata. Callbacks run on the
// player event path and must return promptly.
type TrackedMedia struct {
	URL         string
	PlaylistKey string
	Title       string
	Subtitle    string
	ArtworkKey  string
	SeriesID    string
	EpisodeID   string
	ScopeKey    string
	Loopback     bool
	DirectStream bool
	HTTPHeaders  http.Header
	OfflineCopy  bool
	Resume      float64
	Subtitles   []TrackedSubtitle
	Segments    []model.MediaSegment
	// LoadSegments runs once in the background after the file has loaded.
	LoadSegments func() []model.MediaSegment
	Progress     func(TrackedProgress)
	Release      func()
}

// TrackedPlaylistItem describes one entry in a scraped or library playlist.
// Remote items resolve lazily in mpv's on_load hook so large series never open
// network streams ahead of time while still supporting next/prev/random jumps.
type TrackedPlaylistItem struct {
	PlaylistKey string
	Title       string
	Subtitle    string
	ArtworkKey  string
	SeriesID    string
	EpisodeID   string
	ScopeKey    string
	Duration    float64
	Progress    float64
	Watched     bool
	IsNetwork   bool
	Resolve     func(ctx context.Context) (TrackedMedia, error)
}

type TrackedProgress struct {
	Position, Duration     float64
	Paused, Watched, Final bool
}

func (m *TrackedMedia) Close() {
	if m.Release != nil {
		m.Release()
	}
}

type trackedPlaylistState struct {
	mu          sync.Mutex
	items       map[string]TrackedPlaylistItem
	preResolved map[string]*TrackedMedia
	cancelLoad  context.CancelFunc
	closed      bool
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
		c.resolveTrackedPlaylistOnLoad()
	}); id == 0 {
		logger.Logf(logger.General, logger.LevelWarning, "register tracked playlist on_load hook failed")
	}
}

func (c *Core) closeTrackedPlaylist() {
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
	c.trackedPlaylist.mu.Lock()
	cancel := c.trackedPlaylist.cancelLoad
	c.trackedPlaylist.cancelLoad = nil
	pre := c.trackedPlaylist.preResolved
	c.trackedPlaylist.preResolved = nil
	c.trackedPlaylist.items = nil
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

func (c *Core) currentPlaylistEntryFilename() string {
	if c.MPV == nil {
		return ""
	}
	if pos, err := c.MPV.GetInt("playlist-pos"); err == nil && pos >= 0 {
		if name, err := c.MPV.GetString("playlist/" + stringInt(int(pos)) + "/filename"); err == nil && name != "" {
			return name
		}
	}
	return ""
}

func (c *Core) resolveTrackedPlaylistOnLoad() {
	if c.MPV == nil {
		return
	}
	path := c.currentPlaylistEntryFilename()
	if path == "" {
		path, _ = c.MPV.GetString("path")
	}
	if path == "" {
		path, _ = c.MPV.GetString("stream-open-filename")
	}
	if path == "" {
		return
	}
	id := mediaIdentity(path)

	c.trackedPlaylist.mu.Lock()
	if c.trackedPlaylist.closed {
		c.trackedPlaylist.mu.Unlock()
		return
	}
	item, ok := c.trackedPlaylist.items[id]
	if !ok {
		c.trackedPlaylist.mu.Unlock()
		return
	}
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

	var media TrackedMedia
	if pre != nil {
		media = *pre
	} else {
		if item.Resolve == nil {
			return
		}
		resolved, err := item.Resolve(ctx)
		if err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "resolve playlist episode %q: %v", item.Title, err)
			return
		}
		media = resolved
	}
	if ctx.Err() != nil {
		media.Close()
		return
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
			return
		}
	}

	resolvedCopy := media
	c.setPendingMedia(&resolvedCopy)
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
	if len(items) == 1 {
		mergeTrackedItemMetadata(&initial, items[0])
		return c.OpenTrackedMedia(initial)
	}
	if err := c.Start(); err != nil {
		return err
	}
	_ = c.AttachRender()

	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()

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

	previous := c.Info.Snapshot()
	c.cancelWorkers(false)
	c.Info.SetThumbnails(nil, 0)
	c.Info.Update(func(s *Snapshot) {
		s.CurrentURL = initial.URL
		s.State = model.StateLoading
		s.ActiveSegment = nil
		s.resetNetworkStats()
		s.IsNetworkResource = localPath(initial.URL) == ""
		if strings.TrimSpace(initial.Title) != "" {
			s.Title = initial.Title
		} else {
			s.Title = mediaFilename(initial.URL)
		}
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
		c.Info.Update(func(s *Snapshot) {
			s.CurrentURL = previous.CurrentURL
			s.Title = previous.Title
			s.MediaTitle = previous.MediaTitle
			s.IsNetworkResource = previous.IsNetworkResource
			s.ActiveSegment = previous.ActiveSegment
		})
		return err
	}

	// Append subsequent episodes after startIndex, then prepend earlier episodes
	// using playlist-move so mpv never starts loading episode 0 when opening episode N.
	count := 1
	for i := startIndex + 1; i < len(items); i++ {
		key := items[i].PlaylistKey
		if key == "" {
			continue
		}
		if err := c.MPV.Command("loadfile", key, "append"); err == nil {
			count++
		}
	}
	insertAt := 0
	for i := 0; i < startIndex; i++ {
		key := items[i].PlaylistKey
		if key == "" {
			continue
		}
		if err := c.MPV.Command("loadfile", key, "append"); err != nil {
			continue
		}
		if err := c.MPV.PlaylistMove(count, insertAt); err != nil {
			break
		}
		insertAt++
		count++
	}

	c.behavior.shuffleMu.Lock()
	c.behavior.shuffleCount = 0
	c.Info.Update(func(s *Snapshot) { s.Shuffle = false })
	c.behavior.shuffleMu.Unlock()
	return nil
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
