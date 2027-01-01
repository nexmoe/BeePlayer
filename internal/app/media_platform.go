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
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaPlatform struct {
	catalog         catalogState
	detailScrapes   sync.Map
	once            sync.Once
	mu              sync.Mutex
	err             error
	closed          bool
	ctx             context.Context
	cancel          context.CancelFunc
	work            sync.WaitGroup
	sources         vfs.Registry
	scrapers        library.ScraperRegistry
	tmdbMu          sync.Mutex
	omdbMu          sync.Mutex
	builtinMu       sync.Mutex
	sourceMu        sync.Mutex
	syncDeviceMu    sync.Mutex
	liveSources     map[string]library.Source
	activity        chan struct{}
	sourceErrors    map[string]error
	scans           map[string]*sourceScan
	scanProgress    map[string]library.ScanProgress
	scanTimes       map[string]time.Time
	globalScrape    *library.ScanProgress
	globalScrapeRun *pendingScrapeRun
	settingsOff     []func()
	extensionsMu    sync.Mutex
	extOnce         sync.Once
	extManager      *extman.Manager
	extErr          error
	playing         bool
	changes         mediaChanges
	welcomeIndex    welcomeIndexCache
	downloadRates   downloadRateTracker
	pluginMu        sync.RWMutex
	danmaku         map[string]plugin.DanmakuProvider
	details         map[string]plugin.DetailSection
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
	loadArtwork := func(ctx context.Context, sourceID, name string, embedded bool) ([]byte, error) {
		p, err := a.sourceProvider(ctx, sourceID)
		if err != nil {
			return nil, err
		}
		local, ok := p.(*vfs.Local)
		if !ok || a.FFmpeg == nil {
			return nil, fs.ErrInvalid
		}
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
	manager, err := a.extensionManager()
	if err != nil {
		return err
	}
	dir := a.Config.String(config.KeyDownloadDir)
	if dir == "" {
		dir = a.defaultDownloadDir()
	}
	downloads, err := download.NewManager(ctx, db, &m.sources, download.Options{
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
	m.scanProgress = make(map[string]library.ScanProgress)
	m.scanTimes = make(map[string]time.Time)
	m.sourceMu.Unlock()
	a.VFSRegistry, a.LibraryDB, a.ExtMan, a.Downloads = &m.sources, db, manager, downloads
	a.Library = library.NewService(db, a.VFSRegistry, &m.scrapers, artwork, library.ScrapeQueueOptions{
		LanguageFunc: a.scrapeLanguage,
		PriorityFunc: a.scraperPriority,
	})
	a.Library.Scanner.Probe = a.probeLibraryMedia
	a.DownloadResolver = &download.Resolver{DB: db}
	a.CloudSync = syncpkg.NewService(db, a.VFSRegistry, device)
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
	m.work.Go(a.runMediaPlatform)
	return nil
}

func (a *Application) effectiveLocale() string {
	choice := strings.TrimSpace(a.Config.String(config.KeyAppLanguage))
	switch strings.ToLower(choice) {
	case "", "system", "auto":
		return i18n.Locale()
	default:
		return choice
	}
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

func (a *Application) SearchRematchCandidates(ctx context.Context, itemID, query string) ([]library.RematchCandidate, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onScraperNeeded")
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
	if err := a.Library.Rematch(ctx, itemID, providerID, externalID, lock); err != nil {
		return err
	}
	a.media.detailScrapes.Delete(itemID)
	return nil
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
	a.refreshExtensions()
	a.mediaBackground(func(ctx context.Context) { a.restoreSources(ctx, true) })
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var syncTime time.Time
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.activity:
			a.refreshPlaybackActivity()
		case <-ticker.C:
			a.refreshPlaybackActivity()
			if !a.media.playing {
				a.refreshExtensions()
			}
			if a.Config.Bool(config.KeyCloudSyncEnabled) && time.Since(syncTime) >= 5*time.Minute {
				syncTime = time.Now()
				a.mediaBackground(func(ctx context.Context) {
					mediaWarning("cloud sync", a.syncCloud(ctx))
				})
			}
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

func (a *Application) refreshPlaybackActivity() {
	playing := a.playbackActive()
	a.Downloads.SetPlaybackActive(playing && a.Config.Bool(config.KeyDownloadPauseDuringPlayback))
	a.media.extensionsMu.Lock()
	defer a.media.extensionsMu.Unlock()
	if playing != a.media.playing {
		a.media.playing = playing
		if err := a.ExtMan.SetPlaybackActive(playing); err != nil {
			mediaWarning("activate extension updates", err)
		}
		if !playing {
			a.refreshExtensionsLocked()
		}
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
	return a.syncCloud(ctx)
}

func (a *Application) syncCloud(ctx context.Context) error {
	if !a.Config.Bool(config.KeyCloudSyncEnabled) {
		return errors.New("cloud sync is disabled")
	}
	id := a.Config.String(config.KeyCloudSyncSourceID)
	if _, err := a.sourceProvider(ctx, id); err != nil {
		return err
	}
	if err := a.CloudSync.Sync(ctx, id, a.Config.String(config.KeyCloudSyncPath)); err != nil {
		return err
	}
	a.restoreSources(ctx, false)
	a.media.changes.notify()
	return nil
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
