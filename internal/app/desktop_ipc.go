package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type desktopRow = map[string]any

func desktopPage[T any](rows []T, p ipc.DesktopParams, key string, project func(T) desktopRow) desktopRow {
	start := min(p.Offset, len(rows))
	end := start + min(p.Limit, len(rows)-start)
	page := make([]desktopRow, 0, end-start)
	for _, row := range rows[start:end] {
		page = append(page, project(row))
	}
	out := desktopRow{key: page, "total": len(rows)}
	if end < len(rows) {
		out["nextOffset"] = end
	}
	return out
}

func catalogEntry(e vfs.Entry) desktopRow {
	return desktopRow{"library": e.Classification, "path": e.Path, "name": e.Name, "isDir": e.IsDir, "kind": e.MediaKind, "live": e.Live, "hasArtwork": e.ArtworkURL != "", "subtitle": e.Subtitle, "size": e.Size}
}

func libraryEntry(item library.MediaItem) desktopRow {
	return desktopRow{"itemId": item.ID, "detailUrl": (model.MediaLink{ItemID: item.ID}).URL(), "title": item.Title, "kind": item.Kind, "year": item.Year, "hasArtwork": item.PosterKey != "", "live": library.DecodeMediaMetadata(item.MetadataJSON).Live, "locked": item.ScrapeLocked}
}

func (a *Application) desktopLibraryHits(ctx context.Context, query string, limit int) ([]library.SearchResult, error) {
	hits, err := a.Library.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	if providers := a.libraryProviders().groupedMovies(); len(providers) > 0 && len(hits) > 0 {
		idx := (welcomeLibrary{welcomeBridge{app: a}}).index()
		hits = idx.groupMovieHits(hits, providers)
	}
	return hits, nil
}

func (a *Application) desktopMediaLinks(ctx context.Context, queries []string) (desktopRow, error) {
	if len(queries) == 0 || len(queries) > ipc.MaxMediaLinkQueries {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: expected 1 to %d title queries", ipc.MaxMediaLinkQueries)
	}
	results := make([]desktopRow, 0, len(queries))
	for _, query := range queries {
		query = strings.TrimSpace(query)
		searchURL := (model.MediaLink{Query: query}).URL()
		if searchURL == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: expected a nonempty title of at most 256 characters")
		}
		hits, err := a.desktopLibraryHits(ctx, query, 30)
		if err != nil {
			return nil, err
		}
		title := model.NormalizeWorkTitle(query)
		matches := make([]desktopRow, 0)
		for _, hit := range hits {
			if hit.Episode == nil && (model.NormalizeWorkTitle(hit.Item.Title) == title || model.NormalizeWorkTitle(hit.Item.OriginalTitle) == title) {
				matches = append(matches, libraryEntry(hit.Item))
			}
		}
		results = append(results, desktopRow{"query": query, "searchUrl": searchURL, "matches": matches})
	}
	return desktopRow{"results": results}, nil
}

func actionResult(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return desktopRow{"ok": true}, nil
}

