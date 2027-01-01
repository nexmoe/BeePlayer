package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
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
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaOrigin struct {
	catalog           *library.CatalogPlayback
	playbackURL       string
	paused            bool
	workWatched       bool
	workKey           string
	languageKeys      []string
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
	file, err := a.libraryPlaybackFile(ctx, files, itemID, episodeID)
	if err != nil {
		return err
	}
	return a.playMediaFile(ctx, file)
}

func (a *Application) libraryPlaybackFile(ctx context.Context, files []library.MediaFile, itemID, episodeID string) (library.MediaFile, error) {
	if episodeID == "" {
		episodes, err := a.LibraryDB.ListEpisodes(ctx, itemID)
		if err != nil {
			return library.MediaFile{}, err
		}
		for _, episode := range episodes {
			for _, file := range files {
				if file.EpisodeID == episode.ID && !file.IsLocalCopy {
					return file, nil
				}
			}
		}
	} else {
		episode, err := a.LibraryDB.GetEpisode(ctx, episodeID)
		if err != nil {
			return library.MediaFile{}, err
		}
		if episode.SeriesID != itemID {
			return library.MediaFile{}, errors.New("ERR_INVALID_REQUEST: episode does not belong to the requested series")
		}
	}
	for _, file := range files {
		if !file.IsLocalCopy && (episodeID != "" && file.EpisodeID == episodeID || episodeID == "" && file.ItemID == itemID) {
			return file, nil
		}
	}
	return library.MediaFile{}, fs.ErrNotExist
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
	choice := sourceChoiceFromContext(ctx)
	choice.sourceID = file.SourceID
	indexedSelection := &playbackSelection{choice: choice}
	ctx = context.WithValue(ctx, indexedSourceSelectionKey{}, indexedSelection)
	if p, live := a.VFSRegistry.Get(file.SourceID); file.SourceID != "" && (!live || p.Kind() == vfs.SourcePlugin) {
		if err := a.prepareExistingSource(ctx, file.SourceID); err != nil {
			name, cleanErr := vfs.CleanPath(file.Path)
			choice, _ := ctx.Value(playbackSourceKey{}).(string)
			if cleanErr != nil || a.DownloadResolver == nil ||
				ctx.Value(playbackRetryKey{}) != nil || ctx.Value(manualSourceKey{}) != nil {
				return err
			}
			local, resolveErr := a.DownloadResolver.ResolveRoute(ctx, file.SourceID, name, file.ID, choice)
			if resolveErr != nil || local.LocalPath == "" {
				return errors.Join(err, resolveErr)
			}
		}
	}
	media, err := a.buildTrackedMedia(ctx, file)
	if err != nil {
		return err
	}
	playlistItems, startIdx := a.buildSeriesPlaylist(ctx, file)
	keepSource := media.SourcePinned || media.Routes.HasChoices()
	if len(playlistItems) == 0 && keepSource && (media.DirectStream || media.Loopback) {
		playlistItems = []player.TrackedPlaylistItem{{
			PlaylistKey: media.HistoryURL, Title: media.Title, IsNetwork: true,
			SourcePinned: func() bool { return indexedSelection.get().pinned },
			Resolve: func(ctx context.Context) (player.TrackedMedia, error) {
				ctx = context.WithValue(ctx, indexedSourceSelectionKey{}, indexedSelection)
				return a.buildTrackedMedia(indexedSelection.get().playbackContext(ctx), file)
			},
		}}
		startIdx = 0
	}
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
		if strings.HasPrefix(item.ScopeKey, "series:work:") {
			media.ScopeKey, media.Title, media.Subtitle, media.ArtworkKey = item.ScopeKey, item.Title, item.Subtitle, item.ArtworkKey
		} else if media.ScopeKey == "" {
			media.ScopeKey = item.ScopeKey
		}
	}
	preparedCore, _ := ctx.Value(welcomePlaybackCoreKey{}).(*player.Core)
	if preparedCore != nil && ctx.Err() == nil {
		if err := preparedCore.Start(); err != nil {
			media.Close()
			return err
		}
	}
	err = a.commitPlayback(ctx, func() error {
		core := preparedCore
		if core == nil {
			core = a.coreForOpen(a.Config.Bool(config.KeyAlwaysOpenInNewWindow) && !platform.IsSingleWindow())
			if a.uiReady {
				if session := a.Sessions[core.ID]; session != nil {
					session.Main.CancelPlaybackPreparation()
				}
			}
		}
		var openErr error
		if (len(playlistItems) > 1 || ctx.Value(catalogPlaybackKey{}) != nil || keepSource) && startIdx >= 0 && startIdx < len(playlistItems) {
			openErr = core.OpenTrackedPlaylist(playlistItems, startIdx, media)
		} else {
			openErr = core.OpenTrackedMedia(media)
		}
		if openErr == nil && a.uiReady && preparedCore == nil {
			if session := a.Sessions[core.ID]; session != nil && !core.Info.Snapshot().InMiniPlayer {
				a.presentPlayer(session)
			}
		}
		return openErr
	})
	if err != nil {
		media.Close()
	}
	return err
}

