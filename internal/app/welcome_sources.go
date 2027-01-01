package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type downloadRateSample struct {
	doneBytes int64
	sampledAt time.Time
	speedBps  float64
}

type downloadRateTracker struct {
	mu      sync.Mutex
	samples map[string]downloadRateSample
}

type downloadRateSnapshot struct {
	speed int64
	eta   time.Duration
}

type activeDownloadProgress struct {
	done  int64
	total int64
}

func (t *downloadRateTracker) sample(active map[string]activeDownloadProgress, now time.Time) map[string]downloadRateSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.samples == nil {
		t.samples = make(map[string]downloadRateSample)
	}
	// Clean stale task IDs that are no longer actively downloading.
	for id := range t.samples {
		if _, ok := active[id]; !ok {
			delete(t.samples, id)
		}
	}
	out := make(map[string]downloadRateSnapshot, len(active))
	for id, cur := range active {
		prev, ok := t.samples[id]
		if !ok || cur.done < prev.doneBytes {
			t.samples[id] = downloadRateSample{doneBytes: cur.done, sampledAt: now}
			continue
		}
		speed := prev.speedBps
		dt := now.Sub(prev.sampledAt).Seconds()
		if dt >= 0.1 && cur.done > prev.doneBytes {
			inst := float64(cur.done-prev.doneBytes) / dt
			if speed <= 0 {
				speed = inst
			} else {
				speed = 0.35*inst + 0.65*speed
			}
			t.samples[id] = downloadRateSample{doneBytes: cur.done, sampledAt: now, speedBps: speed}
		} else if dt >= 5.0 && cur.done == prev.doneBytes {
			speed *= 0.5
			if speed < 1024 {
				speed = 0
			}
			t.samples[id] = downloadRateSample{doneBytes: cur.done, sampledAt: now, speedBps: speed}
		}
		snap := downloadRateSnapshot{speed: int64(speed)}
		if speed > 0 && cur.total > cur.done {
			snap.eta = time.Duration(float64(cur.total-cur.done) / speed * float64(time.Second))
		}
		out[id] = snap
	}
	return out
}

