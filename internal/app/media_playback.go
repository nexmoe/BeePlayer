package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaOrigin struct {
	catalog           *library.CatalogPlayback
	source, name, key string
	server            vfs.MediaServerProvider
	serverItem        string
}

func (a *Application) PlayMediaItem(ctx context.Context, itemID, episodeID string) error {
	if err := a.ensureMediaPlatform(); err != nil {
		return err
	}
	files, err := a.LibraryDB.ListAllMediaFiles(ctx)
	if err != nil {
		return err
	}
	if episodeID == "" {
		episodes, err := a.LibraryDB.ListEpisodes(ctx, itemID)
		if err != nil {
			return err
		}
		for _, episode := range episodes {
			for _, file := range files {
				if file.EpisodeID == episode.ID && !file.IsLocalCopy {
					return a.playMediaFile(ctx, file)
				}
			}
		}
	}
	for _, file := range files {
		if !file.IsLocalCopy && (episodeID != "" && file.EpisodeID == episodeID || episodeID == "" && file.ItemID == itemID) {
			return a.playMediaFile(ctx, file)
		}
	}
	return fs.ErrNotExist
}

func (a *Application) PlayVFS(ctx context.Context, sourceID, name string) error {
	return a.playMediaFile(ctx, library.MediaFile{SourceID: sourceID, Path: name})
}

func (a *Application) playMediaFile(ctx context.Context, file library.MediaFile) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	file = a.hydrateLibraryMediaFile(ctx, file)
	if p, live := a.VFSRegistry.Get(file.SourceID); file.SourceID != "" && (!live || p.Kind() == vfs.SourcePlugin) {
		if err := a.prepareExistingSource(ctx, file.SourceID); err != nil {
			return err
		}
	}
	media, err := a.buildTrackedMedia(ctx, file)
	if err != nil {
		return err
	}
	playlistItems, startIdx := a.buildSeriesPlaylist(ctx, file)
	if len(playlistItems) > 0 && startIdx >= 0 && startIdx < len(playlistItems) {
		item := playlistItems[startIdx]
		media.PlaylistKey = item.PlaylistKey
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
	open := func() {
		if err = ctx.Err(); err != nil {
			return
		}
		if a.closing.Load() {
			err = fs.ErrClosed
			return
		}
		core := a.Players.ActiveOrNewForMenuAction(a.Config.Bool(config.KeyAlwaysOpenInNewWindow) && !platform.IsSingleWindow())
		if (len(playlistItems) > 1 || ctx.Value(catalogPlaybackKey{}) != nil) && startIdx >= 0 && startIdx < len(playlistItems) {
			err = core.OpenTrackedPlaylist(playlistItems, startIdx, media)
		} else {
			err = core.OpenTrackedMedia(media)
		}
		if err == nil && a.uiReady {
			if session := a.Sessions[core.ID]; session != nil && !core.Info.Snapshot().InMiniPlayer {
				a.presentPlayer(session)
			}
		}
	}
	if a.uiReady {
		result := make(chan error, 1)
		var claimed atomic.Bool
		mygo.App.WhenReady(func() {
			if claimed.Swap(true) {
				return
			}
			open()
			result <- err
		})
		var openErr error
		select {
		case openErr = <-result:
		case <-ctx.Done():
			// Once the UI has claimed the media, wait for the real outcome.
			// It may already be presenting a player that owns the streams.
			if !claimed.Swap(true) {
				media.Close()
				return ctx.Err()
			}
			openErr = <-result
		}
		if openErr != nil {
			media.Close()
		}
		return openErr
	} else {
		open()
	}
	if err != nil {
		media.Close()
	}
	return err
}

func (a *Application) hydrateLibraryMediaFile(ctx context.Context, file library.MediaFile) library.MediaFile {
	if a.LibraryDB == nil {
		return file
	}
	if file.IsLocalCopy && file.OriginFileID != "" {
		if origin, err := a.LibraryDB.GetMediaFile(ctx, file.OriginFileID); err == nil {
			file = origin
		}
	}
	if file.EpisodeID == "" && file.ItemID == "" {
		if file.ID != "" {
			if stored, err := a.LibraryDB.GetMediaFile(ctx, file.ID); err == nil {
				return stored
			}
		}
		if file.SourceID != "" && file.Path != "" {
			if clean, err := vfs.CleanPath(file.Path); err == nil && clean != "" {
				if stored, err := a.LibraryDB.FindMediaFile(ctx, file.SourceID, clean); err == nil {
					return stored
				}
			}
		}
	}
	return file
}

