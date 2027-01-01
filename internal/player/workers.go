package player

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/diagnostics"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"golang.org/x/text/language"
)

type workerState struct {
	mu              sync.Mutex
	generation      uint64
	cancel          context.CancelFunc
	ctx             context.Context
	playlistChanged chan struct{}
	previewSlot     chan struct{}
	wg              sync.WaitGroup
	closed          bool
}

func (c *Core) cancelWorkers(close bool) {
	c.workers.mu.Lock()
	c.workers.generation++
	if c.workers.cancel != nil {
		c.workers.cancel()
		c.workers.cancel = nil
	}
	if close {
		c.workers.closed = true
	}
	c.workers.mu.Unlock()
	if close {
		c.workers.wg.Wait()
	}
}
func (c *Core) beginWorkers() {
	c.startWorkers(c.prepareWorkers())
}

// Publish a valid cancellation scope before the UI sees the player's new
// generation. A source change can be requested at the first FileLoaded tick.
func (c *Core) prepareWorkers() uint64 {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	if c.workers.closed {
		return 0
	}
	if c.workers.cancel != nil {
		c.workers.cancel()
	}
	c.workers.generation++
	c.workers.ctx, c.workers.cancel = context.WithCancel(context.Background())
	c.workers.playlistChanged = make(chan struct{}, 1)
	if c.workers.previewSlot == nil {
		c.workers.previewSlot = make(chan struct{}, 1)
	}
	return c.workers.generation
}

func (c *Core) startWorkers(ticket uint64) {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	if c.workers.closed || c.workers.generation != ticket {
		return
	}
	ctx, playlistChanged := c.workers.ctx, c.workers.playlistChanged
	path := c.Info.published().CurrentURL
	c.workers.wg.Go(func() { c.watchPlaylistMetadata(ctx, ticket, playlistChanged) })
	for _, fn := range []func(context.Context, uint64, string){c.loadRelatedFiles, c.generateThumbnails, c.loadMediaMetadata, c.inspectPlayback, c.scanDovi} {
		c.workers.wg.Add(1)
		go func(f func(context.Context, uint64, string)) { defer c.workers.wg.Done(); f(ctx, ticket, path) }(fn)
	}
}

type cancellableDoviReader struct {
	context.Context
	file *os.File
}

func (r cancellableDoviReader) Read(p []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

func (c *Core) scanDovi(ctx context.Context, ticket uint64, location string) {
	path := localPath(location)
	if path == "" || ctx.Err() != nil {
		return
	}
	// Avoid opening FIFOs and device nodes, which can block before fstat.
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	stat, err = file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return
	}
	info, err := mpv.ScanDovi(cancellableDoviReader{ctx, file}, 12<<20)
	if err != nil || info.Profile == 0 || ctx.Err() != nil {
		return
	}
	// Serialize the ticket check and update with worker cancellation. Deliver
	// listeners after releasing the worker lock to avoid callback deadlocks.
	c.workers.mu.Lock()
	var notify func()
	if !c.workers.closed && c.workers.generation == ticket && ctx.Err() == nil {
		notify = c.Info.update(func(s *Snapshot) {
			// Container configuration, when available, is authoritative over
			// the RPU's inferred profile.
			if s.DoviProfile == 0 || s.DoviProfile == info.Profile {
				s.DoviProfile, s.DoviEL = info.Profile, info.EL
			}
			s.HDRFormat = "Dolby Vision"
			s.VideoHDR = true
		})
	}
	c.workers.mu.Unlock()
	if notify != nil {
		notify()
	}
}
func (c *Core) ticketValid(ticket uint64) bool {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	return !c.workers.closed && c.workers.generation == ticket
}
func localPath(raw string) string {
	if filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || !strings.Contains(raw, ":") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.Scheme == "" {
		return raw
	}
	if !strings.EqualFold(u.Scheme, "file") || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
		return ""
	}
	path := u.Path
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}
func (c *Core) loadRelatedFiles(ctx context.Context, ticket uint64, path string) {
	c.autoAddSiblings(ctx, ticket, path)
	c.autoLoadFilesInFolder(ctx, ticket, path)
	c.autoSearchSubtitles(ctx, ticket, path)
}