func (b welcomeSources) ListSources() []welcome.SourceItem {
	idx := (welcomeLibrary{b.welcomeBridge}).indexPtr()
	rows := idx.sourceRows
	counts := idx.sourceCounts
	out := make([]welcome.SourceItem, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.ID == "beeplayer.offline" {
			continue
		}
		// Skip stale plugin rows whose plugin is neither live nor configured with a PluginID.
		if row.Kind == string(vfs.SourcePlugin) {
			cfg, _ := sourceSettings(row)
			var live bool
			if b.app.VFSRegistry != nil {
				_, live = b.app.VFSRegistry.Get(row.ID)
			}
			if !live && cfg.PluginID == "" {
				continue
			}
		}
		view := b.sourceItem(row)
		view.ItemCount = counts[row.ID]
		out = append(out, view)
		seen[row.ID] = true
	}
	if b.app.VFSRegistry != nil {
		for _, p := range b.app.VFSRegistry.List() {
			if (p.Kind() == vfs.SourcePlugin || b.app.Plugins.InstallableSource(p.Kind())) && !seen[p.ID()] {
				// Home-only providers contribute rows, never media connections.
				if cp, ok := p.(vfs.CatalogProvider); ok {
					if caps, on := cp.CatalogCapabilities(); on && caps.Schema.Catalog != nil && caps.Schema.Catalog.HomeOnly {
						continue
					}
				}
				// A live subscription can precede the asynchronous SQLite
				// snapshot. Preserve its provider key and editable settings.
				m := &b.app.media
				m.sourceMu.Lock()
				row, configured := m.liveSources[p.ID()]
				m.sourceMu.Unlock()
				if !configured {
					row = library.Source{ID: p.ID(), Name: providerName(p), Kind: string(p.Kind())}
				}
				view := b.sourceItem(row)
				view.ItemCount = counts[p.ID()]
				out = append(out, view)
			}
		}
	}
	slices.SortFunc(out, func(a, b welcome.SourceItem) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (b welcomeSources) sourceItem(row library.Source) welcome.SourceItem {
	m := &b.app.media
	m.sourceMu.Lock()
	out := welcome.SourceItem{ID: row.ID, Name: row.Name, Kind: welcome.SourceKind(row.Kind), Endpoint: row.Endpoint,
		Status: welcome.SourceOffline, LastScanAt: m.scanTimes[row.ID], ScanDisabled: !row.ScanEnabled && row.Kind != string(vfs.SourcePlugin)}
	out.Config, _ = sourceSettings(row)
	if p, ok := m.sources.Get(row.ID); ok {
		out.ScanDisabled = out.ScanDisabled || !vfs.ScanAllowed(p)
		out.Status = welcome.SourceOnline
	}
	if err := m.sourceErrors[row.ID]; err != nil {
		out.Status = welcome.SourceError
		out.LastError = err.Error()
		if out.Kind == welcome.SourceLocal {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				out.LastError = i18n.T("welcome.sources.folderMissing")
			case errors.Is(err, fs.ErrPermission):
				out.LastError = i18n.T("welcome.sources.folderPermission")
			}
		}
	}
	if m.scans[row.ID] != nil {
		out.Status = welcome.SourceScanning
	}
	m.sourceMu.Unlock()
	if out.Kind == welcome.SourcePlugin && out.Config.PluginID != "" && b.app.pluginHosts != nil {
		p := b.app.sourcePlugin(out.Config.PluginID)
		switch {
		case p == nil && !bundledSourcePlugin(out.Config.PluginID):
			out.Status, out.ScanDisabled, out.LastError = welcome.SourceMissingPlugin, true, ""
		case p == nil || !p.Available() || p.State == plugin.StateReadyLazy || out.Status == welcome.SourceOffline:
			out.Status, out.ScanDisabled, out.LastError = welcome.SourceNeedsPlugin, true, ""
		}
		if meta, err := b.app.sourceBinding(out.Config); err == nil {
			if msg := meta.library.MigrationNotice(out.Config.PluginFields); msg != "" {
				out.Status = welcome.SourceError
				out.LastError = msg
				out.ScanDisabled = true
			}
		}
	}
	if b.app.Plugins.InstallableSource(vfs.SourceKind(row.Kind)) {
		if _, enabled := b.app.Plugins.NativeSource(vfs.SourceKind(row.Kind)); !enabled {
			out.Status, out.ScanDisabled, out.LastError = welcome.SourceMissingPlugin, true, ""
		}
	}
	if progress, ok := b.app.SourceScanProgress(row.ID); ok {
		view := toScanProgressView(progress)
		out.ScanProgress = &view
	} else if out.Status == welcome.SourceScanning {
		out.ScanProgress = &welcome.ScanProgressView{Phase: "scanning"}
	}
	return out
}

func (b welcomeSources) ListDir(ctx context.Context, sourceID, dir string) ([]welcome.BrowserEntry, error) {
	db, _, ok := b.db()
	if !ok {
		return nil, fs.ErrClosed
	}
	p, err := b.app.sourceProviderForUse(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	entries, err := p.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	tasks, err := db.ListDownloads(ctx)
	if err != nil {
		return nil, err
	}
	offline := make(map[string]bool)
	downloading := make(map[string]bool)
	for _, task := range tasks {
		if task.SourceID != sourceID || task.ParentID != "" {
			continue
		}
		switch task.State {
		case download.StateCompleted:
			offline[task.RemotePath] = true
		case download.StateRunning, download.StateQueued:
			downloading[task.RemotePath] = true
		}
	}
	out := make([]welcome.BrowserEntry, 0, len(entries))
	for _, row := range entries {
		artworkURL := row.ArtworkURL
		if p.Kind() != vfs.SourcePlugin {
			artworkURL = firstNonempty(artworkURL, row.Meta["artworkUrl"], row.Meta["poster"], row.Meta["logo"])
		}
		subtitle := firstNonempty(row.Subtitle, row.Meta["subtitle"], row.Meta["remarks"])
		item := welcome.BrowserEntry{SourceID: sourceID, Path: row.Path, Name: row.Name, IsDir: row.IsDir,
			Size: row.Size, ModTime: row.ModTime, MediaKind: welcome.MediaKind(firstNonempty(row.MediaKind, string(welcome.MediaOther))),
			ArtworkURL: artworkURL, Subtitle: subtitle,
			IsOffline: offline[row.Path], IsDownloading: downloading[row.Path]}
		if !row.IsDir {
			item.PlayURL = sourcePlayURL(sourceID, row.Path)
		}
		out = append(out, item)
	}
	return out, nil
}

func (b welcomeSources) AddSource(cfg welcome.SourceConfig) (welcome.SourceItem, error) {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return welcome.SourceItem{}, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 15*time.Second)
	defer cancel()
	row, err := b.app.AddVFSSource(ctx, cfg)
	if err == nil && b.app.SettingsWindow != nil {
		b.app.SettingsWindow.RefreshMediaViews()
	}
	return b.sourceItem(row), err
}

func (b welcomeSources) UpdateSource(id string, cfg welcome.SourceConfig) (welcome.SourceItem, error) {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return welcome.SourceItem{}, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 15*time.Second)
	defer cancel()
	row, err := b.app.UpdateVFSSource(ctx, id, cfg)
	if err == nil && b.app.SettingsWindow != nil {
		b.app.SettingsWindow.RefreshMediaViews()
	}
	return b.sourceItem(row), err
}

