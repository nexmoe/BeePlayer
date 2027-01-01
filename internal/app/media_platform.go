package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaPlatform struct {
	comparisons        sourceComparisons
	catalog            catalogState
	workSyncPending    atomic.Bool
	activatingScrapers atomic.Bool
	once               sync.Once
	mu                 sync.Mutex
	err                error
	closed             bool
	ctx                context.Context
	cancel             context.CancelFunc
	work               sync.WaitGroup
	sources            vfs.Registry
	scrapers           library.ScraperRegistry
	tmdbMu             sync.Mutex
	omdbMu             sync.Mutex
	builtinMu          sync.Mutex
	sourceMu           sync.Mutex
	syncDeviceMu       sync.Mutex
	localDeviceOnce    sync.Once
	localDeviceName    string
	localPlayingSig    string
	liveSources        map[string]library.Source
	activity           chan struct{}
	sourceErrors       map[string]error
	scans              map[string]*sourceScan
	deletingSources    map[string]bool
	scanProgress       map[string]library.ScanProgress
	scanTimes          map[string]time.Time
	globalScrape       *library.ScanProgress
	globalScrapeRun    *pendingScrapeRun
	settingsOff        []func()
	streamPosterSlot   chan struct{}

	extOnce       sync.Once
	extManager    *extman.Manager
	extErr        error
	changes       mediaChanges
	welcomeIndex  welcomeIndexCache
	downloadRates downloadRateTracker
	pluginMu      sync.RWMutex
	danmaku       map[string]plugin.DanmakuProvider
	details       map[string]plugin.DetailSection
}

type pendingScrapeRun struct {
	done chan struct{}
	err  error
}

func (a *Application) defaultDownloadDir() string {
	if platform.IsMobile() {
		if runtime.GOOS == "ios" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				docs := filepath.Join(home, "Documents", "Downloads")
				if os.MkdirAll(docs, 0755) == nil {
					return docs
				}
			}
		}
		return filepath.Join(a.dataDir, "Downloads")
	}
	if downloads, err := mygo.App.Path(mygo.PathDownloads); err == nil && downloads != "" {
		return filepath.Join(downloads, "BeePlayer")
	}
	return filepath.Join(a.dataDir, "Downloads")
}

func (a *Application) ensureMediaPlatform() error {
	m := &a.media
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || a.closing.Load() {
		return fs.ErrClosed
	}
	m.once.Do(func() { m.err = a.openMediaPlatform() })
	return m.err
}