func (a *Application) buildTrackedMedia(ctx context.Context, file library.MediaFile) (player.TrackedMedia, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return player.TrackedMedia{}, err
	}
	defer done()
	file = a.hydrateLibraryMediaFile(ctx, file)
	media, origin, err := a.resolveVFSPlayback(ctx, file)
	if err != nil {
		return player.TrackedMedia{}, err
	}
	if play, ok := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback); ok && play.Record.SourceID == origin.source && play.Episode.Path == origin.name {
		origin.catalog = play
		item := catalogPlaylistItem(play.Record, play.Episode)
		media.Title, media.Subtitle, media.ArtworkKey = item.Title, item.Subtitle, item.ArtworkKey
		media.SeriesID, media.EpisodeID, media.ScopeKey = item.SeriesID, item.EpisodeID, item.ScopeKey
		media.Live = play.Record.Card.Live
	}
	closeStreams := media.Release
	write, closeProgress, err := a.trackMediaProgress(origin)
	if err != nil {
		media.Close()
		return player.TrackedMedia{}, err
	}
	media.Progress = write
	media.Release = func() {
		closeStreams()
		closeProgress()
	}
	if provider, ok := origin.server.(vfs.SegmentProvider); ok {
		a.prepareMediaSegments(&media, provider, origin.serverItem)
	}
	if origin.catalog == nil {
		a.attachLibraryMetadata(ctx, file, origin, &media)
	}
	if media.Live {
		media.Resume = 0
	}
	return media, nil
}

func (a *Application) attachLibraryMetadata(ctx context.Context, file library.MediaFile, origin mediaOrigin, media *player.TrackedMedia) {
	if a.LibraryDB == nil {
		return
	}
	if file.EpisodeID != "" {
		if ep, err := a.LibraryDB.GetEpisode(ctx, file.EpisodeID); err == nil {
			media.EpisodeID = ep.ID
			media.SeriesID = ep.SeriesID
			if ep.SeriesID != "" {
				media.ScopeKey = "series:" + ep.SeriesID
			}
			media.Title = formatEpisodePlaylistTitle(ep, file)
			if ep.SeriesID != "" {
				if series, err := a.LibraryDB.GetMediaItem(ctx, ep.SeriesID); err == nil {
					media.Subtitle = series.Title
					media.ArtworkKey = firstNonempty(ep.StillKey, series.BackdropKey, series.PosterKey)
				}
			}
			if media.ArtworkKey == "" {
				media.ArtworkKey = ep.StillKey
			}
			return
		}
	}
	if file.ItemID != "" {
		if item, err := a.LibraryDB.GetMediaItem(ctx, file.ItemID); err == nil {
			media.Title = firstNonempty(item.Title, file.DisplayName)
			media.ArtworkKey = firstNonempty(item.BackdropKey, item.PosterKey)
			media.Live = !media.OfflineCopy && library.DecodeMediaMetadata(item.MetadataJSON).Live
		}
	}
	if media.ScopeKey == "" && origin.source != "" && origin.name != "" && media.Loopback {
		dir := path.Dir(origin.name)
		if dir == "." {
			dir = ""
		}
		media.ScopeKey = "vfs:" + origin.source + ":" + dir
	}
}

func formatEpisodePlaylistTitle(ep library.Episode, file library.MediaFile) string {
	if ep.SeasonNum > 0 || ep.EpisodeNum > 0 {
		code := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
		if title := strings.TrimSpace(ep.Title); title != "" && !strings.EqualFold(title, code) {
			return code + " · " + title
		}
		return code
	}
	return firstNonempty(ep.Title, file.DisplayName, path.Base(file.Path))
}

func pickMatchingEpisodeFile(candidates []library.MediaFile, target library.MediaFile) (library.MediaFile, bool) {
	if len(candidates) == 0 {
		return library.MediaFile{}, false
	}
	targetDir := path.Dir(target.Path)
	targetParent := path.Dir(targetDir)
	best := candidates[0]
	bestScore := -1
	for _, cand := range candidates {
		score := 0
		if cand.SourceID == target.SourceID {
			score += 10
			candDir := path.Dir(cand.Path)
			if candDir == targetDir {
				score += 5
			} else if path.Dir(candDir) == targetParent {
				score += 3
			}
		}
		if score > bestScore {
			bestScore = score
			best = cand
		}
	}
	return best, true
}