func (b welcomeSources) RemoveSource(id string) error {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 60*time.Second)
	defer cancel()
	err = b.app.DeleteVFSSource(ctx, id)
	if err == nil && b.app.SettingsWindow != nil {
		b.app.SettingsWindow.RefreshMediaViews()
	}
	return err
}

func (b welcomeSources) RescanSource(id string) error {
	if err := b.app.ensureMediaPlatform(); err != nil {
		return err
	}
	b.app.mediaBackground(func(ctx context.Context) { _, err := b.app.ScanSource(ctx, id); mediaWarning("scan source", err) })
	return nil
}

func (b welcomeSources) AuthenticateJellyfin(ctx context.Context, kind welcome.SourceKind, serverURL, username, password string) (string, string, error) {
	res, err := b.app.AuthenticateJellyfinSource(ctx, kind, serverURL, username, password)
	if err != nil {
		return "", "", err
	}
	return res.UserID, res.AccessToken, nil
}

func (b welcomeSources) StartPlexPIN(ctx context.Context) (int64, string, string, error) {
	pin, authURL, err := b.app.StartPlexAuthPIN(ctx)
	if err != nil {
		return 0, "", "", err
	}
	return pin.ID, pin.Code, authURL, nil
}

func (b welcomeSources) PollPlexPIN(ctx context.Context, pinID int64) (string, []welcome.PlexDiscoveredServer, bool, error) {
	token, rawServers, ready, err := b.app.PollPlexAuthPIN(ctx, pinID)
	if err != nil || !ready {
		return token, nil, ready, err
	}
	servers := make([]welcome.PlexDiscoveredServer, 0, len(rawServers))
	for _, srv := range rawServers {
		servers = append(servers, welcome.PlexDiscoveredServer{
			Name:  srv.Name,
			URL:   vfs.BestPlexConnectionURL(srv),
			Token: firstNonempty(srv.AccessToken, token),
			Owned: srv.Owned,
		})
	}
	return token, servers, true, nil
}

// SearchFiles keeps the combined, synchronous API for callers outside the grid.
// The grid searches the index immediately and schedules live sources separately.
func (b welcomeSources) SearchFiles(query string) []welcome.BrowserEntry {
	_, ctx, ok := b.db()
	if !ok {
		return nil
	}
	local := b.SearchLocalFiles(query)
	return append(local, b.searchPluginFiles(ctx, query, local, false)...)
}

func (b welcomeSources) SearchLocalFiles(query string) []welcome.BrowserEntry {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	idx := (welcomeLibrary{b.welcomeBridge}).indexPtr()
	var out []welcome.BrowserEntry
	retired := idx.retiredCatalogItems(b.app.libraryProviders())
	for i, searchPath := range idx.lazySearchPaths() {
		if !strings.Contains(searchPath, query) {
			continue
		}
		file := &idx.allFiles[i]
		if idx.retiredCatalogFile(file, retired) {
			continue
		}
		_, offline := idx.completedDownload(*file)
		out = append(out, welcome.BrowserEntry{SourceID: file.SourceID, Path: file.Path,
			Name: firstNonempty(file.DisplayName, path.Base(file.Path)), Size: file.Size, ModTime: file.ModTime,
			MediaKind: welcome.MediaVideo, PlayURL: filePlayURL(*file), IsOffline: offline, IsDownloading: idx.isDownloading(*file)})
		if len(out) == 50 {
			break
		}
	}
	return out
}

// SearchPluginFiles returns only the additional live hits, keeping indexed files
// first and deduplicating by source and path across the combined 50-file limit.
func (b welcomeSources) SearchPluginFiles(ctx context.Context, query string, local []welcome.BrowserEntry) []welcome.BrowserEntry {
	return b.searchPluginFiles(ctx, query, local, true)
}