func (a *Application) openMediaPlatform() (err error) {
	m := &a.media
	ctx, cancel := context.WithCancel(context.Background())
	db, err := library.Open(ctx, filepath.Join(a.dataDir, "library.sqlite"), library.Options{HistoryPath: filepath.Join(a.dataDir, "history.json")})
	if err != nil {
		cancel()
		return err
	}
	defer func() {
		if err != nil {
			cancel()
			_ = db.Close()
		}
	}()
	device, err := a.syncDeviceID()
	if err != nil {
		return err
	}
	youtube, err := library.NewYouTubeScraper(library.WebVideoScraperOptions{})
	if err != nil {
		return err
	}
	bilibili, err := library.NewBilibiliScraper(library.WebVideoScraperOptions{})
	if err != nil {
		return err
	}
	for _, scraper := range []library.ScraperProvider{youtube, bilibili} {
		if err := m.scrapers.RegisterProvider(scraper); err != nil {
			return err
		}
	}
	// Bound simultaneous FFmpeg decodes for visible library thumbnails.
	artworkSlot := make(chan struct{}, max(2, min(4, runtime.NumCPU()/2)))
	m.streamPosterSlot = make(chan struct{}, 2)
	loadArtwork := func(ctx context.Context, sourceID, name string, embedded bool) ([]byte, error) {
		p, err := a.sourceProvider(ctx, sourceID)
		if err != nil {
			return nil, err
		}
		if a.FFmpeg == nil {
			return nil, fs.ErrInvalid
		}
		if local, ok := p.(*vfs.Local); ok {
			select {
			case artworkSlot <- struct{}{}:
				defer func() { <-artworkSlot }()
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			path, err := local.PlaybackPath(ctx, name)
			if err != nil {
				return nil, err
			}
			if embedded {
				data, _, err := a.FFmpeg.ReadArtwork(ctx, path)
				return data, err
			}
			return a.FFmpeg.ExtractPosterJPEG(ctx, path, 1600, 2)
		}
		if embedded {
			return nil, fs.ErrInvalid
		}
		select {
		case artworkSlot <- struct{}{}:
			defer func() { <-artworkSlot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		extractCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		streamURL, release, err := a.openPosterStreamURL(extractCtx, p, nil, name)
		if err != nil {
			return nil, err
		}
		defer release()
		return a.FFmpeg.ExtractStreamPosterJPEG(extractCtx, streamURL, 1280, 5)
	}
	artwork, err := library.OpenArtworkCache(library.ArtworkOptions{
		Directory: filepath.Join(a.dataDir, "artwork"), Sources: &m.sources,
		PluginLoader: a.loadPluginArtwork,
		EmbeddedLoader: func(ctx context.Context, sourceID, name string) ([]byte, error) {
			return loadArtwork(ctx, sourceID, name, true)
		},
		FrameLoader: func(ctx context.Context, sourceID, name string) ([]byte, error) {
			return loadArtwork(ctx, sourceID, name, false)
		},
	})
	if err != nil {
		return err
	}
	dir := a.Config.String(config.KeyDownloadDir)
	if dir == "" {
		dir = a.defaultDownloadDir()
	}
	downloads, err := download.NewManager(ctx, db, &m.sources, download.Options{
		OnFinished: m.changes.notify, OnProgress: m.changes.notifyProgress,
		Root: dir, MaxConcurrent: a.Config.Int(config.KeyDownloadConcurrency),
		GlobalBytesPerSecond: a.downloadRate(),
		PlaybackActive:       a.playbackActive() && a.Config.Bool(config.KeyDownloadPauseDuringPlayback),
	})
	if err != nil {
		return err
	}

	m.ctx, m.cancel = ctx, cancel
	m.sourceMu.Lock()
	m.sourceErrors = make(map[string]error)
	m.liveSources = make(map[string]library.Source)
	m.scans = make(map[string]*sourceScan)
	m.deletingSources = make(map[string]bool)
	m.scanProgress = make(map[string]library.ScanProgress)
	m.scanTimes = make(map[string]time.Time)
	m.sourceMu.Unlock()
	a.VFSRegistry, a.LibraryDB, a.Downloads = &m.sources, db, downloads
	a.Library = library.NewService(db, a.VFSRegistry, &m.scrapers, artwork, library.ScrapeQueueOptions{
		LanguageFunc: a.scrapeLanguage,
		PriorityFunc: a.scraperPriority,
	})
	a.Library.Scanner.Probe = a.probeLibraryMedia
	a.DownloadResolver = &download.Resolver{DB: db}
	a.SyncV2, err = newSyncV2Manager(a, device, a.syncFactory)
	if err != nil {
		return err
	}
	for _, key := range []config.Key{config.KeyTmdbMirrorURL, config.KeyTmdbImageMirrorURL, config.KeyAppLanguage} {
		m.settingsOff = append(m.settingsOff, a.Config.Subscribe(key, func(config.Key, any) {
			if mygo.App.IsReady() {
				go a.configureTMDB()
			} else {
				a.configureTMDB()
			}
		}))
	}
	m.settingsOff = append(m.settingsOff, mygo.App.OnLocaleChanged(func(string) {
		if mygo.App.IsReady() {
			go a.configureTMDB()
		} else {
			a.configureTMDB()
		}
	}))
	if mygo.App.IsReady() {
		go a.configureTMDB()
		go a.configureOMDb()
	} else {
		a.configureTMDB()
		a.configureOMDb()
	}
	m.settingsOff = append(m.settingsOff, a.Config.Subscribe(config.KeyOmdbMirrorURL, func(config.Key, any) {
		if mygo.App.IsReady() {
			go a.configureOMDb()
		} else {
			a.configureOMDb()
		}
	}))
	for _, key := range []config.Key{
		config.KeyScraperDoubanEnabled, config.KeyDoubanMirrorURL,
		config.KeyScraperBangumiEnabled, config.KeyScraperTVmazeEnabled, config.KeyScraperITunesEnabled,
		config.KeyBangumiMirrorURL, config.KeyScraperPriority,
	} {
		m.settingsOff = append(m.settingsOff, a.Config.Subscribe(key, func(changed config.Key, _ any) {
			// The queue reads priority directly from the current preferences.
			if changed != config.KeyScraperPriority {
				a.configureBuiltinScrapers(changed)
			}
			m.changes.notify()
		}))
	}
	a.configureBuiltinScrapers()
	for _, key := range []config.Key{config.KeyDownloadConcurrency, config.KeyDownloadSpeedLimitKB, config.KeyDownloadPauseDuringPlayback} {
		m.settingsOff = append(m.settingsOff, a.Config.Subscribe(key, func(config.Key, any) {
			downloads.SetLimits(a.Config.Int(config.KeyDownloadConcurrency), a.downloadRate())
			a.signalMediaActivity()
		}))
	}
	m.settingsOff = append(m.settingsOff, m.changes.subscribe(func() {
		// Worker notifications must never write MyGo signals off the UI
		// thread. An unopened settings page refreshes when selected.
		if mygo.App.IsReady() {
			mygo.App.WhenReady(func() {
				if !a.closing.Load() && a.SettingsWindow != nil && (a.SettingsWindow.IsMounted() || a.SettingsWindow.Window() != nil) {
					a.SettingsWindow.RefreshMediaViews()
				}
			})
		}
	}))
	m.changes.setOnChange(func(urgent bool) {
		if m.welcomeIndex.useAsync(a) {
			m.welcomeIndex.scheduleRebuild(a, urgent)
		}
	})
	if m.welcomeIndex.useAsync(a) {
		m.welcomeIndex.scheduleRebuild(a, true)
	}
	if a.SyncV2.online() {
		m.work.Go(a.SyncV2.requestSync)
	}
	m.work.Go(a.runMediaPlatform)
	return nil
}

func (a *Application) effectiveLocale() string {
	if a.Config != nil {
		if choice := i18n.NormalizeChoice(a.Config.String(config.KeyAppLanguage)); choice != i18n.LangSystem {
			return choice
		}
	}
	return i18n.Match(i18n.Locale())
}

func (a *Application) scrapeLanguage() string {
	return library.TMDBLanguage(a.effectiveLocale())
}

func (a *Application) scraperPriority() []string {
	return strings.Split(a.Config.String(config.KeyScraperPriority), ",")
}

func (a *Application) configureBuiltinScrapers(changed ...config.Key) {
	m := &a.media
	m.builtinMu.Lock()
	defer m.builtinMu.Unlock()
	for _, builtin := range []struct {
		id          string
		enabled     config.Key
		mirror      config.Key
		newProvider func() (library.ScraperProvider, error)
	}{
		{library.DoubanID, config.KeyScraperDoubanEnabled, config.KeyDoubanMirrorURL, func() (library.ScraperProvider, error) {
			return library.NewDouban(library.DoubanOptions{BaseURL: a.Config.String(config.KeyDoubanMirrorURL)})
		}},
		{library.BangumiID, config.KeyScraperBangumiEnabled, config.KeyBangumiMirrorURL, func() (library.ScraperProvider, error) {
			return library.NewBangumi(library.BangumiOptions{BaseURL: a.Config.String(config.KeyBangumiMirrorURL)})
		}},
		{library.TVmazeID, config.KeyScraperTVmazeEnabled, "", func() (library.ScraperProvider, error) {
			return library.NewTVmaze(library.TVmazeOptions{})
		}},
		{library.ITunesID, config.KeyScraperITunesEnabled, "", func() (library.ScraperProvider, error) {
			return library.NewITunes(library.ITunesOptions{})
		}},
	} {
		if len(changed) > 0 && !slices.Contains(changed, builtin.enabled) && !slices.Contains(changed, builtin.mirror) {
			continue
		}
		if !a.Config.Bool(builtin.enabled) {
			_ = m.scrapers.UnregisterProvider(builtin.id)
			continue
		}
		provider, err := builtin.newProvider()
		if err != nil {
			mediaWarning("configure "+builtin.id, err)
			continue
		}
		mediaWarning("register "+builtin.id, m.scrapers.ReplaceProvider(provider))
	}
}

func (a *Application) configureTMDB() bool {
	if a.closing.Load() {
		return false
	}
	m := &a.media
	m.tmdbMu.Lock()
	defer m.tmdbMu.Unlock()
	if a.closing.Load() {
		return false
	}
	key, err := a.Secrets.Get(config.TMDBAPIKeySecret)
	if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		mediaWarning("read TMDB credential", err)
		return false
	}
	if strings.TrimSpace(string(key)) == "" {
		m.scrapers.UnregisterProvider(library.TMDBID)
		return false
	}
	provider, err := library.NewTMDB(library.TMDBOptions{
		APIKey:       string(key),
		BaseURL:      a.Config.String(config.KeyTmdbMirrorURL),
		ImageBaseURL: a.Config.String(config.KeyTmdbImageMirrorURL),
		Language:     a.scrapeLanguage(),
	})
	if err != nil {
		mediaWarning("configure TMDB", err)
		return false
	}
	err = m.scrapers.ReplaceProvider(provider)
	mediaWarning("register TMDB", err)
	return err == nil
}

// reloadTMDB also handles credential changes saved directly by Settings.
func (a *Application) reloadTMDB() {
	a.syncChanged(syncv2.DomainSecrets)
	if a.configureTMDB() {
		a.mediaBackground(func(ctx context.Context) {
			mediaWarning("scrape pending media", a.scrapePendingAll(ctx, true))
		})
	}
	a.media.changes.notify()
}

func (a *Application) SetTMDBAPIKey(key string) error {
	if err := a.ensureMediaPlatform(); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	var err error
	if key == "" {
		err = a.Secrets.Delete(config.TMDBAPIKeySecret)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			err = nil
		}
	} else {
		err = a.Secrets.Set(config.TMDBAPIKeySecret, []byte(key))
	}
	if err == nil {
		a.reloadTMDB()
	}
	return err
}

func (a *Application) TestTMDBKey(ctx context.Context, rawKey, mirrorURL string) (library.TMDBTestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := strings.TrimSpace(rawKey)
	if key == "" && a.Secrets != nil {
		stored, err := a.Secrets.Get(config.TMDBAPIKeySecret)
		if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return library.TMDBTestResult{}, err
		}
		key = strings.TrimSpace(string(stored))
	}
	if key == "" {
		return library.TMDBTestResult{}, errors.New("TMDB API key required")
	}
	mirror := strings.TrimSpace(mirrorURL)
	if mirror == "" && a.Config != nil {
		mirror = strings.TrimSpace(a.Config.String(config.KeyTmdbMirrorURL))
	}
	testCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		testCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	provider, err := library.NewTMDB(library.TMDBOptions{
		APIKey:   key,
		BaseURL:  mirror,
		Language: a.scrapeLanguage(),
	})
	if err != nil {
		return library.TMDBTestResult{}, err
	}
	return provider.TestConnection(testCtx)
}

