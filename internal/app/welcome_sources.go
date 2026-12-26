package app

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func (b welcomeSources) ListSources() []welcome.SourceItem {
	db, ctx, ok := b.db()
	if !ok {
		return nil
	}
	rows, _ := db.ListSources(ctx)
	files, _ := db.ListAllMediaFiles(ctx)
	counts := make(map[string]int)
	for _, file := range files {
		if !file.IsLocalCopy {
			counts[file.SourceID]++
		}
	}
	out := make([]welcome.SourceItem, 0, len(rows))
	for _, row := range rows {
		if row.ID == "beeplayer.offline" || row.Kind == string(vfs.SourcePlugin) {
			continue
		}
		view := b.sourceItem(row)
		view.ItemCount = counts[row.ID]
		out = append(out, view)
	}
	for _, p := range b.app.VFSRegistry.List() {
		if p.Kind() == vfs.SourcePlugin {
			view := b.sourceItem(library.Source{ID: p.ID(), Name: providerName(p), Kind: string(p.Kind())})
			view.ItemCount = counts[p.ID()]
			out = append(out, view)
		}
	}
	slices.SortFunc(out, func(a, b welcome.SourceItem) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (b welcomeSources) sourceItem(row library.Source) welcome.SourceItem {
	m := &b.app.media
	m.sourceMu.Lock()
	out := welcome.SourceItem{ID: row.ID, Name: row.Name, Kind: welcome.SourceKind(row.Kind), Endpoint: row.Endpoint,
		Status: welcome.SourceOffline, LastScanAt: m.scanTimes[row.ID]}
	out.Config, _ = sourceSettings(row)
	if _, ok := m.sources.Get(row.ID); ok {
		out.Status = welcome.SourceOnline
	}
	if err := m.sourceErrors[row.ID]; err != nil {
		out.Status = welcome.SourceError
		out.LastError = err.Error()
	}
	if m.scans[row.ID] != nil {
		out.Status = welcome.SourceScanning
	}
	m.sourceMu.Unlock()
	if progress, ok := b.app.SourceScanProgress(row.ID); ok {
		view := toScanProgressView(progress)
		out.ScanProgress = &view
	} else if out.Status == welcome.SourceScanning {
		out.ScanProgress = &welcome.ScanProgressView{Phase: "scanning"}
	}
	return out
}

func (b welcomeSources) ListDir(ctx context.Context, sourceID, dir string) ([]welcome.BrowserEntry, error) {
	db, _, ok := b.db()
	if !ok {
		return nil, fs.ErrClosed
	}
	p, err := b.app.sourceProvider(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	entries, err := p.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	tasks, err := db.ListDownloads(ctx)
	if err != nil {
		return nil, err
	}
	offline := make(map[string]bool)
	for _, task := range tasks {
		if task.SourceID == sourceID && task.State == download.StateCompleted && task.ParentID == "" {
			offline[task.RemotePath] = true
		}
	}
	out := make([]welcome.BrowserEntry, 0, len(entries))
	for _, row := range entries {
		item := welcome.BrowserEntry{SourceID: sourceID, Path: row.Path, Name: row.Name, IsDir: row.IsDir,
			Size: row.Size, ModTime: row.ModTime, MediaKind: welcome.MediaKind(firstNonempty(row.MediaKind, string(welcome.MediaOther))),
			IsOffline: offline[row.Path]}
		if !row.IsDir {
			item.PlayURL = sourcePlayURL(sourceID, row.Path)
		}
		out = append(out, item)
	}
	return out, nil
}

func (b welcomeSources) AddSource(cfg welcome.SourceConfig) (welcome.SourceItem, error) {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return welcome.SourceItem{}, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 15*time.Second)
	defer cancel()
	row, err := b.app.AddVFSSource(ctx, cfg)
	if err == nil && b.app.SettingsWindow != nil {
		b.app.SettingsWindow.RefreshMediaViews()
	}
	return b.sourceItem(row), err
}

func (b welcomeSources) UpdateSource(id string, cfg welcome.SourceConfig) (welcome.SourceItem, error) {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return welcome.SourceItem{}, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 15*time.Second)
	defer cancel()
	row, err := b.app.UpdateVFSSource(ctx, id, cfg)
	if err == nil && b.app.SettingsWindow != nil {
		b.app.SettingsWindow.RefreshMediaViews()
	}
	return b.sourceItem(row), err
}

func (b welcomeSources) RemoveSource(id string) error {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 15*time.Second)
	defer cancel()
	err = b.app.DeleteVFSSource(ctx, id)
	if err == nil && b.app.SettingsWindow != nil {
		b.app.SettingsWindow.RefreshMediaViews()
	}
	return err
}