func (b welcomeSources) searchPluginFiles(ctx context.Context, query string, local []welcome.BrowserEntry, libraryGrid bool) []welcome.BrowserEntry {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" || len(local) >= 50 || b.app.VFSRegistry == nil || ctx.Err() != nil {
		return nil
	}
	var out []welcome.BrowserEntry
	var idx welcomeLibraryIndex
	var seen map[sourcePathKey]bool
	for _, p := range b.app.VFSRegistry.List() {
		ps, ok := p.(*vfs.PluginSource)
		if !ok {
			continue
		}
		if caps, on := ps.CatalogCapabilities(); on && (libraryGrid && caps.Search || caps.Schema.Catalog != nil && caps.Schema.Catalog.HomeOnly) {
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		hits, err := ps.Search(sctx, query)
		cancel()
		if err != nil || len(hits) == 0 {
			continue
		}
		if seen == nil {
			idx = (welcomeLibrary{b.welcomeBridge}).index()
			seen = make(map[sourcePathKey]bool, len(local))
			for _, file := range local {
				seen[sourcePathKey{sourceID: file.SourceID, remotePath: file.Path}] = true
			}
		}
		for _, hit := range hits {
			sp := sourcePathKey{sourceID: ps.ID(), remotePath: hit.Path}
			if seen[sp] {
				continue
			}
			seen[sp] = true
			_, offline := idx.completedBySourcePath[sp]
			entry := welcome.BrowserEntry{
				SourceID:      ps.ID(),
				Path:          hit.Path,
				Name:          firstNonempty(hit.Name, path.Base(hit.Path)),
				IsDir:         hit.IsDir,
				Size:          hit.Size,
				ModTime:       hit.ModTime,
				MediaKind:     welcome.MediaKind(firstNonempty(hit.MediaKind, string(welcome.MediaOther))),
				ArtworkURL:    hit.ArtworkURL,
				Subtitle:      firstNonempty(hit.Subtitle, hit.Meta["subtitle"], hit.Meta["remarks"]),
				IsOffline:     offline,
				IsDownloading: idx.activeBySourcePath[sp],
			}
			if !hit.IsDir {
				entry.PlayURL = sourcePlayURL(ps.ID(), hit.Path)
			}
			out = append(out, entry)
			if len(local)+len(out) == 50 {
				return out
			}
		}
	}
	return out
}

func (b welcomeDownloads) ListTasks() []welcome.DownloadTaskView {
	idx := (welcomeLibrary{b.welcomeBridge}).indexPtr()
	tasks := idx.downloads
	if len(tasks) == 0 {
		return nil
	}

	activeProgress := make(map[string]activeDownloadProgress)
	for _, row := range tasks {
		if row.ParentID == "" && row.State == download.StateRunning {
			activeProgress[row.ID] = activeDownloadProgress{done: row.DoneBytes, total: row.TotalBytes}
		}
	}
	rates := b.app.media.downloadRates.sample(activeProgress, time.Now())

	out := make([]welcome.DownloadTaskView, 0, len(tasks))
	for _, row := range tasks {
		if row.ParentID != "" {
			continue
		}
		state := welcome.DownloadState(row.State)
		switch row.State {
		case download.StateRunning:
			state = welcome.DownloadActive
		case download.StateInterrupted:
			state = welcome.DownloadFailed
		}
		item := welcome.DownloadTaskView{
			ID:         row.ID,
			SourceID:   row.SourceID,
			SourceName: idx.sources[row.SourceID].Name,
			Title:      path.Base(row.RemotePath),
			RemotePath: row.RemotePath,
			Route:      row.Route,
			LocalPath:  row.LocalPath,
			DoneBytes:  row.DoneBytes,
			TotalBytes: row.TotalBytes,
			State:      state,
			Error:      row.Error,
		}
		if state == welcome.DownloadActive {
			if snap, ok := rates[row.ID]; ok {
				item.SpeedBytesPerSec = snap.speed
				item.ETA = snap.eta
			}
		}
		if state == welcome.DownloadCompleted {
			item.PlayURL = sourcePlayURL(row.SourceID, row.RemotePath)
			if row.SourceID == "beeplayer.offline" {
				item.PlayURL = filePlayURL(library.MediaFile{ID: "offline:" + row.ID})
			}
		}

		// Enrich with linked MediaItem / Episode metadata & artwork from the cached snapshot.
		file := idx.fileByID[row.OriginFileID]
		if file == nil && row.SourceID == "beeplayer.offline" {
			file = idx.fileByID["offline:"+row.ID]
		}
		if file == nil && row.SourceID != "" && row.RemotePath != "" {
			file = idx.fileBySourcePath[sourcePathKey{sourceID: row.SourceID, remotePath: row.RemotePath}]
		}
		if file != nil {
			itemID := file.ItemID
			if file.EpisodeID != "" {
				if ep := idx.lookupEpisode(file.EpisodeID); ep != nil {
					itemID = firstNonempty(itemID, ep.SeriesID)
				}
			}
			if original := idx.itemByID[itemID]; original != nil {
				display := idx.displayPlayback(library.PlaybackEntry{Item: *original, Episode: idx.lookupEpisode(file.EpisodeID)})
				mediaItem := display.Item
				item.MediaID = mediaItem.ID
				item.PosterKey = mediaItem.PosterKey
				if file.EpisodeID != "" {
					item.MediaKind = welcome.MediaSeries
					item.Title = firstNonempty(mediaItem.Title, item.Title)
					if ep := display.Episode; ep != nil {
						if strings.TrimSpace(ep.Title) != "" {
							item.Subtitle = fmt.Sprintf("S%d E%d · %s", ep.SeasonNum, ep.EpisodeNum, ep.Title)
						} else {
							item.Subtitle = fmt.Sprintf("S%d E%d", ep.SeasonNum, ep.EpisodeNum)
						}
						item.BackdropKey = firstNonempty(ep.StillKey, mediaItem.BackdropKey, mediaItem.PosterKey)
					} else {
						item.BackdropKey = firstNonempty(mediaItem.BackdropKey, mediaItem.PosterKey)
					}
				} else {
					item.MediaKind = welcome.MediaKind(mediaItem.Kind)
					item.Title = firstNonempty(mediaItem.Title, item.Title)
					if mediaItem.Kind == string(welcome.MediaVideo) {
						item.Subtitle = mediaItem.Creator
					} else if mediaItem.Year > 0 {
						item.Subtitle = fmt.Sprintf("%d", mediaItem.Year)
					}
					item.BackdropKey = firstNonempty(mediaItem.BackdropKey, mediaItem.PosterKey)
				}
			}
		}
		idx.enrichDownload(&item, row)
		out = append(out, item)
	}
	return out
}