func (a *Application) configureOMDb() bool {
	if a.closing.Load() {
		return false
	}
	m := &a.media
	m.omdbMu.Lock()
	defer m.omdbMu.Unlock()
	if a.closing.Load() {
		return false
	}
	key, err := a.Secrets.Get(config.OMDBAPIKeySecret)
	if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		mediaWarning("read OMDb credential", err)
		return false
	}
	if strings.TrimSpace(string(key)) == "" {
		_ = m.scrapers.UnregisterProvider(library.OMDbID)
		return false
	}
	provider, err := library.NewOMDb(library.OMDbOptions{
		APIKey:  string(key),
		BaseURL: a.Config.String(config.KeyOmdbMirrorURL),
	})
	if err != nil {
		mediaWarning("configure OMDb", err)
		return false
	}
	err = m.scrapers.ReplaceProvider(provider)
	mediaWarning("register OMDb", err)
	return err == nil
}

func (a *Application) reloadOMDb() {
	a.syncChanged(syncv2.DomainSecrets)
	if a.configureOMDb() {
		a.mediaBackground(func(ctx context.Context) {
			mediaWarning("scrape pending media", a.scrapePendingAll(ctx, true))
		})
	}
	a.media.changes.notify()
}

func (a *Application) SetOMDbAPIKey(key string) error {
	if err := a.ensureMediaPlatform(); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	var err error
	if key == "" {
		err = a.Secrets.Delete(config.OMDBAPIKeySecret)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			err = nil
		}
	} else {
		err = a.Secrets.Set(config.OMDBAPIKeySecret, []byte(key))
	}
	if err == nil {
		a.reloadOMDb()
	}
	return err
}

