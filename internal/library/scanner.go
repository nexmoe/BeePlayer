package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"path"
	"runtime"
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
	ItemIDs   []string
	ScrapeErr error `json:"-"`
}

// Scanner keeps scans for a source serialized while allowing unrelated sources
// to be scanned concurrently.
type Scanner struct {
	DB *DB
	// Probe may be called concurrently for different files in one scan.
	Probe  func(context.Context, vfs.Provider, vfs.Entry) (*ProbedMedia, error)
	active sync.Map
}

type ProbedMedia struct {
	Title, Artist, Genre, Date, Description, SourceURL string
	DurationSec                                        float64
	Width, Height                                      int
	VideoCodec, AudioCodec, HDRFormat                  string
	HasArtwork                                         bool
}

func (s *Scanner) Scan(ctx context.Context, provider vfs.Provider, root string, notify func(ScanProgress)) (ScanResult, error) {
	var result ScanResult
	if s == nil || s.DB == nil || provider == nil || provider.ID() == "" {
		return result, fs.ErrInvalid
	}
	root, err := vfs.CleanPath(root)
	if !vfs.ScanAllowed(provider) {
		return result, nil
	}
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
	_, isServer := provider.(vfs.MediaServerProvider)
	pluginSource, isPlugin := provider.(*vfs.PluginSource)
	list := provider.List
	if isPlugin {
		list = pluginSource.ListForScan
	}
	var existing map[string]scanStamp
	var variants map[string][]MediaFile
	if isServer {
		known, err := s.DB.ListMediaFiles(ctx, provider.ID())
		if err != nil {
			return result, err
		}
		variants = make(map[string][]MediaFile)
		for _, file := range known {
			if id, _, ok := strings.Cut(file.Path, "/version/"); ok && !file.IsLocalCopy {
				variants[id] = append(variants[id], file)
			}
		}
	} else {
		existing, err = s.DB.scanStamps(ctx, provider.ID())
		if err != nil {
			return result, err
		}
	}
	pending := []scanFolder{{path: root}}
	visited := map[string]bool{}
	updated := map[string]bool{}
	type failedPluginDir struct {
		dir scanFolder
		err error
	}
	const maxPluginDirRetries = 4
	var failedDirs []failedPluginDir
	pluginSubdirsOK := 0
	var scanErr error
	publish := func() {
		if notify != nil {
			notify(result.ScanProgress)
		}
	}
	// Publish only committed results, in directory order and outside the
	// SQLite transaction. A callback can safely query the rows it sees.
	report := func(job scanJob) {
		result.Visited++
		result.Path = job.path
		if f := job.file; f == nil {
			result.Skipped++
		} else {
			if scanErr == nil {
				scanErr = f.err
			}
			if f.preserve {
				return
			}
			if !updated[f.id] {
				result.ItemIDs = append(result.ItemIDs, f.id)
				updated[f.id] = true
			}
			result.Updated++
		}
		// Cancellation from a callback cannot undo the committed batch.
		// Account for the remaining rows without issuing more callbacks.
		if ctx.Err() == nil {
			publish()
		}
	}
	result.Phase = "scanning"
	publish()
	for len(pending) > 0 || (len(failedDirs) > 0 && pluginSubdirsOK > 0) {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if len(pending) == 0 {
			for i := len(failedDirs) - 1; i >= 0; i-- {
				retry := failedDirs[i].dir
				retry.retried = true
				delete(visited, retry.path)
				pending = append(pending, retry)
			}
			failedDirs = failedDirs[:0]
		}
		dir := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if visited[dir.path] {
			continue
		}
		visited[dir.path] = true
		entries, err := list(ctx, dir.path)
		if err != nil {
			// Independent online sections may be temporarily unavailable.
			// Defer one retry until sibling sections finish, and report a
			// partial scan without abandoning siblings if it still fails.
			if isPlugin && dir.path != root && ctx.Err() == nil {
				if !dir.retried && len(failedDirs) < maxPluginDirRetries {
					failedDirs = append(failedDirs, failedPluginDir{dir: dir, err: err})
				} else if scanErr == nil {
					scanErr = formatPluginDirScanError(dir, err)
				}
				continue
			}
			return result, err
		}
		if isPlugin && dir.path != root {
			pluginSubdirsOK++
		}
		// A plugin can put its primary collections first. Do not let path
		// sorting and the LIFO worklist reverse that priority.
		firstChild := len(pending)
		if !isPlugin && !slices.IsSortedFunc(entries, func(a, b vfs.Entry) int { return strings.Compare(a.Path, b.Path) }) {
			slices.SortFunc(entries, func(a, b vfs.Entry) int { return strings.Compare(a.Path, b.Path) })
		}
		sidecars := indexSidecars(entries)
		sharedSidecars := sidecars.forFile("")
		seriesEntries := sharedSidecars
		if _, seasonal := seasonNumber(path.Base(dir.displayPath)); seasonal && len(dir.parentSidecars) > 0 {
			seriesEntries = dir.parentSidecars
		}
		var batch []scanJob
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			workers := min(4, max(2, runtime.NumCPU()))
			if isServer || batch[0].file.catalog {
				workers = 1
			}
			prepare := func(ctx context.Context, f *scanFile) {
				s.prepare(ctx, provider, root, dir, seriesEntries, f)
			}
			before := result.Visited
			err := s.processBatch(ctx, provider, batch, workers, notify != nil, prepare, report)
			// The failed file was visited, but never published as updated.
			if n := result.Visited - before; err != nil && n < len(batch) {
				result.Visited++
				result.Path = batch[n].path
			}
			clear(batch)
			batch = batch[:0]
			return err
		}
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
				if hiddenScanDirectory(path.Base(entry.Path)) || hiddenScanDirectory(name) {
					continue
				}
				series := dir.series
				if isServer && (strings.EqualFold(entry.Meta["type"], "series") || entry.Meta["type"] == "show") {
					series = entry.Meta
				}
				pending = append(pending, scanFolder{path: entry.Path, displayPath: path.Join(dir.displayPath, name), parentSidecars: sharedSidecars, series: series})
				continue
			}
			catalog := isPlugin && (entry.Live || entry.MediaKind == "movie" ||
				entry.MediaKind == "series" && entry.Meta["series_id"] != "" ||
				entry.MediaKind == "video" && (entry.Classification != nil || entry.Scrape != nil || entry.ArtworkURL != "" || !videoExtension(path.Ext(name)) || pluginSource.HasMetadata()))
			if !catalog && entry.MediaKind != "video" && !videoExtension(path.Ext(name)) {
				continue
			}
			old, known := existing[entry.Path]
			var stem string
			var siblings []vfs.Entry
			assets := emptyScanAssets
			if catalog {
				stem = strings.TrimSuffix(name, path.Ext(name))
				if len(sidecars) > 0 {
					siblings = sidecars.forFile(stem)
				}
				if entry.ETag != "" || !entry.ModTime.IsZero() {
					assets = catalogScanSignature(entry)
				}
			} else if len(sidecars) > 0 || len(seriesEntries) != 0 {
				stem = strings.TrimSuffix(name, path.Ext(name))
				if len(sidecars) > 0 {
					siblings = sidecars.forFile(stem)
				}
				if len(siblings)+len(seriesEntries) != 0 {
					assets = sidecarSignature(stem, siblings, seriesEntries)
				}
			}
			job := scanJob{path: entry.Path}
			if known && old.unchanged(entry, assets) {
				if len(batch) == 0 {
					report(job)
					continue
				}
			} else {
				if stem == "" {
					stem = strings.TrimSuffix(name, path.Ext(name))
				}
				// Keep catalog callbacks serialized, even in mixed directories.
				if len(batch) > 0 && batch[0].file.catalog != catalog {
					if err := flush(); err != nil {
						return result, err
					}
				}
				job.file = &scanFile{entry: entry, name: name, stem: stem, assets: assets, catalog: catalog,
					siblings: siblings, variants: variants[entry.Path], known: known}
			}
			batch = append(batch, job)
			if len(batch) == 64 {
				if err := flush(); err != nil {
					return result, err
				}
			}
		}
		if isPlugin {
			slices.Reverse(pending[firstChild:])
		}
		if err := flush(); err != nil {
			return result, err
		}
	}
	if scanErr == nil && len(failedDirs) > 0 {
		scanErr = formatPluginDirScanError(failedDirs[0].dir, failedDirs[0].err)
	}
	return result, scanErr
}