func (c *Core) autoLoadFilesInFolder(ctx context.Context, ticket uint64, path string) {
	if c.manager == nil {
		return
	}
	path = localPath(path)
	if path == "" {
		return
	}
	cfg := c.manager.Deps.Config
	var mode config.SubtitleMatching
	if cfg.JSON(config.KeySubtitleMatching, &mode) == nil && mode != config.SubtitleMatchingBeePlayer {
		return
	}
	matcher := subtitle.AutoFileMatcher{SearchPaths: strings.Split(cfg.String(config.KeySubAutoLoadSearchPath), ":"), PreferredLanguages: strings.Split(cfg.String(config.KeySubLang), ","), PriorityStrings: strings.Split(cfg.String(config.KeySubAutoLoadPriorityString), ",")}
	result, err := matcher.Match(path)
	if err != nil || ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}
	list := result.Subtitles[filepath.Clean(path)]
	if len(list) == 0 {
		return
	}
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()

	node, _ := c.MPV.GetNode("track-list")
	tracks, _ := mpv.DecodeTracks(node)
	loaded := make(map[string]bool)
	c.lifecycleMu.Lock()
	for _, track := range tracks {
		if track.Type != model.TrackSub || !track.External || track.ExternalFilename == "" {
			continue
		}
		filename := mediaIdentity(track.ExternalFilename)
		loaded[filename] = true
		if source := c.convertedSubtitles[filepath.Dir(filename)]; source != "" {
			loaded[source] = true
		}
	}
	c.lifecycleMu.Unlock()

	identity := mediaIdentity(path)
	generation := c.Info.Snapshot().PlaybackGeneration
	var addedIDs []int
	existingIDs := make(map[int]bool, len(tracks))
	for _, tr := range tracks {
		if tr.Type == model.TrackSub {
			existingIDs[tr.ID] = true
		}
	}
	for _, subPath := range list {
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		filename := mediaIdentity(subPath)
		if loaded[filename] {
			continue
		}
		title, lang := inferSubtitleLangAndTitle(path, subPath)

		// Serialize each add with explicit opens, allowing a switch between files.
		c.behavior.openMu.Lock()
		current, err := c.MPV.GetString("path")
		if err != nil || mediaIdentity(current) != identity || ctx.Err() != nil || !c.ticketValid(ticket) {
			c.behavior.openMu.Unlock()
			return
		}
		err = c.loadExternalSubtitle(subPath, "auto", title, lang)
		c.behavior.openMu.Unlock()
		if err == nil {
			loaded[filename] = true
		}
	}
	if ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}
	if postNode, err := c.MPV.GetNode("track-list"); err == nil {
		if postTracks, err := mpv.DecodeTracks(postNode); err == nil {
			for _, tr := range postTracks {
				if tr.Type == model.TrackSub && tr.External && !existingIDs[tr.ID] {
					addedIDs = append(addedIDs, tr.ID)
				}
			}
		}
	}
	if len(addedIDs) == 0 {
		return
	}
	if c.applyRememberedSubtitlesLocked(generation) {
		return
	}
	if c.isPrimarySubtitleExplicitlyDisabledLocked(generation) {
		return
	}
	if sid, err := c.MPV.GetInt("sid"); err != nil || sid <= 0 {
		_ = c.selectSubtitleTrackLocked("sid", "secondary-sid", "sub-visibility", addedIDs[0])
		c.syncTrackSelection()
	}
}

func inferSubtitleLangAndTitle(mediaPath, subPath string) (title, lang string) {
	mediaName := filepath.Base(mediaPath)
	mediaStem := strings.TrimSuffix(mediaName, filepath.Ext(mediaName))
	mediaStems := []string{mediaStem}
	if stripped := subtitle.StripDownloaderFormatSuffix(mediaStem); stripped != mediaStem {
		mediaStems = append(mediaStems, stripped)
	}
	subName := filepath.Base(subPath)
	subExt := filepath.Ext(subName)
	subStem := strings.TrimSuffix(subName, subExt)
	title = subName
	for _, stem := range mediaStems {
		if strings.EqualFold(stem, subStem) {
			return title, ""
		}
		if len(subStem) > len(stem) && strings.EqualFold(subStem[:len(stem)], stem) {
			suffix := subStem[len(stem):]
			if trimmed := strings.TrimLeft(suffix, ".-_ "); trimmed != "" && trimmed != suffix {
				subStem = trimmed
				title = trimmed + subExt
				break
			}
		}
	}

	parts := strings.FieldsFunc(subStem, func(r rune) bool {
		return strings.ContainsRune(". []()", r)
	})
	if len(parts) == 0 {
		return title, ""
	}
	// Try the complete tag first, then suffixes after labels such as "ai-".
	for candidate := strings.ReplaceAll(parts[len(parts)-1], "_", "-"); candidate != ""; {
		base, rest, _ := strings.Cut(candidate, "-")
		if (len(base) == 2 || len(base) == 3) && subtitle.LanguageCode(base) != "" {
			if tag, err := language.Parse(candidate); err == nil {
				return title, tag.String()
			}
		}
		candidate = rest
	}
	return title, ""
}