func (a *Application) TestOMDbKey(ctx context.Context, rawKey, mirrorURL string) (library.OMDbTestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := strings.TrimSpace(rawKey)
	if key == "" && a.Secrets != nil {
		stored, err := a.Secrets.Get(config.OMDBAPIKeySecret)
		if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return library.OMDbTestResult{}, err
		}
		key = strings.TrimSpace(string(stored))
	}
	if key == "" {
		return library.OMDbTestResult{}, errors.New("OMDb API key required")
	}
	mirror := strings.TrimSpace(mirrorURL)
	if mirror == "" && a.Config != nil {
		mirror = strings.TrimSpace(a.Config.String(config.KeyOmdbMirrorURL))
	}
	testCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		testCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	provider, err := library.NewOMDb(library.OMDbOptions{
		APIKey:  key,
		BaseURL: mirror,
	})
	if err != nil {
		return library.OMDbTestResult{}, err
	}
	return provider.TestConnection(testCtx)
}

func (a *Application) HasScrapers() bool {
	return len(a.ActiveScraperNames()) > 0
}

func (a *Application) HasTMDB() bool {
	if a.ensureMediaPlatform() != nil {
		return false
	}
	_, ok := a.media.scrapers.Get(library.TMDBID)
	return ok
}

func (a *Application) ActiveScraperNames() []string {
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onScraperNeeded")
	}
	return a.registeredScraperNames()
}