func formatPluginDirScanError(dir scanFolder, err error) error {
	label := strings.TrimSpace(dir.displayPath)
	if label == "" {
		label = dir.path
	}
	return fmt.Errorf("%s: %w", label, err)
}

// Unchanged files need only a signature. Read the full base row inside
// the write transaction for changed files and media server versions.
type scanStamp struct {
	size, mtime  int64
	etag, assets string
	hasID        bool
}

func (d *DB) scanStamps(ctx context.Context, sourceID string) (map[string]scanStamp, error) {
	rows, err := d.db.Query(ctx, "SELECT path,size,mtime_ns,etag,scan_assets,id<>'' FROM media_files WHERE source_id=?", sourceID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]scanStamp, len(rows.Values))
	for _, row := range rows.Values {
		out[readText(row[0])] = scanStamp{size: row[1].(int64), mtime: row[2].(int64), etag: readText(row[3]), assets: readText(row[4]), hasID: row[5].(int64) != 0}
	}
	return out, nil
}

func (s scanStamp) unchanged(entry vfs.Entry, assets string) bool {
	return s.hasID && s.assets == assets && s.size == entry.Size && s.etag == entry.ETag &&
		readMtime(s.mtime).Equal(entry.ModTime) && (entry.ETag != "" || !entry.ModTime.IsZero())
}

// catalogScanSignature captures entry-level catalog fields so plugin sources
// that supply an ETag or ModTime can skip unchanged items on rescan while still
// refreshing whenever labels, artwork, routes, filters or categories change.
func catalogScanSignature(entry vfs.Entry) string {
	h := sha256.New()
	var numBuf [32]byte
	write := func(s string) {
		b := strconv.AppendInt(numBuf[:0], int64(len(s)), 10)
		b = append(b, ':')
		_, _ = h.Write(b)
		if s != "" {
			_, _ = io.WriteString(h, s)
		}
		_, _ = h.Write([]byte{'\n'})
	}
	if entry.CatalogID != "" {
		write(entry.CatalogID)
	}
	write(entry.Name)
	write(entry.MediaKind)
	write(entry.ArtworkURL)
	write(entry.Subtitle)
	if entry.Live {
		write("live:1")
	} else {
		write("live:0")
	}
	if entry.Scrape != nil {
		if *entry.Scrape {
			write("scrape:1")
		} else {
			// Import the source opt-out once for rows indexed before the
			// automatic detail lookup policy was persisted.
			write("scrape:0:v2")
		}
	} else {
		write("scrape:-")
	}
	if len(entry.Meta) > 0 {
		keys := make([]string, 0, len(entry.Meta))
		for k := range entry.Meta {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			v := entry.Meta[k]
			n := len("meta:") + len(k) + 1 + len(v)
			b := strconv.AppendInt(numBuf[:0], int64(n), 10)
			b = append(b, ':')
			_, _ = h.Write(b)
			_, _ = io.WriteString(h, "meta:")
			_, _ = io.WriteString(h, k)
			_, _ = h.Write([]byte{'='})
			_, _ = io.WriteString(h, v)
			_, _ = h.Write([]byte{'\n'})
		}
	}
	if entry.Classification != nil {
		if b, err := json.Marshal(entry.Classification); err == nil {
			_, _ = h.Write(b)
		}
	}
	return fmt.Sprintf("cat1:%x", h.Sum(nil))
}

var emptyScanAssets = sidecarSignature("", nil, nil)

type scanFolder struct {
	path, displayPath string
	parentSidecars    []vfs.Entry
	series            map[string]string
	retried           bool
}

type scanJob struct {
	path string
	file *scanFile // nil for unchanged files interspersed with updates
}