func (c *Core) autoAddSiblings(ctx context.Context, ticket uint64, location string) {
	cfg := c.deps.Config
	path := localPath(location)
	if cfg == nil || path == "" || !cfg.Bool(config.KeyPlaylistAutoAdd) {
		return
	}
	path = mediaIdentity(path)
	c.behavior.openMu.Lock()
	eligible := c.behavior.autoAddPath == path
	c.behavior.openMu.Unlock()
	if !eligible || ctx.Err() != nil {
		return
	}
	siblings, err := subtitle.SiblingMedia(path)
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	if !c.ticketValid(ticket) || c.behavior.autoAddPath != path {
		return
	}
	c.behavior.autoAddPath = ""
	if err != nil || len(siblings) < 2 || !cfg.Bool(config.KeyPlaylistAutoAdd) {
		return
	}
	count, err := c.MPV.GetInt("playlist-count")
	if err != nil || count != 1 || !c.ticketValid(ticket) {
		return
	}
	current := 0
	for _, sibling := range siblings {
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if sibling == path {
			current = -1
			continue
		}
		if err := c.MPV.Command("loadfile", sibling, "append"); err != nil {
			continue
		}
		if current >= 0 {
			if err := c.MovePlaylistItem(int(count), current); err != nil {
				return
			}
			current++
		}
		count++
	}
	if c.Info.Snapshot().Shuffle {
		_ = c.setPlaylistShuffle(true)
	}
}
func (c *Core) generateThumbnails(ctx context.Context, ticket uint64, path string) {
	if c.manager == nil || !c.ticketValid(ticket) {
		return
	}
	epoch := c.Info.currentThumbnailEpoch()
	deps := c.manager.Deps
	local := localPath(path)
	if deps.FFmpeg == nil || local == "" && c.shouldSkipRemoteThumbnails(path) {
		c.Info.updateThumbnails(nil, 1, true, epoch, true, false)
		return
	}
	const width = ffmpeg.TimelineThumbnailPixelWidth
	var key ffmpeg.CacheKey
	var cacheable bool
	if local != "" {
		if k, err := ffmpeg.NewCacheKey(local, width); err == nil {
			key, cacheable = k, true
		} else {
			c.Info.updateThumbnails(nil, 1, true, epoch, true, true)
			return
		}
		path = local
	}
	if cacheable && deps.ThumbnailCache != nil {
		if ts, ok, _ := deps.ThumbnailCache.LookupContext(ctx, key); ok && c.ticketValid(ticket) {
			c.Info.updateThumbnails(ts, 1, false, epoch, true, false)
			return
		}
	}
	// Let initial playback settle before starting a cold-cache decode pass.
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	if local == "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	batch, err := deps.FFmpeg.StreamThumbnails(ctx, path, width, 100, func(ts []model.Thumbnail, progress float64) {
		if ctx.Err() == nil && c.ticketValid(ticket) {
			c.Info.updateThumbnails(ts, progress, true, epoch, true, false)
		}
	})
	if c.ticketValid(ticket) {
		c.Info.updateThumbnails(nil, 1, true, epoch, true, err != nil)
		if err == nil && ctx.Err() == nil && cacheable && deps.ThumbnailCache != nil {
			_ = deps.ThumbnailCache.StoreBatch(key, batch)
		}
	}
}

// shouldSkipRemoteThumbnails avoids launching a competing full-stream FFmpeg
// decode pass on live broadcasts or HLS playlists (where sequential segment
// downloads starve playback bandwidth and trigger repeated rebuffering).
func (c *Core) shouldSkipRemoteThumbnails(raw string) bool {
	snap := c.Info.published()
	return snap.Live || c.hls.activeSession() != nil || isHLSStream(raw, snap.FileFormat, c.previewTrackedMedia(raw))
}
func (c *Core) schedulePlaylistProbe() {
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	if c.workers.closed || c.workers.ctx == nil || c.workers.ctx.Err() != nil {
		return
	}
	select {
	case c.workers.playlistChanged <- struct{}{}:
	default:
	}
}

