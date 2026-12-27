package settings

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// LibraryPageState tracks live media library counts, manual scanning feedback,
// keychain-backed TMDB API credentials, active scraper plugins, and artwork cache status.
type LibraryPageState struct {
	w *SettingsWindow

	sourceCount    *ui.Signal[int]
	movieCount     *ui.Signal[int]
	seriesCount    *ui.Signal[int]
	scraperPlugins *ui.Signal[[]string]

	scanning   *ui.Signal[bool]
	scanStatus *ui.Signal[string]
	scanIsErr  *ui.Signal[bool]

	scraping     *ui.Signal[bool]
	scrapeStatus *ui.Signal[string]
	scrapeIsErr  *ui.Signal[bool]

	tmdbKey     *ui.Signal[string]
	tmdbLoaded  atomic.Bool
	tmdbTesting *ui.Signal[bool]
	tmdbStatus  *ui.Signal[string]
	tmdbIsErr   *ui.Signal[bool]

	omdbKey     *ui.Signal[string]
	omdbLoaded  atomic.Bool
	omdbTesting *ui.Signal[bool]
	omdbStatus  *ui.Signal[string]
	omdbIsErr   *ui.Signal[bool]

	cacheStatus *ui.Signal[string]
	cacheIsErr  *ui.Signal[bool]
}

func newLibraryPageState(w *SettingsWindow) *LibraryPageState {
	ls := &LibraryPageState{
		w:              w,
		sourceCount:    ui.NewSignal(0),
		movieCount:     ui.NewSignal(0),
		seriesCount:    ui.NewSignal(0),
		scraperPlugins: ui.NewSignalFunc([]string{}, nil),
		scanning:       ui.NewSignal(false),
		scanStatus:     ui.NewSignal(""),
		scanIsErr:      ui.NewSignal(false),
		scraping:       ui.NewSignal(false),
		scrapeStatus:   ui.NewSignal(""),
		scrapeIsErr:    ui.NewSignal(false),
		tmdbKey:        ui.NewSignal(""),
		tmdbTesting:    ui.NewSignal(false),
		tmdbStatus:     ui.NewSignal(""),
		tmdbIsErr:      ui.NewSignal(false),
		omdbKey:        ui.NewSignal(""),
		omdbTesting:    ui.NewSignal(false),
		omdbStatus:     ui.NewSignal(""),
		omdbIsErr:      ui.NewSignal(false),
		cacheStatus:    ui.NewSignal(""),
		cacheIsErr:     ui.NewSignal(false),
	}
	ls.RefreshStats()
	return ls
}

// EnsureTMDBKeyLoaded lazily reads the TMDB API key from SecretsStore so app
// startup never blocks on OS keychain prompts before the Library page is opened.
func (ls *LibraryPageState) EnsureTMDBKeyLoaded() {
	if ls == nil || ls.w == nil || ls.w.deps.Secrets == nil {
		return
	}
	if !ls.tmdbLoaded.CompareAndSwap(false, true) {
		return
	}
	secrets := ls.w.deps.Secrets
	apply := func(val string) {
		if ls.tmdbKey.Peek() == "" && val != "" {
			ls.tmdbKey.Set(val)
		}
	}
	if !mygo.App.IsReady() {
		if b, err := secrets.Get(config.TMDBAPIKeySecret); err == nil {
			apply(strings.TrimSpace(string(b)))
		}
		return
	}
	go func() {
		if b, err := secrets.Get(config.TMDBAPIKeySecret); err == nil {
			val := strings.TrimSpace(string(b))
			ls.w.postMain(func() { apply(val) })
		}
	}()
}

// EnsureOMDbKeyLoaded lazily reads the OMDb API key from SecretsStore.
func (ls *LibraryPageState) EnsureOMDbKeyLoaded() {
	if ls == nil || ls.w == nil || ls.w.deps.Secrets == nil {
		return
	}
	if !ls.omdbLoaded.CompareAndSwap(false, true) {
		return
	}
	secrets := ls.w.deps.Secrets
	apply := func(val string) {
		if ls.omdbKey.Peek() == "" && val != "" {
			ls.omdbKey.Set(val)
		}
	}
	if !mygo.App.IsReady() {
		if b, err := secrets.Get(config.OMDBAPIKeySecret); err == nil {
			apply(strings.TrimSpace(string(b)))
		}
		return
	}
	go func() {
		if b, err := secrets.Get(config.OMDBAPIKeySecret); err == nil {
			val := strings.TrimSpace(string(b))
			ls.w.postMain(func() { apply(val) })
		}
	}()
}

