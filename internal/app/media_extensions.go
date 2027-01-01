package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func (a *Application) extensionManager() (*extman.Manager, error) {
	m := &a.media
	m.extOnce.Do(func() {
		m.extManager, m.extErr = extman.NewManager(extman.Options{Directory: filepath.Join(a.dataDir, "extensions")})
	})
	return m.extManager, m.extErr
}

// Legacy callers can keep checking their dependencies by ID. An old binary
// left on disk must not make a removed plugin appear installed.
func (a *Application) extensionDescriptor(id string) (extman.Descriptor, error) {
	if id == extman.YTDLP || id == extman.HDRScopes {
		p := a.Plugins.Plugin(id)
		if p == nil {
			return extman.Descriptor{}, fs.ErrNotExist
		}
		return extman.Descriptor{ID: id, Version: p.Manifest.Version, Platform: "any"}, nil
	}
	manager, err := a.extensionManager()
	if err != nil {
		return extman.Descriptor{}, err
	}
	installed, err := manager.Installed(id)
	return installed.Descriptor, err
}

// migratePlaybackPlugins preserves verified legacy installations without
// creating an extension directory or contacting the catalog on a fresh profile.
func (a *Application) migratePlaybackPlugins() {
	if a.SafeMode {
		return
	}
	var resolverDir string
	for _, id := range []string{extman.YTDLP, extman.HDRScopes} {
		if _, err := os.Stat(filepath.Join(a.dataDir, "extensions", id)); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				mediaWarning("inspect legacy extension", err)
			}
			continue
		}
		manager, err := a.extensionManager()
		if err != nil {
			mediaWarning("open legacy extensions", err)
			return
		}
		installed, err := manager.Installed(id)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				mediaWarning("read legacy extension", err)
			}
			continue
		}
		if id == extman.YTDLP {
			resolverDir = installed.Directory
			continue
		}
		mediaWarning("migrate "+id, sourceplugin.Store().MigrateBuiltin(context.Background(), id, a.Plugins))
	}
	mediaWarning("migrate resolver", a.resolver.Migrate(a.Config, resolverDir))
	a.resolver.Refresh()
}

// migrateDefaultStorePlugins pre-installs default official store plugins once
// on a fresh profile and migrates any legacy optional Studio installation.
func (a *Application) migrateDefaultStorePlugins() {
	if a.SafeMode || a.Plugins == nil {
		return
	}
	store := sourceplugin.Store()
	ctx := context.Background()
	for _, id := range []string{"org.beeplayer.charts", "io.beeplayer.scraper.bilibili-pgc"} {
		mediaWarning("install default plugin "+id, store.MigrateBuiltin(ctx, id, a.Plugins))
	}
	mediaWarning("migrate "+plugin.StudioID, store.MigrateOptionalBuiltin(ctx, plugin.StudioID, a.Plugins))
}

func (a *Application) refreshResolver() {
	a.resolver.Refresh()
	for _, core := range a.Players.All() {
		core.RefreshResolver()
	}
}