const (
	maxLoadedArtworkBytes = 12 << 20
	maxSidecarJSONBytes   = 4 << 20
)

type mediaMetadata struct {
	Title        string
	Artist       string
	Album        string
	ThumbnailURL string
}

func (c *Core) activeArtworkKey() string {
	c.history.mu.Lock()
	var key string
	if c.history.tracked != nil {
		key = strings.TrimSpace(c.history.tracked.ArtworkKey)
	}
	c.history.mu.Unlock()
	if key != "" {
		return key
	}
	snap := c.Info.Snapshot()
	for _, it := range snap.Playlist {
		if (it.IsCurrent || it.IsPlaying) && strings.TrimSpace(it.ArtworkKey) != "" {
			return strings.TrimSpace(it.ArtworkKey)
		}
	}
	return ""
}

func (c *Core) loadMediaMetadata(ctx context.Context, ticket uint64, path string) {
	local := localPath(path)
	var (
		info      *model.VideoInfo
		art       []byte
		extraMeta mediaMetadata
		artKey    = c.activeArtworkKey()
	)

	if local != "" {
		if c.manager != nil && c.manager.Deps.FFmpeg != nil {
			decoder := c.manager.Deps.FFmpeg
			if probed, err := decoder.ProbeVideoInfo(ctx, local); err == nil && probed != nil {
				info = probed
			}
			if ctx.Err() != nil || !c.ticketValid(ticket) {
				return
			}
			if embedded, _, err := decoder.ReadArtwork(ctx, local); err == nil && len(embedded) > 0 {
				art = embedded
			}
		}
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if len(art) == 0 {
			art = readLocalSidecarArtwork(local)
		}
		if sidecarMeta, ok := readLocalSidecarInfo(local); ok {
			extraMeta = sidecarMeta
		}
	} else if c.MPV != nil && c.manager != nil && c.manager.Deps.Resolver != nil && c.manager.Deps.Resolver.Options().Enabled {
		if resolved := c.resolvedMetadata.Load(); resolved != nil {
			extraMeta = *resolved
		} else if raw, err := c.MPV.GetNode("user-data/mpv/ytdl/json-subprocess-result"); err == nil && raw != nil {
			if parsed, ok := parseYTDLNodeMetadata(raw); ok {
				extraMeta = parsed
			}
		}
	}

	if ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}

	// Fallback to TrackedMedia / Playlist ArtworkKey (e.g. Library, VFS, plugin catalogs).
	if len(art) == 0 && artKey != "" && c.manager != nil && c.manager.Deps.LoadArtwork != nil {
		if loaded, err := c.manager.Deps.LoadArtwork(ctx, artKey); err == nil && len(loaded) > 0 {
			art = loaded
		}
	}

	// Fallback to remote thumbnail URL (e.g. yt-dlp podcast/video thumbnail or .info.json).
	if len(art) == 0 && extraMeta.ThumbnailURL != "" {
		if c.manager != nil && c.manager.Deps.LoadArtwork != nil {
			if loaded, err := c.manager.Deps.LoadArtwork(ctx, extraMeta.ThumbnailURL); err == nil && len(loaded) > 0 {
				art = loaded
			}
		}
		if len(art) == 0 && ctx.Err() == nil && c.ticketValid(ticket) {
			if loaded, err := fetchRemoteArtworkBytes(ctx, extraMeta.ThumbnailURL); err == nil && len(loaded) > 0 {
				art = loaded
			}
		}
	}

	if ctx.Err() != nil || !c.ticketValid(ticket) {
		return
	}

	if info == nil && len(art) == 0 && extraMeta.Title == "" && extraMeta.Artist == "" && extraMeta.Album == "" {
		return
	}

	c.workers.mu.Lock()
	if c.workers.closed || c.workers.generation != ticket || ctx.Err() != nil {
		c.workers.mu.Unlock()
		return
	}
	notify := c.Info.update(func(s *Snapshot) {
		if info != nil {
			if info.Title != "" && s.catalogTitle == "" {
				s.Title = info.Title
			}
			if info.Artist != "" {
				s.Artist = info.Artist
			}
			if info.Album != "" {
				s.Album = info.Album
			}
			if info.DoviProfile > 0 {
				if s.DoviProfile != 0 && s.DoviProfile != info.DoviProfile {
					s.DoviEL = ""
				}
				s.DoviProfile, s.HDRFormat, s.VideoHDR = info.DoviProfile, "Dolby Vision", true
			} else if s.DoviProfile == 0 && info.HDRFormat != "" {
				s.HDRFormat, s.VideoHDR = info.HDRFormat, true
			}
		}
		if extraMeta.Title != "" && strings.TrimSpace(s.Title) == "" {
			s.Title = extraMeta.Title
		}
		if extraMeta.Artist != "" && (strings.TrimSpace(s.Artist) == "" || looksLikeHostname(s.Artist)) {
			s.Artist = extraMeta.Artist
		}
		if extraMeta.Album != "" && strings.TrimSpace(s.Album) == "" {
			s.Album = extraMeta.Album
		}
		if len(art) > 0 {
			s.Artwork = art
		}
		// Keep active playlist item's artist/artwork key in sync when resolved.
		for i := range s.Playlist {
			if !s.Playlist[i].IsCurrent && !s.Playlist[i].IsPlaying {
				continue
			}
			if extraMeta.Artist != "" && (strings.TrimSpace(s.Playlist[i].Artist) == "" || looksLikeHostname(s.Playlist[i].Artist)) {
				s.Playlist[i].Artist = extraMeta.Artist
			}
			if extraMeta.ThumbnailURL != "" && strings.TrimSpace(s.Playlist[i].ArtworkKey) == "" {
				s.Playlist[i].ArtworkKey = extraMeta.ThumbnailURL
			}
		}
	})
	c.workers.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func looksLikeHostname(s string) bool {
	v := strings.TrimSpace(s)
	if v == "" || strings.ContainsAny(v, " \t\r\n/") {
		return false
	}
	if strings.HasPrefix(strings.ToLower(v), "www.") && strings.Contains(v[4:], ".") {
		return true
	}
	return false
}