// RefreshStats updates live source, movie, TV show, and active JS scraper plugin counts.
func (ls *LibraryPageState) RefreshStats() {
	sources := 0
	movies := 0
	series := 0

	seenSourceIDs := make(map[string]struct{})
	if ls.w.deps.Library != nil && ls.w.deps.Library.DB != nil {
		ctx := context.Background()
		if rows, err := ls.w.deps.Library.DB.ListSources(ctx); err == nil {
			for _, r := range rows {
				if r.ID == "" || r.ID == "beeplayer.offline" || r.Kind == string(vfs.SourcePlugin) {
					continue
				}
				seenSourceIDs[r.ID] = struct{}{}
			}
		}
		if items, err := ls.w.deps.Library.DB.ListMediaItems(ctx); err == nil {
			for _, it := range items {
				switch it.Kind {
				case "movie":
					movies++
				case "series":
					series++
				}
			}
		}
	}
	if ls.w.deps.VFSRegistry != nil {
		for _, p := range ls.w.deps.VFSRegistry.List() {
			if p.Kind() == vfs.SourcePlugin && p.ID() != "" {
				seenSourceIDs[p.ID()] = struct{}{}
			}
		}
	}
	sources = len(seenSourceIDs)

	var scrapers []string
	if ls.w.deps.Plugins != nil {
		for _, p := range ls.w.deps.Plugins.Plugins() {
			if p == nil || !p.Enabled {
				continue
			}
			if slices.Contains(p.Manifest.Permissions, plugin.PermissionBeePlayerScraper) {
				name := strings.TrimSpace(p.Manifest.Name)
				if name == "" {
					name = p.Manifest.Identifier
				}
				scrapers = append(scrapers, name)
			}
		}
		slices.SortFunc(scrapers, func(a, b string) int {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		})
	}

	ls.sourceCount.Set(sources)
	ls.movieCount.Set(movies)
	ls.seriesCount.Set(series)
	ls.scraperPlugins.Set(scrapers)
}

// ScanAllNow runs an incremental library scan across all enabled sources and updates inline status feedback.
func (ls *LibraryPageState) ScanAllNow(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	var err error
	switch {
	case ls.w.deps.OnScanLibraryNow != nil:
		err = ls.w.deps.OnScanLibraryNow(ctx)
	case ls.w.deps.Library != nil && ls.w.deps.Library.DB != nil:
		rows, listErr := ls.w.deps.Library.DB.ListSources(ctx)
		if listErr != nil {
			err = listErr
			break
		}
		scanned := 0
		seen := make(map[string]bool)
		for _, src := range rows {
			if src.ID == "" || src.ID == "beeplayer.offline" || !src.ScanEnabled {
				continue
			}
			seen[src.ID] = true
			scanned++
			if _, scanErr := ls.w.deps.Library.Scan(ctx, src.ID, "", nil); scanErr != nil {
				err = errors.Join(err, scanErr)
			}
		}
		if ls.w.deps.VFSRegistry != nil {
			for _, p := range ls.w.deps.VFSRegistry.List() {
				if p.Kind() == vfs.SourcePlugin && p.ID() != "" && !seen[p.ID()] {
					scanned++
					if _, scanErr := ls.w.deps.Library.Scan(ctx, p.ID(), "", nil); scanErr != nil {
						err = errors.Join(err, scanErr)
					}
				}
			}
		}
		if scanned == 0 {
			err = errors.New(i18n.T("settings.library.scanNoSources"))
		}
	default:
		err = errors.New(i18n.T("settings.library.scanUnavailable"))
	}

	ls.RefreshStats()
	if ls.w.utilitiesState != nil {
		ls.w.utilitiesState.RefreshStats()
	}
	if err != nil {
		ls.scanIsErr.Set(true)
		ls.scanStatus.Set(i18n.Tf("settings.library.scanFailed", map[string]any{"err": err.Error()}))
		return err
	}
	ls.scanIsErr.Set(false)
	ls.scanStatus.Set(i18n.Tf("settings.library.scanDone", map[string]any{"time": time.Now().Format("15:04:05")}))
	return nil
}

// ScrapePendingNow runs metadata scraping for all unmatched items and updates inline status feedback.
func (ls *LibraryPageState) ScrapePendingNow(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	var err error
	switch {
	case ls.w.deps.OnScrapePendingNow != nil:
		err = ls.w.deps.OnScrapePendingNow(ctx)
	case ls.w.deps.Library != nil:
		if ls.w.deps.Library.Scrapers == nil || len(ls.w.deps.Library.Scrapers.List()) == 0 {
			err = library.ErrNoScrapers
		} else {
			err = ls.w.deps.Library.ScrapePending(ctx, "", nil)
		}
	default:
		err = errors.New(i18n.T("settings.library.scanUnavailable"))
	}

	ls.RefreshStats()
	if ls.w.utilitiesState != nil {
		ls.w.utilitiesState.RefreshStats()
	}
	if err != nil {
		ls.scrapeIsErr.Set(true)
		if errors.Is(err, library.ErrNoScrapers) {
			ls.scrapeStatus.Set(i18n.T("settings.library.scrapeNoScrapers"))
		} else {
			ls.scrapeStatus.Set(i18n.Tf("settings.library.scrapeFailed", map[string]any{"err": err.Error()}))
		}
		return err
	}
	ls.scrapeIsErr.Set(false)
	ls.scrapeStatus.Set(i18n.Tf("settings.library.scrapeDone", map[string]any{"time": time.Now().Format("15:04:05")}))
	return nil
}