func (b welcomeDownloads) ActiveCount() int {
	return (welcomeLibrary{b.welcomeBridge}).indexPtr().activeDownloads
}

func (b welcomeDownloads) Subscribe(fn func()) func() {
	off := b.welcomeBridge.Subscribe(fn)
	ctx, done, err := b.app.startMediaWork()
	if err != nil {
		return off
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		previous, _ := b.app.LibraryDB.ListDownloads(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rows, err := b.app.LibraryDB.ListDownloads(ctx)
				if err == nil && !reflect.DeepEqual(previous, rows) {
					previous = rows
					if b.app.media.welcomeIndex.useAsync(b.app) {
						b.app.media.welcomeIndex.scheduleRebuild(b.app, false)
					}
					fn()
				}
			}
		}
	}()
	return func() { off(); cancel() }
}

func (b welcomeDownloads) Enqueue(sourceID, name, _ string) error {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 30*time.Second)
	defer cancel()
	_, err = b.app.EnqueueDownload(ctx, sourceID, name)
	return err
}

func (a *Application) EnqueueDownload(ctx context.Context, sourceID, name string) ([]library.Download, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return a.enqueueDownload(ctx, sourceID, name, download.EnqueueOptions{})
}

func (a *Application) enqueueDownload(ctx context.Context, sourceID, name string, opts download.EnqueueOptions) ([]library.Download, error) {
	p, err := a.sourceProviderForUse(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if err := a.ensureProviderRow(ctx, p); err != nil {
		return nil, err
	}
	origin, err := a.LibraryDB.FindMediaFile(ctx, sourceID, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	opts.OriginFileID, opts.AutoDeleteOnWatched = origin.ID, a.Config.Bool(config.KeyDownloadDeleteOnWatched)
	rows, err := a.Downloads.Enqueue(ctx, sourceID, name, opts)
	a.media.changes.notify()
	return rows, err
}

func (b welcomeDownloads) Pause(id string) error {
	return b.control(id, (*download.Manager).Pause)
}
func (b welcomeDownloads) Resume(id string) error {
	return b.control(id, (*download.Manager).Resume)
}
func (b welcomeDownloads) Cancel(id string) error {
	return b.control(id, (*download.Manager).Cancel)
}
func (b welcomeDownloads) Delete(id string) error {
	return b.control(id, (*download.Manager).Delete)
}

func (b welcomeDownloads) control(id string, fn func(*download.Manager, context.Context, string) error) error {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 10*time.Second)
	defer cancel()
	err = fn(b.app.Downloads, ctx, id)
	b.app.media.changes.notify()
	return err
}
