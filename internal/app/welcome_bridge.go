package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io/fs"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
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

var (
	_ welcome.LibraryProvider       = welcomeLibrary{}
	_ welcome.SourceBrowserProvider = welcomeSources{}
	_ welcome.DownloadProvider      = welcomeDownloads{}
)

func (b welcomeBridge) Subscribe(fn func()) func() { return b.app.media.changes.subscribe(fn) }

func (b welcomeBridge) db() (*library.DB, context.Context, bool) {
	if err := b.app.ensureMediaPlatform(); err != nil {
		return nil, context.Background(), false
	}
	return b.app.LibraryDB, b.app.media.ctx, true
}

func (a *Application) newWelcomeWindow(version string) *welcome.WelcomeWindow {
	b := welcomeBridge{app: a}
	return welcome.New(welcome.WelcomeDeps{
		Config: a.Config, History: a.History, FFmpeg: a.FFmpeg, ThumbCache: a.ThumbnailCache, Version: version,
		Library: welcomeLibrary{b}, Sources: welcomeSources{b}, Downloads: welcomeDownloads{b},
		ArtworkLoader: a.loadWelcomeArtwork, DetailSections: a.welcomeDetailSections, AppActions: a.Actions,
		Actions: welcome.WelcomeActions{
			OpenFileDialog: a.Actions.OpenFileDialog, OpenURLWindow: a.Actions.OpenURLWindow, OpenSettingsWindow: a.Actions.OpenSettingsWindow,
			OpenExternalURL: a.openExternalURL,
			PlayFiles: func(paths []string) { a.openFiles(paths, false) }, PlayURL: a.playWelcomeURL,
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
}

func (a *Application) loadWelcomeArtwork(ctx context.Context, reference string) (*ui.Bitmap, bool) {
	if err := a.ensureMediaPlatform(); err != nil {
		return nil, false
	}
	data, err := a.Library.Artwork.Get(ctx, reference, library.ArtworkPreview)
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

func (b welcomeLibrary) ContinueWatching() []welcome.ContinueItem {
	db, ctx, ok := b.db()
	if !ok {
		return nil
	}
	entries, _ := b.app.Library.ContinueWatching(ctx, 50)
	next, _ := b.app.Library.NextUp(ctx, 20)
	history := make(map[string]model.HistoryEntry)
	for _, row := range b.app.History.Entries() {
		history[library.LegacyMediaKey(row.URL)] = row
	}
	out := make([]welcome.ContinueItem, 0, len(entries)+len(next))
	for _, row := range entries {
		if row.File == nil {
			if entry, ok := history[row.Progress.MediaKey]; ok {
				out = append(out, welcome.ContinueItem{ID: row.Progress.MediaKey, Title: entry.Name, URL: entry.URL,
					Position: entry.Progress, Duration: entry.Duration, Remaining: max(0, entry.Duration-entry.Progress),
					IsLocal: !entry.IsNetwork, IsNetwork: entry.IsNetwork, LastPlayedAt: entry.Date})
			}
		} else {
			out = append(out, b.continueItem(ctx, db, row, false))
		}
	}
	for _, row := range next {
		out = append(out, b.continueItem(ctx, db, row, true))
	}
	return out
}

func (b welcomeLibrary) continueItem(ctx context.Context, db *library.DB, row library.PlaybackEntry, next bool) welcome.ContinueItem {
	file := *row.File
	source, _ := db.GetSource(ctx, file.SourceID)
	origin := firstNonempty(file.OriginFileID, file.ID)
	out := welcome.ContinueItem{ID: origin, MediaID: firstNonempty(row.Item.ID, origin), Title: firstNonempty(row.Item.Title, file.DisplayName, path.Base(file.Path)),
		SourceID: file.SourceID, SourceName: source.Name, SourceKind: welcome.SourceKind(source.Kind), URL: filePlayURL(file),
		PosterKey: row.Item.PosterKey, BackdropKey: row.Item.BackdropKey, LastPlayedAt: row.Progress.LastPlayedAt,
		Position: mediaDuration(row.Progress.PositionSec), Duration: mediaDuration(row.Progress.DurationSec),
		IsNextUp: next, IsLocal: source.Kind == "local", IsNetwork: source.Kind != "local", IsOffline: file.IsLocalCopy || offlineAvailable(ctx, db, file)}
	out.Remaining = max(0, out.Duration-out.Position)
	if row.Episode != nil {
		out.EpisodeID, out.Subtitle = row.Episode.ID, row.Episode.Title
	} else if row.Item.Kind == string(welcome.MediaVideo) && row.Item.Creator != "" {
		out.Subtitle = row.Item.Creator
	}
	return out
}

type welcomeLibraryIndex struct {
	items     []library.MediaItem
	files     map[string][]library.MediaFile
	progress  map[string]library.WatchProgress
	sources   map[string]library.Source
	favorites map[string]bool
}

func (b welcomeLibrary) index() welcomeLibraryIndex {
	out := welcomeLibraryIndex{files: make(map[string][]library.MediaFile), progress: make(map[string]library.WatchProgress),
		sources: make(map[string]library.Source), favorites: make(map[string]bool)}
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
	return out
}

func (idx welcomeLibraryIndex) card(row library.MediaItem, episodeID string) welcome.MediaCard {
	out := welcome.MediaCard{ID: row.ID, Kind: welcome.MediaKind(row.Kind), Title: row.Title,
		OriginalTitle: row.OriginalTitle, Creator: row.Creator, Platform: row.Platform, SourceURL: row.SourceURL,
		Year: row.Year, Rating: row.Rating, PosterKey: row.PosterKey, BackdropKey: row.BackdropKey,
		AddedAt: row.AddedAt, Favorite: idx.favorites[row.ID], Unwatched: !idx.progress[row.ID].Watched}
	for _, file := range idx.files[firstNonempty(episodeID, row.ID)] {
		out.SourceID, out.SourceName, out.PlayURL = file.SourceID, idx.sources[file.SourceID].Name, filePlayURL(file)
		out.Duration = mediaDuration(file.DurationSec)
		if idx.progress[file.ID].Watched {
			out.Unwatched = false
		}
		out.Tags = mediaTags(file)
		break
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
	out := &welcome.MediaDetail{MediaCard: idx.card(row, ""), Overview: row.Overview, ScrapeLocked: row.ScrapeLocked}
	_ = json.Unmarshal([]byte(row.ExternalIDsJSON), &out.ExternalIDs)
	for _, file := range idx.files[id] {
		codec := fileCodecs(file)
		out.Versions = append(out.Versions, welcome.MediaVersion{ID: file.ID, Label: firstNonempty(file.DisplayName, path.Base(file.Path)),
			Path: file.Path, SourceID: file.SourceID, Size: file.Size, IsLocalCopy: offlineAvailable(ctx, db, file), PlayURL: filePlayURL(file),
			VideoCodec: codec.VideoCodec, AudioCodec: codec.AudioCodec, Resolution: codec.Resolution, HDRFormat: codec.HDRFormat})
		if out.RemotePath == "" {
			out.RemotePath, out.IsOffline, out.Runtime = file.Path, offlineAvailable(ctx, db, file), mediaDuration(file.DurationSec)
			out.Position = mediaDuration(idx.progress[file.ID].PositionSec)
			out.Resolution, out.HDRFormat, out.AudioFormat = codec.Resolution, codec.HDRFormat, codec.AudioCodec
		}
	}
	episodes, _ := db.ListEpisodes(ctx, id)
	for _, ep := range episodes {
		if n := len(out.Seasons); n == 0 || out.Seasons[n-1].Number != ep.SeasonNum {
			out.Seasons = append(out.Seasons, welcome.Season{Number: ep.SeasonNum})
		}
		item := welcome.Episode{ID: ep.ID, Title: ep.Title, Overview: ep.Overview, StillKey: ep.StillKey,
			SeasonNum: ep.SeasonNum, EpisodeNum: ep.EpisodeNum, AirDate: ep.AirDate, Runtime: mediaDuration(ep.RuntimeSec)}
		progress := idx.progress[ep.ID]
		for _, file := range idx.files[ep.ID] {
			item.SourceID, item.RemotePath, item.PlayURL = file.SourceID, file.Path, filePlayURL(file)
			item.IsOffline = offlineAvailable(ctx, db, file)
			fileProgress := idx.progress[file.ID]
			if fileProgress.LastPlayedAt.After(progress.LastPlayedAt) {
				progress = fileProgress
			}
			break
		}
		item.Progress, item.Watched = mediaDuration(progress.PositionSec), progress.Watched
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
		for _, provider := range b.app.Library.Scrapers.List() {
			if !slices.Contains(provider.Kinds(), row.Kind) {
				continue
			}
			candidates, err := provider.Search(ctx, library.ScrapeQuery{Kind: row.Kind, Title: firstNonempty(query, row.Title)})
			if err != nil || len(candidates) == 0 {
				mediaWarning("search metadata for rematch", err)
				continue
			}
			err = b.app.Library.Rematch(ctx, id, provider.ID(), candidates[0].ExternalID, row.ScrapeLocked)
			mediaWarning("rematch media", err)
			b.app.media.changes.notify()
			return
		}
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