// SaveTMDBAPIKey persists or deletes the TMDB API key strictly via SecretsStore (never plaintext config).
func (ls *LibraryPageState) SaveTMDBAPIKey(raw string) error {
	trimmed := strings.TrimSpace(raw)
	secrets := ls.w.deps.Secrets
	if secrets == nil {
		err := errors.New("secrets store unavailable")
		ls.tmdbIsErr.Set(true)
		ls.tmdbStatus.Set(err.Error())
		return err
	}
	var err error
	if trimmed == "" {
		err = secrets.Delete(config.TMDBAPIKeySecret)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			err = nil
		}
	} else {
		err = secrets.Set(config.TMDBAPIKeySecret, []byte(trimmed))
	}
	if err != nil {
		ls.tmdbIsErr.Set(true)
		ls.tmdbStatus.Set(i18n.Tf("settings.network.tmdbSaveErr", map[string]any{"err": err.Error()}))
		return err
	}
	ls.tmdbKey.Set(trimmed)
	ls.tmdbIsErr.Set(false)
	if trimmed == "" {
		ls.tmdbStatus.Set(i18n.T("settings.network.tmdbCleared"))
	} else {
		ls.tmdbStatus.Set(i18n.T("settings.network.tmdbSaved"))
	}
	if ls.w.deps.OnTMDBKeyChanged != nil {
		ls.w.deps.OnTMDBKeyChanged()
	}
	return nil
}

// ClearTMDBAPIKey removes the TMDB API key from the OS credential store.
func (ls *LibraryPageState) ClearTMDBAPIKey() error {
	return ls.SaveTMDBAPIKey("")
}

func (ls *LibraryPageState) runTMDBTest(ctx context.Context, rawKey string) (status string, isErr bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" && ls.w.deps.Secrets != nil {
		if b, getErr := ls.w.deps.Secrets.Get(config.TMDBAPIKeySecret); getErr == nil {
			trimmed = strings.TrimSpace(string(b))
		}
	}
	if trimmed == "" {
		msg := i18n.T("settings.network.tmdbTestEmpty")
		return msg, true, errors.New(msg)
	}
	mirror := ""
	if ls.w.deps.Config != nil {
		mirror = strings.TrimSpace(ls.w.deps.Config.String(config.KeyTmdbMirrorURL))
	}
	var res library.TMDBTestResult
	if ls.w.deps.OnTestTMDBKey != nil {
		res, err = ls.w.deps.OnTestTMDBKey(ctx, trimmed, mirror)
	} else {
		testCtx := ctx
		var cancel context.CancelFunc
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			testCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
		}
		var provider *library.TMDB
		provider, err = library.NewTMDB(library.TMDBOptions{
			APIKey:   trimmed,
			BaseURL:  mirror,
			Language: library.TMDBLanguage(i18n.Locale()),
		})
		if err == nil {
			res, err = provider.TestConnection(testCtx)
		}
	}
	if err != nil {
		if errors.Is(err, library.ErrTMDBUnauthorized) {
			return i18n.T("settings.network.tmdbTestUnauthorized"), true, err
		}
		return i18n.Tf("settings.network.tmdbTestFailed", map[string]any{"err": err.Error()}), true, err
	}
	authLabel := "v3 API Key"
	if res.AuthKind == "v4" {
		authLabel = "v4 Token"
	}
	ms := max(1, int(res.Latency.Milliseconds()))
	return i18n.Tf("settings.network.tmdbTestOk", map[string]any{
		"auth": authLabel,
		"ms":   ms,
	}), false, nil
}

// TestTMDBAPIKey verifies the typed (or saved) TMDB API key against TMDB /configuration
// and updates inline status feedback.
func (ls *LibraryPageState) TestTMDBAPIKey(ctx context.Context, rawKey string) error {
	status, isErr, err := ls.runTMDBTest(ctx, rawKey)
	ls.w.postMain(func() {
		ls.tmdbIsErr.Set(isErr)
		ls.tmdbStatus.Set(status)
	})
	return err
}