func readLocalSidecarArtwork(mediaPath string) []byte {
	dir := filepath.Dir(mediaPath)
	base := filepath.Base(mediaPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stems := []string{stem}
	if stripped := subtitle.StripDownloaderFormatSuffix(stem); stripped != "" && stripped != stem {
		stems = append(stems, stripped)
	}
	exts := []string{".jpg", ".jpeg", ".webp", ".png"}
	var candidates []string
	for _, st := range stems {
		for _, ext := range exts {
			candidates = append(candidates, filepath.Join(dir, st+ext))
		}
	}
	if isAudioFilename(mediaPath) {
		for _, name := range []string{"cover", "folder", "front", "album", "artwork"} {
			for _, ext := range exts {
				candidates = append(candidates, filepath.Join(dir, name+ext))
			}
		}
	}
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxLoadedArtworkBytes {
			continue
		}
		data, err := os.ReadFile(cand)
		if err != nil || len(data) == 0 {
			continue
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			return data
		}
	}
	return nil
}

func readLocalSidecarInfo(mediaPath string) (mediaMetadata, bool) {
	dir := filepath.Dir(mediaPath)
	base := filepath.Base(mediaPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stems := []string{stem}
	if stripped := subtitle.StripDownloaderFormatSuffix(stem); stripped != "" && stripped != stem {
		stems = append(stems, stripped)
	}
	for _, st := range stems {
		cand := filepath.Join(dir, st+".info.json")
		info, err := os.Stat(cand)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxSidecarJSONBytes {
			continue
		}
		data, err := os.ReadFile(cand)
		if err != nil || len(data) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(data, &obj); err != nil {
			continue
		}
		if meta, ok := extractMediaMetadata(obj); ok {
			return meta, true
		}
	}
	return mediaMetadata{}, false
}

func parseYTDLNodeMetadata(raw any) (mediaMetadata, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return mediaMetadata{}, false
	}
	if stdout, ok := m["stdout"].(string); ok && strings.TrimSpace(stdout) != "" {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(stdout), &parsed); err == nil {
			if meta, ok := extractMediaMetadata(parsed); ok {
				return meta, true
			}
		}
	}
	return extractMediaMetadata(m)
}