func (b welcomeSources) RescanSource(id string) error {
	if err := b.app.ensureMediaPlatform(); err != nil {
		return err
	}
	b.app.mediaBackground(func(ctx context.Context) { _, err := b.app.ScanSource(ctx, id); mediaWarning("scan source", err) })
	return nil
}

func (b welcomeSources) SearchFiles(query string) []welcome.BrowserEntry {
	db, ctx, ok := b.db()
	if !ok {
		return nil
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	rows, _ := db.ListAllMediaFiles(ctx)
	var out []welcome.BrowserEntry
	for _, file := range rows {
		if !file.IsLocalCopy && strings.Contains(strings.ToLower(file.Path), query) {
			out = append(out, welcome.BrowserEntry{SourceID: file.SourceID, Path: file.Path,
				Name: firstNonempty(file.DisplayName, path.Base(file.Path)), Size: file.Size, ModTime: file.ModTime,
				MediaKind: welcome.MediaVideo, PlayURL: filePlayURL(file), IsOffline: offlineAvailable(ctx, db, file)})
			if len(out) == 50 {
				break
			}
		}
	}
	return out
}

func (b welcomeDownloads) ListTasks() []welcome.DownloadTaskView {
	db, ctx, ok := b.db()
	if !ok {
		return nil
	}
	tasks, _ := db.ListDownloads(ctx)
	sources, _ := db.ListSources(ctx)
	names := make(map[string]string, len(sources))
	for _, src := range sources {
		names[src.ID] = src.Name
	}
	out := make([]welcome.DownloadTaskView, 0, len(tasks))
	for _, row := range tasks {
		if row.ParentID != "" {
			continue
		}
		state := welcome.DownloadState(row.State)
		switch row.State {
		case download.StateRunning:
			state = welcome.DownloadActive
		case download.StateInterrupted:
			state = welcome.DownloadFailed
		}
		item := welcome.DownloadTaskView{ID: row.ID, SourceID: row.SourceID, SourceName: names[row.SourceID],
			Title: path.Base(row.RemotePath), RemotePath: row.RemotePath, LocalPath: row.LocalPath,
			DoneBytes: row.DoneBytes, TotalBytes: row.TotalBytes, State: state, Error: row.Error}
		if state == welcome.DownloadCompleted {
			item.PlayURL = sourcePlayURL(row.SourceID, row.RemotePath)
		}
		out = append(out, item)
	}
	return out
}

func (b welcomeDownloads) ActiveCount() int {
	rows := b.ListTasks()
	n := 0
	for _, row := range rows {
		if row.State == welcome.DownloadActive || row.State == welcome.DownloadQueued {
			n++
		}
	}
	return n
}

func (b welcomeDownloads) Subscribe(fn func()) func() {
	off := b.welcomeBridge.Subscribe(fn)
	ctx, done, err := b.app.startMediaWork()
	if err != nil {
		return off
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		previous, _ := b.app.LibraryDB.ListDownloads(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rows, err := b.app.LibraryDB.ListDownloads(ctx)
				if err == nil && !reflect.DeepEqual(previous, rows) {
					previous = rows
					fn()
				}
			}
		}
	}()
	return func() { off(); cancel() }
}

func (b welcomeDownloads) Enqueue(sourceID, name, _ string) error {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 30*time.Second)
	defer cancel()
	_, err = b.app.EnqueueDownload(ctx, sourceID, name)
	return err
}

func (a *Application) EnqueueDownload(ctx context.Context, sourceID, name string) ([]library.Download, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	p, err := a.sourceProvider(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if err := a.ensureProviderRow(ctx, p); err != nil {
		return nil, err
	}
	origin, err := a.LibraryDB.FindMediaFile(ctx, sourceID, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	rows, err := a.Downloads.Enqueue(ctx, sourceID, name, download.EnqueueOptions{
		OriginFileID: origin.ID, AutoDeleteOnWatched: a.Config.Bool(config.KeyDownloadDeleteOnWatched),
	})
	a.media.changes.notify()
	return rows, err
}

func (b welcomeDownloads) Pause(id string) error {
	return b.control(id, (*download.Manager).Pause)
}
func (b welcomeDownloads) Resume(id string) error {
	return b.control(id, (*download.Manager).Resume)
}
func (b welcomeDownloads) Cancel(id string) error {
	return b.control(id, (*download.Manager).Cancel)
}
func (b welcomeDownloads) Delete(id string) error {
	return b.control(id, (*download.Manager).Delete)
}

func (b welcomeDownloads) control(id string, fn func(*download.Manager, context.Context, string) error) error {
	life, done, err := b.app.startMediaWork()
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(life, 10*time.Second)
	defer cancel()
	err = fn(b.app.Downloads, ctx, id)
	b.app.media.changes.notify()
	return err
}