// SaveOMDbAPIKey persists or deletes the OMDb API key via SecretsStore.
func (ls *LibraryPageState) SaveOMDbAPIKey(raw string) error {
	trimmed := strings.TrimSpace(raw)
	secrets := ls.w.deps.Secrets
	if secrets == nil {
		err := errors.New("secrets store unavailable")
		ls.omdbIsErr.Set(true)
		ls.omdbStatus.Set(err.Error())
		return err
	}
	var err error
	if trimmed == "" {
		err = secrets.Delete(config.OMDBAPIKeySecret)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			err = nil
		}
	} else {
		err = secrets.Set(config.OMDBAPIKeySecret, []byte(trimmed))
	}
	if err != nil {
		ls.omdbIsErr.Set(true)
		ls.omdbStatus.Set(i18n.Tf("settings.library.omdbSaveErr", map[string]any{"err": err.Error()}))
		return err
	}
	ls.omdbKey.Set(trimmed)
	ls.omdbIsErr.Set(false)
	if trimmed == "" {
		ls.omdbStatus.Set(i18n.T("settings.library.omdbCleared"))
	} else {
		ls.omdbStatus.Set(i18n.T("settings.library.omdbSaved"))
	}
	if ls.w.deps.OnOMDbKeyChanged != nil {
		ls.w.deps.OnOMDbKeyChanged()
	}
	return nil
}

// ClearOMDbAPIKey removes the OMDb API key from the OS credential store.
func (ls *LibraryPageState) ClearOMDbAPIKey() error {
	return ls.SaveOMDbAPIKey("")
}

func (ls *LibraryPageState) runOMDbTest(ctx context.Context, rawKey string) (status string, isErr bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" && ls.w.deps.Secrets != nil {
		if b, getErr := ls.w.deps.Secrets.Get(config.OMDBAPIKeySecret); getErr == nil {
			trimmed = strings.TrimSpace(string(b))
		}
	}
	if trimmed == "" {
		msg := i18n.T("settings.library.omdbTestEmpty")
		return msg, true, errors.New(msg)
	}
	mirror := ""
	if ls.w.deps.Config != nil {
		mirror = strings.TrimSpace(ls.w.deps.Config.String(config.KeyOmdbMirrorURL))
	}
	var res library.OMDbTestResult
	if ls.w.deps.OnTestOMDbKey != nil {
		res, err = ls.w.deps.OnTestOMDbKey(ctx, trimmed, mirror)
	} else {
		testCtx := ctx
		var cancel context.CancelFunc
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			testCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
		}
		var provider *library.OMDb
		provider, err = library.NewOMDb(library.OMDbOptions{
			APIKey:  trimmed,
			BaseURL: mirror,
		})
		if err == nil {
			res, err = provider.TestConnection(testCtx)
		}
	}
	if err != nil {
		if errors.Is(err, library.ErrOMDbUnauthorized) {
			return i18n.T("settings.library.omdbTestUnauthorized"), true, err
		}
		return i18n.Tf("settings.library.omdbTestFailed", map[string]any{"err": err.Error()}), true, err
	}
	ms := max(1, int(res.Latency.Milliseconds()))
	return i18n.Tf("settings.library.omdbTestOk", map[string]any{
		"ms": ms,
	}), false, nil
}

// TestOMDbAPIKey verifies the typed (or saved) OMDb API key and updates inline status feedback.
func (ls *LibraryPageState) TestOMDbAPIKey(ctx context.Context, rawKey string) error {
	status, isErr, err := ls.runOMDbTest(ctx, rawKey)
	ls.w.postMain(func() {
		ls.omdbIsErr.Set(isErr)
		ls.omdbStatus.Set(status)
	})
	return err
}

