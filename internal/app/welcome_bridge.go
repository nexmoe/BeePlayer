package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"maps"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaChanges struct {
	mu        sync.Mutex
	next      uint64
	listeners map[uint64]func()
}

func (m *mediaChanges) subscribe(fn func()) func() {
	m.mu.Lock()
	if m.listeners == nil {
		m.listeners = make(map[uint64]func())
	}
	m.next++
	id := m.next
	m.listeners[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.listeners, id)
		m.mu.Unlock()
	}
}

func (m *mediaChanges) notify() {
	m.mu.Lock()
	callbacks := slices.Collect(maps.Values(m.listeners))
	m.mu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
}

type welcomeBridge struct{ app *Application }
type welcomeLibrary struct{ welcomeBridge }
type welcomeSources struct{ welcomeBridge }
type welcomeDownloads struct{ welcomeBridge }
type welcomeDefaultPlayer struct{ app *Application }

var (
	_ welcome.LibraryProvider         = welcomeLibrary{}
	_ welcome.SourceBrowserProvider   = welcomeSources{}
	_ welcome.MediaServerAuthProvider = welcomeSources{}
	_ welcome.DownloadProvider        = welcomeDownloads{}
	_ welcome.DefaultPlayerProvider   = welcomeDefaultPlayer{}
)

var defaultVideoProbeExtensions = []string{"mp4", "mkv", "mov"}

func defaultVideoPlayerExtensions() []string {
	exts := make([]string, 0, len(model.VideoExtensions))
	for _, ext := range model.VideoExtensions {
		switch ext {
		case "gif", "webp", "apng":
			// Keep animated image formats on the user's image viewer by default.
			continue
		default:
			exts = append(exts, ext)
		}
	}
	slices.Sort(exts)
	return slices.Compact(exts)
}

func (p welcomeDefaultPlayer) IsDefaultVideoPlayer() bool {
	if p.app == nil || p.app.Extras == nil {
		return true
	}
	status := platform.QueryDefaultExtensions(p.app.Extras, defaultVideoProbeExtensions)
	for _, ext := range defaultVideoProbeExtensions {
		if status[ext] {
			return true
		}
	}
	return false
}

func (p welcomeDefaultPlayer) SetAsDefaultVideoPlayer() error {
	if p.app == nil || p.app.Extras == nil {
		return platform.ErrUnsupported
	}
	exts := defaultVideoPlayerExtensions()
	var assoc config.FileAssociationConfig
	if p.app.Config != nil {
		assoc = config.ReadFileAssociations(p.app.Config)
	}
	iconStyle := assoc.IconStyle
	if iconStyle == "" {
		iconStyle = "default"
	}
	req := platform.FileAssociationRequest{
		Extensions:        exts,
		IconStyle:         iconStyle,
		FolderContextMenu: assoc.FolderContextMenu,
		ShowPlaylistMenu:  assoc.ShowPlaylistMenu,
		ShowPlayMenu:      assoc.ShowPlayMenu,
		AutoPlay:          assoc.AutoPlay,
	}
	if err := platform.ApplyFileAssociations(p.app.Extras, req); err != nil {
		return err
	}
	if runtime.GOOS == "windows" && !p.IsDefaultVideoPlayer() {
		return p.app.Extras.SetAsDefaultPlayer(exts)
	}
	return nil
}

func (b welcomeBridge) Subscribe(fn func()) func() { return b.app.media.changes.subscribe(fn) }

func (b welcomeBridge) db() (*library.DB, context.Context, bool) {
	if err := b.app.ensureMediaPlatform(); err != nil {
		return nil, context.Background(), false
	}
	return b.app.LibraryDB, b.app.media.ctx, true
}

func (a *Application) newWelcomeWindow(version string) *welcome.WelcomeWindow {
	b := welcomeBridge{app: a}
	w := welcome.New(welcome.WelcomeDeps{
		PluginSlots: a.PluginSlots, PluginSDUI: a.PluginSDUI, PluginSurfaces: a.PluginSurfaces, PluginThemes: a.PluginThemes,
		MountPluginWebView: a.mountPluginWebView, PluginSearchProviders: a.pluginSearchProviders, PluginSourceSchemas: a.pluginSourceSchemas,
		OnPluginAction: a.onPluginAction, OnPluginRouteActivate: a.activatePluginRoute,
		Config: a.Config, History: a.History, FFmpeg: a.FFmpeg, ThumbCache: a.ThumbnailCache, Version: version,
		Library: welcomeLibrary{b}, Sources: welcomeSources{b}, Downloads: welcomeDownloads{b}, MediaAuth: welcomeSources{b}, DefaultPlayer: welcomeDefaultPlayer{app: a},
		ArtworkLoader: a.loadWelcomeArtwork, HeroArtworkLoader: a.loadWelcomeHeroArtwork, DetailSections: a.welcomeDetailSections, AppActions: a.Actions,
		Actions: welcome.WelcomeActions{
			OpenFileDialog: a.Actions.OpenFileDialog, OpenURLWindow: a.Actions.OpenURLWindow, OpenSettingsWindow: a.Actions.OpenSettingsWindow,
			OpenExternalURL: a.openExternalURL,
			PlayFiles:       func(paths []string) { a.openFiles(paths, false) }, PlayURL: a.playWelcomeURL,
			RevealFile: func(name string) { _ = a.Extras.OpenInFileManager(name) },
			ChooseFolder: func() (string, bool) {
				items, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true})
				if err != nil || len(items) == 0 {
					return "", false
				}
				return items[0], true
			},
		},
	})
	a.wireReviewWorkbench(w)
	return w
}

func (a *Application) loadWelcomeArtwork(ctx context.Context, reference string) (*ui.Bitmap, bool) {
	return a.loadWelcomeArtworkLevel(ctx, reference, library.ArtworkCard)
}

func (a *Application) loadWelcomeHeroArtwork(ctx context.Context, reference string) (*ui.Bitmap, bool) {
	return a.loadWelcomeArtworkLevel(ctx, reference, library.ArtworkOriginal)
}

