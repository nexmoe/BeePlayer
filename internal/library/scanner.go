package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type ScanProgress struct {
	Path                                   string
	Directories, Visited, Updated, Skipped int
	Phase                                  string // "scanning" or "scraping"
	ScrapeDone, ScrapeTotal                int
	CurrentTitle                           string
}

type ScanResult struct {
	ScanProgress
	ItemIDs []string
}

// Scanner keeps scans for a source serialized while allowing unrelated sources
// to be scanned concurrently.
type Scanner struct {
	DB     *DB
	active sync.Map
}

func (s *Scanner) Scan(ctx context.Context, provider vfs.Provider, root string, notify func(ScanProgress)) (ScanResult, error) {
	var result ScanResult
	if s == nil || s.DB == nil || provider == nil || provider.ID() == "" {
		return result, fs.ErrInvalid
	}
	root, err := vfs.CleanPath(root)
	if err != nil {
		return result, err
	}
	if _, busy := s.active.LoadOrStore(provider.ID(), struct{}{}); busy {
		return result, fmt.Errorf("scan already running: %w", fs.ErrExist)
	}
	defer s.active.Delete(provider.ID())
	if _, err := s.DB.GetSource(ctx, provider.ID()); err != nil {
		return result, err
	}
	known, err := s.DB.ListMediaFiles(ctx, provider.ID())
	if err != nil {
		return result, err
	}
	existing := make(map[string]MediaFile, len(known))
	for _, file := range known {
		existing[file.Path] = file
	}
	type folder struct {
		path, displayPath string
		parentSidecars    []vfs.Entry
	}
	pending := []folder{{path: root}}
	visited := map[string]bool{}
	updated := map[string]bool{}
	var scanErr error
	logError := func(err error) {
		if scanErr == nil {
			scanErr = err
		}
	}
	publish := func() {
		if notify != nil {
			notify(result.ScanProgress)
		}
	}
	result.Phase = "scanning"
	publish()
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		dir := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if visited[dir.path] {
			continue
		}
		visited[dir.path] = true
		entries, err := provider.List(ctx, dir.path)
		if err != nil {
			return result, err
		}
		slices.SortFunc(entries, func(a, b vfs.Entry) int { return strings.Compare(a.Path, b.Path) })
		sidecars := indexSidecars(entries)
		sharedSidecars := sidecars.forFile("")
		result.Directories++
		result.Path = dir.path
		publish()
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			clean, err := vfs.CleanPath(entry.Path)
			if err != nil || clean == "" || clean != entry.Path {
				continue
			}
			name := entry.Name
			if name == "" || strings.ContainsAny(name, "/\\") {
				name = path.Base(entry.Path)
			}
			if entry.IsDir {
				pending = append(pending, folder{entry.Path, path.Join(dir.displayPath, name), sharedSidecars})
				continue
			}
			if entry.MediaKind != "video" && !videoExtension(path.Ext(name)) {
				continue
			}
			result.Visited++
			result.Path = entry.Path
			old := existing[entry.Path]
			seriesEntries := sharedSidecars
			if _, seasonal := seasonNumber(path.Base(dir.displayPath)); seasonal && len(dir.parentSidecars) > 0 {
				seriesEntries = dir.parentSidecars
			}
			stem := strings.TrimSuffix(name, path.Ext(name))
			siblings := sidecars.forFile(stem)
			assets := sidecarSignature(stem, siblings, seriesEntries)
			if old.scanAssets == assets && old.ID != "" && old.Size == entry.Size && old.ETag == entry.ETag && old.ModTime.Equal(entry.ModTime) &&
				(entry.ETag != "" || !entry.ModTime.IsZero()) {
				result.Skipped++
				publish()
				continue
			}
			parsed := ParseFilename(path.Join(dir.displayPath, name))
			if dir.displayPath == "" && root != "" && provider.Kind() != vfs.SourcePlex && provider.Kind() != vfs.SourceJellyfin && provider.Kind() != vfs.SourceEmby {
				parsed = ParseFilename(path.Join(dir.path, name))
			}
			number, numberErr := strconv.Atoi(entry.Meta["episode"])
			if strings.EqualFold(entry.Meta["type"], "episode") && numberErr == nil {
				parsed.Episode, parsed.IsEpisode = number, true
				season, err := strconv.Atoi(entry.Meta["season"])
				if err != nil {
					season = 1
				}
				parsed.Season = season
				if title := entry.Meta["series_title"]; title != "" {
					parsed.Title = title
				}
			}
			if year, err := strconv.Atoi(entry.Meta["year"]); err == nil && year > 0 && !parsed.IsEpisode {
				parsed.Year = year
			}
			nfo, err := readNFO(ctx, provider, siblings, stem+".nfo")
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				logError(fmt.Errorf("read media NFO for %s: %w", entry.Path, err))
			}
			if nfo.XMLName.Local == "" && !parsed.IsEpisode {
				nfo, err = readNFO(ctx, provider, siblings, "movie.nfo")
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					logError(fmt.Errorf("read movie NFO for %s: %w", entry.Path, err))
				}
			}
			if nfo.XMLName.Local == "episodedetails" && nfo.Episode != nil {
				parsed.IsEpisode, parsed.Episode = true, *nfo.Episode
				if nfo.Season != nil {
					parsed.Season = *nfo.Season
				} else if parsed.Season == 0 {
					parsed.Season = 1
				}
			}
			art := DiscoverArtwork(entry.Path, siblings)
			var episodeNFO NFO
			if parsed.IsEpisode {
				episodeNFO, nfo = nfo, NFO{}
				nfo, err = readNFO(ctx, provider, seriesEntries, "tvshow.nfo")
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					logError(fmt.Errorf("read series NFO for %s: %w", entry.Path, err))
				}
				seriesArt := discoverArtwork("", seriesEntries)
				art.Poster, art.Backdrop = firstText(seriesArt.Poster, art.Poster), firstText(seriesArt.Backdrop, art.Backdrop)
			}
			id, err := s.index(ctx, provider.ID(), entry, old, parsed, nfo, episodeNFO, art, assets)
			if err != nil {
				return result, err
			}
			if !updated[id] {
				result.ItemIDs = append(result.ItemIDs, id)
				updated[id] = true
			}
			result.Updated++
			publish()
		}
	}
	return result, scanErr
}

