package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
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
	return desktopRow{"path": e.Path, "name": e.Name, "isDir": e.IsDir, "kind": e.MediaKind, "live": e.Live, "hasArtwork": e.ArtworkURL != "", "subtitle": e.Subtitle, "size": e.Size}
}

func libraryEntry(item library.MediaItem) desktopRow {
	return desktopRow{"itemId": item.ID, "title": item.Title, "kind": item.Kind, "year": item.Year, "hasArtwork": item.PosterKey != "", "live": library.DecodeMediaMetadata(item.MetadataJSON).Live, "locked": item.ScrapeLocked}
}

func actionResult(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return desktopRow{"ok": true}, nil
}

func (a *Application) desktopCall(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p ipc.DesktopParams
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Offset < 0 || p.Limit < 0 || p.Limit > 100 {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments or page size (maximum 100)")
	}
	if p.Limit == 0 {
		p.Limit = 30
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
		a.pluginHosts.onUI(a.pluginsChanged)
		return desktopRow{"pluginId": loaded.Manifest.Identifier, "version": loaded.Manifest.Version, "state": loaded.State, "development": true}, nil
	case "plugin_unload_dev":
		restored, err := a.Plugins.UnloadDevelopment(id)
		if err != nil {
			return nil, err
		}
		a.pluginHosts.onUI(a.pluginsChanged)
		return desktopRow{"pluginId": id, "restored": restored}, nil
	case "plugin_sources":
		schemas := a.pluginSourceSchemas()
		providers := []desktopRow{}
		for _, b := range a.pluginHosts.list(id, "source") {
			meta := b.data.(pluginSourceMeta)
			row := desktopRow{"pluginId": meta.pluginID, "providerId": meta.key, "name": meta.name, "multiInstance": meta.multiInstance, "autoScan": meta.scanEnabled, "customMetadata": meta.call.Callbacks["0.getMetadata"] != nil, "search": meta.call.Callbacks["0.search"] != nil}
			if meta.scrape != nil {
				row["scrape"] = *meta.scrape
			}
			for _, s := range schemas {
				if s.PluginID == meta.pluginID {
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
			for key := range a.pluginSecretFieldKeys(id) {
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
			title := s.Title
			if strings.Contains(title, "://") {
				title = ""
			}
			rows = append(rows, desktopRow{"player": core.Label(), "title": title, "state": s.State.String(), "position": s.Position, "duration": s.Duration, "speed": s.Speed, "volume": s.Volume, "muted": s.Muted, "network": s.IsNetworkResource, "bytesPerSecond": s.CacheSpeed, "bufferedSeconds": s.DemuxCacheDuration, "cacheBytes": s.CacheUsed, "buffering": s.Buffering, "bufferPercent": s.CacheBufferingState, "format": s.FileFormat, "videoBitrate": s.VideoBitrate, "audioBitrate": s.AudioBitrate})
		}
		return desktopRow{"players": rows}, nil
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
				err = errors.New("could not open media")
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
			return nil, errors.New("no matching player")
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
		}
		return nil, errors.New("ERR_INVALID_REQUEST: expected resume, pause, stop, seek (seconds) or speed (multiplier)")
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
			return nil, errors.New("operation requires a plugin source")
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
		result, err := a.ScanSource(ctx, p.SourceID)
		if err != nil {
			return nil, err
		}
		return desktopRow{"visited": result.Visited, "updated": result.Updated, "skipped": result.Skipped, "scrapeFailed": result.ScrapeErr != nil}, nil
	case "source_play":
		return actionResult(a.PlayVFS(ctx, p.SourceID, p.Path))
	case "library_search":
		hits, err := a.Library.Search(ctx, p.Query, p.Limit)
		if err != nil {
			return nil, err
		}
		items := make([]desktopRow, 0, len(hits))
		for _, hit := range hits {
			row := libraryEntry(hit.Item)
			if hit.Episode != nil {
				row["episodeId"] = hit.Episode.ID
			}
			items = append(items, row)
		}
		return desktopRow{"items": items}, nil
	case "library_get":
		item, err := a.LibraryDB.GetMediaItem(ctx, p.ItemID)
		if err != nil {
			return nil, err
		}
		row := libraryEntry(item)
		row["overview"], row["creator"], row["rating"] = item.Overview, item.Creator, item.Rating
		return row, nil
	case "library_play":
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
		return desktopPage(rows, p, "downloads", func(d library.Download) desktopRow {
			return desktopRow{"downloadId": d.ID, "sourceId": d.SourceID, "state": d.State, "doneBytes": d.DoneBytes, "totalBytes": d.TotalBytes}
		}), nil
	case "download_control":
		switch p.Action {
		case "pause":
			return actionResult(a.Downloads.Pause(ctx, p.DownloadID))
		case "resume":
			return actionResult(a.Downloads.Resume(ctx, p.DownloadID))
		}
	}
	return nil, fmt.Errorf("ERR_INVALID_REQUEST: unsupported %s operation", req.Method)
}