func (a *Application) loadWelcomeArtworkLevel(ctx context.Context, reference string, level library.ArtworkLevel) (*ui.Bitmap, bool) {
	if err := a.ensureMediaPlatform(); err != nil {
		return nil, false
	}
	data, err := a.Library.Artwork.Get(ctx, reference, level)
	if err != nil {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	return ui.NewBitmap(img), true
}

func (a *Application) welcomeDetailSections(item *welcome.MediaDetail) []welcome.DetailSection {
	a.media.pluginMu.RLock()
	rows := slices.Sorted(maps.Keys(a.media.details))
	sections := make([]welcome.DetailSection, 0, len(rows))
	for _, id := range rows {
		section := a.media.details[id]
		sections = append(sections, welcome.DetailSection{ID: id, Title: section.Title, LoadHTML: func(ctx context.Context) ([]byte, error) {
			return section.LoadFile(ctx, map[string]any{
				"id": item.ID, "title": item.Title, "year": item.Year, "kind": item.Kind, "externalIds": item.ExternalIDs,
			})
		}})
	}
	a.media.pluginMu.RUnlock()
	if a.pluginHosts != nil {
		seen := map[[2]string]bool{}
		for _, b := range a.pluginHosts.list("", "detail") {
			key := [2]string{b.call.PluginID, b.key}
			if !seen[key] {
				seen[key] = true
				sections = append(sections, b.data.(welcome.DetailSection))
			}
		}
	}
	return sections
}

func filePlayURL(file library.MediaFile) string {
	return (&url.URL{Scheme: "beeplayer-file", Opaque: file.ID}).String()
}

func sourcePlayURL(source, name string) string {
	values := url.Values{"source": {source}, "path": {name}}
	return (&url.URL{Scheme: "beeplayer-vfs", RawQuery: values.Encode()}).String()
}

func (a *Application) playWelcomeURL(raw string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "beeplayer-vfs" && u.Scheme != "beeplayer-file" {
		a.openRecent(raw)
		return
	}
	a.mediaBackground(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if u.Scheme == "beeplayer-file" {
			file, err := a.LibraryDB.GetMediaFile(ctx, u.Opaque)
			if err == nil {
				err = a.playMediaFile(ctx, file)
			}
			mediaWarning("play library file", err)
			return
		}
		mediaWarning("play source file", a.PlayVFS(ctx, u.Query().Get("source"), u.Query().Get("path")))
	})
}

func parseContinueFilename(candidates ...string) library.ParsedFilename {
	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if u, err := url.Parse(raw); err == nil && u.Path != "" {
			if decoded, err := url.PathUnescape(u.Path); err == nil && decoded != "" {
				raw = decoded
			} else {
				raw = u.Path
			}
		}
		if parsed := library.ParseFilename(raw); parsed.IsEpisode && parsed.Episode > 0 {
			return parsed
		}
	}
	return library.ParsedFilename{}
}

type localSourceRoot struct {
	source library.Source
	roots  []string
}

func localFilePathForURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if !strings.Contains(raw, "://") {
		return raw, true
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", false
	}
	return filepath.FromSlash(p), true
}

func localPathVariants(p string) []string {
	clean := filepath.Clean(p)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	variants := []string{clean}
	if eval, err := filepath.EvalSymlinks(clean); err == nil && eval != "" && eval != clean {
		variants = append(variants, eval)
	}
	return variants
}

func localSourceRoots(ctx context.Context, db *library.DB) []localSourceRoot {
	sources, err := db.ListSources(ctx)
	if err != nil {
		return nil
	}
	out := make([]localSourceRoot, 0, len(sources))
	for _, src := range sources {
		if src.Kind != "local" || src.ConfigJSON == "" {
			continue
		}
		var cfg welcome.SourceConfig
		if err := json.Unmarshal([]byte(src.ConfigJSON), &cfg); err != nil || strings.TrimSpace(cfg.LocalPath) == "" {
			continue
		}
		out = append(out, localSourceRoot{
			source: src,
			roots:  localPathVariants(cfg.LocalPath),
		})
	}
	slices.SortFunc(out, func(a, b localSourceRoot) int {
		la, lb := 0, 0
		if len(a.roots) > 0 {
			la = len(a.roots[0])
		}
		if len(b.roots) > 0 {
			lb = len(b.roots[0])
		}
		return lb - la
	})
	return out
}

func localFilePlaybackPath(source library.Source, relPath string) string {
	if source.Kind != "local" || source.ConfigJSON == "" || relPath == "" {
		return ""
	}
	var cfg welcome.SourceConfig
	if err := json.Unmarshal([]byte(source.ConfigJSON), &cfg); err != nil || strings.TrimSpace(cfg.LocalPath) == "" {
		return ""
	}
	joined := filepath.Join(cfg.LocalPath, filepath.FromSlash(relPath))
	if eval, err := filepath.EvalSymlinks(joined); err == nil && eval != "" {
		return eval
	}
	return filepath.Clean(joined)
}

func resolveLocalPlaybackEntry(ctx context.Context, db *library.DB, roots []localSourceRoot, rawURL string) (library.PlaybackEntry, library.Source, bool) {
	if len(roots) == 0 {
		return library.PlaybackEntry{}, library.Source{}, false
	}
	localPath, ok := localFilePathForURL(rawURL)
	if !ok {
		return library.PlaybackEntry{}, library.Source{}, false
	}
	targets := localPathVariants(localPath)
	for _, sr := range roots {
		for _, root := range sr.roots {
			for _, target := range targets {
				rel, err := filepath.Rel(root, target)
				if err != nil || rel == "." || !filepath.IsLocal(rel) {
					continue
				}
				cleanRel, err := vfs.CleanPath(filepath.ToSlash(rel))
				if err != nil || cleanRel == "" {
					continue
				}
				file, err := db.GetMediaFile(ctx, library.MediaFileID(sr.source.ID, cleanRel))
				if err != nil {
					continue
				}
				entry := library.PlaybackEntry{File: &file}
				itemID := file.ItemID
				if file.EpisodeID != "" {
					if ep, err := db.GetEpisode(ctx, file.EpisodeID); err == nil {
						entry.Episode = &ep
						if ep.SeriesID != "" {
							itemID = ep.SeriesID
						}
					}
				}
				if itemID != "" {
					if item, err := db.GetMediaItem(ctx, itemID); err == nil {
						entry.Item = item
					}
				}
				return entry, sr.source, true
			}
		}
	}
	return library.PlaybackEntry{}, library.Source{}, false
}