func (a *Application) buildSeriesPlaylist(ctx context.Context, file library.MediaFile) ([]player.TrackedPlaylistItem, int) {
	if session, ok := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession); ok {
		return a.catalogPlaylist(ctx, session, file)
	}
	if a.LibraryDB == nil || file.EpisodeID == "" {
		return nil, -1
	}
	ep, err := a.LibraryDB.GetEpisode(ctx, file.EpisodeID)
	if err != nil || ep.SeriesID == "" {
		return nil, -1
	}
	episodes, err := a.LibraryDB.ListEpisodes(ctx, ep.SeriesID)
	if err != nil || len(episodes) == 0 {
		return nil, -1
	}
	series, _ := a.LibraryDB.GetMediaItem(ctx, ep.SeriesID)
	seriesFiles, err := a.LibraryDB.ListSeriesMediaFiles(ctx, ep.SeriesID)
	if err != nil {
		return nil, -1
	}
	filesByEpisode := make(map[string][]library.MediaFile, len(episodes))
	for _, f := range seriesFiles {
		if !f.IsLocalCopy && f.EpisodeID != "" {
			filesByEpisode[f.EpisodeID] = append(filesByEpisode[f.EpisodeID], f)
		}
	}
	sourcesByID := make(map[string]library.Source)
	if srcs, err := a.LibraryDB.ListSources(ctx); err == nil {
		for _, src := range srcs {
			sourcesByID[src.ID] = src
		}
	}
	progressByKey := make(map[string]library.WatchProgress)
	if rows, err := a.LibraryDB.ListWatchProgress(ctx); err == nil {
		for _, row := range rows {
			progressByKey[row.MediaKey] = row
		}
	}

	items := make([]player.TrackedPlaylistItem, 0, len(episodes))
	startIndex := -1
	scopeKey := "series:" + ep.SeriesID

	for _, e := range episodes {
		var chosen library.MediaFile
		if e.ID == file.EpisodeID {
			chosen = file
		} else {
			cand, ok := pickMatchingEpisodeFile(filesByEpisode[e.ID], file)
			if !ok {
				continue
			}
			chosen = cand
		}

		cleanName, err := vfs.CleanPath(chosen.Path)
		if err != nil || cleanName == "" {
			continue
		}
		if chosen.ID == "" {
			chosen.ID = library.MediaFileID(chosen.SourceID, cleanName)
		}

		playlistKey := filePlayURL(chosen)
		isNetwork := true
		if a.DownloadResolver != nil {
			if out, err := a.DownloadResolver.Resolve(ctx, chosen.SourceID, cleanName, chosen.ID); err == nil && out.LocalPath != "" {
				playlistKey = out.LocalPath
				isNetwork = false
			}
		}
		if isNetwork {
			if src, ok := sourcesByID[chosen.SourceID]; ok && src.Kind == "local" {
				if local := localFilePlaybackPath(src, cleanName); local != "" {
					playlistKey = local
					isNetwork = false
				}
			}
		}

		originKey := firstNonempty(chosen.OriginFileID, chosen.ID)
		prog := progressByKey[originKey]
		if prog.MediaKey == "" {
			prog = progressByKey[e.ID]
		}
		dur := chosen.DurationSec
		if dur <= 0 {
			dur = e.RuntimeSec
		}
		if dur <= 0 {
			dur = prog.DurationSec
		}

		epFile := chosen
		if e.ID == file.EpisodeID {
			startIndex = len(items)
		}
		items = append(items, player.TrackedPlaylistItem{
			PlaylistKey: playlistKey,
			Title:       formatEpisodePlaylistTitle(e, chosen),
			Subtitle:    series.Title,
			ArtworkKey:  firstNonempty(e.StillKey, series.BackdropKey, series.PosterKey),
			SeriesID:    ep.SeriesID,
			EpisodeID:   e.ID,
			ScopeKey:    scopeKey,
			Duration:    dur,
			Progress:    prog.PositionSec,
			Watched:     prog.Watched,
			IsNetwork:   isNetwork,
			Resolve: func(resolveCtx context.Context) (player.TrackedMedia, error) {
				return a.buildTrackedMedia(resolveCtx, epFile)
			},
		})
	}
	if startIndex < 0 {
		return nil, -1
	}
	return items, startIndex
}

