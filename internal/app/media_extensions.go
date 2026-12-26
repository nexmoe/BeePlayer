package app

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const openListSourceID = "beeplayer.openlist"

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
		if installed, err := manager.Installed(extman.YTDLP); err == nil {
			a.YTDLP.SetManagedExecutable(extensionExecutable(installed.Directory, "yt-dlp"))
		}
		return
	}
}

// RefreshExtensions applies packages installed through ExtMan. The drives
// package supplies a launcher that accepts BEEPLAYER_LISTEN and serves /dav.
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
	m := &a.media
	if installed, err := a.ExtMan.Installed(extman.YTDLP); err == nil {
		a.YTDLP.SetManagedExecutable(extensionExecutable(installed.Directory, "yt-dlp"))
	} else if errors.Is(err, fs.ErrNotExist) {
		a.YTDLP.SetManagedExecutable("")
	}
	installed, err := a.ExtMan.Installed(extman.Drives)
	if err != nil {
		return
	}
	executable := extensionExecutable(installed.Directory, "openlist")
	if executable == m.driveExecutable {
		return
	}
	if _, err := os.Stat(executable); err != nil {
		mediaWarning("find OpenList extension", err)
		return
	}
	runner, err := extman.NewDriveRunner(extman.ProcessOptions{Executable: executable})
	if err != nil {
		mediaWarning("configure OpenList extension", err)
		return
	}
	p, err := extman.MountWebDAV(runner, vfs.WebDAVConfig{ID: openListSourceID}, "dav")
	if err != nil {
		runner.Close()
		mediaWarning("create OpenList mount", err)
		return
	}
	m.sources.Replace(p)
	if m.drive != nil {
		m.drive.Close()
	}
	m.drive, m.driveExecutable = runner, executable
	a.Downloads.Wake()
	m.changes.notify()
}

func extensionExecutable(directory, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(directory, name)
}

// StartDrives starts or wakes the installed drive process and returns its VFS ID.
func (a *Application) StartDrives(ctx context.Context) (string, error) {
	life, done, err := a.startMediaWork()
	if err != nil {
		return "", err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	defer context.AfterFunc(life, cancel)()
	a.refreshExtensions()
	a.media.extensionsMu.Lock()
	runner := a.media.drive
	a.media.extensionsMu.Unlock()
	if runner == nil {
		return "", fs.ErrNotExist
	}
	lease, err := runner.Acquire(ctx)
	if err != nil {
		return "", err
	}
	return openListSourceID, lease.Close()
}