type scanFile struct {
	entry              vfs.Entry
	known              bool
	name, stem, assets string
	siblings           []vfs.Entry
	catalog, preserve  bool
	versions           []vfs.MediaVersion
	variants           []MediaFile
	parsed             ParsedFilename
	meta               scanMetadata
	nfo, episodeNFO    NFO
	art                SidecarArtwork
	err                error
	id                 string
	ready              chan struct{}
}

// Workers own distinct files. Only the coordinator reads their results,
// commits the ordered prefix, and calls report. Join every worker before
// returning so cancellation cannot race a provider being closed.
func (s *Scanner) processBatch(ctx context.Context, provider vfs.Provider, batch []scanJob, workers int, progress bool,
	prepare func(context.Context, *scanFile), report func(scanJob)) error {
	if len(batch) == 1 {
		prepare(ctx, batch[0].file)
	} else {
		workCtx, cancel := context.WithCancel(ctx)
		queue := make(chan *scanFile, len(batch))
		for _, job := range batch {
			if f := job.file; f != nil {
				f.ready = make(chan struct{})
				queue <- f
			}
		}
		close(queue)
		var wg sync.WaitGroup
		for range min(workers, len(queue)) {
			wg.Go(func() {
				for f := range queue {
					if workCtx.Err() != nil {
						return
					}
					prepare(workCtx, f)
					close(f.ready)
				}
			})
		}
		defer func() { cancel(); wg.Wait() }()
	}

	start := 0
	last := time.Now()
	for i, job := range batch {
		if f := job.file; f != nil && f.ready != nil {
			select {
			case <-f.ready:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Slow probes should not delay progress until all 64 files finish.
		if i+1 < len(batch) && (!progress || time.Since(last) < 100*time.Millisecond) {
			continue
		}
		if err := s.commitBatch(ctx, provider, batch[start:i+1], report); err != nil {
			return err
		}
		start, last = i+1, time.Now()
	}
	return ctx.Err()
}

// Fresh, independent movies/videos can share two INSERT statements. Plain
// INSERT is important. If any identity already exists (e.g. another source
// indexed the same movie), roll back and use the ordered merge path below.
func (s *Scanner) insertNewBatch(ctx context.Context, provider vfs.Provider, batch []scanJob) bool {
	if len(batch) < 2 {
		return false
	}
	for _, job := range batch {
		f := job.file
		if f == nil || f.entry.CatalogID != "" || f.known || f.preserve || f.meta.server || f.meta.kind == "series" {
			return false
		}
	}
	itemArgs := make([]any, 0, len(batch)*len(items.columns))
	fileArgs := make([]any, 0, len(batch)*len(files.columns))
	for _, job := range batch {
		f := job.file
		f.id = f.newItemID(provider)
		item, file, err := f.merge(provider, MediaItem{}, MediaFile{})
		if err != nil {
			return false
		}
		itemArgs = append(itemArgs, items.values(item)...)
		fileArgs = append(fileArgs, files.values(file)...)
	}
	err := s.DB.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute(items.insertMany(len(batch)), itemArgs...); err != nil {
			return err
		}
		_, err := tx.Execute(files.insertMany(len(batch)), fileArgs...)
		return err
	})
	return err == nil
}