func (a *Application) registeredScraperNames() []string {
	if a.ensureMediaPlatform() != nil {
		return nil
	}
	var names []string
	for _, scraper := range a.Library.ScrapeQueue.OrderedProviders() {
		kinds := scraper.Kinds()
		if slices.Contains(kinds, "movie") || slices.Contains(kinds, "series") {
			names = append(names, scraper.Name())
		}
	}
	return names
}

func (a *Application) activateScrapersInBackground() {
	const event = "onScraperNeeded"
	busy := &a.media.activatingScrapers
	if a.Plugins == nil || !a.Plugins.HasPendingActivation(event) || !busy.CompareAndSwap(false, true) {
		return
	}
	ctx, done, err := a.startMediaWork()
	if err != nil {
		busy.Store(false)
		return
	}
	go func() {
		defer done()
		defer busy.Store(false)
		if ctx.Err() == nil {
			_ = a.Plugins.TriggerActivation(event)
		}
		if ctx.Err() == nil {
			a.media.changes.notifyUI()
		}
	}()
}

// A season and several providers may finish together. Publish the work
// immediately to open windows and coalesce the expensive sync projection.
func (a *Application) workChanged() {
	a.media.changes.notify()
	if a.SyncV2 == nil || !a.media.workSyncPending.CompareAndSwap(false, true) {
		return
	}
	a.mediaBackground(func(ctx context.Context) {
		defer a.media.workSyncPending.Store(false)
		select {
		case <-ctx.Done():
			return
		case <-time.After(350 * time.Millisecond):
		}
		a.syncChanged(syncv2.DomainLibrary)
	})
}

// Explicit catalog links and unambiguous provider IDs may share a user
// correction. A title/year match is sufficient for display, never for editing
// another library record.
func (b welcomeLibrary) rematchTarget(id string) string {
	if !strings.HasPrefix(id, "catalog:") {
		return id
	}
	idx := b.indexPtr()
	if linked := idx.personal.Indexed[id]; linked != "" && idx.itemByID[linked] != nil {
		return linked
	}
	if v, ok := b.catalogView(id); ok && !v.record.Card.Live {
		target := catalogDetailIdentity(v)
		matches := idx.matchingDetailItems(target, id, "")
		if len(matches) == 1 {
			if _, shared := target.match(itemDetailIdentity(matches[0].row)); shared {
				return matches[0].row.ID
			}
		}
	}
	return id
}

func (a *Application) SearchRematchCandidates(ctx context.Context, itemID, query string) ([]library.RematchCandidate, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onScraperNeeded")
	}
	b := welcomeLibrary{welcomeBridge{app: a}}
	itemID = b.rematchTarget(itemID)
	if strings.HasPrefix(itemID, "catalog:") {
		return b.searchCatalogRematch(ctx, itemID, query)
	}
	return a.Library.SearchMetadata(ctx, itemID, query)
}

func (a *Application) ApplyRematch(ctx context.Context, itemID, providerID, externalID string, lock bool) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	defer a.media.changes.notify()
	b := welcomeLibrary{welcomeBridge{app: a}}
	itemID = b.rematchTarget(itemID)
	if strings.HasPrefix(itemID, "catalog:") {
		return b.applyCatalogRematch(ctx, itemID, providerID, externalID, lock)
	}
	a.SyncV2.BeginLibraryScan()
	var edited []string
	defer func() { a.SyncV2.endScans(edited) }()
	if err := a.Library.Rematch(ctx, itemID, providerID, externalID, lock); err != nil {
		return err
	}
	a.cancelDetailScrapes(itemID)
	edited, err = a.rematchedSources(ctx, itemID)
	mediaWarning("locate rematched sources", err)
	return nil
}