func extractMediaMetadata(m map[string]any) (mediaMetadata, bool) {
	if len(m) == 0 {
		return mediaMetadata{}, false
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					return trimmed
				}
			}
		}
		return ""
	}
	var meta mediaMetadata
	meta.Title = str("track", "title")
	meta.Artist = str("artist", "creator", "channel", "uploader", "series")
	meta.Album = str("album", "series", "playlist_title")
	if strings.EqualFold(meta.Album, meta.Artist) || strings.EqualFold(meta.Album, meta.Title) {
		meta.Album = ""
	}
	if thumb := normalizeArtworkURL(str("thumbnail")); thumb != "" {
		meta.ThumbnailURL = thumb
	} else if list, ok := m["thumbnails"].([]any); ok {
		var bestURL string
		bestScore := -1
		for _, item := range list {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			u, _ := tm["url"].(string)
			u = normalizeArtworkURL(u)
			if u == "" {
				continue
			}
			score := 0
			if w, ok := tm["width"].(float64); ok && w > 0 {
				score = int(w)
			} else if pref, ok := tm["preference"].(float64); ok {
				score = int(pref) + 100
			}
			if bestURL == "" || score >= bestScore {
				bestURL = u
				bestScore = score
			}
		}
		meta.ThumbnailURL = bestURL
	}
	ok := meta.Title != "" || meta.Artist != "" || meta.Album != "" || meta.ThumbnailURL != ""
	return meta, ok
}

func normalizeArtworkURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.String()
}