func (w *SettingsWindow) buildPageLibrary() *Page {
	cfg := w.deps.Config
	ls := w.libraryState
	us := w.utilitiesState
	const (
		cacheBadgeMinW    = float32(72)
		cacheClearBtnMinW = float32(68)
	)

	sections := []*Section{
		{
			ID:    sectionID(PageLibrary, "Scanning & Sources"),
			Title: i18n.T("settings.library.sec.scanning"),
			Items: []*Item{
				CustomRow(
					i18n.T("settings.library.overview"),
					i18n.T("settings.library.overviewDesc"),
					func(rc *renderCtx) { w.renderLibraryOverviewStrip(rc) },
					"library", "sources", "movies", "tv shows", "series", "scan", "scan all", "manage sources",
				).WithIcon("folder-open"),
				SwitchRow(cfg, config.KeyLibraryAutoScan,
					i18n.T("settings.general.libraryAutoScan"),
					i18n.T("settings.general.libraryAutoScanDesc"),
					"library", "media library", "auto-scan", "scan", "sources",
				).WithIcon("sync"),
			},
		},
		{
			ID:    sectionID(PageLibrary, "Metadata Scraping"),
			Title: i18n.T("settings.library.sec.metadata"),
			Items: []*Item{
				CustomRow(
					i18n.T("settings.network.tmdbApiKey"),
					i18n.T("settings.network.tmdbApiKeyDesc"),
					func(rc *renderCtx) { w.renderTMDBKeyControl(rc) },
					"tmdb", "api key", "test", "metadata", "scraper", "poster", "secrets", "keychain",
				).WithIcon("sparkles"),
				StringRow(cfg, config.KeyTmdbMirrorURL,
					i18n.T("settings.network.tmdbMirror"),
					i18n.T("settings.network.tmdbMirrorDesc"),
					"https://api.themoviedb.org/3",
					"tmdb", "mirror", "proxy", "metadata", "scraper",
				).WithIcon("globe"),
				StringRow(cfg, config.KeyTmdbImageMirrorURL,
					i18n.T("settings.network.tmdbImageMirror"),
					i18n.T("settings.network.tmdbImageMirrorDesc"),
					"https://image.tmdb.org/t/p",
					"tmdb", "image", "poster", "mirror", "proxy", "metadata", "scraper",
				).WithIcon("appearance"),

				CardBreak(),

				// Card 2: OMDb (IMDb / Rotten Tomatoes / Metacritic ratings & rematch)
				CustomRow(
					i18n.T("settings.library.omdbApiKey"),
					i18n.T("settings.library.omdbApiKeyDesc"),
					func(rc *renderCtx) { w.renderOMDbKeyControl(rc) },
					"omdb", "imdb", "rotten tomatoes", "metacritic", "rating", "api key", "metadata", "scraper", "keychain",
				).WithIcon("star"),
				StringRow(cfg, config.KeyOmdbMirrorURL,
					i18n.T("settings.library.omdbMirror"),
					i18n.T("settings.library.omdbMirrorDesc"),
					"https://www.omdbapi.com",
					"omdb", "imdb", "mirror", "proxy", "metadata", "scraper",
				).WithIcon("globe"),

				CardBreak(),

				// Card 3: Built-in Zero-Key Scrapers + Active Summary + Scrape Pending
				SwitchRow(cfg, config.KeyScraperDoubanEnabled,
					i18n.T("settings.library.scraperDouban"),
					i18n.T("settings.library.scraperDoubanDesc"),
					"douban", "豆瓣", "rating", "评分", "scraper", "metadata", "zero-key",
				).WithIcon("star").WithNestedWhen(cfg, config.KeyScraperDoubanEnabled,
					StringRow(cfg, config.KeyDoubanMirrorURL,
						i18n.T("settings.library.doubanMirror"),
						i18n.T("settings.library.doubanMirrorDesc"),
						"https://frodo.douban.com",
						"douban", "豆瓣", "mirror", "proxy", "url", "scraper",
					),
				),
				SwitchRow(cfg, config.KeyScraperBangumiEnabled,
					i18n.T("settings.library.scraperBangumi"),
					i18n.T("settings.library.scraperBangumiDesc"),
					"bangumi", "anime", "scraper", "metadata", "zero-key",
				).WithIcon("sparkles").WithNestedWhen(cfg, config.KeyScraperBangumiEnabled,
					StringRow(cfg, config.KeyBangumiMirrorURL,
						i18n.T("settings.library.bangumiMirror"),
						i18n.T("settings.library.bangumiMirrorDesc"),
						"https://api.bgm.tv",
						"bangumi", "mirror", "proxy", "url", "scraper",
					),
				),
				SwitchRow(cfg, config.KeyScraperTVmazeEnabled,
					i18n.T("settings.library.scraperTVmaze"),
					i18n.T("settings.library.scraperTVmazeDesc"),
					"tvmaze", "tv", "series", "episodes", "scraper", "metadata", "zero-key",
				).WithIcon("video"),
				SwitchRow(cfg, config.KeyScraperITunesEnabled,
					i18n.T("settings.library.scraperITunes"),
					i18n.T("settings.library.scraperITunesDesc"),
					"apple tv", "itunes", "movies", "scraper", "metadata", "zero-key",
				).WithIcon("star"),
				w.buildScrapersSummaryItem(),
				CustomRow(
					i18n.T("settings.library.scrapePendingTitle"),
					i18n.T("settings.library.scrapePendingDesc"),
					func(rc *renderCtx) { w.renderScrapePendingControl(rc) },
					"scrape", "pending", "metadata", "poster", "tmdb", "bangumi", "tvmaze", "itunes", "refresh",
				).WithIcon("sparkles"),
			},
		},
		{
			ID:    sectionID(PageLibrary, "Artwork & Poster Cache"),
			Title: i18n.T("settings.library.sec.artworkCache"),
			Items: []*Item{
				InlineRow(
					i18n.T("settings.storage.artworkCache"),
					i18n.T("settings.storage.artworkCacheDesc"),
					func(rc *renderCtx) {
						ui.Badge(us.artworkCacheMB).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(cacheBadgeMinW))
						ui.Button(i18n.T("common.clear")).
							Label(i18n.T("settings.storage.clearArtworkLabel")).
							Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
							OnClick(func() {
								var err error
								if w.deps.Library != nil && w.deps.Library.Artwork != nil {
									err = w.deps.Library.Artwork.Clear()
								} else if w.deps.ArtworkCacheDir != "" {
									err = clearDirectoryContents(w.deps.ArtworkCacheDir)
								}
								if err != nil {
									ls.cacheIsErr.Set(true)
									ls.cacheStatus.Set(i18n.Tf("settings.storage.artworkClearFailed", map[string]any{"err": err.Error()}))
									return
								}
								us.RefreshStats()
								ls.cacheIsErr.Set(false)
								ls.cacheStatus.Set(i18n.T("settings.storage.artworkCleared"))
							})
					},
					"artwork", "poster", "cover", "cache", "clear", "library",
				).WithIcon("appearance"),
			},
		},
		{
			ID:        sectionID(PageLibrary, "Status"),
			Frameless: true,
			Visible:   func() bool { return ls.cacheStatus.Get() != "" },
			Items: []*Item{
				{
					Render: func(rc *renderCtx) {
						ui.Row().
							Label("Library Status Banner").
							Style(
								s.Width(s.Fill),
								s.Padding(10, 14),
								s.Radius(10),
								s.BorderWidth(1),
								s.Align(s.Center),
								s.Gap(10),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									if ls.cacheIsErr.Get() {
										return s.Of(
											s.Background(sc.danger.Alpha(0.10)),
											s.BorderColor(sc.danger.Alpha(0.32)),
										)
									}
									return s.Of(
										s.Background(sc.positive.Alpha(0.10)),
										s.BorderColor(sc.positive.Alpha(0.32)),
									)
								}),
							).Children(func() {
							ui.Text(ls.cacheStatus).Style(
								s.Grow(1),
								s.MinWidth(0),
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									if ls.cacheIsErr.Get() {
										return s.TextColor(sc.danger)
									}
									return s.TextColor(sc.positive)
								}),
							)
							ui.ButtonBase().
								Label(i18n.T("settings.plugin.dismissNotice")).
								OnClick(func() { ls.cacheStatus.Set("") }).
								Style(
									s.Width(20),
									s.Height(20),
									s.Radius(10),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										return s.Hover(s.Background(rc.sc().hoverBg))
									}),
								).Children(func() {
								kubaiLineIconView("circle-x", 14, 1.75, kubaiSubtleIconColor)
							})
						})
					},
				},
			},
		},
	}
	sections = append(sections, w.buildDownloadsSections()...)
	sections = append(sections, w.buildSyncSections()...)

	return &Page{
		ID:              PageLibrary,
		Title:           i18n.T("settings.library.mergedTitle"),
		Icon:            "library",
		ShowSubSections: false,
		Sections:        sections,
	}
}