// A manual match can affect multiple versions of a movie, or a series whose
// episodes live on different shares. Only publish indexes for those shares.
func (a *Application) rematchedSources(ctx context.Context, itemID string) ([]string, error) {
	files, err := a.LibraryDB.ListAllMediaFiles(ctx)
	if err != nil {
		return nil, err
	}
	series, err := a.LibraryDB.ListSeriesMediaFiles(ctx, itemID)
	if err != nil {
		return nil, err
	}
	sources, err := a.LibraryDB.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	affected := make(map[string]bool)
	for _, f := range files {
		if !f.IsLocalCopy && f.ItemID == itemID {
			affected[f.SourceID] = true
		}
	}
	for _, f := range series {
		if !f.IsLocalCopy {
			affected[f.SourceID] = true
		}
	}
	var ids []string
	for _, source := range sources {
		if affected[source.ID] && library.IsIndexSyncableSourceKind(source.Kind) {
			ids = append(ids, source.ID)
		}
	}
	return ids, nil
}

func (a *Application) ScrapePendingAll(ctx context.Context) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	return a.scrapePendingAll(ctx, false)
}

func (a *Application) scrapePendingAll(ctx context.Context, afterCredentialChange bool) (err error) {
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onScraperNeeded")
	}
	m := &a.media
	m.sourceMu.Lock()
	for m.globalScrapeRun != nil {
		active := m.globalScrapeRun
		m.sourceMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-active.done:
			if !afterCredentialChange {
				return active.err
			}
			// The previous run may have already attempted items with the old credential.
		}
		m.sourceMu.Lock()
	}
	run := &pendingScrapeRun{done: make(chan struct{})}
	m.globalScrapeRun = run
	m.sourceMu.Unlock()
	a.SyncV2.BeginLibraryScan()
	var scraped bool
	defer func() {
		if !scraped {
			a.SyncV2.EndLibraryScan("")
			return
		}
		var ids []string
		if rows, e := a.LibraryDB.ListSources(ctx); e == nil {
			for _, row := range rows {
				if library.IsIndexSyncableSourceKind(row.Kind) {
					ids = append(ids, row.ID)
				}
			}
		}
		a.SyncV2.endScans(ids)
	}()
	defer func() {
		m.sourceMu.Lock()
		run.err = err
		m.globalScrapeRun, m.globalScrape = nil, nil
		close(run.done)
		m.sourceMu.Unlock()
		m.changes.notify()
	}()
	var lastNotify time.Time
	return a.Library.ScrapePending(ctx, "", func(progress library.ScanProgress) {
		m.sourceMu.Lock()
		m.globalScrape = &progress
		scraped = scraped || progress.ScrapeDone > 0
		m.sourceMu.Unlock()
		now := time.Now()
		if progress.ScrapeDone == progress.ScrapeTotal {
			lastNotify = now
			m.changes.notify()
		} else if now.Sub(lastNotify) >= mediaProgressNotifyInterval {
			lastNotify = now
			m.changes.notifyProgress()
		}
	})
}

func (a *Application) GlobalScrapeProgress() (library.ScanProgress, bool) {
	m := &a.media
	m.sourceMu.Lock()
	defer m.sourceMu.Unlock()
	if m.globalScrape == nil {
		return library.ScanProgress{}, false
	}
	return *m.globalScrape, true
}

func (a *Application) runMediaPlatform() {
	m := &a.media
	a.refreshPlaybackActivity()
	a.mediaBackground(func(ctx context.Context) { a.restoreSources(ctx, a.automaticScanAllowed()) })
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.activity:
			a.refreshPlaybackActivity()
		case <-ticker.C:
			a.refreshPlaybackActivity()
		}
	}
}

func (a *Application) downloadRate() int64 {
	return min(int64(1<<53), int64(max(0, a.Config.Int(config.KeyDownloadSpeedLimitKB)))) * 1024
}

func (a *Application) signalMediaActivity() {
	select {
	case a.media.activity <- struct{}{}:
	default:
	}
}