func (a *Application) resolveVFSPlayback(ctx context.Context, file library.MediaFile) (player.TrackedMedia, mediaOrigin, error) {
	var media player.TrackedMedia
	var origin mediaOrigin
	if file.IsLocalCopy {
		var err error
		file, err = a.LibraryDB.GetMediaFile(ctx, file.OriginFileID)
		if err != nil {
			return media, origin, err
		}
	}
	name, err := vfs.CleanPath(file.Path)
	if err != nil || name == "" {
		return media, origin, fs.ErrInvalid
	}
	out, err := a.DownloadResolver.Resolve(ctx, file.SourceID, name, file.ID)
	if err != nil {
		return media, origin, err
	}
	choice, _ := ctx.Value(playbackSourceKey{}).(string)
	forceStream := choice != "" || ctx.Value(playbackRetryKey{}) != nil || ctx.Value(manualSourceKey{}) != nil
	if forceStream {
		out.LocalPath = ""
	}
	var providerErr error
	p, _ := a.VFSRegistry.Get(file.SourceID)
	if out.LocalPath == "" || p == nil && (a.isMediaServer(ctx, file.SourceID) || a.isLocalSource(ctx, file.SourceID)) {
		p, providerErr = a.sourceProvider(ctx, file.SourceID)
	}
	origin = mediaOrigin{source: file.SourceID, name: name, key: out.OriginFileID}
	if server, ok := p.(vfs.MediaServerProvider); ok {
		origin.server = server
		origin.serverItem, _, _ = strings.Cut(name, "/")
		if strings.HasPrefix(name, origin.serverItem+"/version/") {
			origin.serverItem = name
		}
	}
	if origin.key == "" {
		origin.key = library.MediaFileID(file.SourceID, name)
		if p != nil {
			if err := a.ensureProviderRow(ctx, p); err != nil {
				return media, origin, err
			}
			if err := a.LibraryDB.RememberMediaFile(ctx, library.MediaFile{ID: origin.key, SourceID: file.SourceID, Path: name}); err != nil {
				return media, origin, err
			}
		}
	}
	var streams []*vfs.StreamSession
	media.Release = func() {
		for _, s := range streams {
			s.Close()
		}
	}
	switch {
	case out.LocalPath != "":
		media.URL, media.OfflineCopy = out.LocalPath, true
		media.Subtitles = localSidecars(ctx, media.URL)
		if local, ok := p.(*vfs.Local); ok {
			if origPath, err := local.PlaybackPath(ctx, name); err == nil && origPath != media.URL {
				media.Subtitles = mergeTrackedSubtitles(media.Subtitles, localSidecars(ctx, origPath))
			}
		}
	case providerErr != nil:
		return media, origin, providerErr
	default:
		if local, ok := p.(*vfs.Local); ok {
			media.URL, err = local.PlaybackPath(ctx, name)
			if err != nil {
				return media, origin, err
			}
			media.Subtitles = localSidecars(ctx, media.URL)
			break
		}
		// Plugin sources returning direct/HLS/DASH streams play straight through mpv
		// with their validated HTTP headers instead of forcing single-file Range proxying.
		if ps, ok := p.(*vfs.PluginSource); ok {
			resolved, routes, rerr := a.playbackStream(ctx, file, name, choice, ps)
			if forceStream {
				if rerr != nil {
					return media, origin, rerr
				}
				if !resolved.Direct {
					return media, origin, errors.New("selected source requires direct playback")
				}
			}
			// Source browser entries may have only an episode label for a name.
			// Ask after resolving so plugins can reuse the cached detail response.
			if file.ItemID == "" && file.EpisodeID == "" && ctx.Value(catalogPlaybackKey{}) == nil {
				if entry, err := ps.Stat(ctx, name); err == nil {
					media.Live = entry.Live
					media.Title = firstNonempty(strings.TrimSpace(entry.Meta["playback_title"]), entry.Name)
				}
			}
			if rerr == nil && resolved.Direct {
				media.URL = resolved.URL
				media.Routes = a.bindPlaybackChoices(ctx, ps, file, choice, routes)
				media.DirectStream = true
				media.HTTPHeaders = resolved.Headers
				media.HLS = strings.EqualFold(resolved.Format, "hls") || strings.EqualFold(resolved.Format, "m3u8")
				media.PreserveReferer = resolved.PreserveReferer
				media.AdFilter = resolved.AdFilter
				media.ExpiresAt = resolved.ExpiresAt
				media.AllowsStreamURL = ps.AllowsStreamURL
				if gw, gerr := a.gateway(); gerr == nil {
					subCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
					subs, serr := gw.OpenSidecars(subCtx, p, name)
					cancel()
					if serr != nil {
						mediaWarning("discover remote subtitles", serr)
					}
					for _, sub := range subs {
						streams = append(streams, sub.StreamSession)
						media.Subtitles = append(media.Subtitles, player.TrackedSubtitle{URL: sub.URL, Title: sub.Entry.Name,
							Language: sub.Language, Default: sub.Default || sub.Forced})
					}
				}
				break
			}
		}
		gw, err := a.gateway()
		if err != nil {
			return media, origin, err
		}
		stream, err := gw.Open(ctx, p, name)
		if err != nil {
			return media, origin, err
		}
		streams = append(streams, stream)
		media.URL, media.Loopback = stream.URL, true
		subCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		subs, err := gw.OpenSidecars(subCtx, p, name)
		cancel()
		if err != nil {
			mediaWarning("discover remote subtitles", err)
		}
		for _, sub := range subs {
			streams = append(streams, sub.StreamSession)
			media.Subtitles = append(media.Subtitles, player.TrackedSubtitle{URL: sub.URL, Title: sub.Entry.Name,
				Language: sub.Language, Default: sub.Default || sub.Forced})
		}
	}
	if progress, err := a.LibraryDB.GetWatchProgress(ctx, origin.key); err == nil &&
		!model.IsPlaylistProgressWatched(progress.PositionSec, progress.DurationSec, progress.Watched) {
		media.Resume = progress.PositionSec
	}
	return media, origin, nil
}