func (w *SettingsWindow) buildScrapersSummaryItem() *Item {
	cfg := w.deps.Config
	ls := w.libraryState
	title := i18n.T("settings.library.scrapersTitle")
	it := &Item{
		Title:       title,
		Description: i18n.T("settings.library.scrapersBuiltinDesc"),
		Keywords:    []string{"scraper", "nfo", "tmdb", "bangumi", "tvmaze", "apple tv", "itunes", "plugin", "beeplayer-scraper", "metadata"},
	}
	it.Render = func(rc *renderCtx) {
		ls.EnsureTMDBKeyLoaded()
		ls.EnsureOMDbKeyLoaded()
		doubanSig := bindPref(cfg, config.KeyScraperDoubanEnabled, func() bool { return cfg.Bool(config.KeyScraperDoubanEnabled) }, func(bool) {})
		bangumiSig := bindPref(cfg, config.KeyScraperBangumiEnabled, func() bool { return cfg.Bool(config.KeyScraperBangumiEnabled) }, func(bool) {})
		tvmazeSig := bindPref(cfg, config.KeyScraperTVmazeEnabled, func() bool { return cfg.Bool(config.KeyScraperTVmazeEnabled) }, func(bool) {})
		itunesSig := bindPref(cfg, config.KeyScraperITunesEnabled, func() bool { return cfg.Bool(config.KeyScraperITunesEnabled) }, func(bool) {})

		activeBuiltins := func() []string {
			names := []string{"Local NFO"}
			if strings.TrimSpace(ls.tmdbKey.Get()) != "" {
				names = append(names, "TMDB")
			}
			if doubanSig.Get() {
				names = append(names, "Douban")
			}
			if strings.TrimSpace(ls.omdbKey.Get()) != "" {
				names = append(names, "OMDb")
			}
			if bangumiSig.Get() {
				names = append(names, "Bangumi")
			}
			if tvmazeSig.Get() {
				names = append(names, "TVmaze")
			}
			if itunesSig.Get() {
				names = append(names, "Apple TV")
			}
			return names
		}

		renderRowShellDyn(rc, it.Icon, title, func() string {
			builtins := strings.Join(activeBuiltins(), ", ")
			plugins := ls.scraperPlugins.Get()
			if len(plugins) > 0 {
				return i18n.Tf("settings.library.scrapersActiveWithPluginsDesc", map[string]any{
					"builtins": builtins,
					"plugins":  strings.Join(plugins, ", "),
				})
			}
			return i18n.Tf("settings.library.scrapersActiveBuiltinDesc", map[string]any{
				"builtins": builtins,
			})
		}, "", func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.End), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Badge(func() string {
					return strings.Join(activeBuiltins(), " · ")
				}).Style(kubaiBadgeStyle(rc.sc, ""))
				ui.Show(func() bool { return len(ls.scraperPlugins.Get()) > 0 }, func() {
					ui.Badge(func() string {
						return i18n.Tf("settings.library.scrapersBadgePlugins", map[string]any{
							"count": len(ls.scraperPlugins.Get()),
						})
					}).Style(kubaiBadgeStyle(rc.sc, "brand"))
				})
			})
		})
	}
	return it.WithIcon("plugins")
}