func (a *Application) playbackActive() bool {
	for _, core := range a.Players.All() {
		switch core.Info.State() {
		case model.StateLoading, model.StatePlaying:
			return true
		}
	}
	return false
}

func (a *Application) localDeviceIdentity() (deviceID, deviceName, platformName string) {
	a.media.mu.Lock()
	syncMgr := a.SyncV2
	a.media.mu.Unlock()
	if syncMgr != nil {
		dev := syncMgr.LocalDevice()
		name := strings.TrimSpace(dev.Name)
		if name == "" {
			name = formatSyncPlatformName(dev.Platform)
		}
		return dev.DeviceID, name, dev.Platform
	}
	a.media.localDeviceOnce.Do(func() {
		a.media.localDeviceName = friendlyDeviceName()
	})
	name := strings.TrimSpace(a.media.localDeviceName)
	if name == "" {
		name = formatSyncPlatformName(runtime.GOOS)
	}
	return "local", name, runtime.GOOS
}

func (a *Application) collectLocalPlayingSessions() []welcome.ActivePlaybackSession {
	if a.Players == nil {
		return nil
	}
	cores := a.Players.All()
	if len(cores) == 0 {
		return nil
	}
	activeCore := a.Players.Active()
	if activeCore != nil && len(cores) > 1 {
		for i, c := range cores {
			if c == activeCore && i > 0 {
				cores[0], cores[i] = cores[i], cores[0]
				break
			}
		}
	}
	deviceID, deviceName, plat := a.localDeviceIdentity()
	now := time.Now()
	var out []welcome.ActivePlaybackSession
	for _, core := range cores {
		if core == nil {
			continue
		}
		s := core.Info.Snapshot()
		if s.State != model.StatePlaying && s.State != model.StatePaused {
			continue
		}
		if s.MediaKey == "" && s.CurrentURL == "" {
			continue
		}
		sess := welcome.ActivePlaybackSession{
			MediaKey:        s.MediaKey,
			MediaID:         s.SeriesID,
			EpisodeID:       s.EpisodeID,
			URL:             s.CurrentURL,
			Title:           firstNonempty(s.Title, s.MediaTitle),
			Position:        mediaDuration(s.Position),
			Duration:        mediaDuration(s.Duration),
			DeviceID:        deviceID,
			DeviceName:      deviceName,
			Platform:        plat,
			IsCurrentDevice: true,
			UpdatedAt:       now,
		}
		if lp, ok := localFilePathForURL(s.CurrentURL); ok {
			sess.LocalPath = lp
		} else if s.MediaKey != "" && filepath.IsAbs(s.MediaKey) {
			sess.LocalPath = s.MediaKey
		}
		out = append(out, sess)
	}
	return out
}

func localPlayingSignature(sessions []welcome.ActivePlaybackSession) string {
	if len(sessions) == 0 {
		return ""
	}
	var b strings.Builder
	for i, s := range sessions {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s.MediaKey)
		b.WriteByte('\x00')
		b.WriteString(s.MediaID)
		b.WriteByte('\x00')
		b.WriteString(s.EpisodeID)
		b.WriteByte('\x00')
		b.WriteString(s.URL)
	}
	return b.String()
}

func (a *Application) syncLocalNowPlaying(ctx context.Context, sessions []welcome.ActivePlaybackSession) {
	a.media.mu.Lock()
	syncMgr := a.SyncV2
	db := a.LibraryDB
	a.media.mu.Unlock()
	if syncMgr == nil || !a.Config.Bool(config.KeySyncV2DomainPlayback) {
		return
	}
	var payload *syncv2.NowPlayingPayload
	for _, s := range sessions {
		key := strings.TrimSpace(s.MediaKey)
		if key == "" || strings.ContainsAny(key, "/\\\x00") {
			continue
		}
		mediaID, episodeID := s.MediaID, s.EpisodeID
		if db != nil && (mediaID == "" || episodeID == "") {
			if file, err := db.GetMediaFile(ctx, key); err == nil {
				if episodeID == "" {
					episodeID = file.EpisodeID
				}
				if mediaID == "" {
					mediaID = file.ItemID
				}
				if mediaID == "" && episodeID != "" {
					if ep, err := db.GetEpisode(ctx, episodeID); err == nil {
						mediaID = ep.SeriesID
					}
				}
			}
		}
		payload = &syncv2.NowPlayingPayload{
			MediaKey:    key,
			MediaID:     mediaID,
			EpisodeID:   episodeID,
			Title:       s.Title,
			PositionSec: s.Position.Seconds(),
			DurationSec: s.Duration.Seconds(),
			UpdatedAt:   s.UpdatedAt.UnixMilli(),
		}
		break
	}
	mediaWarning("sync now playing", syncMgr.UpdateNowPlaying(ctx, payload))
}