func (b welcomeLibrary) ResolveHistoryMetadata(urls []string) map[string]welcome.HistoryMetadata {
	if len(urls) == 0 {
		return nil
	}
	db, ctx, ok := b.db()
	if !ok {
		return nil
	}
	roots := localSourceRoots(ctx, db)
	if len(roots) == 0 {
		return nil
	}
	out := make(map[string]welcome.HistoryMetadata, len(urls))
	for _, raw := range urls {
		if raw == "" {
			continue
		}
		if _, done := out[raw]; done {
			continue
		}
		entry, src, found := resolveLocalPlaybackEntry(ctx, db, roots, raw)
		if !found || entry.File == nil || entry.Item.ID == "" {
			continue
		}
		backdropKey := entry.Item.BackdropKey
		posterKey := entry.Item.PosterKey
		title := firstNonempty(entry.Item.Title, entry.File.DisplayName)
		if entry.Episode != nil && entry.Episode.SeasonNum > 1 {
			meta := library.DecodeMediaMetadata(entry.Item.MetadataJSON)
			if sm, ok := meta.Seasons[entry.Episode.SeasonNum]; ok {
				if !library.IsGenericSeasonTitle(sm.Title, entry.Episode.SeasonNum) {
					title = welcome.ResolveSeasonTitle(title, sm.Title, entry.Episode.SeasonNum)
				}
				if sm.PosterURL != "" {
					posterKey = sm.PosterURL
				}
				if sm.BackdropURL != "" {
					backdropKey = sm.BackdropURL
				} else if entry.Episode.StillKey != "" {
					backdropKey = entry.Episode.StillKey
				}
			}
		}
		if backdropKey == "" && entry.Episode != nil {
			backdropKey = entry.Episode.StillKey
		}
		meta := welcome.HistoryMetadata{
			MediaID:     entry.Item.ID,
			Title:       title,
			PosterKey:   posterKey,
			BackdropKey: backdropKey,
			SourceID:    src.ID,
			SourceName:  src.Name,
			SourceKind:  welcome.SourceKind(src.Kind),
			PlayURL:     filePlayURL(*entry.File),
		}
		if entry.Episode != nil {
			meta.EpisodeID = entry.Episode.ID
			meta.Subtitle = entry.Episode.Title
			meta.SeasonNum = entry.Episode.SeasonNum
			meta.EpisodeNum = entry.Episode.EpisodeNum
			if entry.Episode.SeasonNum > 0 || entry.Episode.EpisodeNum > 0 {
				meta.EpisodeCode = fmt.Sprintf("S%02dE%02d", entry.Episode.SeasonNum, entry.Episode.EpisodeNum)
			}
		} else if entry.Item.Kind == string(welcome.MediaVideo) && entry.Item.Creator != "" {
			meta.Subtitle = entry.Item.Creator
		}
		out[raw] = meta
	}
	return out
}