func (a *Application) commitPlayback(ctx context.Context, open func() error) error {
	commit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if a.closing.Load() {
			return fs.ErrClosed
		}
		return open()
	}
	if !a.uiReady {
		return commit()
	}
	result := make(chan error, 1)
	var claimed atomic.Bool
	mygo.App.WhenReady(func() {
		if !claimed.Swap(true) {
			result <- commit()
		}
	})
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		// Once the UI has claimed the media, it may already own the streams.
		if claimed.Swap(true) {
			return <-result
		}
		return ctx.Err()
	}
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
	media.SourcePinned = sourceChoiceFromContext(ctx).pinned
	if src, err := a.LibraryDB.GetSource(ctx, origin.source); err == nil {
		media.HistorySource = src.Name
	}
	var workProgress library.WatchProgress
	var previousHistoryURL string
	if play, ok := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback); ok && play.Record.SourceID == origin.source && play.Episode.Path == origin.name {
		display := *play
		media.SubtitleTitleAlias = play.Record.Card.OriginalTitle
		if !play.Record.Card.Live {
			idx := (welcomeLibrary{welcomeBridge{app: a}}).catalogDetailIndex(ctx)
			media.SubtitleTitleAlias = subtitleWorkAlias(idx, library.CatalogItemID(play.Record.SourceID, play.Record.Card.ID), media.SubtitleTitleAlias)
			var view catalogView
			if session, ok := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession); ok {
				view = session.view
			}
			workProgress = catalogEpisodeWatch(play.Record.Card.MediaKind, play.Episode, idx.catalogWatchProgress(play.Record, view))
			origin.languageKeys = idx.languagePreferenceKeys(personalCatalogMedia(*play), origin.key)
			record, rows := a.catalogDisplay(idx, play.Record, []vfs.CatalogEpisode{play.Episode})
			display.Record, display.Episode = record, rows[0]
		}
		origin.catalog = &display
		item := catalogPlaylistItem(display.Record, display.Episode)
		media.HistoryURL = item.PlaylistKey
		media.Title, media.Subtitle, media.ArtworkKey = item.Title, item.Subtitle, item.ArtworkKey
		media.SubtitleTitleAlias = firstNonempty(media.SubtitleTitleAlias, display.Record.Card.OriginalTitle)
		media.ReleaseYear = display.Record.Card.Year
		media.SeriesID, media.EpisodeID, media.ScopeKey = item.SeriesID, item.EpisodeID, item.ScopeKey
		media.Live = play.Record.Card.Live
	} else if file.ItemID != "" || file.EpisodeID != "" {
		idx := (welcomeLibrary{welcomeBridge{app: a}}).catalogDetailIndex(ctx)
		workProgress = idx.indexedWatchForFile(file)
		personal := idx.indexedPersonalMedia(file.ItemID, firstNonempty(file.EpisodeID, file.ID))
		origin.languageKeys = idx.languagePreferenceKeys(personal, origin.key)
		previousHistoryURL = media.HistoryURL
		media.HistoryURL = historyURLWithWork(previousHistoryURL, personal)
		if ep := idx.lookupEpisode(file.EpisodeID); ep != nil {
			origin.workKey = ep.ID
		} else if item := idx.itemByID[file.ItemID]; item != nil && item.Kind == "movie" {
			origin.workKey = item.ID
		}
	}
	if workProgress.MediaKey != "" {
		own, _ := a.LibraryDB.GetWatchProgress(ctx, origin.key)
		p := mergeWatchProgress(own, workProgress)
		media.Resume = 0
		if !model.IsPlaylistProgressWatched(p.PositionSec, p.DurationSec, p.Watched) {
			media.Resume = p.PositionSec
		}
		origin.workWatched = p.Watched
	}
	closeStreams := media.Release
	origin.playbackURL = media.URL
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
	media.HistoryAliases = []string{filePlayURL(library.MediaFile{ID: origin.key})}
	if previousHistoryURL != "" && previousHistoryURL != media.HistoryURL {
		media.HistoryAliases = append(media.HistoryAliases, previousHistoryURL)
	}
	if media.OfflineCopy && media.HistoryURL != media.URL {
		media.HistoryAliases = append(media.HistoryAliases, media.URL)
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
					idx := (welcomeLibrary{welcomeBridge{app: a}}).indexPtr()
					row := idx.displayPlayback(library.PlaybackEntry{Item: series, Episode: &ep})
					ep = *row.Episode
					series = row.Item
					media.Title = formatEpisodePlaylistTitle(ep, file)
					media.Subtitle = series.Title
					media.SubtitleTitleAlias = subtitleWorkAlias(idx, series.ID, series.OriginalTitle)
					media.ReleaseYear = series.Year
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
			idx := (welcomeLibrary{welcomeBridge{app: a}}).indexPtr()
			item = idx.displayPlayback(library.PlaybackEntry{Item: item}).Item
			media.Title = firstNonempty(item.Title, file.DisplayName)
			media.SubtitleTitleAlias = subtitleWorkAlias(idx, item.ID, item.OriginalTitle)
			media.ReleaseYear = item.Year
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
	idx := (welcomeLibrary{welcomeBridge{app: a}}).catalogDetailIndex(ctx)
	ep := idx.lookupEpisode(file.EpisodeID)
	if ep == nil || idx.itemByID[ep.SeriesID] == nil {
		return nil, -1
	}
	series := *idx.itemByID[ep.SeriesID]
	target := idx.workIdentity(series.ID, itemDetailIdentity(series))
	matches := idx.matchingDetailItems(target, series.ID, "")
	matches = append(matches, detailMatch{row: series, meta: library.DecodeMediaMetadata(series.MetadataJSON)})
	selection, _ := ctx.Value(indexedSourceSelectionKey{}).(*playbackSelection)
	if selection == nil {
		selection = &playbackSelection{choice: sourceChoiceFromContext(ctx)}
	}

	queue := newWorkPlaylist(idx, series.ID, selection, idx.detailWatchProgress(target, matches))
	for _, e := range idx.seriesEpisodes(series.ID) {
		if e.ID == file.EpisodeID {
			queue.addIndexed(ctx, a, e, file, series, true)
			continue
		}
		var candidates []library.MediaFile
		for _, f := range idx.files[e.ID] {
			if !f.IsLocalCopy && (!selection.get().pinned || f.SourceID == file.SourceID) {
				candidates = append(candidates, f)
			}
		}
		if chosen, ok := pickMatchingEpisodeFile(candidates, file); ok {
			queue.addIndexed(ctx, a, e, chosen, series, false)
		}
	}
	return queue.build(ctx, a, 0)
}

