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
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	mu                sync.Mutex
	next              uint64
	listeners         map[uint64]func()
	dataListeners     map[uint64]func()
	progressListeners map[uint64]func()
	onChange          func(urgent bool)
}

func (m *mediaChanges) setOnChange(fn func(urgent bool)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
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

func (m *mediaChanges) subscribeData(fn func()) func() {
	m.mu.Lock()
	if m.dataListeners == nil {
		m.dataListeners = make(map[uint64]func())
	}
	m.next++
	id := m.next
	m.dataListeners[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.dataListeners, id)
		m.mu.Unlock()
	}
}

func (m *mediaChanges) subscribeProgress(fn func()) func() {
	m.mu.Lock()
	if m.progressListeners == nil {
		m.progressListeners = make(map[uint64]func())
	}
	m.next++
	id := m.next
	m.progressListeners[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.progressListeners, id)
		m.mu.Unlock()
	}
}

func (m *mediaChanges) notify() {
	m.mu.Lock()
	onChange := m.onChange
	callbacks := make([]func(), 0, len(m.listeners)+len(m.dataListeners))
	for _, fn := range m.listeners {
		callbacks = append(callbacks, fn)
	}
	for _, fn := range m.dataListeners {
		callbacks = append(callbacks, fn)
	}
	m.mu.Unlock()
	if onChange != nil {
		onChange(true)
	}
	for _, callback := range callbacks {
		callback()
	}
}

// notifyProgress updates lightweight in-memory UI indicators (such as scan
// counters) immediately while throttling heavy off-thread catalog rebuilds.
func (m *mediaChanges) notifyProgress() {
	m.mu.Lock()
	onChange := m.onChange
	callbacks := make([]func(), 0, len(m.listeners)+len(m.progressListeners))
	for _, fn := range m.listeners {
		callbacks = append(callbacks, fn)
	}
	for _, fn := range m.progressListeners {
		callbacks = append(callbacks, fn)
	}
	m.mu.Unlock()
	if onChange != nil {
		onChange(false)
	}
	for _, callback := range callbacks {
		callback()
	}
}

// notifyUI delivers subscriber callbacks after the background snapshot worker
// has already published a new immutable catalog snapshot.
func (m *mediaChanges) notifyUI() {
	m.mu.Lock()
	callbacks := make([]func(), 0, len(m.listeners)+len(m.dataListeners))
	for _, fn := range m.listeners {
		callbacks = append(callbacks, fn)
	}
	for _, fn := range m.dataListeners {
		callbacks = append(callbacks, fn)
	}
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

func (b welcomeLibrary) SubscribeData(fn func()) func() {
	return b.app.media.changes.subscribeData(fn)
}

func (b welcomeLibrary) SubscribeProgress(fn func()) func() {
	return b.app.media.changes.subscribeProgress(fn)
}

func (b welcomeBridge) db() (*library.DB, context.Context, bool) {
	if err := b.app.ensureMediaPlatform(); err != nil {
		return nil, context.Background(), false
	}
	return b.app.LibraryDB, b.app.media.ctx, true
}

func (a *Application) newWelcomeWindow(version string) *welcome.WelcomeWindow {
	b := welcomeBridge{app: a}
	var settingsHost welcome.SettingsHost
	if a.SettingsWindow != nil {
		settingsHost = a.SettingsWindow
	}
	w := welcome.New(welcome.WelcomeDeps{
		PluginSlots: a.PluginSlots, PluginSDUI: a.PluginSDUI, PluginSurfaces: a.PluginSurfaces, PluginThemes: a.PluginThemes,
		MountPluginWebView: a.mountPluginWebView, PluginSourceSchemas: a.pluginSourceSchemas, BuiltinSourceKinds: a.Plugins.BuiltinSourceKinds,
		AvailableSourcePlugins: a.availableSourcePlugins, PrepareSourcePlugin: a.prepareSourcePlugin, PrepareExistingSource: a.prepareExistingSource,
		PluginSearchProviders: a.pluginSearchProviders, PluginSearchProvidersCtx: a.pluginSearchProvidersCtx,
		OnPluginAction: a.onPluginAction, OnPluginRouteActivate: a.activatePluginRoute,
		Config: a.Config, History: a.History, FFmpeg: a.FFmpeg, ThumbCache: a.ThumbnailCache, Version: version,
		Library: welcomeLibrary{b}, Sources: welcomeSources{b}, Downloads: welcomeDownloads{b}, MediaAuth: welcomeSources{b}, DefaultPlayer: welcomeDefaultPlayer{app: a}, Settings: settingsHost,
		ArtworkLoader: a.loadWelcomeArtwork, HeroArtworkLoader: a.loadWelcomeHeroArtwork, DetailSections: a.welcomeDetailSections, AppActions: a.Actions,
		Actions: welcome.WelcomeActions{
			OpenFileDialog: a.Actions.OpenFileDialog, OpenURLWindow: a.Actions.OpenURLWindow, OpenSettingsWindow: a.Actions.OpenSettingsWindow,
			OpenExternalURL: a.openExternalURL,
			PlayFiles:       func(paths []string) { a.openFiles(paths, false) },
			LaunchPlayback:  a.playWelcomeURL,
			RevealFile:      func(name string) { _ = a.Extras.OpenInFileManager(name) },
			ChooseFolder: func() (string, bool) {
				items, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true})
				if err != nil || len(items) == 0 {
					return "", false
				}
				return items[0], true
			},
		},
	})
	w.OnToggleBigScreen = a.ToggleBigScreenMode
	w.SetLANPairCallbacks(a.lanPairCallbacks())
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
	id := file.ID
	simple := true
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= 0x20 || c >= 0x7f || c == '%' || c == '?' || c == '#' {
			simple = false
			break
		}
	}
	if simple {
		return "beeplayer-file:" + id
	}
	return (&url.URL{Scheme: "beeplayer-file", Opaque: id}).String()
}

func sourcePlayURL(source, name string) string {
	values := url.Values{"source": {source}, "path": {name}}
	return (&url.URL{Scheme: "beeplayer-vfs", RawQuery: values.Encode()}).String()
}