func (w *SettingsWindow) renderLibraryOverviewStrip(rc *renderCtx) {
	ls := w.libraryState
	dispatch := uiDispatcher()

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().
			Label("Library Overview Strip").
			Style(
				s.Width(s.Fill),
				s.Padding(10, 12),
				s.Radius(10),
				s.BorderWidth(1),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(10),
				s.Wrap(true),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Badge(func() string {
					return i18n.Tf("settings.library.sourcesCount", map[string]any{"count": ls.sourceCount.Get()})
				}).Style(
					s.Height(24),
					s.Padding(0, 9),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if ls.sourceCount.Get() > 0 {
							return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
						}
						return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
					}),
				)

				ui.Badge(func() string {
					return i18n.Tf("settings.library.moviesCount", map[string]any{"count": ls.movieCount.Get()})
				}).Style(
					s.Height(24),
					s.Padding(0, 9),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if ls.movieCount.Get() > 0 {
							return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
						}
						return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
					}),
				)

				ui.Badge(func() string {
					return i18n.Tf("settings.library.seriesCount", map[string]any{"count": ls.seriesCount.Get()})
				}).Style(
					s.Height(24),
					s.Padding(0, 9),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if ls.seriesCount.Get() > 0 {
							return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
						}
						return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
					}),
				)
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.Button(i18n.T("settings.library.manageSources")).
					Label(i18n.T("settings.library.manageSources")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
					OnClick(func() { w.openWelcomeSources() })

				ui.PrimaryButton(func() string {
					if ls.scanning.Get() {
						return i18n.T("settings.library.scanning")
					}
					return i18n.T("settings.library.scanAllNow")
				}).
					Label(i18n.T("settings.library.scanAllNow")).
					Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
					Disabled(func() bool {
						return ls.scanning.Get() || (w.deps.OnScanLibraryNow == nil && (w.deps.Library == nil || w.deps.Library.DB == nil))
					}).
					OnClick(func() {
						if ls.scanning.Peek() {
							return
						}
						ls.scanning.Set(true)
						ls.scanIsErr.Set(false)
						ls.scanStatus.Set(i18n.T("settings.library.scanning"))
						if !mygo.App.IsReady() {
							_ = ls.ScanAllNow(context.Background())
							ls.scanning.Set(false)
							return
						}
						go func() {
							_ = ls.ScanAllNow(context.Background())
							dispatch(func() { ls.scanning.Set(false) })
						}()
					})
			})
		})

		ui.Show(func() bool { return ls.scanStatus.Get() != "" }, func() {
			ui.Text(ls.scanStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if ls.scanIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})
	})
}

func (w *SettingsWindow) renderTMDBKeyControl(rc *renderCtx) {
	ls := w.libraryState
	ls.EnsureTMDBKeyLoaded()
	dispatch := uiDispatcher()

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		tmdbRowStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(8)}
		tmdbInpMinW := float32(0)
		if rc.isCompact() {
			tmdbRowStyle = append(tmdbRowStyle, s.Wrap(true))
			tmdbInpMinW = 140
		}
		ui.Row().Style(tmdbRowStyle...).Children(func() {
			ui.TextInput(ls.tmdbKey).
				Password(true).
				Placeholder(i18n.T("settings.network.tmdbApiKeyPlaceholder")).
				Label(i18n.T("settings.network.tmdbApiKey")).
				Style(s.Grow(1), s.MinWidth(tmdbInpMinW), kubaiInputStyle(rc.sc))

			ui.Button(func() string {
				if ls.tmdbTesting.Get() {
					return i18n.T("settings.network.tmdbTesting")
				}
				return i18n.T("settings.network.testTmdbApiKey")
			}).
				Label(i18n.T("settings.network.testTmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				Disabled(func() bool { return ls.tmdbTesting.Get() }).
				OnClick(func() {
					if ls.tmdbTesting.Peek() {
						return
					}
					rawKey := ls.tmdbKey.Peek()
					ls.tmdbTesting.Set(true)
					ls.tmdbIsErr.Set(false)
					ls.tmdbStatus.Set(i18n.T("settings.network.tmdbTesting"))
					if !mygo.App.IsReady() {
						_ = ls.TestTMDBAPIKey(context.Background(), rawKey)
						ls.tmdbTesting.Set(false)
						return
					}
					go func() {
						status, isErr, _ := ls.runTMDBTest(context.Background(), rawKey)
						dispatch(func() {
							ls.tmdbIsErr.Set(isErr)
							ls.tmdbStatus.Set(status)
							ls.tmdbTesting.Set(false)
						})
					}()
				})

			ui.Button(i18n.T("common.save")).
				Label(i18n.T("settings.network.saveTmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = ls.SaveTMDBAPIKey(ls.tmdbKey.Peek())
				})

			ui.Button(i18n.T("common.clear")).
				Label(i18n.T("settings.network.clearTmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = ls.ClearTMDBAPIKey()
				})
		})

		ui.Show(func() bool { return ls.tmdbStatus.Get() != "" }, func() {
			ui.Text(ls.tmdbStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if ls.tmdbIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})
	})
}