func (s *Scanner) commitBatch(ctx context.Context, provider vfs.Provider, batch []scanJob, report func(scanJob)) error {
	if s.insertNewBatch(ctx, provider, batch) {
		for _, job := range batch {
			report(job)
		}
		return nil
	}
	failed := 0
	err := s.DB.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for i, job := range batch {
			if f := job.file; f != nil && !f.preserve {
				if err := f.index(tx, provider); err != nil {
					failed = i
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		// The transaction rolled back. Preserve the successful prefix as
		// the old per-file transactions did, without repeating any probes.
		if failed > 0 && ctx.Err() == nil {
			if prefixErr := s.commitBatch(ctx, provider, batch[:failed], report); prefixErr != nil {
				return prefixErr
			}
		}
		return err
	}
	for _, job := range batch {
		report(job)
	}
	return nil
}

func (s *Scanner) prepare(ctx context.Context, provider vfs.Provider, root string, dir scanFolder, seriesEntries []vfs.Entry, f *scanFile) {
	entry, name, stem, siblings := f.entry, f.name, f.stem, f.siblings
	server, isServer := provider.(vfs.MediaServerProvider)
	pluginSource, isPlugin := provider.(*vfs.PluginSource)
	logError := func(err error) {
		if f.err == nil {
			f.err = err
		}
	}
	// Catalog video names (CCTV-2, episode-like numbers, dots) are
	// display titles, not local movie filenames or series identifiers.
	if f.catalog {
		details, e := pluginSource.Metadata(ctx, entry.Path)
		if e != nil {
			logError(fmt.Errorf("plugin metadata for %s: %w", entry.Path, e))
		}
		kind := entry.MediaKind
		if entry.Live {
			kind = "video"
		} else if kind == "series" {
			season, _ := strconv.Atoi(entry.Meta["season"])
			number, _ := strconv.Atoi(entry.Meta["episode"])
			if number < 1 {
				f.err = fmt.Errorf("invalid plugin episode number for %s", entry.Path)
				f.preserve = true
				return
			}
			f.parsed = ParsedFilename{Season: max(1, season), Episode: number, IsEpisode: true}
		}
		meta := scanMetadata{kind: kind, title: firstText(details.Title, firstText(entry.Name, name)), localTitle: true,
			year: details.Year, creator: details.Creator, overview: firstText(details.Overview, entry.Subtitle),
			thumbnail: firstText(details.ArtworkURL, entry.ArtworkURL), pluginDetails: &details, rating: details.Rating, duration: details.RuntimeSec}
		if (kind == "movie" || kind == "series") && meta.overview == meta.title {
			meta.overview = ""
		}
		meta.codecs.Resolution, meta.codecs.HDRFormat = details.Resolution, details.HDRFormat
		meta.codecs.VideoCodec, meta.codecs.AudioCodec = details.VideoCodec, details.AudioCodec
		f.meta = meta
		return
	}
	var err error
	var versions []vfs.MediaVersion
	if isServer {
		itemID := firstText(entry.Meta["item_id"], entry.Path)
		versions, err = server.GetVersions(ctx, itemID)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Preserve previously indexed versions on a transient lookup failure.
			logError(fmt.Errorf("list media versions for %s: %w", entry.Path, err))
			if len(f.variants) != 0 {
				f.preserve = true
				return
			}
			versions = nil
		}
		seen := make(map[string]bool)
		versions = slices.DeleteFunc(slices.Clone(versions), func(version vfs.MediaVersion) bool {
			clean, err := vfs.CleanPath(version.Path)
			invalid := err != nil || clean == "" || clean != version.Path || seen[clean]
			seen[clean] = true
			return invalid
		})
	}
	parsed := ParseFilename(path.Join(dir.displayPath, name))
	if dir.displayPath == "" && root != "" && provider.Kind() != vfs.SourcePlex && provider.Kind() != vfs.SourceJellyfin && provider.Kind() != vfs.SourceEmby && provider.Kind() != vfs.SourceFnOS {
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
	nfoNames := downloaderStems(stem)
	for i := range nfoNames {
		nfoNames[i] += ".nfo"
	}
	nfo, err := readNFO(ctx, provider, siblings, nfoNames...)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logError(fmt.Errorf("read media NFO for %s: %w", entry.Path, err))
	}
	web, webFilename := ParseWebVideoFilename(name)
	info, hasInfo, err := readYTDLPSidecar(ctx, provider, siblings, stem)
	if err != nil {
		logError(fmt.Errorf("read yt-dlp metadata for %s: %w", entry.Path, err))
	}
	var probe *ProbedMedia
	if s.Probe != nil {
		// File and sidecar metadata remain usable when probing fails.
		probe, _ = s.Probe(ctx, provider, entry)
		if err := ctx.Err(); err != nil {
			return
		}
	}
	probed := ProbedMedia{}
	if probe != nil {
		probed = *probe
	}
	platform, _ := ExtractPlatformID(probed.SourceURL)
	isWeb := hasInfo || webFilename || platform != "" && platform != "web"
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
	art := discoverArtwork(stem, siblings)
	var seriesNFO NFO
	if parsed.IsEpisode && !isWeb {
		seriesNFO, err = readNFO(ctx, provider, seriesEntries, "tvshow.nfo")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			logError(fmt.Errorf("read series NFO for %s: %w", entry.Path, err))
		}
	}
	isWeb = isWeb || nfo.XMLName.Local == "" && seriesNFO.XMLName.Local == "" &&
		probed.Artist != "" && (probed.Description != "" || probed.Date != "")
	isPersonal := !isServer && !isWeb && !parsed.IsEpisode &&
		nfo.XMLName.Local == "" && seriesNFO.XMLName.Local == "" &&
		parsed.TMDBID == "" && art.Poster == "" && art.Logo == "" &&
		(isPersonalVideoFilename(name) || isPersonalProbedVideo(name, parsed, probed))
	kind := "movie"
	var episodeNFO NFO
	switch {
	case isWeb, isPersonal:
		kind = "video"
		art.Poster = firstText(art.Poster, art.Still)
	case parsed.IsEpisode && nfo.XMLName.Local != "movie":
		kind = "series"
		episodeNFO, nfo = nfo, seriesNFO
		seriesArt := discoverArtwork("", seriesEntries)
		art.Poster, art.Backdrop = firstText(seriesArt.Poster, art.Poster), firstText(seriesArt.Backdrop, art.Backdrop)
		art.Logo = firstText(seriesArt.Logo, art.Logo)
	}
	metadata := mergeScanMetadata(kind, isWeb, name, dir.displayPath, parsed, web, nfo, episodeNFO, info, probed)
	if isPlugin {
		metadata.thumbnail = firstText(entry.ArtworkURL, metadata.thumbnail)
	}
	if isServer {
		metadata.applyServer(entry, dir.series)
	}
	f.parsed, f.meta, f.nfo, f.episodeNFO, f.art, f.versions = parsed, metadata, nfo, episodeNFO, art, versions
}

func hiddenScanDirectory(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "@eadir", "#recycle", "$recycle.bin":
		return true
	}
	return false
}

func readYTDLPSidecar(ctx context.Context, p vfs.Provider, siblings []vfs.Entry, stem string) (YTDLPInfo, bool, error) {
	for _, stem := range downloaderStems(stem) {
		for _, entry := range siblings {
			if !strings.EqualFold(path.Base(entry.Path), stem+".info.json") {
				continue
			}
			reader, _, err := p.OpenRange(ctx, entry.Path, 0, -1)
			if err != nil {
				return YTDLPInfo{}, true, err
			}
			info, err := ParseYTDLPInfo(reader)
			return info, true, errors.Join(err, reader.Close())
		}
	}
	return YTDLPInfo{}, false, nil
}

type scanMetadata struct {
	pluginDetails                                                  *vfs.PluginMetadata
	kind, title, creator, platform, sourceURL, overview, thumbnail string
	localTitle, embedded                                           bool
	year                                                           int
	externalIDs                                                    map[string]string
	duration                                                       float64
	server                                                         bool
	rating                                                         float64
	episodeOverview, posterPath, backdropPath, stillPath           string
	codecs                                                         struct {
		VideoCodec string `json:"videoCodec,omitempty"`
		AudioCodec string `json:"audioCodec,omitempty"`
		Resolution string `json:"resolution,omitempty"`
		HDRFormat  string `json:"hdrFormat,omitempty"`
	}
}

func (m *scanMetadata) applyServer(entry vfs.Entry, series map[string]string) {
	m.server = true
	data := entry.Meta
	m.posterPath, m.backdropPath, m.stillPath = data["poster_path"], data["backdrop_path"], data["still_path"]
	if m.kind == "series" {
		m.episodeOverview = data["overview"]
		m.posterPath = firstText(m.posterPath, series["poster_path"])
		m.backdropPath = firstText(m.backdropPath, series["backdrop_path"])
		data = series
	} else if !m.localTitle {
		m.title = firstText(entry.Name, m.title)
	}
	m.overview = firstText(m.overview, data["overview"])
	if rating, err := strconv.ParseFloat(firstText(data["rating"], entry.Meta["rating"]), 64); err == nil && rating > 0 && !math.IsInf(rating, 0) {
		m.rating = rating
	}
}