func (a *Application) playWelcomeURL(raw string, complete func(error)) {
	finish := func(err error) {
		mediaWarning("open welcome playback", err)
		complete(err)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "beeplayer-vfs" && u.Scheme != "beeplayer-file" {
		open := func() { finish(a.openFilesWithResult([]string{raw}, false)) }
		if a.uiReady {
			mygo.App.WhenReady(open)
		} else {
			open()
		}
		return
	}
	if !a.uiReady {
		finish(a.playWelcomeMedia(u))
		return
	}
	go func() {
		err := a.playWelcomeMedia(u)
		mygo.App.WhenReady(func() { finish(err) })
	}()
}

func (a *Application) playWelcomeMedia(u *url.URL) error {
	ctx, done, err := a.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if u.Scheme == "beeplayer-file" {
		return a.playIndexedURL(ctx, u)
	}
	ctx, err = a.catalogPlaybackContext(ctx, u)
	if err != nil {
		return err
	}
	return a.PlayVFS(ctx, u.Query().Get("source"), u.Query().Get("path"))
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

func localSourceRoots(sources []library.Source) []localSourceRoot {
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

func (idx *welcomeLibraryIndex) resolveLocalPlaybackEntry(roots []localSourceRoot, rawURL string) (library.PlaybackEntry, library.Source, bool) {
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
				entry := idx.playbackEntry(library.MediaFileID(sr.source.ID, cleanRel))
				if entry.File == nil {
					continue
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
	idx := b.index()
	roots := localSourceRoots(idx.sourceRows)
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
		entry, src, found := idx.resolveLocalPlaybackEntry(roots, raw)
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

// The snapshot holds the same playback relationships used by ContinueWatching
// and legacy local history. Look up all three rows without additional queries.
func (idx *welcomeLibraryIndex) playbackEntry(id string) library.PlaybackEntry {
	file := idx.fileByID[id]
	if file == nil {
		return library.PlaybackEntry{}
	}
	entry := library.PlaybackEntry{File: file}
	itemID := file.ItemID
	if file.EpisodeID != "" {
		entry.Episode = idx.episodeByID[file.EpisodeID]
		if entry.Episode != nil {
			itemID = entry.Episode.SeriesID
		}
	}
	if item := idx.itemByID[firstNonempty(itemID, id)]; item != nil {
		entry.Item = *item
	}
	return entry
}

func (b welcomeLibrary) ContinueWatching() []welcome.ContinueItem {
	_, ctx, ok := b.db()
	if !ok {
		return nil
	}
	idx := b.indexPtr()
	var next []library.PlaybackEntry
	if idx.nextUpLoaded {
		next = idx.nextUp
	} else if !b.app.media.welcomeIndex.useAsync(b.app) && b.app.Library != nil {
		next, _ = b.app.Library.NextUp(ctx, 20)
	}
	roots := localSourceRoots(idx.sourceRows)
	var history map[string]model.HistoryEntry
	if b.app.History != nil {
		entries := b.app.History.Entries()
		history = make(map[string]model.HistoryEntry, len(entries))
		for _, row := range entries {
			history[library.LegacyMediaKey(row.URL)] = row
		}
	}
	out := make([]welcome.ContinueItem, 0, len(idx.recent)+len(next))
	seenOrigin := make(map[string]struct{}, len(idx.recent))
	seenEpisode := make(map[string]struct{}, len(idx.recent))
	seenSeries := make(map[string]struct{}, len(idx.recent))
	for _, key := range idx.recent {
		row := idx.playbackEntry(key)
		if play, ok := idx.personal.Plays[key]; ok && row.Item.ID == "" {
			c := play.Record.Card
			id := library.CatalogItemID(play.Record.SourceID, c.ID)
			if c.Live || idx.latestCatalog[id] != key {
				continue
			}
			if row.File == nil {
				row.File = &library.MediaFile{ID: key, SourceID: play.Record.SourceID, Path: play.Episode.Path}
			}
			row.Item = library.MediaItem{ID: id, Title: c.Title, Kind: c.MediaKind, PosterKey: c.ArtworkURL}
			if c.MediaKind == "series" {
				row.Episode = &library.Episode{ID: key, Title: play.Episode.Name, SeasonNum: play.Episode.Season, EpisodeNum: play.Episode.Episode}
			}
			row.Progress = idx.progress[key]
			item := idx.continueItem(row, false)
			item.URL = catalogPlayURL(id, play.Record.SourceID, play.Episode.Path, "")
			out = append(out, item)
			seenOrigin[key] = struct{}{}
			continue
		}
		if library.DecodeMediaMetadata(row.Item.MetadataJSON).Live {
			continue
		}
		row.Progress = idx.progress[key]
		if row.File == nil {
			entry, hasHist := history[row.Progress.MediaKey]
			lookupURL := row.Progress.MediaKey
			if hasHist && entry.URL != "" {
				lookupURL = entry.URL
			}
			if resolved, _, matched := idx.resolveLocalPlaybackEntry(roots, lookupURL); matched && resolved.File != nil {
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
				item := idx.continueItem(resolved, false)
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
			item := idx.continueItem(row, false)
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
		item := idx.continueItem(row, true)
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

func (idx *welcomeLibraryIndex) continueItem(row library.PlaybackEntry, next bool) welcome.ContinueItem {
	file := *row.File
	source := idx.sources[file.SourceID]
	// CompletedDownloads uses the path only for files without an ID.
	_, offline := idx.completedByFile[file.ID]
	if file.ID == "" {
		_, offline = idx.completedBySourcePath[sourcePathKey{file.SourceID, file.Path}]
	}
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
		IsNextUp: next, IsLocal: source.Kind == "local", IsNetwork: source.Kind != "local", IsOffline: file.IsLocalCopy || offline}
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

const scanCatalogRefreshInterval = 3 * time.Second

type welcomeIndexCache struct {
	mu           sync.RWMutex
	db           *library.DB
	version      library.CatalogVersion
	providers    libraryProviders
	snapshot     *welcomeLibraryIndex
	published    atomic.Pointer[welcomeLibraryIndex]
	asyncMode    atomic.Bool
	workerMu     sync.Mutex
	workerActive bool
	wake         chan struct{}
	urgent       atomic.Bool
	lastBuild    time.Time
	buildHook    func()
}

func (c *welcomeIndexCache) setAsyncMode(on bool) { c.asyncMode.Store(on) }

func (c *welcomeIndexCache) setBuildHook(fn func()) {
	c.workerMu.Lock()
	c.buildHook = fn
	c.workerMu.Unlock()
}

func (c *welcomeIndexCache) useAsync(a *Application) bool {
	return c.asyncMode.Load() || (a != nil && a.uiReady && mygo.App.IsReady())
}

func (c *welcomeIndexCache) scheduleRebuild(a *Application, urgent bool) {
	if a == nil || a.LibraryDB == nil {
		return
	}
	if urgent {
		c.urgent.Store(true)
	}
	c.workerMu.Lock()
	if c.wake == nil {
		c.wake = make(chan struct{}, 1)
	}
	wake := c.wake
	if !c.workerActive {
		c.workerActive = true
		ctx := a.media.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		a.media.work.Go(func() { c.runWorker(a, ctx) })
	}
	c.workerMu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (c *welcomeIndexCache) runWorker(a *Application, ctx context.Context) {
	defer func() {
		c.workerMu.Lock()
		c.workerActive = false
		c.workerMu.Unlock()
	}()
	c.workerMu.Lock()
	wake := c.wake
	c.workerMu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
		for {
			urgent := c.urgent.Swap(false)
			if !urgent && !c.lastBuild.IsZero() {
				if wait := scanCatalogRefreshInterval - time.Since(c.lastBuild); wait > 0 {
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					case <-wake:
						timer.Stop()
						if c.urgent.Load() {
							continue
						}
					}
				}
			}
			if ctx.Err() != nil {
				return
			}
			if c.rebuildOnce(a, ctx) {
				a.media.changes.notifyUI()
			}
			if !c.urgent.Load() {
				break
			}
		}
	}
}

func nextUpItemsUnchanged(nextUp []library.PlaybackEntry, itemByID map[string]*library.MediaItem) bool {
	for i := range nextUp {
		cur := itemByID[nextUp[i].Item.ID]
		if cur == nil || !sameMediaItem(*cur, nextUp[i].Item) {
			return false
		}
	}
	return true
}

func (c *welcomeIndexCache) rebuildOnce(a *Application, ctx context.Context) bool {
	db := a.LibraryDB
	if db == nil {
		return false
	}
	c.workerMu.Lock()
	hook := c.buildHook
	c.workerMu.Unlock()
	if hook != nil {
		hook()
	}
	if ctx.Err() != nil {
		return false
	}
	version, err := db.CatalogSnapshotVersion(ctx)
	providers := a.libraryProviders()
	c.mu.RLock()
	sameDB := c.db == db
	prev := c.snapshot
	prevVersion := c.version
	sameProv := sameLibraryProviders(c.providers, providers)
	c.mu.RUnlock()
	if err == nil && sameDB && prevVersion == version && prev != nil && sameProv {
		return false
	}
	dirty := library.CatalogAll
	if !sameDB {
		prev = nil
	} else if err == nil && prev != nil {
		dirty = library.DirtyTables(prevVersion, version)
		if dirty == 0 && sameProv {
			c.mu.Lock()
			if c.db == db && c.version == prevVersion {
				c.version = version
			}
			c.mu.Unlock()
			return false
		}
	}
	out, complete := loadWelcomeIndexFrom(ctx, db, prev, dirty)
	if !complete || ctx.Err() != nil {
		return false
	}
	out.providers = providers
	reuseNextUp := prev != nil && prev.nextUpLoaded &&
		dirty&(library.CatalogProgress|library.CatalogEpisodes|library.CatalogFiles) == 0 &&
		(dirty&library.CatalogItems == 0 || nextUpItemsUnchanged(prev.nextUp, out.itemByID))
	if reuseNextUp {
		out.nextUp = prev.nextUp
		out.nextUpLoaded = true
	} else if a.Library != nil {
		if next, nextErr := a.Library.NextUp(ctx, 20); nextErr == nil {
			out.nextUp = next
			out.nextUpLoaded = true
		}
	}
	snap := &out
	snap.prebuildCardsFrom(providers, prev, dirty)
	c.mu.Lock()
	if err == nil {
		c.db, c.version, c.providers, c.snapshot = db, version, providers, snap
	} else {
		c.snapshot = snap
	}
	c.mu.Unlock()
	c.published.Store(snap)
	c.lastBuild = time.Now()
	return true
}

type welcomeCardCache struct {
	mu            sync.RWMutex
	ready         bool
	providers     libraryProviders
	cards         []welcome.MediaCard
	recentlyAdded []welcome.MediaCard
}

type welcomeSearchPathCache struct {
	once  sync.Once
	paths []string
}

// Published snapshots are immutable, including the rows referenced by ID.
type welcomeLibraryIndex struct {
	personal              library.PersonalCatalog
	latestCatalog         map[string]string
	movies                map[string]*movieGroup
	hasPluginMovie        bool
	providers             libraryProviders
	sourceRows            []library.Source
	sourceCounts          map[string]int
	recent                []string
	itemByID              map[string]*library.MediaItem
	fileByID              map[string]*library.MediaFile
	fileBySourcePath      map[sourcePathKey]*library.MediaFile
	episodeByID           map[string]*library.Episode
	items                 []library.MediaItem
	itemMeta              []library.MediaMetadata // Decoded once per snapshot, aligned with items.
	allFiles              []library.MediaFile     // ReadCatalog order: path, id
	searchPathCache       *welcomeSearchPathCache // Lowercase paths aligned with allFiles, built lazily on first search.
	files                 map[string][]library.MediaFile
	episodes              map[string][]library.Episode
	progress              map[string]library.WatchProgress
	sources               map[string]library.Source
	favorites             map[string]bool
	downloads             []library.Download
	activeDownloads       int
	completedByFile       map[string]library.Download
	completedBySourcePath map[sourcePathKey]library.Download
	activeByFile          map[string]bool
	activeBySourcePath    map[sourcePathKey]bool
	pendingMovieSeries    int
	nextUp                []library.PlaybackEntry
	nextUpLoaded          bool

	cardCache *welcomeCardCache
}

func (idx *welcomeLibraryIndex) lazySearchPaths() []string {
	if len(idx.allFiles) == 0 {
		return nil
	}
	cache := idx.searchPathCache
	if cache == nil {
		paths := make([]string, len(idx.allFiles))
		for i := range idx.allFiles {
			if !idx.allFiles[i].IsLocalCopy {
				paths[i] = lowerASCIIOrFold(idx.allFiles[i].Path)
			}
		}
		return paths
	}
	cache.once.Do(func() {
		paths := make([]string, len(idx.allFiles))
		for i := range idx.allFiles {
			if !idx.allFiles[i].IsLocalCopy {
				paths[i] = lowerASCIIOrFold(idx.allFiles[i].Path)
			}
		}
		cache.paths = paths
	})
	return cache.paths
}

func sameLibraryProviders(a, b libraryProviders) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !reflect.DeepEqual(av, bv) {
			return false
		}
	}
	return true
}

func (b welcomeLibrary) indexPtr() *welcomeLibraryIndex {
	cache := &b.app.media.welcomeIndex
	if cache.useAsync(b.app) {
		if snap := cache.published.Load(); snap != nil {
			return snap
		}
		if _, _, ok := b.db(); ok {
			cache.scheduleRebuild(b.app, true)
		}
		return &welcomeLibraryIndex{}
	}
	db, ctx, ok := b.db()
	if !ok {
		return &welcomeLibraryIndex{}
	}
	version, err := db.CatalogSnapshotVersion(ctx)
	if err == nil {
		cache.mu.RLock()
		if cache.db == db && cache.version == version && cache.snapshot != nil {
			snap := cache.snapshot
			cache.mu.RUnlock()
			return snap
		}
		cache.mu.RUnlock()
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	version, err = db.CatalogSnapshotVersion(ctx)
	if err == nil && cache.db == db && cache.version == version && cache.snapshot != nil {
		return cache.snapshot
	}
	var prev *welcomeLibraryIndex
	dirty := library.CatalogAll
	if err == nil && cache.db == db && cache.snapshot != nil {
		prev = cache.snapshot
		dirty = library.DirtyTables(cache.version, version)
		if dirty == 0 {
			cache.version = version
			return cache.snapshot
		}
	}
	out, complete := loadWelcomeIndexFrom(ctx, db, prev, dirty)
	snap := &out
	// Tag a complete snapshot with the version observed before the read.
	// A concurrent commit invalidates it on the next lookup without ever
	// publishing old rows under the newer version.
	if err == nil && complete {
		cache.db, cache.version, cache.snapshot = db, version, snap
		cache.published.Store(snap)
	}
	return snap
}

func (b welcomeLibrary) index() welcomeLibraryIndex {
	return *b.indexPtr()
}

func lowerASCIIOrFold(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 || (c >= 'A' && c <= 'Z') {
			return strings.ToLower(s)
		}
	}
	return s
}

func decodeAllItemMetadata(items []library.MediaItem) []library.MediaMetadata {
	n := len(items)
	if n == 0 {
		return nil
	}
	meta := make([]library.MediaMetadata, n)
	hasNonEmpty := false
	for i := range items {
		if raw := items[i].MetadataJSON; len(raw) > 2 {
			hasNonEmpty = true
			break
		}
	}
	if !hasNonEmpty {
		return meta
	}
	workers := 1
	if n >= 256 {
		workers = min(4, max(1, runtime.NumCPU()))
	}
	if workers == 1 {
		for i := range items {
			if raw := items[i].MetadataJSON; len(raw) > 2 {
				meta[i] = library.DecodeMediaMetadata(raw)
			}
		}
		return meta
	}
	chunk := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for w := range workers {
		start := w * chunk
		if start >= n {
			break
		}
		end := min(n, start+chunk)
		wg.Go(func() {
			for i := start; i < end; i++ {
				if raw := items[i].MetadataJSON; len(raw) > 2 {
					meta[i] = library.DecodeMediaMetadata(raw)
				}
			}
		})
	}
	wg.Wait()
	return meta
}

func decodeItemMetadataIncremental(items []library.MediaItem, prev *welcomeLibraryIndex) []library.MediaMetadata {
	if prev == nil || len(prev.items) == 0 || len(prev.itemMeta) != len(prev.items) {
		return decodeAllItemMetadata(items)
	}
	n := len(items)
	if n == 0 {
		return nil
	}
	meta := make([]library.MediaMetadata, n)
	var prevIdxByID map[string]int
	var decodeIndices []int
	for i := range items {
		raw := items[i].MetadataJSON
		if len(raw) <= 2 {
			continue
		}
		matched := false
		if i < len(prev.items) && prev.items[i].ID == items[i].ID {
			if prev.items[i].MetadataJSON == raw {
				meta[i] = prev.itemMeta[i]
				matched = true
			}
		} else {
			if prevIdxByID == nil {
				prevIdxByID = make(map[string]int, len(prev.items))
				for j := range prev.items {
					prevIdxByID[prev.items[j].ID] = j
				}
			}
			if j, ok := prevIdxByID[items[i].ID]; ok && prev.items[j].MetadataJSON == raw {
				meta[i] = prev.itemMeta[j]
				matched = true
			}
		}
		if !matched {
			decodeIndices = append(decodeIndices, i)
		}
	}
	if len(decodeIndices) == 0 {
		return meta
	}
	if len(decodeIndices) < 64 {
		for _, i := range decodeIndices {
			meta[i] = library.DecodeMediaMetadata(items[i].MetadataJSON)
		}
		return meta
	}
	workers := min(4, max(1, runtime.NumCPU()))
	chunk := (len(decodeIndices) + workers - 1) / workers
	var wg sync.WaitGroup
	for w := range workers {
		start := w * chunk
		if start >= len(decodeIndices) {
			break
		}
		end := min(len(decodeIndices), start+chunk)
		wg.Go(func() {
			for _, i := range decodeIndices[start:end] {
				meta[i] = library.DecodeMediaMetadata(items[i].MetadataJSON)
			}
		})
	}
	wg.Wait()
	return meta
}

func buildFileBySourcePath(allFiles []library.MediaFile) map[sourcePathKey]*library.MediaFile {
	if len(allFiles) == 0 {
		return nil
	}
	out := make(map[sourcePathKey]*library.MediaFile, len(allFiles))
	for i := range allFiles {
		file := &allFiles[i]
		sp := sourcePathKey{sourceID: file.SourceID, remotePath: file.Path}
		if existing, ok := out[sp]; !ok || (existing.IsLocalCopy && !file.IsLocalCopy) {
			out[sp] = file
		}
	}
	return out
}

func loadWelcomeIndexFrom(ctx context.Context, db *library.DB, prev *welcomeLibraryIndex, dirty library.CatalogMask) (welcomeLibraryIndex, bool) {
	if prev == nil || dirty == library.CatalogAll {
		return loadWelcomeIndex(ctx, db)
	}
	if dirty == 0 {
		out := *prev
		out.cardCache = new(welcomeCardCache)
		out.nextUp = nil
		out.nextUpLoaded = false
		return out, true
	}
	catalog, err := db.ReadCatalogMasked(ctx, dirty)
	if err != nil {
		return welcomeLibraryIndex{}, false
	}
	out := *prev
	out.cardCache = new(welcomeCardCache)
	out.nextUp = nil
	out.nextUpLoaded = false

	if dirty&library.CatalogItems != 0 {
		items := catalog.Items
		out.items = items
		out.itemMeta = decodeItemMetadataIncremental(items, prev)
		out.itemByID = make(map[string]*library.MediaItem, len(items))
		out.pendingMovieSeries = 0
		out.hasPluginMovie = false
		for i := range items {
			it := &items[i]
			out.itemByID[it.ID] = it
			if (it.Kind == string(welcome.MediaMovie) || it.Kind == string(welcome.MediaSeries)) &&
				it.ScrapePending() && !it.ScrapeLocked {
				out.pendingMovieSeries++
			}
			if !out.hasPluginMovie && it.Kind == "movie" && it.Year > 0 && out.itemMeta[i].PluginLibrary != nil {
				out.hasPluginMovie = true
			}
		}
	}
	if dirty&library.CatalogSources != 0 {
		out.sourceRows = catalog.Sources
		out.sources = make(map[string]library.Source, len(catalog.Sources))
		for _, source := range catalog.Sources {
			out.sources[source.ID] = source
		}
	}
	if dirty&library.CatalogDownloads != 0 {
		out.downloads = catalog.Downloads
		out.activeDownloads = 0
		if len(catalog.Downloads) > 0 {
			out.completedByFile = make(map[string]library.Download, len(catalog.Downloads))
			out.completedBySourcePath = make(map[sourcePathKey]library.Download, len(catalog.Downloads))
			out.activeByFile = make(map[string]bool)
			out.activeBySourcePath = make(map[sourcePathKey]bool)
			for _, dl := range catalog.Downloads {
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
					out.activeDownloads++
					if dl.OriginFileID != "" {
						out.activeByFile[dl.OriginFileID] = true
					}
					if dl.SourceID != "" && dl.RemotePath != "" {
						out.activeBySourcePath[sp] = true
					}
				}
			}
		} else {
			out.completedByFile = nil
			out.completedBySourcePath = nil
			out.activeByFile = nil
			out.activeBySourcePath = nil
		}
	}
	if dirty&library.CatalogFiles != 0 {
		files := catalog.Files
		out.allFiles = files
		out.fileByID = make(map[string]*library.MediaFile, len(files))
		out.files = make(map[string][]library.MediaFile, len(files))
		out.sourceCounts = make(map[string]int, len(out.sourceRows))
		out.searchPathCache = new(welcomeSearchPathCache)
		hasDownloads := len(out.downloads) > 0
		if hasDownloads {
			out.fileBySourcePath = make(map[sourcePathKey]*library.MediaFile, len(files))
		} else {
			out.fileBySourcePath = nil
		}
		for i := range files {
			file := &files[i]
			out.fileByID[file.ID] = file
			if hasDownloads {
				sp := sourcePathKey{sourceID: file.SourceID, remotePath: file.Path}
				if existing, ok := out.fileBySourcePath[sp]; !ok || (existing.IsLocalCopy && !file.IsLocalCopy) {
					out.fileBySourcePath[sp] = file
				}
			}
			if file.IsLocalCopy {
				continue
			}
			out.sourceCounts[file.SourceID]++
			key := firstNonempty(file.EpisodeID, file.ItemID)
			if group := out.files[key]; len(group) == 0 {
				out.files[key] = files[i : i+1 : i+1]
			} else {
				out.files[key] = append(group, *file)
			}
		}
	} else if len(out.downloads) == 0 {
		out.fileBySourcePath = nil
	} else if out.fileBySourcePath == nil {
		out.fileBySourcePath = buildFileBySourcePath(out.allFiles)
	}
	if dirty&library.CatalogEpisodes != 0 {
		episodes := catalog.Episodes
		out.episodeByID = make(map[string]*library.Episode, len(episodes))
		out.episodes = make(map[string][]library.Episode, min(len(episodes), len(out.items)))
		start := 0
		for i := range episodes {
			ep := &episodes[i]
			out.episodeByID[ep.ID] = ep
			if i+1 == len(episodes) || ep.SeriesID != episodes[i+1].SeriesID {
				out.episodes[ep.SeriesID] = episodes[start : i+1 : i+1]
				start = i + 1
			}
		}
	}
	if dirty&library.CatalogProgress != 0 {
		out.recent = nil
		if len(catalog.Progress) > 0 {
			out.progress = make(map[string]library.WatchProgress, len(catalog.Progress))
			for _, entry := range catalog.Progress {
				out.progress[entry.MediaKey] = entry
				if !entry.Watched && entry.PositionSec > 0 && len(out.recent) < 50 {
					out.recent = append(out.recent, entry.MediaKey)
				}
			}
		} else {
			out.progress = nil
		}
	}
	if dirty&library.CatalogFavorites != 0 {
		if len(catalog.Favorites) > 0 {
			out.favorites = make(map[string]bool, len(catalog.Favorites))
			for _, key := range catalog.Favorites {
				out.favorites[key] = true
			}
		} else {
			out.favorites = nil
		}
	}
	if !out.hasPluginMovie {
		out.movies = nil
	} else if dirty&(library.CatalogItems|library.CatalogFiles|library.CatalogProgress|library.CatalogFavorites|library.CatalogDownloads) != 0 {
		out.movies = out.buildMovieGroups()
	}
	if err := out.loadPersonal(ctx, db); err != nil {
		return welcomeLibraryIndex{}, false
	}
	return out, true
}

func loadWelcomeIndex(ctx context.Context, db *library.DB) (welcomeLibraryIndex, bool) {
	catalog, err := db.ReadCatalog(ctx)
	if err != nil {
		return welcomeLibraryIndex{}, false
	}
	items := catalog.Items
	files := catalog.Files
	episodes := catalog.Episodes
	hasDownloads := len(catalog.Downloads) > 0
	out := welcomeLibraryIndex{
		items:           items,
		allFiles:        files,
		sourceRows:      catalog.Sources,
		downloads:       catalog.Downloads,
		itemByID:        make(map[string]*library.MediaItem, len(items)),
		fileByID:        make(map[string]*library.MediaFile, len(files)),
		episodeByID:     make(map[string]*library.Episode, len(episodes)),
		searchPathCache: new(welcomeSearchPathCache),
		files:           make(map[string][]library.MediaFile, len(files)),
		episodes:        make(map[string][]library.Episode, min(len(episodes), len(items))),
		sources:         make(map[string]library.Source, len(catalog.Sources)),
		sourceCounts:    make(map[string]int, len(catalog.Sources)),
		cardCache:       new(welcomeCardCache),
	}
	if len(catalog.Progress) > 0 {
		out.progress = make(map[string]library.WatchProgress, len(catalog.Progress))
	}
	if len(catalog.Favorites) > 0 {
		out.favorites = make(map[string]bool, len(catalog.Favorites))
	}
	if hasDownloads {
		out.fileBySourcePath = make(map[sourcePathKey]*library.MediaFile, len(files))
		out.completedByFile = make(map[string]library.Download, len(catalog.Downloads))
		out.completedBySourcePath = make(map[sourcePathKey]library.Download, len(catalog.Downloads))
		out.activeByFile = make(map[string]bool)
		out.activeBySourcePath = make(map[sourcePathKey]bool)
	}
	out.itemMeta = decodeAllItemMetadata(items)
	for i := range items {
		it := &items[i]
		out.itemByID[it.ID] = it
		if (it.Kind == string(welcome.MediaMovie) || it.Kind == string(welcome.MediaSeries)) &&
			it.ScrapePending() && !it.ScrapeLocked {
			out.pendingMovieSeries++
		}
		if !out.hasPluginMovie && it.Kind == "movie" && it.Year > 0 && out.itemMeta[i].PluginLibrary != nil {
			out.hasPluginMovie = true
		}
	}
	for i := range files {
		file := &files[i]
		out.fileByID[file.ID] = file
		if hasDownloads {
			sp := sourcePathKey{sourceID: file.SourceID, remotePath: file.Path}
			if existing, ok := out.fileBySourcePath[sp]; !ok || (existing.IsLocalCopy && !file.IsLocalCopy) {
				out.fileBySourcePath[sp] = file
			}
		}
		if file.IsLocalCopy {
			continue
		}
		out.sourceCounts[file.SourceID]++
		key := firstNonempty(file.EpisodeID, file.ItemID)
		if group := out.files[key]; len(group) == 0 {
			// Share the common single-file group with the ordered catalog.
			// Cap it so appending a second version cannot overwrite the next row.
			out.files[key] = files[i : i+1 : i+1]
		} else {
			out.files[key] = append(group, *file)
		}
	}
	// ListAllEpisodes orders each series contiguously. Cap each slice at
	// its last episode so appending cannot overwrite the following series.
	start := 0
	for i := range episodes {
		ep := &episodes[i]
		out.episodeByID[ep.ID] = ep
		if i+1 == len(episodes) || ep.SeriesID != episodes[i+1].SeriesID {
			out.episodes[ep.SeriesID] = episodes[start : i+1 : i+1]
			start = i + 1
		}
	}
	for _, entry := range catalog.Progress {
		out.progress[entry.MediaKey] = entry
		// ListWatchProgress is ordered by recency, then by media key.
		if !entry.Watched && entry.PositionSec > 0 && len(out.recent) < 50 {
			out.recent = append(out.recent, entry.MediaKey)
		}
	}
	for _, source := range catalog.Sources {
		out.sources[source.ID] = source
	}
	for _, key := range catalog.Favorites {
		out.favorites[key] = true
	}
	for _, dl := range catalog.Downloads {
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
			out.activeDownloads++
			if dl.OriginFileID != "" {
				out.activeByFile[dl.OriginFileID] = true
			}
			if dl.SourceID != "" && dl.RemotePath != "" {
				out.activeBySourcePath[sp] = true
			}
		}
	}
	if out.hasPluginMovie {
		out.movies = out.buildMovieGroups()
	}
	if err := out.loadPersonal(ctx, db); err != nil {
		return welcomeLibraryIndex{}, false
	}
	return out, true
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
		card.Ratings = welcome.MergeSeasonRatings(card.Ratings, welcomeRatings(sm.Ratings))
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
	return idx.cardWithMeta(row, library.DecodeMediaMetadata(row.MetadataJSON), episodeID)
}

func (idx welcomeLibraryIndex) cardWithMeta(row library.MediaItem, meta library.MediaMetadata, episodeID string) welcome.MediaCard {
	hasProgress := len(idx.progress) > 0
	hasCompleted := len(idx.completedByFile) > 0 || len(idx.completedBySourcePath) > 0
	hasActive := len(idx.activeByFile) > 0 || len(idx.activeBySourcePath) > 0
	out := welcome.MediaCard{ID: row.ID, CatalogID: meta.CatalogID, PluginLibrary: idx.providers.classify(meta.PluginLibrary), Live: meta.Live, Kind: welcome.MediaKind(row.Kind), Title: row.Title,
		OriginalTitle: row.OriginalTitle, Overview: row.Overview, Genres: meta.Genres, Status: meta.Status, Countries: meta.Countries,
		Creator: row.Creator, Platform: row.Platform, SourceURL: row.SourceURL, Duration: mediaDuration(meta.RuntimeSec),
		Year: row.Year, Rating: row.Rating, Ratings: welcomeRatings(meta.Ratings), PosterKey: row.PosterKey, BackdropKey: row.BackdropKey,
		AddedAt: row.AddedAt, Favorite: idx.favorites[row.ID], Unwatched: !hasProgress || !idx.progress[row.ID].Watched}
	if row.ExternalIDsJSON != "" && row.ExternalIDsJSON != "{}" {
		_ = json.Unmarshal([]byte(row.ExternalIDsJSON), &out.ExternalIDs)
	}
	if row.Kind == string(welcome.MediaSeries) && episodeID == "" {
		eps := idx.episodes[row.ID]
		out.EpisodeCount = len(eps)
		var (
			bestInProgressIdx  = -1
			bestInProgressProg library.WatchProgress
			bestInProgressDur  float64
			firstUnwatchedIdx  = -1
			nextAfterWatchIdx  = -1
			hasLastWatched     bool
			lastWatchedSeason  int
			lastWatchedEpisode int
		)
		for ei := range eps {
			ep := &eps[ei]
			epOffline := false
			epDownloading := false
			var epBytes int64
			var epProg library.WatchProgress
			if hasProgress {
				epProg = idx.progress[ep.ID]
			}
			epDurSec := ep.RuntimeSec
			epFiles := idx.files[ep.ID]
			for fi := range epFiles {
				file := &epFiles[fi]
				if out.SourceID == "" {
					out.SourceID, out.SourceName, out.PlayURL = file.SourceID, idx.sources[file.SourceID].Name, filePlayURL(*file)
					if file.DurationSec > 0 {
						out.Duration = mediaDuration(file.DurationSec)
					}
					out.Tags = mediaTags(*file)
				}
				if epDurSec <= 0 && file.DurationSec > 0 {
					epDurSec = file.DurationSec
				}
				if hasProgress {
					if fp, ok := idx.progress[file.ID]; ok {
						epProg = mergeWatchProgress(epProg, fp)
					}
				}
				if hasCompleted {
					if dl, ok := idx.completedDownload(*file); ok {
						if !epOffline {
							epBytes = downloadSizeBytes(dl, *file)
						}
						epOffline = true
					}
				}
				if hasActive && idx.isDownloading(*file) {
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
				nextAfterWatchIdx = -1
			} else {
				out.UnwatchedCount++
				if firstUnwatchedIdx < 0 {
					firstUnwatchedIdx = ei
				}
				if hasLastWatched && nextAfterWatchIdx < 0 &&
					(ep.SeasonNum > lastWatchedSeason || (ep.SeasonNum == lastWatchedSeason && ep.EpisodeNum > lastWatchedEpisode)) {
					nextAfterWatchIdx = ei
				}
				if epProg.PositionSec > 0 {
					durSec := epProg.DurationSec
					if durSec <= 0 {
						durSec = epDurSec
					}
					replace := bestInProgressIdx < 0 ||
						epProg.LastPlayedAt.After(bestInProgressProg.LastPlayedAt) ||
						(epProg.LastPlayedAt.Equal(bestInProgressProg.LastPlayedAt) &&
							(ep.SeasonNum > eps[bestInProgressIdx].SeasonNum ||
								(ep.SeasonNum == eps[bestInProgressIdx].SeasonNum && ep.EpisodeNum > eps[bestInProgressIdx].EpisodeNum)))
					if replace {
						bestInProgressIdx = ei
						bestInProgressProg = epProg
						bestInProgressDur = durSec
					}
				}
			}
		}
		out.IsOffline = out.OfflineCount > 0
		if len(eps) > 0 {
			out.Unwatched = out.UnwatchedCount > 0
			out.Watched = out.UnwatchedCount == 0
			var targetEp *library.Episode
			if bestInProgressIdx >= 0 {
				targetEp = &eps[bestInProgressIdx]
				out.CurrentSeason = targetEp.SeasonNum
				out.CurrentEpisode = targetEp.EpisodeNum
				if out.CurrentSeason > 0 || out.CurrentEpisode > 0 {
					out.EpisodeCode = fmt.Sprintf("S%02dE%02d", out.CurrentSeason, out.CurrentEpisode)
				}
				out.Position = mediaDuration(bestInProgressProg.PositionSec)
				out.ProgressDur = mediaDuration(bestInProgressDur)
			} else if out.WatchedCount > 0 && out.UnwatchedCount > 0 {
				nextIdx := nextAfterWatchIdx
				if nextIdx < 0 {
					nextIdx = firstUnwatchedIdx
				}
				if nextIdx >= 0 {
					targetEp = &eps[nextIdx]
					out.CurrentSeason = targetEp.SeasonNum
					out.CurrentEpisode = targetEp.EpisodeNum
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
			for i := 1; i < len(eps); i++ {
				if eps[i].SeasonNum != onlySeason {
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
	var bestProg library.WatchProgress
	if hasProgress {
		bestProg = idx.progress[row.ID]
		if episodeID != "" {
			if ep, ok := idx.progress[episodeID]; ok {
				bestProg = mergeWatchProgress(bestProg, ep)
			}
		}
	}
	var fileDurSec float64
	files := idx.files[firstNonempty(episodeID, row.ID)]
	if g := idx.movieGroup(row.ID); g != nil {
		files = g.files
		out.Favorite = g.favorite
	}
	if p := out.PluginLibrary; p != nil && row.Kind == "movie" {
		schema := idx.providers[p.Provider]
		out.MultipleSources = (schema.GroupMoviesByTitleYear && len(files) > 1) ||
			(schema.PlaybackSourceFilter != "" && len(filterValues(p, schema.PlaybackSourceFilter)) > 1)
	}
	for i := range files {
		file := &files[i]
		if i == 0 {
			out.SourceID, out.SourceName, out.PlayURL = file.SourceID, idx.sources[file.SourceID].Name, filePlayURL(*file)
			if file.DurationSec > 0 {
				out.Duration = mediaDuration(file.DurationSec)
			}
			out.Tags = mediaTags(*file)
			if out.PluginLibrary != nil && len(out.Tags) == 0 {
				if resolution := fileCodecs(*file).Resolution; resolution != "" {
					out.Tags = []string{resolution}
				}
			}
		}
		if fileDurSec <= 0 && file.DurationSec > 0 {
			fileDurSec = file.DurationSec
		}
		if hasProgress {
			if fp, ok := idx.progress[file.ID]; ok {
				bestProg = mergeWatchProgress(bestProg, fp)
			}
		}
		if hasCompleted {
			if dl, ok := idx.completedDownload(*file); ok {
				if !out.IsOffline {
					out.OfflineBytes += downloadSizeBytes(dl, *file)
				}
				out.IsOffline = true
			}
		}
		if hasActive && idx.isDownloading(*file) {
			out.IsDownloading = true
		}
	}
	if out.Live {
		// Older versions recorded the live window as an unfinished movie.
		return out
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

// Source deletion cascades to media files. Keep the metadata for regrouping
// if the title is indexed again, but omit source-less plugin cards from feeds.
func orphanedPluginCard(card welcome.MediaCard) bool {
	return card.PluginLibrary != nil && card.SourceID == ""
}

func (idx *welcomeLibraryIndex) buildCardsForProviders(providers libraryProviders) ([]welcome.MediaCard, []welcome.MediaCard) {
	n := len(idx.items)
	if n == 0 {
		return nil, nil
	}
	hasPredecoded := len(idx.itemMeta) == n
	if len(providers) == 0 {
		cards := make([]welcome.MediaCard, n)
		workers := 1
		if n >= 512 {
			workers = min(4, max(1, runtime.NumCPU()))
		}
		if workers == 1 {
			for i := range idx.items {
				if hasPredecoded {
					cards[i] = idx.cardWithMeta(idx.items[i], idx.itemMeta[i], "")
				} else {
					cards[i] = idx.card(idx.items[i], "")
				}
			}
		} else {
			chunk := (n + workers - 1) / workers
			var wg sync.WaitGroup
			for w := range workers {
				start := w * chunk
				if start >= n {
					break
				}
				end := min(n, start+chunk)
				wg.Go(func() {
					for i := start; i < end; i++ {
						if hasPredecoded {
							cards[i] = idx.cardWithMeta(idx.items[i], idx.itemMeta[i], "")
						} else {
							cards[i] = idx.card(idx.items[i], "")
						}
					}
				})
			}
			wg.Wait()
		}
		cards = slices.DeleteFunc(cards, orphanedPluginCard)
		recent := slices.Clone(cards)
		slices.SortStableFunc(recent, func(a, b welcome.MediaCard) int { return b.AddedAt.Compare(a.AddedAt) })
		return cards, recent
	}
	view := *idx
	view.providers = providers
	// Collect active indices first (filtering grouped movie duplicates) so card
	// construction can run in parallel across large plugin libraries.
	type cardTask struct {
		row  library.MediaItem
		meta library.MediaMetadata
		useM bool
	}
	retired := idx.retiredCatalogItems(providers)
	tasks := make([]cardTask, 0, n)
	for i := range view.items {
		row := view.items[i]
		if retired[row.ID] {
			continue
		}
		if g := view.movieGroup(row.ID); g != nil {
			if g.item.ID != row.ID {
				continue
			}
			tasks = append(tasks, cardTask{row: g.item, meta: g.meta, useM: g.hasMeta})
			continue
		}
		if hasPredecoded {
			tasks = append(tasks, cardTask{row: row, meta: idx.itemMeta[i], useM: true})
		} else {
			tasks = append(tasks, cardTask{row: row})
		}
	}
	cards := make([]welcome.MediaCard, len(tasks))
	workers := 1
	if len(tasks) >= 512 {
		workers = min(4, max(1, runtime.NumCPU()))
	}
	if workers == 1 {
		for i := range tasks {
			t := &tasks[i]
			if t.useM {
				cards[i] = view.cardWithMeta(t.row, t.meta, "")
			} else {
				cards[i] = view.card(t.row, "")
			}
		}
	} else {
		chunk := (len(tasks) + workers - 1) / workers
		var wg sync.WaitGroup
		for w := range workers {
			start := w * chunk
			if start >= len(tasks) {
				break
			}
			end := min(len(tasks), start+chunk)
			wg.Go(func() {
				for i := start; i < end; i++ {
					t := &tasks[i]
					if t.useM {
						cards[i] = view.cardWithMeta(t.row, t.meta, "")
					} else {
						cards[i] = view.card(t.row, "")
					}
				}
			})
		}
		wg.Wait()
	}
	cards = slices.DeleteFunc(cards, orphanedPluginCard)
	recent := slices.Clone(cards)
	slices.SortStableFunc(recent, func(a, b welcome.MediaCard) int { return b.AddedAt.Compare(a.AddedAt) })
	return cards, recent
}

func sameMediaItem(a, b library.MediaItem) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Title == b.Title &&
		a.OriginalTitle == b.OriginalTitle &&
		a.SortTitle == b.SortTitle &&
		a.Creator == b.Creator &&
		a.Platform == b.Platform &&
		a.SourceURL == b.SourceURL &&
		a.Year == b.Year &&
		a.Overview == b.Overview &&
		a.Rating == b.Rating &&
		a.PosterKey == b.PosterKey &&
		a.BackdropKey == b.BackdropKey &&
		a.ExternalIDsJSON == b.ExternalIDsJSON &&
		a.MetadataJSON == b.MetadataJSON &&
		a.ScrapeLocked == b.ScrapeLocked &&
		a.LocalTitle == b.LocalTitle &&
		a.ScrapePending() == b.ScrapePending() &&
		a.AddedAt.Equal(b.AddedAt) &&
		a.UpdatedAt.Equal(b.UpdatedAt)
}

func sameWatchProgress(a, b library.WatchProgress) bool {
	return a.MediaKey == b.MediaKey &&
		a.PositionSec == b.PositionSec &&
		a.DurationSec == b.DurationSec &&
		a.Watched == b.Watched &&
		a.LastPlayedAt.Equal(b.LastPlayedAt)
}

func sameMovieGroup(a, b *movieGroup) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.provider != b.provider || a.favorite != b.favorite || a.hasMeta != b.hasMeta ||
		len(a.files) != len(b.files) || len(a.members) != len(b.members) ||
		!sameMediaItem(a.item, b.item) {
		return false
	}
	for i := range a.files {
		if a.files[i].ID != b.files[i].ID {
			return false
		}
	}
	for i := range a.members {
		if a.members[i] != b.members[i] {
			return false
		}
	}
	return true
}

func (idx *welcomeLibraryIndex) progressAffectedItems(prev *welcomeLibraryIndex) map[string]bool {
	affected := make(map[string]bool)
	markKey := func(key string) {
		if key == "" {
			return
		}
		affected[key] = true
		for _, snap := range [2]*welcomeLibraryIndex{idx, prev} {
			if snap == nil {
				continue
			}
			if ep := snap.episodeByID[key]; ep != nil {
				affected[ep.SeriesID] = true
			}
			if f := snap.fileByID[key]; f != nil {
				if f.ItemID != "" {
					affected[f.ItemID] = true
					if g := snap.movieGroup(f.ItemID); g != nil {
						affected[g.item.ID] = true
					}
				}
				if f.EpisodeID != "" {
					if ep := snap.episodeByID[f.EpisodeID]; ep != nil {
						affected[ep.SeriesID] = true
					}
				}
			}
			if g := snap.movieGroup(key); g != nil {
				affected[g.item.ID] = true
			}
		}
	}
	for key, cur := range idx.progress {
		if old, ok := prev.progress[key]; !ok || !sameWatchProgress(cur, old) {
			markKey(key)
		}
	}
	for key := range prev.progress {
		if _, ok := idx.progress[key]; !ok {
			markKey(key)
		}
	}
	return affected
}

func (idx *welcomeLibraryIndex) prebuildCards(providers libraryProviders) {
	idx.prebuildCardsFrom(providers, nil, library.CatalogAll)
}

func (idx *welcomeLibraryIndex) prebuildCardsFrom(providers libraryProviders, prev *welcomeLibraryIndex, dirty library.CatalogMask) {
	if idx.cardCache == nil {
		idx.cardCache = new(welcomeCardCache)
	}
	var cards, recent []welcome.MediaCard
	if prev != nil && prev.cardCache != nil && dirty&(library.CatalogFiles|library.CatalogSources|library.CatalogDownloads) == 0 {
		prev.cardCache.mu.RLock()
		prevReady := prev.cardCache.ready && sameLibraryProviders(prev.cardCache.providers, providers)
		prevCards, prevRecent := prev.cardCache.cards, prev.cardCache.recentlyAdded
		prev.cardCache.mu.RUnlock()
		if prevReady {
			if dirty == 0 {
				cards, recent = prevCards, prevRecent
			} else if len(prevCards) > 0 && len(idx.items) > 0 {
				cards, recent = idx.buildCardsIncremental(providers, prev, dirty, prevCards, prevRecent)
			}
		}
	}
	if cards == nil && len(idx.items) > 0 {
		cards, recent = idx.buildCardsForProviders(providers)
	}
	idx.cardCache.mu.Lock()
	idx.cardCache.ready = true
	idx.cardCache.providers = providers
	idx.cardCache.cards = cards
	idx.cardCache.recentlyAdded = recent
	idx.cardCache.mu.Unlock()
}

func (idx *welcomeLibraryIndex) buildCardsIncremental(
	providers libraryProviders,
	prev *welcomeLibraryIndex,
	dirty library.CatalogMask,
	prevCards, prevRecent []welcome.MediaCard,
) ([]welcome.MediaCard, []welcome.MediaCard) {
	view := *idx
	view.providers = providers
	prevView := *prev
	prevView.providers = providers

	hasPredecoded := len(idx.itemMeta) == len(idx.items)
	var affectedProgress map[string]bool
	if dirty&library.CatalogProgress != 0 {
		affectedProgress = idx.progressAffectedItems(prev)
	}
	var prevCardByID map[string]int
	lookupPrevCard := func(pos int, id string) (welcome.MediaCard, bool) {
		if pos < len(prevCards) && prevCards[pos].ID == id {
			return prevCards[pos], true
		}
		if prevCardByID == nil {
			prevCardByID = make(map[string]int, len(prevCards))
			for j := range prevCards {
				prevCardByID[prevCards[j].ID] = j
			}
		}
		if j, ok := prevCardByID[id]; ok {
			return prevCards[j], true
		}
		return welcome.MediaCard{}, false
	}

	cards := make([]welcome.MediaCard, 0, len(idx.items))
	var changedCards map[string]welcome.MediaCard
	orderOrAddedChanged := false
	tooManyChanges := false
	retired := idx.retiredCatalogItems(providers)
	for i := range idx.items {
		row := idx.items[i]
		if retired[row.ID] {
			continue
		}
		gOut := view.movieGroup(row.ID)
		if gOut != nil && gOut.item.ID != row.ID {
			continue
		}
		pos := len(cards)
		prevCard, hasPrev := lookupPrevCard(pos, row.ID)
		reusable := hasPrev
		if reusable {
			gPrev := prevView.movieGroup(row.ID)
			if gOut != nil || gPrev != nil {
				reusable = sameMovieGroup(gOut, gPrev)
				if reusable && affectedProgress != nil {
					if affectedProgress[row.ID] {
						reusable = false
					} else {
						for _, m := range gOut.members {
							if affectedProgress[m] {
								reusable = false
								break
							}
						}
					}
				}
			} else {
				prevItem := prev.itemByID[row.ID]
				if prevItem == nil || !sameMediaItem(row, *prevItem) {
					reusable = false
				}
				if reusable && dirty&library.CatalogEpisodes != 0 && row.Kind == string(welcome.MediaSeries) {
					if !slices.Equal(idx.episodes[row.ID], prev.episodes[row.ID]) {
						reusable = false
					}
				}
				if reusable && dirty&library.CatalogFavorites != 0 {
					if idx.favorites[row.ID] != prev.favorites[row.ID] {
						reusable = false
					}
				}
				if reusable && affectedProgress != nil && affectedProgress[row.ID] {
					reusable = false
				}
			}
		}

		var card welcome.MediaCard
		if reusable {
			card = prevCard
		} else {
			if gOut != nil {
				if gOut.hasMeta {
					card = view.cardWithMeta(gOut.item, gOut.meta, "")
				} else {
					card = view.card(gOut.item, "")
				}
			} else if hasPredecoded {
				card = view.cardWithMeta(row, idx.itemMeta[i], "")
			} else {
				card = view.card(row, "")
			}
		}
		if orphanedPluginCard(card) {
			continue
		}
		if !reusable && !tooManyChanges {
			if changedCards == nil {
				changedCards = make(map[string]welcome.MediaCard, 8)
			}
			if len(changedCards) < 64 {
				changedCards[card.ID] = card
			} else {
				tooManyChanges = true
			}
		}
		if !orderOrAddedChanged {
			if pos >= len(prevCards) || prevCards[pos].ID != card.ID || !prevCards[pos].AddedAt.Equal(card.AddedAt) {
				orderOrAddedChanged = true
			}
		}
		cards = append(cards, card)
	}

	var recent []welcome.MediaCard
	if !orderOrAddedChanged && !tooManyChanges && len(cards) == len(prevCards) && len(prevRecent) == len(prevCards) {
		if len(changedCards) == 0 {
			recent = prevRecent
		} else {
			recent = slices.Clone(prevRecent)
			remaining := len(changedCards)
			for i := range recent {
				if updated, ok := changedCards[recent[i].ID]; ok {
					recent[i] = updated
					remaining--
					if remaining == 0 {
						break
					}
				}
			}
		}
	} else {
		recent = slices.Clone(cards)
		slices.SortStableFunc(recent, func(a, b welcome.MediaCard) int { return b.AddedAt.Compare(a.AddedAt) })
	}
	return cards, recent
}

func (idx *welcomeLibraryIndex) cachedCards(providers libraryProviders) ([]welcome.MediaCard, []welcome.MediaCard) {
	cache := idx.cardCache
	if cache == nil {
		return idx.buildCardsForProviders(providers)
	}
	cache.mu.RLock()
	if cache.ready && sameLibraryProviders(cache.providers, providers) {
		cards, recent := cache.cards, cache.recentlyAdded
		cache.mu.RUnlock()
		return cards, recent
	}
	cache.mu.RUnlock()
	cards, recent := idx.buildCardsForProviders(providers)
	cache.mu.Lock()
	cache.ready = true
	cache.providers = providers
	cache.cards = cards
	cache.recentlyAdded = recent
	cache.mu.Unlock()
	return cards, recent
}

func (b welcomeLibrary) RecentlyAdded(limit int) []welcome.MediaCard {
	snap := b.indexPtr()
	_, recent := snap.cachedCards(b.app.libraryProviders())
	if limit > 0 && len(recent) > limit {
		return slices.Clone(recent[:limit])
	}
	return slices.Clone(recent)
}

func (b welcomeLibrary) ListMedia(kind welcome.MediaKind, favorites bool) []welcome.MediaCard {
	snap := b.indexPtr()
	all, _ := snap.cachedCards(b.app.libraryProviders())
	if kind == welcome.MediaAll && !favorites {
		return append(slices.Clone(all), b.savedCatalogCards(snap, kind, favorites, "")...)
	}
	out := make([]welcome.MediaCard, 0, len(all))
	for i := range all {
		c := &all[i]
		if (kind == welcome.MediaAll || kind == c.Kind) && (!favorites || c.Favorite) {
			out = append(out, *c)
		}
	}
	return append(out, b.savedCatalogCards(snap, kind, favorites, "")...)
}

func (b welcomeLibrary) Search(query string) []welcome.MediaCard {
	_, ctx, ok := b.db()
	if !ok {
		return nil
	}
	rows, err := b.app.Library.Search(ctx, query, 200)
	if err != nil {
		return nil
	}
	idx := b.index()
	idx.providers = b.app.libraryProviders()
	retired := idx.retiredCatalogItems(idx.providers)
	rows = idx.groupMovieHits(rows, idx.providers.groupedMovies())
	out := make([]welcome.MediaCard, 0, len(rows))
	for _, row := range rows {
		if retired[row.Item.ID] {
			continue
		}
		episode := ""
		if row.Episode != nil {
			episode = row.Episode.ID
		}
		card := idx.card(row.Item, episode)
		if !orphanedPluginCard(card) {
			out = append(out, card)
		}
	}
	return append(out, b.savedCatalogCards(&idx, welcome.MediaAll, false, query)...)
}

func (b welcomeLibrary) GetDetail(id string) (*welcome.MediaDetail, bool) {
	if strings.HasPrefix(id, "catalog:") {
		v, ok := b.catalogView(id)
		if !ok {
			return nil, false
		}
		_, src, _ := b.app.activeCatalog(v.record.SourceID)
		d := b.indexPtr().onlineDetail(src, v)
		return &d, true
	}
	snap := b.indexPtr()
	providers := b.app.libraryProviders()
	item := snap.itemByID[id]
	if item == nil {
		return nil, false
	}
	idx := snap
	var idxCopy welcomeLibraryIndex
	if len(providers) > 0 {
		idxCopy = *snap
		idxCopy.providers = providers
		idx = &idxCopy
	}
	row := *item
	files := idx.files[id]
	if g := idx.movieGroup(id); g != nil {
		row, files = g.item, g.files
		id = row.ID
	}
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
	if row.ExternalIDsJSON != "" && row.ExternalIDsJSON != "{}" {
		_ = json.Unmarshal([]byte(row.ExternalIDsJSON), &out.ExternalIDs)
	}
	if result, ok := b.app.media.detailScrapes.Load(row.ID); ok && !row.ScrapeLocked {
		out.ScrapeState = result.(detailScrape).state
	}
	for _, file := range files {
		codec := fileCodecs(file)
		dl, isOff := idx.completedDownload(file)
		isDl := idx.isDownloading(file)
		src := idx.sources[file.SourceID]
		size := file.Size
		if isOff && dl.DoneBytes > 0 {
			size = dl.DoneBytes
		}
		out.Versions = append(out.Versions, welcome.MediaVersion{ID: file.ID, Label: firstNonempty(file.DisplayName, path.Base(file.Path)),
			Path: file.Path, SourceID: file.SourceID, SourceName: src.Name, SourceKind: welcome.SourceKind(src.Kind),
			Size: size, Duration: mediaDuration(file.DurationSec), IsLocalCopy: isOff, PlayURL: filePlayURL(file),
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
	if row.Kind == "movie" && meta.PluginLibrary != nil {
		out.Versions = idx.movieVersions(files, out.Versions)
	}
	episodes := idx.episodes[id]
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
	raw := file.CodecSummaryJSON
	if len(raw) < 2 || raw == "{}" {
		return mediaCodecs{}
	}
	if strings.IndexByte(raw, '\\') < 0 {
		if out, ok := parseSimpleCodecsJSON(raw); ok {
			return out
		}
	}
	var out mediaCodecs
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func parseSimpleCodecsJSON(s string) (mediaCodecs, bool) {
	var out mediaCodecs
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	if i >= len(s) || s[i] != '{' {
		return mediaCodecs{}, false
	}
	i++
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == ',') {
			i++
		}
		if i >= len(s) {
			return mediaCodecs{}, false
		}
		if s[i] == '}' {
			return out, true
		}
		if s[i] != '"' {
			return mediaCodecs{}, false
		}
		i++
		ks := i
		for i < len(s) && s[i] != '"' {
			i++
		}
		if i >= len(s) {
			return mediaCodecs{}, false
		}
		key := s[ks:i]
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) || s[i] != ':' {
			return mediaCodecs{}, false
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) || s[i] != '"' {
			return mediaCodecs{}, false
		}
		i++
		vs := i
		for i < len(s) && s[i] != '"' {
			i++
		}
		if i >= len(s) {
			return mediaCodecs{}, false
		}
		val := s[vs:i]
		i++
		switch {
		case strings.EqualFold(key, "videoCodec"):
			out.VideoCodec = val
		case strings.EqualFold(key, "audioCodec"):
			out.AudioCodec = val
		case strings.EqualFold(key, "resolution"):
			out.Resolution = val
		case strings.EqualFold(key, "hdrFormat"):
			out.HDRFormat = val
		}
	}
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

func (b welcomeLibrary) ToggleFavorite(id string) (bool, error) {
	db, ctx, ok := b.db()
	if !ok {
		return false, fs.ErrClosed
	}
	if strings.HasPrefix(id, "catalog:") {
		view, ok := b.catalogView(id)
		if !ok {
			return false, fs.ErrNotExist
		}
		on, err := db.ToggleCatalogFavorite(ctx, view.record)
		b.app.media.changes.notify()
		return on, err
	}
	rows, err := db.ListFavorites(ctx)
	if err != nil {
		return false, err
	}
	idx := b.index()
	idx.providers = b.app.libraryProviders()
	if group := idx.movieGroup(id); group != nil {
		id = group.item.ID
		if group.favorite {
			for _, member := range group.members {
				if slices.Contains(rows, member) {
					if err := db.SetFavorite(ctx, member, false); err != nil {
						return true, err
					}
				}
			}
			b.app.media.changes.notify()
			return false, nil
		}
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
	idx := b.indexPtr()
	return welcome.ScraperStatusView{
		HasMovieSeriesScraper: b.app.HasScrapers(),
		PendingMovieSeries:    idx.pendingMovieSeries,
	}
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