func (a *Application) prepareMediaSegments(media *player.TrackedMedia, provider vfs.SegmentProvider, itemID string) {
	life, done, err := a.startMediaWork()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(life, 3*time.Second)
	release := media.Release
	media.Release = func() {
		cancel()
		release()
	}
	result := make(chan []model.MediaSegment, 1)
	media.LoadSegments = func() []model.MediaSegment {
		select {
		case segments := <-result:
			return segments
		case <-ctx.Done():
			select {
			case segments := <-result:
				return segments
			default:
				return nil
			}
		}
	}
	go func() {
		defer done()
		defer close(result)
		defer cancel()
		remote, err := provider.GetMediaSegments(ctx, itemID)
		if err != nil || ctx.Err() != nil {
			return
		}
		segments := make([]model.MediaSegment, 0, len(remote))
		for _, segment := range remote {
			segments = append(segments, model.MediaSegment{
				Kind: model.SegmentKind(segment.Kind), Start: segment.StartSec, End: segment.EndSec, Label: segment.Label,
			})
		}
		result <- segments
	}()
}

func (a *Application) isMediaServer(ctx context.Context, id string) bool {
	row, err := a.LibraryDB.GetSource(ctx, id)
	if err != nil {
		return false
	}
	switch vfs.SourceKind(row.Kind) {
	case vfs.SourceJellyfin, vfs.SourceEmby, vfs.SourcePlex:
		return true
	}
	return false
}

func (a *Application) isLocalSource(ctx context.Context, id string) bool {
	row, err := a.LibraryDB.GetSource(ctx, id)
	return err == nil && vfs.SourceKind(row.Kind) == vfs.SourceLocal
}

func mergeTrackedSubtitles(primary, fallback []player.TrackedSubtitle) []player.TrackedSubtitle {
	if len(fallback) == 0 {
		return primary
	}
	seen := make(map[string]bool, len(primary))
	for _, sub := range primary {
		seen[strings.ToLower(sub.Title)] = true
		seen[sub.URL] = true
	}
	out := append([]player.TrackedSubtitle(nil), primary...)
	for _, sub := range fallback {
		if seen[strings.ToLower(sub.Title)] || seen[sub.URL] {
			continue
		}
		seen[strings.ToLower(sub.Title)] = true
		seen[sub.URL] = true
		out = append(out, sub)
	}
	return out
}