func mergeScanMetadata(kind string, isWeb bool, name, folder string, parsed ParsedFilename, web WebVideoFilename,
	nfo, episodeNFO NFO, info YTDLPInfo, probe ProbedMedia) scanMetadata {
	m := scanMetadata{kind: kind, year: parsed.Year, externalIDs: nfo.externalIDs(), embedded: probe.HasArtwork}
	m.title = firstText(nfo.Title, firstText(info.Title, probe.Title))
	m.localTitle = m.title != ""
	m.overview = firstText(nfo.Plot, firstText(info.Description, probe.Description))
	m.creator = firstText(nfo.Creator, firstText(info.Channel, firstText(info.Uploader, firstText(info.Creator, probe.Artist))))
	m.thumbnail = webThumbnailURL(info.Thumbnail)
	switch kind {
	case "video":
		if isWeb {
			m.title = firstText(m.title, firstText(web.Title, mediaStem(name)))
			m.creator = firstText(m.creator, firstText(web.Creator, folderCreator(folder)))
			m.year = 0
			m.setWebOrigin(info, probe, web)
		} else {
			m.title = firstText(m.title, mediaStem(name))
			m.year = 0
		}
	case "series":
		m.title, m.overview = nfo.Title, nfo.Plot
		m.localTitle = strings.TrimSpace(nfo.Title) != ""
		fallthrough
	default:
		m.title = firstText(m.title, firstText(parsed.Title, name))
		if parsed.TMDBID != "" && m.externalIDs["tmdb"] == "" {
			m.externalIDs["tmdb"] = parsed.TMDBID
		}
	}
	if nfo.Year > 0 {
		m.year = nfo.Year
	} else {
		dates := []string{nfo.Premiered}
		if kind != "series" {
			dates = append(dates, info.UploadDate, probe.Date)
		}
		for _, date := range dates {
			if len(date) >= 4 {
				if year, err := strconv.Atoi(date[:4]); err == nil && year > 0 {
					m.year = year
					break
				}
			}
		}
	}
	runtime := nfo.Runtime
	if kind == "series" {
		runtime = episodeNFO.Runtime
	}
	for _, duration := range []float64{runtime * 60, info.Duration, probe.DurationSec} {
		if duration > 0 {
			m.duration = duration
			break
		}
	}
	codec := func(value, fallback string) string {
		if value == "none" {
			return fallback
		}
		return firstText(value, fallback)
	}
	m.codecs.VideoCodec = codec(info.VCodec, firstText(probe.VideoCodec, web.VideoCodec))
	m.codecs.AudioCodec = codec(info.ACodec, probe.AudioCodec)
	m.codecs.Resolution = firstText(resolutionLabel(info.Width, info.Height),
		firstText(resolutionLabel(probe.Width, probe.Height), firstText(web.Resolution, filenameResolution(name))))
	m.codecs.HDRFormat = probe.HDRFormat
	return m
}

func (m *scanMetadata) setWebOrigin(info YTDLPInfo, probe ProbedMedia, web WebVideoFilename) {
	infoPlatform, infoID := ExtractPlatformID(info.WebpageURL)
	infoURLPlatform := infoPlatform
	extractor := firstText(extractorPlatform(info.ExtractorKey), extractorPlatform(info.Extractor))
	if extractor != "" && (infoPlatform == "" || infoPlatform == "web") {
		infoPlatform = extractor
	}
	if infoPlatform == "" && info.ID != "" {
		infoPlatform = "web"
	}
	if canonicalWebVideoURL(infoPlatform, info.ID) != "" || infoID == "" {
		infoID = firstText(info.ID, infoID)
	}
	probePlatform, probeID := ExtractPlatformID(probe.SourceURL)
	origins := [][2]string{{infoPlatform, infoID}, {probePlatform, probeID}, {web.Platform, web.VideoID}}
	m.platform = "web"
	for _, origin := range origins {
		if platform := origin[0]; platform != "" && platform != "web" {
			m.platform = platform
			break
		}
	}
	for _, origin := range origins {
		platform, id := origin[0], origin[1]
		if platform != m.platform || id == "" {
			continue
		}
		old := m.externalIDs[m.platform]
		if old == "" || canonicalWebVideoURL(m.platform, old) == "" && canonicalWebVideoURL(m.platform, id) != "" {
			m.externalIDs[m.platform] = id
		}
	}
	canonical := canonicalWebVideoURL(m.platform, m.externalIDs[m.platform])
	switch {
	case infoURLPlatform != "":
		m.sourceURL = strings.TrimSpace(info.WebpageURL)
	case probePlatform == m.platform || probePlatform != "" && canonical == "":
		m.sourceURL = strings.TrimSpace(probe.SourceURL)
	}
	m.sourceURL = firstText(m.sourceURL, canonical)
}

func folderCreator(folder string) string {
	switch strings.ToLower(path.Base(folder)) {
	case ".", "/", "downloads", "exports", "subscriptions", "videos", "vidbee", "media", "library", "root":
		return ""
	default:
		return path.Base(folder)
	}
}

// MediaFileID identifies the same origin whether it was browsed or scanned.
func MediaFileID(source, name string) string {
	return libraryID("file", source, name)
}

