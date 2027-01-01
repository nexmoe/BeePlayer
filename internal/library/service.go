package library

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Service is constructed by the library UI path, so playback can open files
// without opening the database or starting scans.
type Service struct {
	DB          *DB
	Scanner     *Scanner
	Scrapers    *ScraperRegistry
	ScrapeQueue *ScrapeQueue
	Artwork     *ArtworkCache
	Sources     *vfs.Registry
}

func NewService(db *DB, sources *vfs.Registry, scrapers *ScraperRegistry, artwork *ArtworkCache, options ScrapeQueueOptions) *Service {
	if sources == nil {
		sources = &vfs.Registry{}
	}
	if scrapers == nil {
		scrapers = &ScraperRegistry{}
	}
	return &Service{DB: db, Scanner: &Scanner{DB: db}, Scrapers: scrapers,
		ScrapeQueue: NewScrapeQueue(db, scrapers, options), Artwork: artwork, Sources: sources}
}

func (s *Service) Scan(ctx context.Context, sourceID, root string, notify func(ScanProgress)) (ScanResult, error) {
	source, ok := s.Sources.Get(sourceID)
	if !ok {
		return ScanResult{}, fs.ErrNotExist
	}
	if !vfs.ScanAllowed(source) {
		return ScanResult{}, nil
	}
	result, err := s.Scanner.Scan(ctx, source, root, notify)
	if ctx.Err() == nil {
		var scrapeNotify func(ScanProgress)
		if notify != nil {
			scrapeNotify = func(progress ScanProgress) {
				progress.Directories, progress.Visited = result.Directories, result.Visited
				progress.Updated, progress.Skipped = result.Updated, result.Skipped
				notify(progress)
			}
		}
		if scrapeErr := s.ScrapePending(ctx, sourceID, scrapeNotify); scrapeErr != nil {
			if ctx.Err() != nil {
				err = errors.Join(err, ctx.Err())
			} else {
				result.ScrapeErr = scrapeErr
			}
		}
	}
	return result, err
}

func (s *Service) ScrapePending(ctx context.Context, sourceID string, notify func(ScanProgress)) error {
	var kinds []string
	for _, scraper := range s.Scrapers.List() {
		kinds = append(kinds, scraper.Kinds()...)
	}
	if len(kinds) == 0 {
		return nil
	}
	slices.Sort(kinds)
	pending, err := s.DB.pendingScrapes(ctx, sourceID, slices.Compact(kinds))
	if err != nil || len(pending) == 0 {
		return err
	}
	var report func(int, int, string)
	if notify != nil {
		report = func(done, total int, title string) {
			notify(ScanProgress{Phase: "scraping", ScrapeDone: done, ScrapeTotal: total, CurrentTitle: title})
		}
	}
	return s.ScrapeQueue.RunWithProgress(ctx, report, pending...)
}

func (s *Service) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	return s.DB.Search(ctx, query, limit)
}

func (s *Service) SearchMetadata(ctx context.Context, itemID, query string) ([]RematchCandidate, error) {
	item, err := s.DB.GetMediaItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSpace(scrapeTitle(item))
	title := firstText(query, base)
	year := 0
	if strings.EqualFold(title, base) {
		year = item.Year
	} else if strings.EqualFold(title, strings.TrimSpace(item.Title)) {
		title = base
		year = item.Year
	}
	candidates, err := s.ScrapeQueue.SearchCandidates(ctx, item.Kind, title, year)
	if item.Kind == "video" && len(candidates) == 0 && (err == nil || errors.Is(err, ErrNoScrapers)) {
		meta := DecodeMediaMetadata(item.MetadataJSON)
		if !meta.Live && meta.PluginLibrary == nil {
			movieCandidates, movieErr := s.ScrapeQueue.SearchCandidates(ctx, "movie", title, year)
			if movieErr == nil || !errors.Is(movieErr, ErrNoScrapers) || errors.Is(err, ErrNoScrapers) {
				return movieCandidates, movieErr
			}
		}
	}
	return candidates, err
}

func (s *Service) Rematch(ctx context.Context, itemID, providerID, externalID string, lock bool) error {
	return s.ScrapeQueue.Rematch(ctx, itemID, providerID, externalID, lock)
}

func (s *Service) SetScrapeLocked(ctx context.Context, itemID string, locked bool) error {
	err := s.DB.SetWorkScrapeLocked(ctx, itemID, locked)
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Standalone videos have no movie/series Work and retain their
	// per-item lock.
	_, err = s.DB.db.ExecuteTables(ctx, CatalogItems, "UPDATE media_items SET scrape_locked=?,updated_at=? WHERE id=? AND kind NOT IN ('series','movie')", locked, time.Now().UnixMicro(), itemID)
	return err
}

type PlaybackEntry struct {
	Item     MediaItem
	Episode  *Episode
	File     *MediaFile
	Progress WatchProgress
}

func playbackLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	return min(limit, 200)
}