func fetchRemoteArtworkBytes(ctx context.Context, rawURL string) ([]byte, error) {
	target := normalizeArtworkURL(rawURL)
	if target == "" {
		return nil, errors.New("invalid artwork url")
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	client := netutil.NewClient(15 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artwork HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxLoadedArtworkBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxLoadedArtworkBytes {
		return nil, errors.New("artwork size out of range")
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	return data, nil
}
func (c *Core) watchPlaylistMetadata(ctx context.Context, ticket uint64, changes <-chan struct{}) {
	if c.manager == nil || c.manager.Deps.FFmpeg == nil {
		return
	}
	ctrl := c.manager.Deps.FFmpeg
	for {
		updated := false
		for _, item := range c.Info.Snapshot().Playlist {
			if ctx.Err() != nil {
				return
			}
			path := localPath(item.Filename)
			if path == "" {
				continue
			}
			if c.cachedPlaylistVideoInfo(path) == nil {
				info, err := ctrl.ProbeVideoInfo(ctx, path)
				if err == nil && info != nil {
					c.cachePlaylistVideoInfo(path, info)
					updated = true
				}
			}
		}
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if updated {
			c.Info.Update(func(s *Snapshot) {
				for i := range s.Playlist {
					item := &s.Playlist[i]
					path := localPath(item.Filename)
					if path == "" {
						continue
					}
					if info := c.cachedPlaylistVideoInfo(path); info != nil {
						if info.Duration > 0 {
							item.Duration = info.Duration.Seconds()
						}
						if info.Artist != "" {
							item.Artist = info.Artist
						}
						// Only populate container Title tags for audio-only tracks so
						// local video filenames stay stable and never mutate on playback.
						if !info.HasVideo && item.Title == "" && info.Title != "" {
							item.Title = info.Title
						}
						if item.Progress > 0 && !item.Watched {
							item.Watched = model.IsPlaylistProgressWatched(item.Progress, item.Duration, false)
						}
					}
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
		}
	}
}
func (c *Core) subtitleProvider(id string) (subtitle.Provider, error) {
	if c.manager == nil || c.manager.Deps.Subtitles == nil {
		return nil, errors.New("subtitle registry unavailable")
	}
	if id == "" {
		id = c.manager.Deps.Config.String(config.KeyOnlineSubProvider)
	}
	p, ok := c.manager.Deps.Subtitles.Get(id)
	if !ok {
		return nil, errors.New("subtitle provider unavailable")
	}
	return p, nil
}
func (c *Core) SearchOnlineSubtitles(ctx context.Context) ([]subtitle.Candidate, error) {
	return c.searchOnlineSubtitles(ctx, c.Info.Snapshot().CurrentURL, true)
}

func (c *Core) searchOnlineSubtitles(ctx context.Context, location string, showOSD bool) ([]subtitle.Candidate, error) {
	p, err := c.subtitleProvider("")
	if err != nil {
		return nil, err
	}
	if showOSD {
		c.osd(model.OSDFindOnlineSub, "")
	}
	v, err := p.Search(ctx, subtitle.SearchRequest{MediaPath: location, Languages: strings.Split(c.manager.Deps.Config.String(config.KeySubLang), ",")})
	if !showOSD || ctx.Err() != nil {
		return v, err
	}
	if err != nil {
		c.osd(model.OSDNetworkError, err.Error())
	} else if len(v) == 0 {
		c.osd(model.OSDNoSubFound, "")
	}
	return v, err
}
func (c *Core) DownloadOnlineSubtitle(ctx context.Context, candidate subtitle.Candidate) error {
	p, err := c.subtitleProvider(candidate.ProviderID)
	if err != nil {
		return err
	}
	paths, err := subtitle.DownloadTo(ctx, p, candidate, "")
	if err != nil {
		c.osd(model.OSDNetworkError, err.Error())
		return err
	}
	for _, path := range paths {
		if err = c.LoadExternalSubtitle(path); err != nil {
			return err
		}
	}
	c.osd(model.OSDDownloadedSub, candidate.Name)
	return nil
}

// inspectPlayback polls telemetry not exposed by Controller.ObserveProperties.
func (c *Core) inspectPlayback(ctx context.Context, ticket uint64, _ string) {
	health := diagnostics.NewPlaybackHealthTracker(c.ID)
	// Publish only the current generation, even if a cancelled worker starts late.
	c.workers.mu.Lock()
	if c.workers.closed || c.workers.generation != ticket || ctx.Err() != nil {
		c.workers.mu.Unlock()
		return
	}
	unregister := diagnostics.TrackPlayback(c, health)
	c.workers.mu.Unlock()
	defer unregister()
	tuning := c.startBufferTuning(c.Info.Snapshot())
	var meter qualityMeter
	var resolution string
	var width, height int
	// A missing property is not a reset to zero. Establish a baseline on
	// the first successful sample and retain it across transient errors.
	var dropped, decoderDrops, voDelayed int64 = -1, -1, -1
	refresh := func() {
		if !c.ticketValid(ticket) {
			return
		}
		old := c.Info.Snapshot()
		next := old
		next.resetNetworkStats()
		getString := func(name string, dst *string) {
			if v, e := c.MPV.GetString(name); e == nil {
				*dst = v
			}
		}
		getFloat := func(name string, dst *float64) bool {
			if v, e := c.MPV.GetDouble(name); e == nil {
				*dst = v
				return true
			}
			return false
		}
		getInt := func(name string, dst *int64) {
			if v, e := c.MPV.GetInt(name); e == nil {
				*dst = v
			}
		}
		getBool := func(name string, dst *bool) {
			if v, e := c.MPV.GetFlag(name); e == nil {
				*dst = v
			}
		}
		getString("video-codec", &next.VideoCodec)
		getString("audio-codec-name", &next.AudioCodec)
		hwdec := next.HWDec
		getString("hwdec", &hwdec)
		getString("hwdec-current", &next.HWDecCurrent)
		getString("file-format", &next.FileFormat)
		getString("audio-params/channels", &next.Channels)
		getString("audio-device", &next.CurrentAudioDevice)
		getFloat("estimated-vf-fps", &next.EstimatedFPS)
		var avsync float64
		if getFloat("avsync", &avsync) {
			next.AVSync = avsync
		}
		cacheKnown := getFloat("demuxer-cache-duration", &next.DemuxCacheDuration)
		next.CacheDuration = next.DemuxCacheDuration
		getFloat("container-fps", &next.FPS)
		getInt("frame-drop-count", &dropped)
		if dropped >= 0 {
			next.DroppedFrames = dropped
		}
		getInt("decoder-frame-drop-count", &decoderDrops)
		getInt("vo-delayed-frame-count", &voDelayed)
		getInt("file-size", &next.FileSize)
		cache := c.readNetworkCache()
		next.CacheUsed = float64(cache.bytes)
		next.CacheForwardBytes = cache.forwardBytes
		if next.IsNetworkResource {
			next.CacheSpeed = cache.rate
		}
		if v, e := c.MPV.GetInt("cache-buffering-state"); e == nil && v >= 0 {
			next.CacheBufferingState = int(v)
		} else {
			next.CacheBufferingState = 0
		}
		getInt("video-bitrate", &next.VideoBitrate)
		getInt("audio-bitrate", &next.AudioBitrate)
		getBool("paused-for-cache", &next.PausedForCache)
		next.Buffering = next.PausedForCache
		if next.IsNetworkResource && c.ticketValid(ticket) {
			c.measureStream(&meter, &next, cache)
			tuning.update(c, &next, cache)
			c.updateEpisodePreload(ctx, next)
		}
		if v, e := c.MPV.GetInt("audio-params/samplerate"); e == nil {
			next.SampleRate = int(v)
		}
		if v, e := c.MPV.GetInt("playlist-pos"); e == nil {
			next.CurrentPlaylistIndex = int(v)
		}
		if raw, e := c.MPV.GetNode("metadata"); e == nil {
			if m, ok := raw.(map[string]any); ok {
				metaStr := func(keys ...string) string {
					for _, want := range keys {
						for k, rv := range m {
							if strings.EqualFold(k, want) {
								if sv, ok := rv.(string); ok {
									if trimmed := strings.TrimSpace(sv); trimmed != "" {
										return trimmed
									}
								}
							}
						}
					}
					return ""
				}
				if artist := metaStr("artist", "album_artist", "author"); artist != "" {
					if next.Artist == "" || (!looksLikeHostname(artist) && looksLikeHostname(next.Artist)) || (!looksLikeHostname(artist) && next.Artist != artist) {
						next.Artist = artist
					}
				}
				if album := metaStr("album"); album != "" && next.Album == "" {
					next.Album = album
				}
			}
		}
		if ctx.Err() != nil || !c.ticketValid(ticket) {
			return
		}
		if next.VideoCodec != "" && (next.VideoCodec != old.VideoCodec || next.HWDecCurrent != old.HWDecCurrent || next.DisplayWidth != old.DisplayWidth || next.DisplayHeight != old.DisplayHeight) {
			logger.Logf(logger.General, logger.LevelDebug, "player %d video: codec=%s size=%dx%d hwdec=%s hwdec-current=%s fps=%.2f dropped=%d", c.ID, next.VideoCodec, next.DisplayWidth, next.DisplayHeight, hwdec, next.HWDecCurrent, next.FPS, next.DroppedFrames)
		}
		if width != next.DisplayWidth || height != next.DisplayHeight {
			width, height = next.DisplayWidth, next.DisplayHeight
			resolution = fmt.Sprintf("%dx%d", width, height)
		}
		health.Observe(time.Now(), diagnostics.PlaybackSample{
			State: next.State.String(), DroppedFrames: dropped, DecoderDroppedFrames: decoderDrops, VODelayedFrames: voDelayed,
			AVSync: avsync, EstimatedFPS: next.EstimatedFPS, ContainerFPS: next.FPS,
			PausedForCache: next.PausedForCache, CacheDuration: next.CacheDuration,
			HWDec: hwdec, HWDecCurrent: next.HWDecCurrent, VideoCodec: next.VideoCodec,
			Resolution: resolution, HDRFormat: next.HDRFormat,
			Network:  next.IsNetworkResource && cacheKnown && (next.Duration <= 0 || next.Duration-next.Position > 1),
			Inactive: next.Seeking || next.State != model.StatePlaying,
		})
		c.Info.Update(func(s *Snapshot) {
			if s.PlaybackGeneration != next.PlaybackGeneration || s.CurrentURL != next.CurrentURL {
				return
			}
			s.Quality = next.Quality
			s.VideoCodec = next.VideoCodec
			s.AudioCodec = next.AudioCodec
			s.HWDecCurrent = next.HWDecCurrent
			s.FileFormat = next.FileFormat
			s.Channels = next.Channels
			s.CurrentAudioDevice = next.CurrentAudioDevice
			s.EstimatedFPS = next.EstimatedFPS
			s.AVSync = next.AVSync
			s.DemuxCacheDuration = next.DemuxCacheDuration
			s.CacheDuration = next.CacheDuration
			s.FPS = next.FPS
			s.DroppedFrames = next.DroppedFrames
			s.FileSize = next.FileSize
			s.CacheUsed = next.CacheUsed
			s.CacheForwardBytes = next.CacheForwardBytes
			s.CacheSpeed = next.CacheSpeed
			s.CacheBufferingState = next.CacheBufferingState
			s.VideoBitrate = next.VideoBitrate
			s.AudioBitrate = next.AudioBitrate
			s.PausedForCache = next.PausedForCache
			s.Buffering = next.Buffering
			s.SampleRate = next.SampleRate
			s.CurrentPlaylistIndex = next.CurrentPlaylistIndex
			s.Artist = next.Artist
			s.Album = next.Album
		})
	}
	refresh()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}