func (b welcomeLibrary) ContinueWatching() []welcome.ContinueItem {
	db, ctx, ok := b.db()
	if !ok {
		return nil
	}
	entries, _ := b.app.Library.ContinueWatching(ctx, 50)
	next, _ := b.app.Library.NextUp(ctx, 20)
	roots := localSourceRoots(ctx, db)
	history := make(map[string]model.HistoryEntry)
	for _, row := range b.app.History.Entries() {
		history[library.LegacyMediaKey(row.URL)] = row
	}
	out := make([]welcome.ContinueItem, 0, len(entries)+len(next))
	seenOrigin := make(map[string]struct{}, len(entries))
	seenEpisode := make(map[string]struct{}, len(entries))
	seenSeries := make(map[string]struct{}, len(entries))
	for _, row := range entries {
		if row.File == nil {
			entry, hasHist := history[row.Progress.MediaKey]
			lookupURL := row.Progress.MediaKey
			if hasHist && entry.URL != "" {
				lookupURL = entry.URL
			}
			if resolved, _, matched := resolveLocalPlaybackEntry(ctx, db, roots, lookupURL); matched && resolved.File != nil {
				resolved.Progress = row.Progress
				if resolved.Progress.PositionSec <= 0 && hasHist && entry.Progress > 0 {
					resolved.Progress.PositionSec = entry.Progress.Seconds()
				}
				if resolved.Progress.DurationSec <= 0 && hasHist && entry.Duration > 0 {
					resolved.Progress.DurationSec = entry.Duration.Seconds()
				}
				if resolved.Progress.LastPlayedAt.IsZero() && hasHist {
					resolved.Progress.LastPlayedAt = entry.Date
				}
				item := b.continueItem(ctx, db, resolved, false)
				item.ID = row.Progress.MediaKey
				if item.ID != "" {
					seenOrigin[item.ID] = struct{}{}
				}
				if orig := firstNonempty(resolved.File.OriginFileID, resolved.File.ID); orig != "" {
					seenOrigin[orig] = struct{}{}
				}
				if item.EpisodeID != "" {
					seenEpisode[item.EpisodeID] = struct{}{}
				}
				if item.MediaID != "" && item.EpisodeID != "" {
					seenSeries[item.MediaID] = struct{}{}
				}
				out = append(out, item)
				continue
			}
			if hasHist {
				item := welcome.ContinueItem{ID: row.Progress.MediaKey, Title: entry.Name, URL: entry.URL,
					Position: entry.Progress, Duration: entry.Duration, Remaining: max(0, entry.Duration-entry.Progress),
					IsLocal: !entry.IsNetwork, IsNetwork: entry.IsNetwork, LastPlayedAt: entry.Date}
				if localPath, ok := localFilePathForURL(entry.URL); ok {
					item.LocalPath = localPath
				}
				if parsed := parseContinueFilename(entry.URL, entry.Name); parsed.IsEpisode && parsed.Episode > 0 {
					item.SeasonNum, item.EpisodeNum = parsed.Season, parsed.Episode
					item.EpisodeCode = fmt.Sprintf("S%02dE%02d", parsed.Season, parsed.Episode)
				}
				out = append(out, item)
			}
		} else {
			item := b.continueItem(ctx, db, row, false)
			if item.ID != "" {
				seenOrigin[item.ID] = struct{}{}
			}
			if item.EpisodeID != "" {
				seenEpisode[item.EpisodeID] = struct{}{}
			}
			if item.MediaID != "" && item.EpisodeID != "" {
				seenSeries[item.MediaID] = struct{}{}
			}
			out = append(out, item)
		}
	}
	for _, row := range next {
		item := b.continueItem(ctx, db, row, true)
		if _, dup := seenOrigin[item.ID]; dup {
			continue
		}
		if item.EpisodeID != "" {
			if _, dup := seenEpisode[item.EpisodeID]; dup {
				continue
			}
		}
		if item.MediaID != "" {
			if _, hasActive := seenSeries[item.MediaID]; hasActive {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func (b welcomeLibrary) continueItem(ctx context.Context, db *library.DB, row library.PlaybackEntry, next bool) welcome.ContinueItem {
	file := *row.File
	source, _ := db.GetSource(ctx, file.SourceID)
	origin := firstNonempty(file.OriginFileID, file.ID)
	dur := mediaDuration(row.Progress.DurationSec)
	if dur <= 0 && file.DurationSec > 0 {
		dur = mediaDuration(file.DurationSec)
	}
	if dur <= 0 && row.Episode != nil && row.Episode.RuntimeSec > 0 {
		dur = mediaDuration(row.Episode.RuntimeSec)
	}
	backdropKey := row.Item.BackdropKey
	posterKey := row.Item.PosterKey
	title := firstNonempty(row.Item.Title, file.DisplayName, path.Base(file.Path))
	if row.Episode != nil && row.Episode.SeasonNum > 1 {
		meta := library.DecodeMediaMetadata(row.Item.MetadataJSON)
		if sm, ok := meta.Seasons[row.Episode.SeasonNum]; ok {
			if !library.IsGenericSeasonTitle(sm.Title, row.Episode.SeasonNum) {
				title = welcome.ResolveSeasonTitle(title, sm.Title, row.Episode.SeasonNum)
			}
			if sm.PosterURL != "" {
				posterKey = sm.PosterURL
			}
			if sm.BackdropURL != "" {
				backdropKey = sm.BackdropURL
			} else if row.Episode.StillKey != "" {
				backdropKey = row.Episode.StillKey
			}
		}
	}
	if backdropKey == "" && row.Episode != nil {
		backdropKey = row.Episode.StillKey
	}
	out := welcome.ContinueItem{ID: origin, MediaID: firstNonempty(row.Item.ID, origin), Title: title,
		SourceID: file.SourceID, SourceName: source.Name, SourceKind: welcome.SourceKind(source.Kind), URL: filePlayURL(file),
		LocalPath: localFilePlaybackPath(source, file.Path),
		PosterKey: posterKey, BackdropKey: backdropKey, LastPlayedAt: row.Progress.LastPlayedAt,
		Position: mediaDuration(row.Progress.PositionSec), Duration: dur,
		IsNextUp: next, IsLocal: source.Kind == "local", IsNetwork: source.Kind != "local", IsOffline: file.IsLocalCopy || offlineAvailable(ctx, db, file)}
	if !next && out.Position > 0 && out.Duration > out.Position {
		out.Remaining = out.Duration - out.Position
	}
	if row.Episode != nil {
		out.EpisodeID, out.Subtitle = row.Episode.ID, row.Episode.Title
		out.SeasonNum, out.EpisodeNum = row.Episode.SeasonNum, row.Episode.EpisodeNum
		if row.Episode.SeasonNum > 0 || row.Episode.EpisodeNum > 0 {
			out.EpisodeCode = fmt.Sprintf("S%02dE%02d", row.Episode.SeasonNum, row.Episode.EpisodeNum)
		}
	} else if row.Item.Kind == string(welcome.MediaVideo) && row.Item.Creator != "" {
		out.Subtitle = row.Item.Creator
	} else if row.Item.Kind != string(welcome.MediaMovie) && row.Item.Kind != string(welcome.MediaVideo) {
		if parsed := parseContinueFilename(file.Path, file.DisplayName); parsed.IsEpisode && parsed.Episode > 0 {
			out.SeasonNum, out.EpisodeNum = parsed.Season, parsed.Episode
			out.EpisodeCode = fmt.Sprintf("S%02dE%02d", parsed.Season, parsed.Episode)
		}
	}
	return out
}

type sourcePathKey struct {
	sourceID   string
	remotePath string
}

type welcomeLibraryIndex struct {
	items                 []library.MediaItem
	files                 map[string][]library.MediaFile
	episodes              map[string][]library.Episode
	progress              map[string]library.WatchProgress
	sources               map[string]library.Source
	favorites             map[string]bool
	completedByFile       map[string]library.Download
	completedBySourcePath map[sourcePathKey]library.Download
	activeByFile          map[string]bool
	activeBySourcePath    map[sourcePathKey]bool
}

func (b welcomeLibrary) index() welcomeLibraryIndex {
	out := welcomeLibraryIndex{
		files:                 make(map[string][]library.MediaFile),
		episodes:              make(map[string][]library.Episode),
		progress:              make(map[string]library.WatchProgress),
		sources:               make(map[string]library.Source),
		favorites:             make(map[string]bool),
		completedByFile:       make(map[string]library.Download),
		completedBySourcePath: make(map[sourcePathKey]library.Download),
		activeByFile:          make(map[string]bool),
		activeBySourcePath:    make(map[sourcePathKey]bool),
	}
	db, ctx, ok := b.db()
	if !ok {
		return out
	}
	out.items, _ = db.ListMediaItems(ctx)
	files, _ := db.ListAllMediaFiles(ctx)
	for _, file := range files {
		if !file.IsLocalCopy {
			key := firstNonempty(file.EpisodeID, file.ItemID)
			out.files[key] = append(out.files[key], file)
		}
	}
	progress, _ := db.ListWatchProgress(ctx)
	for _, entry := range progress {
		out.progress[entry.MediaKey] = entry
	}
	sources, _ := db.ListSources(ctx)
	for _, source := range sources {
		out.sources[source.ID] = source
	}
	favorites, _ := db.ListFavorites(ctx)
	for _, key := range favorites {
		out.favorites[key] = true
	}
	downloads, _ := db.ListDownloads(ctx)
	for _, dl := range downloads {
		if dl.ParentID != "" {
			continue
		}
		sp := sourcePathKey{sourceID: dl.SourceID, remotePath: dl.RemotePath}
		switch dl.State {
		case download.StateCompleted:
			if dl.OriginFileID != "" {
				if _, exists := out.completedByFile[dl.OriginFileID]; !exists {
					out.completedByFile[dl.OriginFileID] = dl
				}
			}
			if dl.SourceID != "" && dl.RemotePath != "" {
				if _, exists := out.completedBySourcePath[sp]; !exists {
					out.completedBySourcePath[sp] = dl
				}
			}
		case download.StateRunning, download.StateQueued:
			if dl.OriginFileID != "" {
				out.activeByFile[dl.OriginFileID] = true
			}
			if dl.SourceID != "" && dl.RemotePath != "" {
				out.activeBySourcePath[sp] = true
			}
		}
	}
	for _, item := range out.items {
		if item.Kind == string(welcome.MediaSeries) {
			eps, _ := db.ListEpisodes(ctx, item.ID)
			if len(eps) > 0 {
				out.episodes[item.ID] = eps
			}
		}
	}
	return out
}

func downloadSizeBytes(dl library.Download, file library.MediaFile) int64 {
	if dl.TotalBytes > 0 {
		return dl.TotalBytes
	}
	if dl.DoneBytes > 0 {
		return dl.DoneBytes
	}
	return file.Size
}

func (idx welcomeLibraryIndex) completedDownload(file library.MediaFile) (library.Download, bool) {
	if file.ID != "" {
		if dl, ok := idx.completedByFile[file.ID]; ok {
			return dl, true
		}
	}
	if file.SourceID != "" && file.Path != "" {
		if dl, ok := idx.completedBySourcePath[sourcePathKey{sourceID: file.SourceID, remotePath: file.Path}]; ok {
			return dl, true
		}
	}
	return library.Download{}, false
}

func (idx welcomeLibraryIndex) isDownloading(file library.MediaFile) bool {
	if file.ID != "" && idx.activeByFile[file.ID] {
		return true
	}
	if file.SourceID != "" && file.Path != "" && idx.activeBySourcePath[sourcePathKey{sourceID: file.SourceID, remotePath: file.Path}] {
		return true
	}
	return false
}

func mergeWatchProgress(cur, cand library.WatchProgress) library.WatchProgress {
	if cand.MediaKey == "" {
		return cur
	}
	if cur.MediaKey == "" {
		return cand
	}
	if cand.LastPlayedAt.After(cur.LastPlayedAt) {
		return cand
	}
	if cur.LastPlayedAt.After(cand.LastPlayedAt) {
		return cur
	}
	if cand.Watched && !cur.Watched {
		return cand
	}
	if cand.PositionSec > cur.PositionSec {
		return cand
	}
	return cur
}

func welcomeRatings(src []library.MediaRating) []welcome.MediaRating {
	if len(src) == 0 {
		return nil
	}
	out := make([]welcome.MediaRating, 0, len(src))
	for _, r := range src {
		out = append(out, welcome.MediaRating{
			Source: r.Source,
			Value:  r.Value,
			Scale:  r.Scale,
			Votes:  r.Votes,
			Label:  r.Label,
		})
	}
	return out
}

func welcomeCastMembers(src []library.CastMember) []welcome.CastMember {
	if len(src) == 0 {
		return nil
	}
	out := make([]welcome.CastMember, 0, len(src))
	for _, cm := range src {
		out = append(out, welcome.CastMember{
			Name:       cm.Name,
			Character:  cm.Character,
			Role:       cm.Role,
			ProfileKey: cm.ProfileURL,
		})
	}
	return out
}

func applySeasonMetadataToCard(card *welcome.MediaCard, row library.MediaItem, sm library.SeasonMetadata, seasonNum int) {
	if !library.IsGenericSeasonTitle(sm.Title, seasonNum) {
		card.Title = welcome.ResolveSeasonTitle(card.Title, sm.Title, seasonNum)
	}
	if !library.IsGenericSeasonTitle(sm.OriginalTitle, seasonNum) {
		card.OriginalTitle = sm.OriginalTitle
	}
	if sm.Year > 0 {
		card.Year = sm.Year
	}
	if sm.Overview != "" {
		card.Overview = sm.Overview
	}
	if sm.PosterURL != "" {
		card.PosterKey = sm.PosterURL
	}
	if sm.BackdropURL != "" {
		card.BackdropKey = sm.BackdropURL
	} else if sm.PosterURL != "" && sm.PosterURL != row.PosterKey {
		card.BackdropKey = ""
	}
	if len(sm.Ratings) > 0 {
		card.Ratings = welcomeRatings(sm.Ratings)
		if sm.Rating > 0 {
			card.Rating = sm.Rating
		} else {
			card.Rating = sm.Ratings[0].Value
		}
	} else if sm.Rating > 0 {
		card.Rating = sm.Rating
	}
	if len(sm.Genres) > 0 {
		card.Genres = sm.Genres
	}
	if len(sm.Countries) > 0 {
		card.Countries = sm.Countries
	}
	if sm.Status != "" {
		card.Status = sm.Status
	}
	if sm.RuntimeSec > 0 {
		card.Duration = mediaDuration(sm.RuntimeSec)
	}
}

func (idx welcomeLibraryIndex) card(row library.MediaItem, episodeID string) welcome.MediaCard {
	meta := library.DecodeMediaMetadata(row.MetadataJSON)
	out := welcome.MediaCard{ID: row.ID, Live: meta.Live, Kind: welcome.MediaKind(row.Kind), Title: row.Title,
		OriginalTitle: row.OriginalTitle, Overview: row.Overview, Genres: meta.Genres, Status: meta.Status, Countries: meta.Countries,
		Creator: row.Creator, Platform: row.Platform, SourceURL: row.SourceURL, Duration: mediaDuration(meta.RuntimeSec),
		Year: row.Year, Rating: row.Rating, Ratings: welcomeRatings(meta.Ratings), PosterKey: row.PosterKey, BackdropKey: row.BackdropKey,
		AddedAt: row.AddedAt, Favorite: idx.favorites[row.ID], Unwatched: !idx.progress[row.ID].Watched}
	if row.Kind == string(welcome.MediaSeries) && episodeID == "" {
		eps := idx.episodes[row.ID]
		out.EpisodeCount = len(eps)
		type inProgressEp struct {
			ep     library.Episode
			prog   library.WatchProgress
			durSec float64
		}
		var (
			bestInProgress     *inProgressEp
			firstUnwatched     *library.Episode
			nextAfterWatched   *library.Episode
			hasLastWatched     bool
			lastWatchedSeason  int
			lastWatchedEpisode int
		)
		for _, ep := range eps {
			epOffline := false
			epDownloading := false
			var epBytes int64
			epProg := idx.progress[ep.ID]
			epDurSec := ep.RuntimeSec
			for _, file := range idx.files[ep.ID] {
				if out.SourceID == "" {
					out.SourceID, out.SourceName, out.PlayURL = file.SourceID, idx.sources[file.SourceID].Name, filePlayURL(file)
					if file.DurationSec > 0 {
						out.Duration = mediaDuration(file.DurationSec)
					}
					out.Tags = mediaTags(file)
				}
				if epDurSec <= 0 && file.DurationSec > 0 {
					epDurSec = file.DurationSec
				}
				epProg = mergeWatchProgress(epProg, idx.progress[file.ID])
				if dl, ok := idx.completedDownload(file); ok {
					if !epOffline {
						epBytes = downloadSizeBytes(dl, file)
					}
					epOffline = true
				}
				if idx.isDownloading(file) {
					epDownloading = true
				}
			}
			if epOffline {
				out.OfflineCount++
				out.OfflineBytes += epBytes
			}
			if epDownloading {
				out.IsDownloading = true
			}
			if epProg.Watched {
				out.WatchedCount++
				hasLastWatched = true
				lastWatchedSeason, lastWatchedEpisode = ep.SeasonNum, ep.EpisodeNum
				nextAfterWatched = nil
			} else {
				out.UnwatchedCount++
				if firstUnwatched == nil {
					epCopy := ep
					firstUnwatched = &epCopy
				}
				if hasLastWatched && nextAfterWatched == nil &&
					(ep.SeasonNum > lastWatchedSeason || (ep.SeasonNum == lastWatchedSeason && ep.EpisodeNum > lastWatchedEpisode)) {
					epCopy := ep
					nextAfterWatched = &epCopy
				}
				if epProg.PositionSec > 0 {
					durSec := epProg.DurationSec
					if durSec <= 0 {
						durSec = epDurSec
					}
					replace := bestInProgress == nil ||
						epProg.LastPlayedAt.After(bestInProgress.prog.LastPlayedAt) ||
						(epProg.LastPlayedAt.Equal(bestInProgress.prog.LastPlayedAt) &&
							(ep.SeasonNum > bestInProgress.ep.SeasonNum ||
								(ep.SeasonNum == bestInProgress.ep.SeasonNum && ep.EpisodeNum > bestInProgress.ep.EpisodeNum)))
					if replace {
						bestInProgress = &inProgressEp{ep: ep, prog: epProg, durSec: durSec}
					}
				}
			}
		}
		out.IsOffline = out.OfflineCount > 0
		if len(eps) > 0 {
			out.Unwatched = out.UnwatchedCount > 0
			out.Watched = out.UnwatchedCount == 0
			var targetEp *library.Episode
			if bestInProgress != nil {
				targetEp = &bestInProgress.ep
				out.CurrentSeason = bestInProgress.ep.SeasonNum
				out.CurrentEpisode = bestInProgress.ep.EpisodeNum
				if out.CurrentSeason > 0 || out.CurrentEpisode > 0 {
					out.EpisodeCode = fmt.Sprintf("S%02dE%02d", out.CurrentSeason, out.CurrentEpisode)
				}
				out.Position = mediaDuration(bestInProgress.prog.PositionSec)
				out.ProgressDur = mediaDuration(bestInProgress.durSec)
			} else if out.WatchedCount > 0 && out.UnwatchedCount > 0 {
				nextEp := nextAfterWatched
				if nextEp == nil {
					nextEp = firstUnwatched
				}
				if nextEp != nil {
					targetEp = nextEp
					out.CurrentSeason = nextEp.SeasonNum
					out.CurrentEpisode = nextEp.EpisodeNum
					if out.CurrentSeason > 0 || out.CurrentEpisode > 0 {
						out.EpisodeCode = fmt.Sprintf("S%02dE%02d", out.CurrentSeason, out.CurrentEpisode)
					}
				}
			}
			if targetEp != nil {
				if files := idx.files[targetEp.ID]; len(files) > 0 {
					file := files[0]
					out.SourceID, out.SourceName, out.PlayURL = file.SourceID, idx.sources[file.SourceID].Name, filePlayURL(file)
					if file.DurationSec > 0 {
						out.Duration = mediaDuration(file.DurationSec)
					}
					out.Tags = mediaTags(file)
				}
			}
			// If this series only has episodes from a single season > 1, reflect that
			// season's metadata on the library card and spotlight.
			onlySeason := eps[0].SeasonNum
			singleSeason := onlySeason > 1
			for _, ep := range eps[1:] {
				if ep.SeasonNum != onlySeason {
					singleSeason = false
					break
				}
			}
			if singleSeason {
				if sm, ok := meta.Seasons[onlySeason]; ok {
					applySeasonMetadataToCard(&out, row, sm, onlySeason)
				}
			}
			return out
		}
	}
	bestProg := idx.progress[row.ID]
	if episodeID != "" {
		bestProg = mergeWatchProgress(bestProg, idx.progress[episodeID])
	}
	var fileDurSec float64
	for i, file := range idx.files[firstNonempty(episodeID, row.ID)] {
		if i == 0 {
			out.SourceID, out.SourceName, out.PlayURL = file.SourceID, idx.sources[file.SourceID].Name, filePlayURL(file)
			if file.DurationSec > 0 {
				out.Duration = mediaDuration(file.DurationSec)
			}
			out.Tags = mediaTags(file)
		}
		if fileDurSec <= 0 && file.DurationSec > 0 {
			fileDurSec = file.DurationSec
		}
		bestProg = mergeWatchProgress(bestProg, idx.progress[file.ID])
		if dl, ok := idx.completedDownload(file); ok {
			if !out.IsOffline {
				out.OfflineBytes += downloadSizeBytes(dl, file)
			}
			out.IsOffline = true
		}
		if idx.isDownloading(file) {
			out.IsDownloading = true
		}
	}
	out.Watched = bestProg.Watched
	out.Unwatched = !bestProg.Watched
	if !bestProg.Watched && bestProg.PositionSec > 0 {
		out.Position = mediaDuration(bestProg.PositionSec)
		durSec := bestProg.DurationSec
		if durSec <= 0 {
			durSec = fileDurSec
		}
		if durSec <= 0 {
			durSec = meta.RuntimeSec
		}
		out.ProgressDur = mediaDuration(durSec)
	}
	return out
}

func (b welcomeLibrary) RecentlyAdded(limit int) []welcome.MediaCard {
	rows := b.ListMedia(welcome.MediaAll, false)
	slices.SortStableFunc(rows, func(a, b welcome.MediaCard) int { return b.AddedAt.Compare(a.AddedAt) })
	if limit > 0 && len(rows) > limit {
		return rows[:limit]
	}
	return rows
}

func (b welcomeLibrary) ListMedia(kind welcome.MediaKind, favorites bool) []welcome.MediaCard {
	idx := b.index()
	out := make([]welcome.MediaCard, 0, len(idx.items))
	for _, row := range idx.items {
		if (kind == welcome.MediaAll || string(kind) == row.Kind) && (!favorites || idx.favorites[row.ID]) {
			out = append(out, idx.card(row, ""))
		}
	}
	return out
}

func (b welcomeLibrary) Search(query string) []welcome.MediaCard {
	_, ctx, ok := b.db()
	if !ok {
		return nil
	}
	rows, err := b.app.Library.Search(ctx, query, 50)
	if err != nil || len(rows) == 0 {
		return nil
	}
	idx := b.index()
	out := make([]welcome.MediaCard, 0, len(rows))
	for _, row := range rows {
		episode := ""
		if row.Episode != nil {
			episode = row.Episode.ID
		}
		out = append(out, idx.card(row.Item, episode))
	}
	return out
}

func (b welcomeLibrary) GetDetail(id string) (*welcome.MediaDetail, bool) {
	db, ctx, ok := b.db()
	if !ok {
		return nil, false
	}
	row, err := db.GetMediaItem(ctx, id)
	if err != nil {
		return nil, false
	}
	idx := b.index()
	card := idx.card(row, "")
	meta := library.DecodeMediaMetadata(row.MetadataJSON)
	castMembers := welcomeCastMembers(meta.CastMembers)
	out := &welcome.MediaDetail{
		MediaCard:     card,
		Overview:      row.Overview,
		Tagline:       meta.Tagline,
		Genres:        meta.Genres,
		Status:        meta.Status,
		Countries:     meta.Countries,
		Directors:     meta.Directors,
		Cast:          meta.Cast,
		CastMembers:   castMembers,
		Runtime:       mediaDuration(meta.RuntimeSec),
		ScrapeLocked:  row.ScrapeLocked,
		IsOffline:     card.IsOffline,
		IsDownloading: card.IsDownloading,
	}
	// Preserve series-level base fields on MediaDetail so switching between
	// seasons always resolves cleanly from the base series + active season.
	out.MediaCard.Title = row.Title
	out.MediaCard.OriginalTitle = row.OriginalTitle
	out.MediaCard.Year = row.Year
	out.MediaCard.Rating = row.Rating
	out.MediaCard.Ratings = welcomeRatings(meta.Ratings)
	out.MediaCard.PosterKey = row.PosterKey
	out.MediaCard.BackdropKey = row.BackdropKey
	out.MediaCard.Genres = meta.Genres
	out.MediaCard.Status = meta.Status
	out.MediaCard.Countries = meta.Countries
	if src, ok := idx.sources[card.SourceID]; ok {
		out.SourceKind = welcome.SourceKind(src.Kind)
		if out.SourceName == "" {
			out.SourceName = src.Name
		}
	}
	_ = json.Unmarshal([]byte(row.ExternalIDsJSON), &out.ExternalIDs)
	for _, file := range idx.files[id] {
		codec := fileCodecs(file)
		dl, isOff := idx.completedDownload(file)
		isDl := idx.isDownloading(file)
		src := idx.sources[file.SourceID]
		out.Versions = append(out.Versions, welcome.MediaVersion{ID: file.ID, Label: firstNonempty(file.DisplayName, path.Base(file.Path)),
			Path: file.Path, SourceID: file.SourceID, SourceName: src.Name, SourceKind: welcome.SourceKind(src.Kind),
			Size: file.Size, Duration: mediaDuration(file.DurationSec), IsLocalCopy: isOff, PlayURL: filePlayURL(file),
			VideoCodec: codec.VideoCodec, AudioCodec: codec.AudioCodec, Resolution: codec.Resolution, HDRFormat: codec.HDRFormat})
		if isOff {
			out.IsOffline = true
			out.MediaCard.IsOffline = true
			if out.OfflineTaskID == "" {
				out.OfflineTaskID = dl.ID
			}
		}
		if isDl {
			out.IsDownloading = true
			out.MediaCard.IsDownloading = true
		}
		if out.RemotePath == "" {
			out.RemotePath = file.Path
			out.FileSize = file.Size
			out.SourceKind = welcome.SourceKind(src.Kind)
			if src.Name != "" {
				out.SourceName = src.Name
			}
			if file.DurationSec > 0 {
				out.Runtime = mediaDuration(file.DurationSec)
			}
			out.Position = mediaDuration(idx.progress[file.ID].PositionSec)
			out.Resolution, out.HDRFormat, out.AudioFormat = codec.Resolution, codec.HDRFormat, codec.AudioCodec
		}
	}
	episodes := idx.episodes[id]
	if len(episodes) == 0 {
		episodes, _ = db.ListEpisodes(ctx, id)
	}
	epOfflineCount := 0
	epDownloading := false
	for _, ep := range episodes {
		if n := len(out.Seasons); n == 0 || out.Seasons[n-1].Number != ep.SeasonNum {
			season := welcome.Season{Number: ep.SeasonNum}
			if sm, ok := meta.Seasons[ep.SeasonNum]; ok {
				if !library.IsGenericSeasonTitle(sm.Title, ep.SeasonNum) {
					season.DisplayTitle = sm.Title
				}
				if !library.IsGenericSeasonTitle(sm.OriginalTitle, ep.SeasonNum) {
					season.OriginalTitle = sm.OriginalTitle
				}
				season.Year = sm.Year
				season.AirDate = sm.AirDate
				season.Overview = sm.Overview
				season.PosterKey = sm.PosterURL
				season.BackdropKey = sm.BackdropURL
				season.Rating = sm.Rating
				season.Ratings = welcomeRatings(sm.Ratings)
				season.Genres = sm.Genres
				season.Status = sm.Status
				season.Countries = sm.Countries
				season.Runtime = mediaDuration(sm.RuntimeSec)
				season.Directors = sm.Directors
				season.Cast = sm.Cast
				season.CastMembers = welcomeCastMembers(sm.CastMembers)
				if len(sm.ExternalIDs) > 0 {
					season.ExternalIDs = maps.Clone(sm.ExternalIDs)
				}
			}
			out.Seasons = append(out.Seasons, season)
		}
		item := welcome.Episode{ID: ep.ID, Title: ep.Title, Overview: ep.Overview, StillKey: ep.StillKey,
			SeasonNum: ep.SeasonNum, EpisodeNum: ep.EpisodeNum, AirDate: ep.AirDate, Runtime: mediaDuration(ep.RuntimeSec)}
		progress := idx.progress[ep.ID]
		for i, file := range idx.files[ep.ID] {
			if i == 0 {
				src := idx.sources[file.SourceID]
				codec := fileCodecs(file)
				item.SourceID, item.SourceName, item.SourceKind = file.SourceID, src.Name, welcome.SourceKind(src.Kind)
				item.RemotePath, item.PlayURL, item.FileSize = file.Path, filePlayURL(file), file.Size
				var cParts []string
				for _, p := range []string{codec.Resolution, codec.VideoCodec, codec.HDRFormat, codec.AudioCodec} {
					if strings.TrimSpace(p) != "" {
						cParts = append(cParts, strings.TrimSpace(p))
					}
				}
				item.CodecSummary = strings.Join(cParts, " · ")
				if item.Runtime <= 0 && file.DurationSec > 0 {
					item.Runtime = mediaDuration(file.DurationSec)
				}
				if out.RemotePath == "" {
					out.RemotePath = file.Path
					out.FileSize = file.Size
					out.SourceKind = welcome.SourceKind(src.Kind)
					if src.Name != "" {
						out.SourceName = src.Name
					}
					if out.CodecSummary == "" {
						out.CodecSummary = item.CodecSummary
					}
					if out.Resolution == "" {
						out.Resolution, out.HDRFormat, out.AudioFormat = codec.Resolution, codec.HDRFormat, codec.AudioCodec
					}
				}
			}
			if _, isOff := idx.completedDownload(file); isOff {
				item.IsOffline = true
			}
			if idx.isDownloading(file) {
				item.IsDownloading = true
			}
			progress = mergeWatchProgress(progress, idx.progress[file.ID])
		}
		if item.IsOffline {
			epOfflineCount++
		}
		if item.IsDownloading {
			epDownloading = true
		}
		item.Progress, item.Watched, item.LastPlayedAt = mediaDuration(progress.PositionSec), progress.Watched, progress.LastPlayedAt
		if !item.Watched {
			out.UnwatchedCount++
		}
		if ep.StillKey != "" {
			out.Stills = append(out.Stills, ep.StillKey)
		}
		season := &out.Seasons[len(out.Seasons)-1]
		season.Episodes = append(season.Episodes, item)
	}
	if len(episodes) != 0 {
		out.Unwatched = out.UnwatchedCount != 0
		out.EpisodeCount = len(episodes)
		out.OfflineCount = epOfflineCount
		out.IsOffline = out.IsOffline || epOfflineCount > 0
		out.MediaCard.IsOffline = out.IsOffline
		out.IsDownloading = out.IsDownloading || epDownloading
		out.MediaCard.IsDownloading = out.IsDownloading
	}
	return out, true
}

type mediaCodecs struct{ VideoCodec, AudioCodec, Resolution, HDRFormat string }

func fileCodecs(file library.MediaFile) mediaCodecs {
	var out mediaCodecs
	_ = json.Unmarshal([]byte(file.CodecSummaryJSON), &out)
	return out
}

func mediaTags(file library.MediaFile) []string {
	codec := fileCodecs(file)
	var tags []string
	if codec.Resolution == "4K" || strings.HasPrefix(codec.Resolution, "2160") {
		tags = append(tags, "4K")
	}
	if codec.HDRFormat != "" && codec.HDRFormat != "SDR" {
		tags = append(tags, codec.HDRFormat)
	}
	return tags
}

func mediaDuration(sec float64) time.Duration { return time.Duration(sec * float64(time.Second)) }

func offlineAvailable(ctx context.Context, db *library.DB, file library.MediaFile) bool {
	rows, _ := db.CompletedDownloads(ctx, file.SourceID, file.Path, file.ID)
	return len(rows) != 0
}

func (b welcomeLibrary) ToggleFavorite(id string) (bool, error) {
	db, ctx, ok := b.db()
	if !ok {
		return false, fs.ErrClosed
	}
	rows, err := db.ListFavorites(ctx)
	if err != nil {
		return false, err
	}
	on := !slices.Contains(rows, id)
	err = db.SetFavorite(ctx, id, on)
	b.app.media.changes.notify()
	return on, err
}

func (b welcomeLibrary) MarkWatched(id, episode string, watched bool) error {
	db, ctx, ok := b.db()
	if !ok {
		return fs.ErrClosed
	}
	key := firstNonempty(episode, id)
	idx := b.index()
	files := idx.files[key]
	if file, err := db.GetMediaFile(ctx, key); err == nil {
		files = []library.MediaFile{file}
	}
	if len(files) == 0 {
		files = []library.MediaFile{{ID: key}}
	}
	var result error
	for _, file := range files {
		row := idx.progress[file.ID]
		row.MediaKey, row.Watched, row.UpdatedAt = file.ID, watched, time.Now()
		if watched {
			row.DurationSec = max(row.DurationSec, file.DurationSec)
			row.PositionSec = row.DurationSec
			row.LastPlayedAt = row.UpdatedAt
		}
		if err := db.PutWatchProgress(ctx, row); err != nil {
			result = errors.Join(result, err)
			continue
		}
		if p, ok := b.app.VFSRegistry.Get(file.SourceID); ok {
			if server, ok := p.(vfs.MediaServerProvider); ok {
				itemID, _, _ := strings.Cut(file.Path, "/")
				result = errors.Join(result, server.MarkWatched(ctx, itemID, watched))
			}
		}
		if watched && b.app.Config.Bool(config.KeyDownloadDeleteOnWatched) {
			result = errors.Join(result, b.app.Downloads.DeleteWatched(ctx, file.SourceID, file.Path, file.ID))
		}
	}
	b.app.media.changes.notify()
	return result
}

func (b welcomeLibrary) RemoveContinue(id string) error {
	db, ctx, ok := b.db()
	if !ok {
		return fs.ErrClosed
	}
	err := db.DeleteWatchProgress(ctx, id)
	b.app.media.changes.notify()
	return err
}

func (b welcomeLibrary) Rematch(id, query string) error {
	db, ctx, ok := b.db()
	if !ok {
		return fs.ErrClosed
	}
	row, err := db.GetMediaItem(ctx, id)
	if err != nil {
		return err
	}
	b.app.mediaBackground(func(ctx context.Context) {
		candidates, err := b.app.Library.SearchMetadata(ctx, id, query)
		if err != nil || len(candidates) == 0 {
			mediaWarning("search metadata for rematch", err)
			return
		}
		best := candidates[0]
		mediaWarning("rematch media", b.app.Library.Rematch(ctx, id, best.ProviderID, best.ExternalID, row.ScrapeLocked))
		b.app.media.changes.notify()
	})
	return nil
}

func toScanProgressView(p library.ScanProgress) welcome.ScanProgressView {
	return welcome.ScanProgressView{
		Phase:        p.Phase,
		Path:         p.Path,
		Directories:  p.Directories,
		Visited:      p.Visited,
		Updated:      p.Updated,
		Skipped:      p.Skipped,
		ScrapeDone:   p.ScrapeDone,
		ScrapeTotal:  p.ScrapeTotal,
		CurrentTitle: p.CurrentTitle,
	}
}

func (b welcomeLibrary) SearchRematch(ctx context.Context, mediaID, query string) ([]welcome.RematchCandidate, error) {
	candidates, err := b.app.SearchRematchCandidates(ctx, mediaID, query)
	if err != nil {
		if errors.Is(err, library.ErrNoScrapers) {
			return nil, welcome.ErrNoScrapers
		}
		return nil, err
	}
	out := make([]welcome.RematchCandidate, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, welcome.RematchCandidate{
			ProviderID:    c.ProviderID,
			ProviderName:  c.ProviderName,
			ExternalID:    c.ExternalID,
			Title:         c.Title,
			OriginalTitle: c.OriginalTitle,
			Year:          c.Year,
			Overview:      c.Overview,
			PosterURL:     c.PosterURL,
		})
	}
	return out, nil
}

func (b welcomeLibrary) ApplyRematch(ctx context.Context, mediaID, providerID, externalID string, lock bool) error {
	if err := b.app.ApplyRematch(ctx, mediaID, providerID, externalID, lock); err != nil {
		if errors.Is(err, library.ErrNoScrapers) {
			return welcome.ErrNoScrapers
		}
		return err
	}
	return nil
}

func (b welcomeLibrary) ScrapeProgress() (welcome.ScanProgressView, bool) {
	progress, ok := b.app.GlobalScrapeProgress()
	if !ok {
		return welcome.ScanProgressView{}, false
	}
	return toScanProgressView(progress), true
}

func (b welcomeLibrary) ScraperStatus() welcome.ScraperStatusView {
	st := welcome.ScraperStatusView{
		HasMovieSeriesScraper: b.app.HasScrapers(),
	}
	idx := b.index()
	for _, row := range idx.items {
		if (row.Kind == string(welcome.MediaMovie) || row.Kind == string(welcome.MediaSeries)) &&
			row.ScrapePending() && !row.ScrapeLocked {
			st.PendingMovieSeries++
		}
	}
	return st
}

func (b welcomeLibrary) SetScrapeLocked(id string, locked bool) error {
	_, ctx, ok := b.db()
	if !ok {
		return fs.ErrClosed
	}
	err := b.app.Library.SetScrapeLocked(ctx, id, locked)
	b.app.media.changes.notify()
	return err
}