func (w *SettingsWindow) renderOMDbKeyControl(rc *renderCtx) {
	ls := w.libraryState
	ls.EnsureOMDbKeyLoaded()
	dispatch := uiDispatcher()

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		omdbRowStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(8)}
		omdbInpMinW := float32(0)
		if rc.isCompact() {
			omdbRowStyle = append(omdbRowStyle, s.Wrap(true))
			omdbInpMinW = 140
		}
		ui.Row().Style(omdbRowStyle...).Children(func() {
			ui.TextInput(ls.omdbKey).
				Password(true).
				Placeholder(i18n.T("settings.library.omdbApiKeyPlaceholder")).
				Label(i18n.T("settings.library.omdbApiKey")).
				Style(s.Grow(1), s.MinWidth(omdbInpMinW), kubaiInputStyle(rc.sc))

			ui.Button(func() string {
				if ls.omdbTesting.Get() {
					return i18n.T("settings.library.omdbTesting")
				}
				return i18n.T("settings.library.testOmdbApiKey")
			}).
				Label(i18n.T("settings.library.testOmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				Disabled(func() bool { return ls.omdbTesting.Get() }).
				OnClick(func() {
					if ls.omdbTesting.Peek() {
						return
					}
					rawKey := ls.omdbKey.Peek()
					ls.omdbTesting.Set(true)
					ls.omdbIsErr.Set(false)
					ls.omdbStatus.Set(i18n.T("settings.library.omdbTesting"))
					if !mygo.App.IsReady() {
						_ = ls.TestOMDbAPIKey(context.Background(), rawKey)
						ls.omdbTesting.Set(false)
						return
					}
					go func() {
						status, isErr, _ := ls.runOMDbTest(context.Background(), rawKey)
						dispatch(func() {
							ls.omdbIsErr.Set(isErr)
							ls.omdbStatus.Set(status)
							ls.omdbTesting.Set(false)
						})
					}()
				})

			ui.Button(i18n.T("common.save")).
				Label(i18n.T("settings.library.saveOmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = ls.SaveOMDbAPIKey(ls.omdbKey.Peek())
				})

			ui.Button(i18n.T("common.clear")).
				Label(i18n.T("settings.library.clearOmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = ls.ClearOMDbAPIKey()
				})
		})

		ui.Show(func() bool { return ls.omdbStatus.Get() != "" }, func() {
			ui.Text(ls.omdbStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if ls.omdbIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})
	})
}

func (w *SettingsWindow) renderScrapePendingControl(rc *renderCtx) {
	ls := w.libraryState
	dispatch := uiDispatcher()

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
			ui.Button(func() string {
				if ls.scraping.Get() {
					return i18n.T("settings.library.scraping")
				}
				return i18n.T("settings.library.scrapePendingBtn")
			}).
				Label(i18n.T("settings.library.scrapePendingBtn")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				Disabled(func() bool {
					return ls.scraping.Get() || (w.deps.OnScrapePendingNow == nil && w.deps.Library == nil)
				}).
				OnClick(func() {
					if ls.scraping.Peek() {
						return
					}
					ls.scraping.Set(true)
					ls.scrapeIsErr.Set(false)
					ls.scrapeStatus.Set(i18n.T("settings.library.scraping"))
					if !mygo.App.IsReady() {
						_ = ls.ScrapePendingNow(context.Background())
						ls.scraping.Set(false)
						return
					}
					go func() {
						_ = ls.ScrapePendingNow(context.Background())
						dispatch(func() { ls.scraping.Set(false) })
					}()
				})
		})

		ui.Show(func() bool { return ls.scrapeStatus.Get() != "" }, func() {
			ui.Text(ls.scrapeStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if ls.scrapeIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})
	})
}
