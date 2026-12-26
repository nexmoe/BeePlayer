package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	syncpkg "github.com/nexmoe/BeePlayer/internal/sync"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaPlatform struct {
	once            sync.Once
	mu              sync.Mutex
	err             error
	closed          bool
	ctx             context.Context
	cancel          context.CancelFunc
	work            sync.WaitGroup
	sources         vfs.Registry
	scrapers        library.ScraperRegistry
	sourceMu        sync.Mutex
	liveSources     map[string]library.Source
	activity        chan struct{}
	sourceErrors    map[string]error
	scans           map[string]context.CancelFunc
	scanTimes       map[string]time.Time
	settingsOff     []func()
	drive           *extman.ProcessRunner
	driveExecutable string
	extensionsMu    sync.Mutex
	extOnce         sync.Once
	extManager      *extman.Manager
	extErr          error
	playing         bool
	changes         mediaChanges
	pluginMu        sync.RWMutex
	danmaku         map[string]plugin.DanmakuProvider
	details         map[string]plugin.DetailSection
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
	artwork, err := library.OpenArtworkCache(library.ArtworkOptions{Directory: filepath.Join(a.dataDir, "artwork"), Sources: &m.sources})
	if err != nil {
		return err
	}
	manager, err := a.extensionManager()
	if err != nil {
		return err
	}
	dir := a.Config.String(config.KeyDownloadDir)
	if dir == "" {
		downloads, err := mygo.App.Path(mygo.PathDownloads)
		if err != nil {
			return err
		}
		dir = filepath.Join(downloads, "BeePlayer")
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
	m.sourceErrors = make(map[string]error)
	m.liveSources = make(map[string]library.Source)
	m.scans = make(map[string]context.CancelFunc)
	m.scanTimes = make(map[string]time.Time)
	a.VFSRegistry, a.LibraryDB, a.ExtMan, a.Downloads = &m.sources, db, manager, downloads
	a.Library = library.NewService(db, a.VFSRegistry, &m.scrapers, artwork, library.ScrapeQueueOptions{})
	a.DownloadResolver = &download.Resolver{DB: db}
	a.CloudSync = syncpkg.NewService(db, a.VFSRegistry, device)
	a.reloadTMDB()
	m.settingsOff = append(m.settingsOff, a.Config.Subscribe(config.KeyTmdbMirrorURL, func(config.Key, any) { a.reloadTMDB() }))
	for _, key := range []config.Key{config.KeyDownloadConcurrency, config.KeyDownloadSpeedLimitKB, config.KeyDownloadPauseDuringPlayback} {
		m.settingsOff = append(m.settingsOff, a.Config.Subscribe(key, func(config.Key, any) {
			downloads.SetLimits(a.Config.Int(config.KeyDownloadConcurrency), a.downloadRate())
			a.signalMediaActivity()
		}))
	}
	m.work.Go(a.runMediaPlatform)
	return nil
}

func (a *Application) reloadTMDB() {
	key, err := a.Secrets.Get(config.TMDBAPIKeySecret)
	if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		mediaWarning("read TMDB credential", err)
		return
	}
	if len(key) == 0 {
		a.media.scrapers.UnregisterProvider(library.TMDBID)
		return
	}
	provider, err := library.NewTMDB(library.TMDBOptions{
		APIKey: strings.TrimSpace(string(key)), BaseURL: a.Config.String(config.KeyTmdbMirrorURL),
	})
	if err != nil {
		mediaWarning("configure TMDB", err)
		return
	}
	a.media.scrapers.UnregisterProvider(library.TMDBID)
	mediaWarning("register TMDB", a.media.scrapers.RegisterProvider(provider))
}

func (a *Application) SetTMDBAPIKey(key string) error {
	if err := a.ensureMediaPlatform(); err != nil {
		return err
	}
	var err error
	if strings.TrimSpace(key) == "" {
		err = a.Secrets.Delete(config.TMDBAPIKeySecret)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			err = nil
		}
	} else {
		err = a.Secrets.Set(config.TMDBAPIKeySecret, []byte(strings.TrimSpace(key)))
	}
	if err == nil {
		a.reloadTMDB()
	}
	return err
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
	if m.drive != nil {
		err = errors.Join(err, m.drive.Close())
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