func localSidecars(ctx context.Context, filename string) []player.TrackedSubtitle {
	dir := filepath.Dir(filename)
	p, err := vfs.NewLocal("playback", dir)
	if err != nil {
		return nil
	}
	defer p.Close()
	found, err := vfs.FindSidecars(ctx, p, filepath.Base(filename))
	if err != nil {
		return nil
	}
	var out []player.TrackedSubtitle
	for _, sub := range found {
		local, err := p.PlaybackPath(ctx, sub.Entry.Path)
		if err == nil {
			out = append(out, player.TrackedSubtitle{URL: local, Title: sub.Entry.Name, Language: sub.Language, Default: sub.Forced})
		}
	}
	return out
}

// The player's callbacks only publish the latest checkpoint. The worker writes
// it in order and drains the final checkpoint before releasing its lease.
func (a *Application) trackMediaProgress(origin mediaOrigin) (func(player.TrackedProgress), func(), error) {
	life, done, err := a.startMediaWork()
	if err != nil {
		return nil, nil, err
	}
	var mu sync.Mutex
	var pending []player.TrackedProgress
	closed := false
	wake := make(chan struct{}, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	write := func(p player.TrackedProgress) {
		mu.Lock()
		if !closed {
			if n := len(pending); n != 0 && !pending[n-1].Final {
				p.Watched = p.Watched || pending[n-1].Watched
				p.Started = p.Started || pending[n-1].Started
				pending[n-1] = p
			} else {
				pending = append(pending, p)
			}
		}
		mu.Unlock()
		signal()
	}
	closeProgress := func() {
		mu.Lock()
		closed = true
		mu.Unlock()
		signal()
	}
	go func() {
		defer done()
		for {
			select {
			case <-wake:
			case <-life.Done():
				closeProgress()
			}
			mu.Lock()
			batch, finished := slices.Clone(pending), closed
			pending = pending[:0]
			mu.Unlock()
			for _, p := range batch {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := a.writeMediaProgress(ctx, origin, p)
				if err == nil {
					origin.catalog = nil
				} // The episode mapping is stored with the first successful checkpoint.
				mediaWarning("write playback progress", err)
				cancel()
			}
			if finished {
				return
			}
		}
	}()
	return write, closeProgress, nil
}

func (a *Application) writeMediaProgress(ctx context.Context, origin mediaOrigin, p player.TrackedProgress) error {
	now := time.Now()
	previous, err := a.LibraryDB.GetWatchProgress(ctx, origin.key)
	firstEntry := errors.Is(err, fs.ErrNotExist)
	if err != nil && !firstEntry {
		return err
	}
	watched := !p.Live && (p.Watched || previous.Watched)
	playedAt := p.RecordedAt
	if playedAt.IsZero() {
		playedAt = now
	}
	progress := library.WatchProgress{MediaKey: origin.key, PositionSec: p.Position,
		DurationSec: p.Duration, Watched: watched, LastPlayedAt: playedAt, UpdatedAt: now}
	if origin.catalog != nil {
		err = a.LibraryDB.PutCatalogProgress(ctx, *origin.catalog, progress)
	} else {
		err = a.LibraryDB.PutWatchProgress(ctx, progress)
	}
	if err != nil {
		return err
	}
	// Routine 5-second playing checkpoints persist to SQLite without forcing a
	// full WelcomeWindow rebuild on the shared main UI thread.
	if firstEntry || p.Started || p.Paused || p.Final || watched != previous.Watched ||
		(!p.Live && previous.PositionSec <= 0 && p.Position > 0) {
		a.media.changes.notify()
	}
	if p.Live {
		return nil
	}
	if h := a.pluginHosts; h != nil {
		event := map[string]any{"mediaKey": origin.key, "position": p.Position, "duration": p.Duration, "watched": p.Watched}
		h.emit("library.onProgress", event)
		if p.Watched && !previous.Watched {
			h.emit("library.onWatched", event)
		}
	}
	if p.Watched && p.Final && a.Config.Bool(config.KeyDownloadDeleteOnWatched) {
		err = a.Downloads.DeleteWatched(ctx, origin.source, origin.name, origin.key)
	} else {
		err = nil
	}
	if origin.server != nil {
		err = errors.Join(err, origin.server.ReportProgress(ctx, origin.serverItem, p.Position, p.Duration, p.Paused))
		if p.Watched && !previous.Watched {
			err = errors.Join(err, origin.server.MarkWatched(ctx, origin.serverItem, true))
		}
	}
	return err
}
