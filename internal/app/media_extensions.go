package app

import (
	"errors"
	"io/fs"
	"net"
	"net/url"
	"path/filepath"
	"runtime"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
)

func (a *Application) extensionManager() (*extman.Manager, error) {
	m := &a.media
	m.extOnce.Do(func() {
		m.extManager, m.extErr = extman.NewManager(extman.Options{Directory: filepath.Join(a.dataDir, "extensions")})
	})
	return m.extManager, m.extErr
}

// Online URLs may need the installed resolver even before Welcome has opened.
func (a *Application) prepareOnlinePlayback(files []string) {
	if !a.Config.Bool(config.KeyYtdlEnabled) {
		return
	}
	for _, raw := range files {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" ||
			u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback() {
			continue
		}
		manager, err := a.extensionManager()
		if err != nil {
			mediaWarning("open extensions", err)
			return
		}
		a.applyExtensionPackages(manager)
		return
	}
}

// RefreshExtensions applies packages installed through ExtMan.
func (a *Application) RefreshExtensions() error {
	_, done, err := a.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	a.refreshExtensions()
	return nil
}

func (a *Application) refreshExtensions() {
	a.media.extensionsMu.Lock()
	defer a.media.extensionsMu.Unlock()
	a.refreshExtensionsLocked()
}

func (a *Application) refreshExtensionsLocked() {
	a.applyExtensionPackages(a.ExtMan)
}

func (a *Application) applyExtensionPackages(manager *extman.Manager) {
	if manager == nil {
		return
	}
	hadScopes := a.Plugins.BuiltinEnabled(extman.HDRScopes)
	for _, id := range []string{extman.YTDLP, extman.HDRScopes} {
		installed, err := manager.Installed(id)
		switch {
		case err == nil:
			a.Plugins.SyncBuiltinPackage(id, installed.Descriptor.Version)
		case errors.Is(err, fs.ErrNotExist):
			a.Plugins.SyncBuiltinPackage(id, "")
		default:
			mediaWarning("read extension package", err)
		}
		if id == extman.YTDLP {
			if err == nil && a.Plugins.BuiltinEnabled(id) {
				a.YTDLP.SetManagedExecutable(extensionExecutable(installed.Directory, "yt-dlp"))
			} else {
				a.YTDLP.SetManagedExecutable("")
			}
		}
	}
	if hadScopes != a.Plugins.BuiltinEnabled(extman.HDRScopes) {
		for _, core := range a.Players.All() {
			core.RefreshHDRScopes()
		}
	}
}

func extensionExecutable(directory, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(directory, name)
}