// MediaFileID identifies the same origin whether it was browsed or scanned.
func MediaFileID(source, name string) string {
	return libraryID("file", source, name)
}

func libraryID(kind string, parts ...string) string {
	return fmt.Sprintf("%s:%x", kind, sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
}

func artworkReference(sourceID, name string, version ...string) string {
	if name == "" {
		return ""
	}
	ref := "vfs:" + url.PathEscape(sourceID) + "/" + url.PathEscape(name)
	if len(version) != 0 && version[0] != "" {
		ref += "?v=" + version[0]
	}
	return ref
}

func firstText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

func decodeExternalIDs(raw string) map[string]string {
	ids := make(map[string]string)
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &ids)
	}
	if ids == nil {
		return make(map[string]string)
	}
	return ids
}

func (s *Scanner) index(ctx context.Context, source string, entry vfs.Entry, old MediaFile, parsed ParsedFilename,
	nfo, episodeNFO NFO, art SidecarArtwork, assets string) (string, error) {
	now := time.Now()
	kind := "movie"
	if parsed.IsEpisode {
		kind = "series"
	}
	title := firstText(nfo.Title, firstText(parsed.Title, entry.Name))
	year := parsed.Year
	if nfo.Year > 0 {
		year = nfo.Year
	} else if len(nfo.Premiered) >= 4 {
		if nfoYear, err := strconv.Atoi(nfo.Premiered[:4]); err == nil {
			year = nfoYear
		}
	}
	parsedIDs := nfo.externalIDs()
	if parsed.TMDBID != "" {
		parsedIDs["tmdb"] = parsed.TMDBID
	}
	id := old.ItemID
	err := s.DB.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if id == "" && old.EpisodeID != "" {
			previous, err := txGet(tx, episodes, "WHERE id=?", old.EpisodeID)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			id = previous.SeriesID
		}
		if id == "" {
			id = libraryID(kind, normalizedText(title, false), strconv.Itoa(year))
			if series := entry.Meta["series_id"]; parsed.IsEpisode && series != "" {
				id = libraryID(kind, source, series)
			}
			if tmdb := parsedIDs["tmdb"]; tmdb != "" {
				id = libraryID(kind, "tmdb", tmdb)
			}
		}
		item, err := txGet(tx, items, "WHERE id=?", id)
		if errors.Is(err, fs.ErrNotExist) {
			item = MediaItem{ID: id, Kind: kind, Title: title, Year: year, AddedAt: now, UpdatedAt: now}
		} else if err != nil {
			return err
		}
		if !item.ScrapeLocked {
			item.Title = firstText(nfo.Title, item.Title)
			item.LocalTitle = strings.TrimSpace(nfo.Title) != ""
			item.OriginalTitle = firstText(nfo.OriginalTitle, item.OriginalTitle)
			item.SortTitle = firstText(nfo.SortTitle, firstText(item.SortTitle, item.Title))
			item.Overview = firstText(nfo.Plot, item.Overview)
			item.PosterKey = firstText(artworkReference(source, art.Poster, assets), item.PosterKey)
			item.BackdropKey = firstText(artworkReference(source, art.Backdrop, assets), item.BackdropKey)
			if nfo.Rating != 0 {
				item.Rating = nfo.Rating
			}
			if nfo.Year > 0 || item.Year == 0 {
				item.Year = year
			}
			ids := decodeExternalIDs(item.ExternalIDsJSON)
			for provider, id := range parsedIDs {
				ids[provider] = id
			}
			raw, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			item.ExternalIDsJSON = string(raw)
			item.UpdatedAt, item.scrapePending = now, true
			if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
				return err
			}
		}
		file := old
		if file.ID == "" {
			file.ID = MediaFileID(source, entry.Path)
		}
		file.ItemID, file.SourceID, file.Path, file.Size, file.ETag, file.ModTime = id, source, entry.Path, entry.Size, entry.ETag, entry.ModTime
		file.scanAssets = assets
		if entry.Name != path.Base(entry.Path) {
			file.DisplayName = entry.Name
		}
		if parsed.IsEpisode {
			episode, err := txGet(tx, episodes, "WHERE series_id=? AND season_num=? AND episode_num=?", id, parsed.Season, parsed.Episode)
			if errors.Is(err, fs.ErrNotExist) {
				episode = Episode{ID: libraryID("episode", id, strconv.Itoa(parsed.Season), strconv.Itoa(parsed.Episode)),
					SeriesID: id, SeasonNum: parsed.Season, EpisodeNum: parsed.Episode}
				if strings.EqualFold(entry.Meta["type"], "episode") {
					episode.Title = entry.Name
				}
			} else if err != nil {
				return err
			}
			if !item.ScrapeLocked {
				episode.Title = firstText(episodeNFO.Title, episode.Title)
				episode.Overview = firstText(episodeNFO.Plot, episode.Overview)
				episode.AirDate = firstText(episodeNFO.Aired, episode.AirDate)
				episode.StillKey = firstText(artworkReference(source, art.Still, assets), episode.StillKey)
				if episodeNFO.Runtime > 0 {
					episode.RuntimeSec = episodeNFO.Runtime * 60
				}
			}
			if _, err := tx.Execute(episodes.upsert(), episodes.values(episode)...); err != nil {
				return err
			}
			file.EpisodeID = episode.ID
		} else {
			file.EpisodeID = ""
			if nfo.Runtime > 0 && !item.ScrapeLocked {
				file.DurationSec = nfo.Runtime * 60
			}
		}
		_, err = tx.Execute(files.upsert(), files.values(file)...)
		return err
	})
	return id, err
}