func (a *Application) desktopCall(ctx context.Context, req ipc.DevRequest) (any, error) {
	if res, handled, err := a.desktopPluginCall(ctx, req); handled {
		return res, err
	}
	if res, handled, err := a.desktopSettingsCall(ctx, req); handled {
		return res, err
	}
	var p ipc.DesktopParams
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Offset < 0 || p.Limit < 0 || p.Limit > 100 || p.Season != nil && *p.Season < 0 {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments or page size (maximum 100)")
	}
	if p.Limit == 0 {
		p.Limit = 30
	}
	if ipc.IsPlaybackWindowTool(req.Method) {
		return a.desktopPlaybackWindowTool(ctx, req, p.Player)
	}
	id := req.PluginID
	switch req.Method {
	case "plugin_load_dev":
		if !filepath.IsAbs(p.Dir) {
			return nil, errors.New("ERR_INVALID_REQUEST: absolute checkout directory required")
		}
		loaded, err := a.Plugins.LoadDevelopment(p.Dir)
		if err != nil {
			return nil, err
		}
		if a.LibraryDB != nil {
			_ = a.LibraryDB.ClearDevCatalogDetails(ctx, loaded.Manifest.Identifier)
		}
		a.pluginHosts.onUI(a.pluginsChanged)
		return desktopRow{"pluginId": loaded.Manifest.Identifier, "version": loaded.Manifest.Version, "state": loaded.State, "development": true}, nil
	case "plugin_unload_dev":
		restored, err := a.Plugins.UnloadDevelopment(id)
		if err != nil {
			return nil, err
		}
		if a.LibraryDB != nil {
			_ = a.LibraryDB.ClearDevCatalogDetails(ctx, id)
		}
		a.pluginHosts.onUI(a.pluginsChanged)
		return desktopRow{"pluginId": id, "restored": restored}, nil
	case "plugin_sources":
		if id != "" {
			if pl := a.Plugins.Plugin(id); pl != nil && pl.Available() && pl.State == plugin.StateReadyLazy {
				_ = a.Plugins.ActivateOnDemand(id)
			}
		}
		schemas := a.pluginSourceSchemas()
		providers := []desktopRow{}
		for _, b := range a.pluginHosts.list(id, "source") {
			meta := b.data.(pluginSourceMeta)
			row := desktopRow{
				"pluginId":       meta.pluginID,
				"providerId":     meta.key,
				"name":           meta.name,
				"multiInstance":  meta.multiInstance,
				"autoScan":       meta.scanEnabled,
				"customMetadata": meta.call.Callbacks["0.getMetadata"] != nil,
				"search":         meta.call.Callbacks["0.search"] != nil,
				"catalogBrowse":  meta.call.Callbacks["0.queryCatalog"] != nil,
				"catalogSearch":  meta.call.Callbacks["0.searchCatalog"] != nil,
				"catalogDetail":  meta.call.Callbacks["0.getCatalogDetail"] != nil,
			}
			if len(meta.library.Categories)+len(meta.library.Filters) > 0 || meta.library.Catalog != nil || meta.library.Layout != nil {
				row["library"] = meta.library
			}
			if meta.scrape != nil {
				row["scrape"] = *meta.scrape
			}
			for _, s := range schemas {
				if s.PluginID == meta.pluginID && (s.ProviderKey == "" || s.ProviderKey == meta.key) {
					row["fields"] = s.Fields
					break
				}
			}
			providers = append(providers, row)
		}
		return desktopRow{"providers": providers}, nil
	case "plugin_source_preview":
		if id == "" {
			return nil, fs.ErrInvalid
		}
		if err := a.Plugins.TriggerActivation("onSource:" + id); err != nil {
			return nil, err
		}
		for _, b := range a.pluginHosts.list(id, "source") {
			if p.ProviderID != "" && b.key != p.ProviderID {
				continue
			}
			for key := range a.pluginSecretFieldKeys(id, b.key) {
				a.Plugins.RegisterSecret(id, p.Config[key])
			}
			preview, err := buildPluginVFSProvider("preview-"+mediaID(), "", p.Config, b.data.(pluginSourceMeta))
			if err != nil {
				return nil, err
			}
			defer preview.Close()

			rows, err := preview.List(ctx, p.Path)
			if err != nil {
				return nil, err
			}
			return desktopPage(rows, p, "entries", catalogEntry), nil
		}
		return nil, errors.New("no registered source for this plugin")
	case "player_list":
		rows := []desktopRow{}
		for _, core := range a.Players.All() {
			s := core.Info.Snapshot()
			title := s.DisplayTitle(false)
			if strings.Contains(title, "://") {
				title = ""
			}
			row := desktopRow{
				"player": core.Label(), "title": title, "state": s.State.String(), "position": s.Position, "duration": s.Duration,
				"live": s.Live, "seekable": s.CanSeek(), "speed": s.Speed, "volume": s.Volume, "muted": s.Muted,
				"network": s.IsNetworkResource, "bytesPerSecond": s.CacheSpeed, "bufferedSeconds": s.DemuxCacheDuration,
				"quality": s.Quality, "cacheBytes": s.CacheUsed, "buffering": s.Buffering, "bufferPercent": s.CacheBufferingState,
				"format": s.FileFormat, "videoBitrate": s.VideoBitrate, "audioBitrate": s.AudioBitrate,
			}
			if s.PlaybackFailure != nil {
				row["playbackError"] = desktopRow{"code": "ERR_PLAYBACK_OPEN", "retryable": s.PlaybackFailure.CanRetry()}
			}
			rows = append(rows, row)
		}
		return desktopRow{"players": rows}, nil
	case "player_network", "player_network_limit":
		core := a.pluginHosts.player(plugin.HostCall{Instance: p.Player})
		if core == nil {
			return nil, errDesktopPlayer
		}
		if req.Method == "player_network_limit" {
			if p.Value == nil {
				return nil, errors.New("ERR_INVALID_REQUEST: expected integer KiB/s")
			}
			if err := core.LimitStream(*p.Value); err != nil {
				return nil, err
			}
		}
		s := core.Info.Snapshot()
		s.Quality.BytesLimit = core.StreamLimit()
		return desktopRow{
			"player": core.Label(), "generation": s.PlaybackGeneration, "state": s.State.String(), "live": s.Live,
			"position": s.Position, "network": s.IsNetworkResource, "speed": s.Speed,
			"bytesPerSecond": s.CacheSpeed, "bufferedSeconds": s.DemuxCacheDuration, "buffering": s.Buffering,
			"format": s.FileFormat, "videoBitrate": s.VideoBitrate, "audioBitrate": s.AudioBitrate,
			"droppedFrames": s.DroppedFrames, "avSync": s.AVSync, "quality": s.Quality,
		}, nil
	case "player_open":
		u, err := url.Parse(p.Path)
		if !filepath.IsAbs(p.Path) && (err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http")) {
			return nil, errors.New("ERR_INVALID_REQUEST: use an absolute media path or HTTP(S) URL")
		}
		done := make(chan error, 1)
		a.pluginHosts.onUI(func() {
			if ctx.Err() != nil {
				done <- ctx.Err()
				return
			}
			_, err := a.openRequest(ipc.OpenRequest{Files: []string{p.Path}})
			if err != nil {
				err = errors.New("ERR_PLAYBACK_OPEN: could not open media")
			}
			done <- err
		})
		select {
		case err := <-done:
			return actionResult(err)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	case "player_control":
		core := a.pluginHosts.player(plugin.HostCall{Instance: p.Player})
		if core == nil {
			return nil, errDesktopPlayer
		}
		switch p.Action {
		case "resume":
			return actionResult(core.Resume())
		case "pause":
			return actionResult(core.Pause())
		case "stop":
			return actionResult(core.Stop())
		case "seek":
			if p.Value != nil && *p.Value >= 0 {
				return actionResult(core.SeekTo(*p.Value))
			}
		case "speed":
			if p.Value != nil && *p.Value > 0 {
				return actionResult(core.SetSpeed(*p.Value))
			}
		case "volume":
			if p.Value != nil && *p.Value >= 0 && *p.Value <= 100 {
				return actionResult(core.SetVolume(*p.Value))
			}
		case "mute", "unmute":
			return actionResult(core.SetMuted(p.Action == "mute"))
		case "audio_track":
			return actionResult(desktopTrackChoice(core, model.TrackAudio, core.Info.Snapshot().AudioTracks, p.Value))
		case "subtitle_track":
			return actionResult(desktopTrackChoice(core, model.TrackSub, core.Info.Snapshot().SubTracks, p.Value))
		case "next":
			return actionResult(core.PlaylistNext())
		case "previous":
			return actionResult(core.PlaylistPrev())
		case "chapter":
			if p.Value != nil && *p.Value >= 0 && math.Trunc(*p.Value) == *p.Value && *p.Value < float64(len(core.Info.Snapshot().Chapters)) {
				return actionResult(core.PlayChapter(int(*p.Value)))
			}
		}
		return nil, errors.New("ERR_INVALID_REQUEST: invalid player action or value")
	case "player_tracks", "player_playlist", "player_playlist_edit", "player_chapters", "player_transcripts", "player_transcript", "player_capture", "player_clip",
		"player_subtitle_search", "player_subtitle_apply":
		return a.desktopPlayerTool(ctx, req, p)
	case "cast_devices", "cast_status", "cast_control":
		var cast struct{ Index, Seconds *int }
		if err := json.Unmarshal(req.Params, &cast); err != nil {
			return nil, fs.ErrInvalid
		}
		return a.desktopCast(req.Method, p.Action, p.Player, cast.Index, cast.Seconds)
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	switch req.Method {
	case "source_list":
		rows, err := a.LibraryDB.ListSources(ctx)
		if err != nil {
			return nil, err
		}
		return desktopPage(rows, p, "sources", func(row library.Source) desktopRow {
			cfg, _ := sourceSettings(row)
			_, active := a.SourceScanProgress(row.ID)
			return desktopRow{"sourceId": row.ID, "pluginId": cfg.PluginID, "name": row.Name, "kind": row.Kind, "autoScan": row.ScanEnabled, "scanning": active}
		}), nil
	case "source_browse", "source_search", "source_resolve":
		source, err := a.sourceProvider(ctx, p.SourceID)
		if err != nil {
			return nil, err
		}
		if req.Method == "source_browse" {
			rows, err := source.List(ctx, p.Path)
			if err != nil {
				return nil, err
			}
			return desktopPage(rows, p, "entries", catalogEntry), nil
		}
		ps, ok := source.(*vfs.PluginSource)
		if !ok {
			return nil, errors.New("ERR_UNSUPPORTED: operation requires a plugin source")
		}
		if req.Method == "source_search" {
			rows, err := ps.Search(ctx, p.Query)
			if err != nil {
				return nil, err
			}
			return desktopPage(rows, p, "entries", catalogEntry), nil
		}
		stream, err := ps.ResolvePlaybackStream(ctx, p.Path)
		if err != nil {
			return nil, err
		}
		u, err := url.Parse(stream.URL)
		if err != nil {
			return nil, fs.ErrInvalid
		}
		return desktopRow{"host": u.Host, "scheme": u.Scheme, "direct": stream.Direct, "format": stream.Format, "variantCount": len(stream.Variants)}, nil
	case "source_scan":
		result, err := a.scanSourcePath(ctx, p.SourceID, p.Path)
		if err != nil {
			return nil, err
		}
		return desktopRow{"visited": result.Visited, "updated": result.Updated, "skipped": result.Skipped, "scrapeFailed": result.ScrapeErr != nil}, nil
	case "source_scan_start":
		return a.startDesktopScan(ctx, p)
	case "source_scan_status", "source_scan_cancel":
		return a.desktopScanStatus(req.Method, req.Params)
	case "source_play":
		return actionResult(a.PlayVFS(ctx, p.SourceID, p.Path))
	case "media_links":
		return a.desktopMediaLinks(ctx, p.Queries)
	case "media_search":
		return a.desktopMediaSearch(ctx, req.Params, p.Limit)
	case "library_list":
		return a.desktopLibraryList(req.Params, p)
	case "library_continue":
		return a.desktopLibraryContinue(p), nil
	case "library_history":
		return desktopPage(a.History.Entries(), p, "items", func(entry model.HistoryEntry) desktopRow {
			title := entry.Name
			if strings.Contains(title, "://") {
				title = ""
			} else if filepath.IsAbs(title) {
				title = filepath.Base(title)
			}
			return desktopRow{"title": title, "sourceName": entry.SourceName, "lastPlayedAt": entry.Date,
				"positionSec": entry.Progress.Seconds(), "durationSec": entry.Duration.Seconds(),
				"watched": model.IsPlaylistProgressWatched(entry.Progress.Seconds(), entry.Duration.Seconds(), false)}
		}), nil
	case "library_resume":
		return a.desktopLibraryResume(ctx, req.Params)
	case "library_set_state":
		return a.desktopLibraryState(ctx, req.Params, p)
	case "library_search":
		hits, err := a.desktopLibraryHits(ctx, p.Query, p.Limit)
		if err != nil {
			return nil, err
		}
		items := make([]desktopRow, 0, len(hits))
		for _, hit := range hits {
			row := libraryEntry(hit.Item)
			if hit.Episode != nil {
				row["episodeId"] = hit.Episode.ID
				row["episodeDetailUrl"] = (model.MediaLink{ItemID: hit.Item.ID, EpisodeID: hit.Episode.ID}).URL()
			}
			items = append(items, row)
		}
		return desktopRow{"items": items}, nil
	case "library_get":
		item, err := a.LibraryDB.GetMediaItem(ctx, p.ItemID)
		if err != nil {
			return nil, err
		}
		var versions []desktopRow
		if item.Kind == "movie" {
			lib := welcomeLibrary{welcomeBridge{app: a}}
			idx := lib.index()
			idx.providers = a.libraryProviders()
			if g := idx.movieGroup(item.ID); g != nil {
				item = g.item
			}
			if det, ok := lib.GetDetail(item.ID); ok && len(det.Versions) > 1 {
				for _, v := range det.Versions {
					versions = append(versions, desktopRow{"versionId": v.ID, "label": v.Label, "offline": v.IsLocalCopy})
				}
			}
		}
		row := libraryEntry(item)
		if len(versions) > 0 {
			row["versions"] = versions
		}
		meta := library.DecodeMediaMetadata(item.MetadataJSON)
		row["library"], row["hasBackdrop"], row["runtimeSec"] = a.libraryProviders().classify(meta.PluginLibrary), item.BackdropKey != "", meta.RuntimeSec
		row["originalTitle"], row["genres"], row["countries"] = item.OriginalTitle, meta.Genres, meta.Countries
		row["status"], row["tagline"], row["directors"], row["cast"] = meta.Status, meta.Tagline, meta.Directors, meta.Cast
		row["overview"], row["creator"], row["rating"] = item.Overview, item.Creator, item.Rating
		if item.Kind == "series" {
			lib := welcomeLibrary{welcomeBridge{app: a}}
			if detail, ok := lib.GetDetail(item.ID); ok {
				desktopLibraryEpisodes(detail, p, row)
			}
		}
		return row, nil
	case "library_play":
		if p.VersionID != "" {
			return actionResult(a.playLibraryEpisodeVersion(ctx, p.ItemID, p.EpisodeID, p.VersionID))
		}
		return actionResult(a.PlayMediaItem(ctx, p.ItemID, p.EpisodeID))
	case "library_match_candidates":
		rows, err := a.SearchRematchCandidates(ctx, p.ItemID, p.Query)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			rows[i].PosterURL = ""
		}
		return desktopRow{"candidates": rows}, nil
	case "library_rematch":
		return actionResult(a.ApplyRematch(ctx, p.ItemID, p.ProviderID, p.ExternalID, p.Lock))
	case "downloads_list":
		rows, err := a.LibraryDB.ListDownloads(ctx)
		if err != nil {
			return nil, err
		}
		return desktopPage(rows, p, "downloads", desktopDownloadRow), nil
	case "download_start":
		rows, err := a.EnqueueDownload(ctx, p.SourceID, p.Path)
		if err != nil {
			return nil, err
		}
		return desktopPage(rows, p, "downloads", desktopDownloadRow), nil
	case "download_get":
		d, err := a.LibraryDB.GetDownload(ctx, p.DownloadID)
		if err != nil {
			return nil, err
		}
		children, err := a.LibraryDB.ListDownloadChildren(ctx, p.DownloadID)
		if err != nil {
			return nil, err
		}
		out := desktopPage(children, p, "children", desktopDownloadRow)
		out["download"] = desktopDownloadRow(d)
		return out, nil
	case "download_control":
		switch p.Action {
		case "pause":
			return actionResult(a.Downloads.Pause(ctx, p.DownloadID))
		case "resume":
			return actionResult(a.Downloads.Resume(ctx, p.DownloadID))
		case "cancel":
			return actionResult(a.Downloads.Cancel(ctx, p.DownloadID))
		}
	}
	return nil, fmt.Errorf("ERR_INVALID_REQUEST: unsupported %s operation", req.Method)
}
