package settings

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// LibraryPageState tracks live media library counts, manual scanning feedback,
// keychain-backed TMDB/OMDb API credentials, and active scraper plugins.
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
			if p == nil || !p.Available() {
				continue
			}
			if slices.Contains(p.Manifest.Permissions, plugin.PermissionBeePlayerScraper) {
				name := strings.TrimSpace(p.Text(i18n.Locale(), p.Manifest.Name))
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