func (a *Application) refreshPlaybackActivity() {
	playing := a.playbackActive()
	a.Downloads.SetPlaybackActive(playing && a.Config.Bool(config.KeyDownloadPauseDuringPlayback))

	sessions := a.collectLocalPlayingSessions()
	sig := localPlayingSignature(sessions)
	a.media.mu.Lock()
	changed := sig != a.media.localPlayingSig
	if changed {
		a.media.localPlayingSig = sig
	}
	syncMgr := a.SyncV2
	ctx := a.media.ctx
	a.media.mu.Unlock()
	if changed {
		a.media.changes.notifyUI()
	}
	if syncMgr != nil && (changed || (len(sessions) == 0 && syncMgr.hasStaleSelfPlaying())) {
		if ctx == nil {
			ctx = context.Background()
		}
		syncCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		a.syncLocalNowPlaying(syncCtx, sessions)
		cancel()
	}
}

func (a *Application) startMediaWork() (context.Context, func(), error) {
	if err := a.ensureMediaPlatform(); err != nil {
		return nil, nil, err
	}
	m := &a.media
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, nil, fs.ErrClosed
	}
	m.work.Add(1)
	return m.ctx, m.work.Done, nil
}

func (a *Application) mediaContext(ctx context.Context) (context.Context, func(), error) {
	life, done, err := a.startMediaWork()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(life, cancel)
	return ctx, func() {
		stop()
		cancel()
		done()
	}, nil
}

func (a *Application) mediaBackground(fn func(context.Context)) {
	ctx, done, err := a.startMediaWork()
	if err != nil {
		return
	}
	go func() {
		defer done()
		fn(ctx)
	}()
}

func (a *Application) gateway() (*vfs.Gateway, error) {
	m := &a.media
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fs.ErrClosed
	}
	if a.VFSGateway == nil {
		var err error
		a.VFSGateway, err = vfs.NewGateway(vfs.GatewayOptions{CacheBytes: 64 << 20})
		if err != nil {
			return nil, err
		}
	}
	return a.VFSGateway, nil
}

func (a *Application) SyncCloud(ctx context.Context) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	return a.SyncV2.SyncNow(ctx)
}

func (a *Application) automaticScanAllowed() bool {
	return !a.Config.Bool(config.KeySyncV2DesktopScanOnly) || platform.DeviceForm(0, 0) == platform.FormDesktop
}

func (a *Application) syncDeviceID() (string, error) {
	a.media.syncDeviceMu.Lock()
	defer a.media.syncDeviceMu.Unlock()
	name := filepath.Join(a.dataDir, "sync-device")
	data, err := os.ReadFile(name)
	if err == nil {
		id := strings.TrimSpace(string(data))
		if _, err := hex.DecodeString(id); len(id) != 32 || err != nil {
			return "", errors.New("invalid cloud sync device ID")
		}
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id := mediaID()
	file, err := os.CreateTemp(a.dataDir, ".sync-device-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(id)
	err = errors.Join(err, file.Close())
	if err != nil {
		return "", err
	}
	return id, os.Rename(file.Name(), name)
}

func mediaID() string {
	var data [16]byte
	rand.Read(data[:])
	return hex.EncodeToString(data[:])
}

func (a *Application) closeMediaPlatform() error {
	m := &a.media
	m.mu.Lock()
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	m.catalog.clear()
	m.work.Wait()
	if a.SyncV2 != nil {
		a.SyncV2.close()
	}
	for _, off := range m.settingsOff {
		off()
	}
	var err error
	if a.Downloads != nil {
		err = errors.Join(err, a.Downloads.Close())
	}
	if a.VFSGateway != nil {
		err = errors.Join(err, a.VFSGateway.Close())
	}
	err = errors.Join(err, m.sources.Close())
	if a.LibraryDB != nil {
		err = errors.Join(err, a.LibraryDB.Close())
	}
	return err
}

func mediaWarning(action string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Default().Logf(logger.General, logger.LevelWarning, "%s: %v", action, err)
	}
}