func (a *Application) resolveVFSPlayback(ctx context.Context, file library.MediaFile) (player.TrackedMedia, mediaOrigin, error) {
	var media player.TrackedMedia
	var origin mediaOrigin
	if file.IsLocalCopy && file.OriginFileID == "" && file.SourceID == "beeplayer.offline" {
		local, err := a.DownloadResolver.DetachedCopy(ctx, file)
		if err != nil {
			return media, origin, err
		}
		origin = mediaOrigin{source: file.SourceID, name: file.Path, key: file.ID}
		media = player.TrackedMedia{
			URL: local, MediaKey: file.ID, HistoryURL: filePlayURL(file), OfflineCopy: true,
			HistoryName: firstNonempty(file.DisplayName, filepath.Base(local)), Subtitles: localSidecars(ctx, local),
			Release: func() {},
		}
		if p, err := a.LibraryDB.GetWatchProgress(ctx, file.ID); err == nil &&
			!model.IsPlaylistProgressWatched(p.PositionSec, p.DurationSec, p.Watched) {
			media.Resume = p.PositionSec
		}
		return media, origin, nil
	}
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
	choice, _ := ctx.Value(playbackSourceKey{}).(string)
	out, err := a.DownloadResolver.ResolveRoute(ctx, file.SourceID, name, file.ID, choice)
	if err != nil {
		return media, origin, err
	}
	reselect := ctx.Value(playbackRetryKey{}) != nil || ctx.Value(manualSourceKey{}) != nil
	forceStream := choice != "" || reselect
	if reselect {
		out.LocalPath = ""
	}
	var providerErr error
	p, _ := a.VFSRegistry.Get(file.SourceID)
	if out.LocalPath == "" || p == nil && (a.isMediaServer(ctx, file.SourceID) || a.isLocalSource(ctx, file.SourceID)) {
		p, providerErr = a.sourceProvider(ctx, file.SourceID)
	}
	origin = mediaOrigin{source: file.SourceID, name: name, key: out.OriginFileID}
	media.HistoryURL = sourcePlayURL(origin.source, origin.name)
	media.HistoryName = firstNonempty(file.DisplayName, path.Base(name))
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
	media.MediaKey = origin.key
	if progress, err := a.LibraryDB.GetWatchProgress(ctx, origin.key); err == nil &&
		!model.IsPlaylistProgressWatched(progress.PositionSec, progress.DurationSec, progress.Watched) {
		media.Resume = progress.PositionSec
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
			if origPath, err := local.PlaybackPath(ctx, name); err == nil {
				media.HistoryURL = origPath
				media.MediaKey = origPath
				if origPath != media.URL {
					media.Subtitles = mergeTrackedSubtitles(media.Subtitles, localSidecars(ctx, origPath))
				}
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
			media.HistoryURL = media.URL
			media.MediaKey = media.URL
			media.Subtitles = localSidecars(ctx, media.URL)
			break
		}
		// Plugin sources returning direct/HLS/DASH streams play straight through mpv
		// with their validated HTTP headers instead of forcing single-file Range proxying.
		if ps, ok := p.(*vfs.PluginSource); ok {
			play, _ := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
			session, _ := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
			retrying := player.IsPlaybackRetry(ctx)
			if session != nil && play != nil && play.Record.SourceID == file.SourceID && play.Episode.Path == name &&
				(retrying || len(play.Episode.Sources) == 0) && !sourceChoiceFromContext(ctx).pinned && ctx.Value(playbackRetryKey{}) == nil {
				ep, err := session.playbackEpisode(ctx, a, play.Episode, retrying)
				if err != nil {
					return media, origin, err
				}
				ctx = session.withEpisode(ctx, ep, "")
			}
			resolved, routes, rerr := a.playbackStream(ctx, file, name, choice, ps, media.Resume)
			if rerr != nil && (forceStream || ctx.Value(catalogPlaybackKey{}) != nil) {
				// The Range gateway would call the same resolver later.
				// Surface a catalog resolution error before accepting the route.
				return media, origin, rerr
			}
			if forceStream {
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
				media.Routes = a.bindPlaybackChoices(ctx, ps, file, choice, routes, resolved.sites)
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
		media.URL, media.FileVersion, media.Loopback = stream.URL, stream.FileVersion, true
		if filename, err := url.PathUnescape(path.Base(stream.URL)); err == nil && file.DisplayName == "" {
			media.HistoryName = filename
		}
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
	return vfs.SourceKind(row.Kind).IsMediaServer()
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
			if n := len(pending); n != 0 && !pending[n-1].Final && pending[n-1].Paused == p.Paused {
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
				origin.paused = p.Paused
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
	watched := !p.Live && (p.Watched || previous.Watched || origin.workWatched)
	playedAt := p.RecordedAt
	if playedAt.IsZero() {
		playedAt = now
	}
	progress := library.WatchProgress{MediaKey: origin.key, PositionSec: p.Position,
		DurationSec: p.Duration, Watched: watched, LastPlayedAt: playedAt, UpdatedAt: now}
	if origin.catalog != nil {
		err = a.LibraryDB.PutCatalogProgress(ctx, *origin.catalog, progress)
	} else if origin.workKey != "" && !p.Live {
		err = a.LibraryDB.PutIndexedWatchProgress(ctx, progress, origin.workKey)
	} else {
		err = a.LibraryDB.PutWatchProgress(ctx, progress)
	}
	if err != nil {
		return err
	}
	if p.Started && !p.Final && !p.Live && a.SyncV2 != nil && origin.playbackURL != "" {
		a.restoreTrackLanguages(origin, a.SyncV2.preferredTrackLanguages(ctx, origin.languageKeys, origin.key))
	}
	// Only the first paused checkpoint is an event. Subsequent paused
	// time-pos updates are seeks. A final checkpoint closes the old episode
	// before a playlist switch, or ends playback entirely.
	if a.SyncV2 != nil && (p.Final || p.Paused && !origin.paused && !p.Started) {
		event := syncv2.PlaybackPause
		if p.Final {
			event = syncv2.PlaybackExit
		}
		for _, core := range a.Players.All() {
			snapshot := core.Info.Snapshot()
			if origin.playbackURL == "" || snapshot.CurrentURL != origin.playbackURL {
				continue
			}
			if snapshot.Seeking && !p.Final {
				event = ""
				break
			}
			langs := watchLanguages{}
			for _, track := range snapshot.AudioTracks {
				if track.ID == snapshot.AID {
					langs.Audio = track.Lang
				}
			}
			for _, track := range snapshot.SubTracks {
				if track.ID == snapshot.SID {
					langs.Sub = track.Lang
				}
			}
			if !p.Live && langs != (watchLanguages{}) {
				mediaWarning("remember track languages", a.SyncV2.remember(ctx, origin.key, langs))
				if origin.workKey != "" && origin.workKey != origin.key {
					mediaWarning("remember episode track languages", a.SyncV2.remember(ctx, origin.workKey, langs))
				}
			}
			break
		}
		if event != "" && a.Config.Bool(config.KeySyncV2DomainPlayback) {
			a.SyncV2.playbackChanged(ctx, origin.key, event)
		}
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
	if origin.server != nil && !origin.server.Kind().LocalProgressOnly() {
		err = errors.Join(err, origin.server.ReportProgress(ctx, origin.serverItem, p.Position, p.Duration, p.Paused))
		if p.Watched && !previous.Watched {
			err = errors.Join(err, origin.server.MarkWatched(ctx, origin.serverItem, true))
		}
	}
	return err
}

// Track IDs are file-local. Prefer an existing selection in the right
// language and leave disabled subtitles and the secondary slot alone.
func matchingLanguage(tracks []model.Track, lang string, current, excluded int) int {
	if lang == "" {
		return 0
	}
	match := 0
	for _, track := range tracks {
		if track.ID <= 0 || track.ID == excluded || !strings.EqualFold(track.Lang, lang) {
			continue
		}
		if track.ID == current {
			return 0
		}
		if match == 0 {
			match = track.ID
		}
	}
	return match
}

func (a *Application) restoreTrackLanguages(origin mediaOrigin, langs watchLanguages) {
	if langs == (watchLanguages{}) {
		return
	}
	for _, core := range a.Players.All() {
		s := core.Info.Snapshot()
		if s.CurrentURL != origin.playbackURL {
			continue
		}
		if id := matchingLanguage(s.AudioTracks, langs.Audio, s.AID, 0); id > 0 {
			mediaWarning("restore audio language", core.SetTrack(model.TrackAudio, id))
		}
		if id := matchingLanguage(s.SubTracks, langs.Sub, s.SID, s.SecondSID); id > 0 && s.SID > 0 && s.SubVisible {
			mediaWarning("restore subtitle language", core.SetTrack(model.TrackSub, id))
		}
		return
	}
}