func libraryID(kind string, parts ...string) string {
	h := sha256.New()
	for i, part := range parts {
		if i > 0 {
			_, _ = h.Write([]byte{0})
		}
		_, _ = h.Write([]byte(part))
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	var out [80]byte
	n := copy(out[:], kind)
	out[n] = ':'
	n++
	n += hex.Encode(out[n:], sum[:])
	return string(out[:n])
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

func serverArtworkReference(sourceID, name string) string {
	clean, err := vfs.CleanPath(name)
	if err != nil || clean == "" || clean != name || strings.ContainsAny(name, "?#") {
		return ""
	}
	u := url.URL{Path: name}
	return "vfs:" + url.PathEscape(sourceID) + "/" + u.EscapedPath()
}

func mediaArtworkReference(scheme, sourceID string, entry vfs.Entry) string {
	version := fmt.Sprintf("%d-%d", mtimeValue(entry.ModTime), entry.Size)
	return scheme + ":" + strings.TrimPrefix(artworkReference(sourceID, entry.Path, version), "vfs:")
}

func firstText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

func cleanStringList(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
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

func (f *scanFile) newItemID(provider vfs.Provider) string {
	entry, meta := f.entry, f.meta
	source, kind := provider.ID(), meta.kind
	switch {
	case kind == "video" || provider.Kind() == vfs.SourcePlugin && (entry.Classification != nil || entry.Scrape != nil && !*entry.Scrape) && kind != "series":
		return libraryID(kind, source, entry.Path)
	case kind == "series" && entry.Meta["series_id"] != "":
		return libraryID(kind, source, entry.Meta["series_id"])
	case meta.externalIDs["tmdb"] != "":
		return libraryID(kind, "tmdb", meta.externalIDs["tmdb"])
	default:
		return libraryID(kind, normalizedText(meta.title, false), strconv.Itoa(meta.year))
	}
}

func (f *scanFile) merge(provider vfs.Provider, item MediaItem, old MediaFile) (MediaItem, MediaFile, error) {
	entry, meta, nfo, art, assets := f.entry, f.meta, f.nfo, f.art, f.assets
	id, source, kind := f.id, provider.ID(), meta.kind
	now := time.Now()
	var codecs []byte
	var err error
	if meta.codecs.VideoCodec != "" || meta.codecs.AudioCodec != "" || meta.codecs.Resolution != "" || meta.codecs.HDRFormat != "" {
		codecs, err = json.Marshal(meta.codecs)
		if err != nil {
			return MediaItem{}, MediaFile{}, err
		}
	}
	if item.ID == "" {
		item = MediaItem{ID: id, Kind: kind, Title: meta.title, Year: meta.year, AddedAt: now}
	}
	kindChanged := item.Kind != kind
	if !item.ScrapeLocked {
		if kindChanged && (kind == "video" || item.Kind == "video") {
			// Discard matches from the previous media kind while retaining
			// the library identity and file-based watch progress.
			item = MediaItem{ID: id, Kind: kind, Title: meta.title, Year: meta.year, AddedAt: item.AddedAt}
		}
		if meta.localTitle || item.Title == "" {
			item.Title = meta.title
		}
		item.LocalTitle = meta.localTitle
		item.OriginalTitle = firstText(nfo.OriginalTitle, item.OriginalTitle)
		if meta.localTitle {
			item.SortTitle = firstText(nfo.SortTitle, item.Title)
		} else {
			item.SortTitle = firstText(nfo.SortTitle, firstText(item.SortTitle, item.Title))
		}
		item.Overview = firstText(meta.overview, item.Overview)
		if meta.server && kind == "series" {
			item.Overview = firstText(item.Overview, meta.episodeOverview)
		}
		item.Creator = firstText(meta.creator, item.Creator)
		item.Platform = firstText(meta.platform, item.Platform)
		item.SourceURL = firstText(meta.sourceURL, item.SourceURL)
		if nfo.Rating != 0 {
			item.Rating = nfo.Rating
		} else if meta.rating > 0 {
			item.Rating = meta.rating
		}
		if meta.year != 0 {
			item.Year = meta.year
		}
		hasMetaChange := provider.Kind() == vfs.SourcePlugin || art.Logo != "" ||
			old.scanAssets != assets && item.MetadataJSON != "" ||
			len(nfo.Genres) > 0 || len(nfo.Countries) > 0 || strings.TrimSpace(nfo.Status) != "" ||
			strings.TrimSpace(nfo.Tagline) != "" || nfo.Runtime > 0 || len(nfo.Directors) > 0 || len(nfo.Actors) > 0
		if hasMetaChange {
			itemMeta := DecodeMediaMetadata(item.MetadataJSON)
			if kind != "video" && art.Logo != "" {
				itemMeta.LocalLogoKey = artworkReference(source, art.Logo, assets)
			} else if old.scanAssets != "" && strings.HasSuffix(itemMeta.LocalLogoKey, "?v="+old.scanAssets) {
				itemMeta.LocalLogoKey = ""
			}
			if provider.Kind() == vfs.SourcePlugin {
				itemMeta.Live = entry.Live
				itemMeta.ScrapeDisabled = entry.Scrape != nil && !*entry.Scrape
				itemMeta.PluginLibrary = entry.Classification
				itemMeta.CatalogID = ""
				if vfs.ValidCatalogID(entry.CatalogID) {
					itemMeta.CatalogID = CatalogItemID(source, entry.CatalogID)
				}
				if p := meta.pluginDetails; p != nil {
					item.OriginalTitle = firstText(p.OriginalTitle, item.OriginalTitle)
					if p.RuntimeSec > 0 {
						itemMeta.RuntimeSec = p.RuntimeSec
					}
					if len(p.Genres) > 0 {
						itemMeta.Genres = cleanStringList(p.Genres)
					}
					if len(p.Countries) > 0 {
						itemMeta.Countries = cleanStringList(p.Countries)
					}
					if len(p.Directors) > 0 {
						itemMeta.Directors = cleanStringList(p.Directors)
					}
					if len(p.Cast) > 0 {
						itemMeta.Cast = cleanStringList(p.Cast[:min(32, len(p.Cast))])
					}
					itemMeta.Tagline = firstText(p.Tagline, itemMeta.Tagline)
					itemMeta.Status = firstText(p.Status, itemMeta.Status)
				}
			}
			if len(nfo.Genres) > 0 {
				itemMeta.Genres = cleanStringList(nfo.Genres)
			}
			if len(nfo.Countries) > 0 {
				itemMeta.Countries = cleanStringList(nfo.Countries)
			}
			if s := strings.TrimSpace(nfo.Status); s != "" {
				itemMeta.Status = s
			}
			if t := strings.TrimSpace(nfo.Tagline); t != "" {
				itemMeta.Tagline = t
			}
			if nfo.Runtime > 0 && itemMeta.RuntimeSec <= 0 {
				itemMeta.RuntimeSec = nfo.Runtime * 60
			}
			if len(nfo.Directors) > 0 {
				itemMeta.Directors = cleanStringList(nfo.Directors)
			}
			if len(nfo.Actors) > 0 {
				var actors []string
				for _, a := range nfo.Actors {
					if name := strings.TrimSpace(a.Name); name != "" {
						actors = append(actors, name)
						if len(actors) >= 12 {
							break
						}
					}
				}
				if len(actors) > 0 {
					itemMeta.Cast = actors
				}
			}
			item.MetadataJSON = EncodeMediaMetadata(itemMeta)
		}
		var ids map[string]string
		if (item.ExternalIDsJSON == "" || item.ExternalIDsJSON == "{}") && len(meta.externalIDs) == 0 {
			item.ExternalIDsJSON = "{}"
		} else {
			ids = decodeExternalIDs(item.ExternalIDsJSON)
			for provider, videoID := range meta.externalIDs {
				ids[provider] = videoID
			}
			raw, err := json.Marshal(ids)
			if err != nil {
				return MediaItem{}, MediaFile{}, err
			}
			item.ExternalIDsJSON = string(raw)
		}
		setScanArtwork(&item, provider, entry, old, meta, art, assets, len(ids) != 0)
		item.scrapePending = true
		if kind == "video" {
			scrapable := len(ids) > 0 && (youtubeVideoID.MatchString(ids[YouTubeID]) || bilibiliVideoID.MatchString(ids[BilibiliID]))
			hasArtwork := item.PosterKey != "" && !strings.HasPrefix(item.PosterKey, "frame:")
			complete := item.Title != "" && hasArtwork && (item.Creator != "" || item.Overview != "")
			item.scrapePending = scrapable && !complete
		}
		if provider.Kind() == vfs.SourcePlugin && (entry.Live || entry.Scrape != nil && !*entry.Scrape) {
			item.scrapePending = false
		}
		if meta.server && (item.Overview != "" || meta.rating > 0 ||
			serverArtworkReference(source, meta.posterPath) != "" || serverArtworkReference(source, meta.backdropPath) != "" ||
			serverArtworkReference(source, meta.stillPath) != "") {
			item.scrapePending = false
		}
	}
	if !item.ScrapeLocked {
		item.Kind, item.UpdatedAt = kind, now
	}
	file := old
	if file.ID == "" {
		file.ID = MediaFileID(source, entry.Path)
	}
	file.ItemID, file.SourceID, file.Path, file.Size, file.ETag, file.ModTime = id, source, entry.Path, entry.Size, entry.ETag, entry.ModTime
	file.scanAssets = assets
	if meta.duration > 0 {
		file.DurationSec = meta.duration
	}
	if len(codecs) > 0 && string(codecs) != "{}" {
		file.CodecSummaryJSON = string(codecs)
	}
	if entry.Name != path.Base(entry.Path) {
		file.DisplayName = entry.Name
	}
	file.EpisodeID = ""
	return item, file, nil
}

func (f *scanFile) index(tx *sqlite.Tx, provider vfs.Provider) error {
	entry, parsed, meta := f.entry, f.parsed, f.meta
	episodeNFO, art, assets := f.episodeNFO, f.art, f.assets
	versions, variants := f.versions, f.variants
	source, kind := provider.ID(), meta.kind
	var old MediaFile
	var id string
	// Read the base row again in case playback remembered it during the scan.
	if meta.server || f.known {
		current, err := txGet(tx, files, "WHERE source_id=? AND path=?", source, entry.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		old = current
		id = old.ItemID
		if id == "" {
			for _, variant := range variants {
				if variant.ItemID != "" {
					id = variant.ItemID
					break
				}
			}
		}
	}
	if id == "" && old.EpisodeID != "" {
		previous, err := txGet(tx, episodes, "WHERE id=?", old.EpisodeID)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		id = previous.SeriesID
	}
	previousID := id
	if kind == "video" && id != "" {
		// A legacy movie or series can group several unrelated web videos.
		// Keep the existing item ID when it belongs only to this file.
		rows, err := tx.Query(`SELECT EXISTS (
				SELECT 1 FROM media_files f WHERE f.id<>? AND f.is_local_copy=0 AND
				(f.item_id=? OR f.episode_id IN (SELECT e.id FROM episodes e WHERE e.series_id=?))
			) FROM media_items WHERE id=? AND kind<>'video' AND scrape_locked=0`, old.ID, id, id, id)
		if err != nil {
			return err
		}
		if len(rows.Values) != 0 && rows.Values[0][0].(int64) != 0 {
			id = ""
		}
	}
	if id == "" {
		id = f.newItemID(provider)
	}
	f.id = id
	previous, err := txGet(tx, items, "WHERE id=?", id)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	item, file, err := f.merge(provider, previous, old)
	if err != nil {
		return err
	}
	if !previous.ScrapeLocked {
		if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
			return err
		}
		if previous.Kind != "" && previous.Kind != "video" && item.Kind == "video" {
			if err := clearWorkAliasTx(tx, id); err != nil {
				return err
			}
		}
	}
	if provider.Kind() == vfs.SourcePlugin && vfs.ValidCatalogID(entry.CatalogID) {
		if err := linkCatalogItem(tx, CatalogItemID(source, entry.CatalogID), id); err != nil {
			return err
		}
	}
	if kind == "series" {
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
			episode.Overview = firstText(episodeNFO.Plot, firstText(meta.episodeOverview, episode.Overview))
			episode.AirDate = firstText(episodeNFO.Aired, episode.AirDate)
			still := firstText(artworkReference(source, art.Still, assets), serverArtworkReference(source, meta.stillPath))
			episode.StillKey = firstText(still, episode.StillKey)
			if episodeNFO.Runtime > 0 {
				episode.RuntimeSec = episodeNFO.Runtime * 60
			}
		}
		if _, err := tx.Execute(episodes.upsert(), episodes.values(episode)...); err != nil {
			return err
		}
		file.EpisodeID = episode.ID
	}
	if len(versions) > 1 || len(versions) == 1 && len(variants) != 0 {
		return indexServerVersions(tx, file, old, versions, variants)
	}
	if len(versions) == 1 {
		version := versions[0]
		file.DisplayName = firstText(version.Name, file.DisplayName)
		if version.Size > 0 {
			file.Size = version.Size
		}
		if version.Duration > 0 {
			file.DurationSec = version.Duration.Seconds()
		}
	}
	if _, err := tx.Execute(files.upsert(), files.values(file)...); err != nil {
		return err
	}
	if len(variants) != 0 {
		if err := retireServerVersions(tx, variants, map[string]bool{file.ID: true}); err != nil {
			return err
		}
	}
	if previousID == "" || (previousID == id && old.EpisodeID == file.EpisodeID) {
		return nil
	}
	if _, err := tx.Execute("UPDATE media_files SET item_id=?,episode_id=? WHERE origin_file_id=?",
		id, nullable(file.EpisodeID), file.ID); err != nil {
		return err
	}
	if old.EpisodeID != "" {
		if _, err := tx.Execute(`DELETE FROM episodes WHERE id=? AND
				NOT EXISTS (SELECT 1 FROM media_files WHERE episode_id=episodes.id)`, old.EpisodeID); err != nil {
			return err
		}
	}
	if previousID != id {
		_, err := tx.Execute(`DELETE FROM media_items WHERE id=? AND
				NOT EXISTS (SELECT 1 FROM media_files WHERE item_id=media_items.id) AND
				NOT EXISTS (SELECT 1 FROM episodes WHERE series_id=media_items.id)`, previousID)
		return err
	}
	return nil
}

// Index the variants atomically. Reuse the original row for the default
// version when possible so watch progress and offline copies keep their IDs.
func indexServerVersions(tx *sqlite.Tx, base, old MediaFile, versions []vfs.MediaVersion, variants []MediaFile) error {
	seen := make(map[string]bool, len(versions))
	for i, version := range versions {
		file, err := txGet(tx, files, "WHERE source_id=? AND path=?", base.SourceID, version.Path)
		if errors.Is(err, fs.ErrNotExist) {
			file.ID = MediaFileID(base.SourceID, version.Path)
			if i == 0 && old.ID != "" {
				file.ID = old.ID
			}
		} else if err != nil {
			return err
		}
		file.ItemID, file.EpisodeID, file.SourceID = base.ItemID, base.EpisodeID, base.SourceID
		file.Path, file.DisplayName, file.Size = version.Path, version.Name, version.Size
		file.DurationSec, file.ModTime = version.Duration.Seconds(), base.ModTime
		file.scanAssets = base.scanAssets
		if _, err := tx.Execute(files.upsert(), files.values(file)...); err != nil {
			return err
		}
		if _, err := tx.Execute("UPDATE media_files SET item_id=?,episode_id=? WHERE origin_file_id=?",
			file.ItemID, nullable(file.EpisodeID), file.ID); err != nil {
			return err
		}
		seen[file.ID] = true
	}
	return retireServerVersions(tx, append(slices.Clone(variants), old), seen)
}

// Keep retired rows addressable for progress and downloads while removing
// them from the item's playable versions.
func retireServerVersions(tx *sqlite.Tx, previousFiles []MediaFile, current map[string]bool) error {
	for _, previous := range previousFiles {
		if previous.ID != "" && !current[previous.ID] && previous.ItemID != "" {
			if _, err := tx.Execute("UPDATE media_files SET item_id=NULL,episode_id=NULL WHERE id=?", previous.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func setScanArtwork(item *MediaItem, provider vfs.Provider, entry vfs.Entry, old MediaFile,
	meta scanMetadata, art SidecarArtwork, assets string, hasExternalID bool) {
	source := provider.ID()
	poster := artworkReference(source, art.Poster, assets)
	backdrop := artworkReference(source, art.Backdrop, assets)
	poster = firstText(poster, serverArtworkReference(source, meta.posterPath))
	backdrop = firstText(backdrop, serverArtworkReference(source, meta.backdropPath))
	embedded, frame := mediaArtworkReference("embedded", source, entry), mediaArtworkReference("frame", source, entry)
	embeddedPath, _, _ := strings.Cut(embedded, "?v=")
	framePath, _, _ := strings.Cut(frame, "?v=")
	sidecarPrefix := "vfs:" + url.PathEscape(source) + "/"
	keep := func(key string) string {
		base, version, _ := strings.Cut(key, "?v=")
		if base == embeddedPath || base == framePath ||
			old.scanAssets != "" && old.scanAssets == version && strings.HasPrefix(base, sidecarPrefix) {
			return ""
		}
		return key
	}
	previousPoster, previousBackdrop := keep(item.PosterKey), keep(item.BackdropKey)
	if poster == "" && meta.embedded && provider.Kind() == vfs.SourceLocal {
		poster = embedded
	}
	poster = firstText(poster, meta.thumbnail)
	if poster == "" && previousPoster != "" && !strings.HasPrefix(previousPoster, "frame:") {
		poster = previousPoster
	}
	if poster == "" && provider.Kind() == vfs.SourceLocal && (item.Kind == "video" || !hasExternalID) {
		poster = frame
	}
	item.PosterKey = firstText(poster, previousPoster)
	if p := meta.pluginDetails; p != nil {
		backdrop = firstText(p.BackdropURL, backdrop)
		if previousBackdrop == previousPoster {
			previousBackdrop = ""
		}
	}
	if item.Kind == "video" && (entry.Live || previousBackdrop == "" || strings.HasPrefix(previousBackdrop, "frame:")) {
		backdrop = firstText(backdrop, item.PosterKey)
	}
	item.BackdropKey = firstText(backdrop, previousBackdrop)
}