// ContinueWatching includes existing history rows even if the file has not
// been scanned into the library yet, keeping only the most recently played
// entry per media item (e.g. a single episode per series).
func (s *Service) ContinueWatching(ctx context.Context, limit int) ([]PlaybackEntry, error) {
	want := playbackLimit(limit)
	rows, err := progress.list(ctx, s.DB, "WHERE watched=0 AND position_sec>0 ORDER BY last_played_at DESC,media_key")
	if err != nil {
		return nil, err
	}
	out := make([]PlaybackEntry, 0, min(len(rows), want))
	seenItem := make(map[string]struct{}, min(len(rows), want))
	for _, row := range rows {
		entry := PlaybackEntry{Progress: row}
		file, err := s.DB.GetMediaFile(ctx, row.MediaKey)
		if err == nil {
			entry.File = &file
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if file.EpisodeID != "" || file.ID == "" {
			episode, err := s.DB.GetEpisode(ctx, firstText(file.EpisodeID, row.MediaKey))
			if err == nil {
				entry.Episode = &episode
				file.ItemID = episode.SeriesID
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		entry.Item, err = s.DB.GetMediaItem(ctx, firstText(file.ItemID, row.MediaKey))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if entry.Item.ID != "" {
			if _, dup := seenItem[entry.Item.ID]; dup {
				continue
			}
			seenItem[entry.Item.ID] = struct{}{}
		}
		out = append(out, entry)
		if len(out) >= want {
			break
		}
	}
	return out, nil
}

// NextUp resolves the next available unwatched episode after the highest
// watched episode of each series, ranked by the series' last watch time.
func (s *Service) NextUp(ctx context.Context, limit int) ([]PlaybackEntry, error) {
	const watched = `WITH watched AS (
		SELECT e.id,e.series_id,e.season_num,e.episode_num,max(w.last_played_at) AS played
		FROM watch_progress w JOIN episodes e ON e.id=w.media_key OR e.id=(SELECT episode_id FROM media_files WHERE id=w.media_key)
		WHERE w.watched=1 GROUP BY e.id
	), ranked AS (
		SELECT *,row_number() OVER (PARTITION BY series_id ORDER BY season_num DESC,episode_num DESC) AS latest,
			max(played) OVER (PARTITION BY series_id) AS recency FROM watched
	), next AS (
		SELECT ranked.series_id,ranked.recency,(SELECT e.id FROM episodes e WHERE e.series_id=ranked.series_id
			AND (e.season_num,e.episode_num)>(ranked.season_num,ranked.episode_num)
			AND EXISTS (SELECT 1 FROM media_files f WHERE f.episode_id=e.id)
			ORDER BY e.season_num,e.episode_num LIMIT 1) AS episode_id FROM ranked WHERE latest=1
	)`
	query := watched + " SELECT i." + strings.Join(items.selectCols, ",i.") + ",e." + strings.Join(episodes.selectCols, ",e.") + ",f." + strings.Join(files.selectCols, ",f.") + `,next.recency
		FROM next JOIN episodes e ON e.id=next.episode_id JOIN media_items i ON i.id=next.series_id
		JOIN media_files f ON f.id=(SELECT id FROM media_files WHERE episode_id=e.id ORDER BY is_local_copy DESC,id LIMIT 1)
		ORDER BY next.recency DESC,i.id LIMIT ?`
	rows, err := s.DB.db.Query(ctx, query, playbackLimit(limit))
	if err != nil {
		return nil, err
	}
	out := make([]PlaybackEntry, 0, len(rows.Values))
	recencyCol := len(items.selectCols) + len(episodes.selectCols) + len(files.selectCols)
	for _, row := range rows.Values {
		episode := episodes.decode(row[len(items.selectCols):])
		file := files.decode(row[len(items.selectCols)+len(episodes.selectCols):])
		var recency time.Time
		if v, ok := row[recencyCol].(int64); ok {
			recency = readTime(v)
		}
		out = append(out, PlaybackEntry{
			Item:     items.decode(row),
			Episode:  &episode,
			File:     &file,
			Progress: WatchProgress{LastPlayedAt: recency},
		})
	}
	return out, nil
}

func (d *DB) pendingScrapes(ctx context.Context, source string, kinds []string) ([]string, error) {
	query := "SELECT i.id FROM media_items i WHERE i.scrape_pending=1 AND i.scrape_locked=0 AND i.kind IN (" +
		strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + ")"
	var args []any
	for _, kind := range kinds {
		args = append(args, kind)
	}
	if source != "" {
		query += ` AND EXISTS (SELECT 1 FROM media_files f WHERE f.source_id=? AND
			(f.item_id=i.id OR f.episode_id IN (SELECT e.id FROM episodes e WHERE e.series_id=i.id)))`
		args = append(args, source)
	}
	rows, err := d.db.Query(ctx, query+" ORDER BY i.id", args...)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows.Values))
	for _, row := range rows.Values {
		ids = append(ids, readText(row[0]))
	}
	return ids, nil
}
