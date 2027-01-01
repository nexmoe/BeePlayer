package settings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

var managedExtensionIDs = []string{
	extman.YTDLP,
	extman.HDRScopes,
}

// ExtensionItemView captures the live UI state of one managed extman extension.
type ExtensionItemView struct {
	ID               string
	Installed        bool
	InstalledVersion string
	AvailableVersion string
	ABI              int
	HasUpdate        bool
	Deferred         bool
	CanInstallOnline bool
	Busy             bool
	Progress         string
}

type extmanPageState struct {
	w        *SettingsWindow
	items    *ui.Signal[[]ExtensionItemView]
	checking *ui.Signal[bool]
	status   *ui.Signal[string]
	errMsg   *ui.Signal[string]

	mu       sync.Mutex
	catalog  extman.Catalog
	busy     map[string]bool
	progress map[string]string
	deferred map[string]bool
}

func newExtmanPageState(w *SettingsWindow) *extmanPageState {
	es := &extmanPageState{
		w:        w,
		items:    ui.NewSignalFunc([]ExtensionItemView{}, nil),
		checking: ui.NewSignal(false),
		status:   ui.NewSignal(""),
		errMsg:   ui.NewSignal(""),
		catalog:  extman.BuiltinCatalog(),
		busy:     make(map[string]bool),
		progress: make(map[string]string),
		deferred: make(map[string]bool),
	}
	es.refresh()
	return es
}

func (es *extmanPageState) refresh() []ExtensionItemView {
	es.mu.Lock()
	cat := es.catalog
	busy := maps.Clone(es.busy)
	prog := maps.Clone(es.progress)
	deferred := maps.Clone(es.deferred)
	es.mu.Unlock()

	mgr := es.w.deps.ExtMan
	platform := extman.CurrentPlatform()
	appVer := "0.2.0"
	abi := 1
	if mgr != nil {
		platform = mgr.Platform()
		appVer = mgr.AppVersion()
		abi = mgr.ABI()
	}

	out := make([]ExtensionItemView, 0, len(managedExtensionIDs))
	for _, id := range managedExtensionIDs {
		item := ExtensionItemView{
			ID:       id,
			ABI:      abi,
			Busy:     busy[id],
			Progress: prog[id],
			Deferred: deferred[id],
		}
		if mgr != nil {
			inst, err := mgr.Installed(id)
			if err == nil {
				item.Installed = true
				item.InstalledVersion = inst.Descriptor.Version
				item.ABI = inst.Descriptor.ABI
			}
			if manager := es.w.deps.Plugins; manager != nil && (err == nil || errors.Is(err, fs.ErrNotExist)) {
				manager.SyncBuiltinPackage(id, item.InstalledVersion)
			}
		}
		if desc, err := cat.Select(id, platform, appVer, abi); err == nil {
			item.AvailableVersion = desc.Version
			item.ABI = desc.ABI
			item.CanInstallOnline = true
			if item.Installed && desc.Version != "" && desc.Version != item.InstalledVersion {
				item.HasUpdate = true
			}
		}
		out = append(out, item)
	}
	es.items.Set(out)
	return out
}

// RefreshExtensions refreshes the live installed/catalog state for all managed extensions.
func (ps *PluginPageState) RefreshExtensions() []ExtensionItemView {
	if ps == nil || ps.ext == nil {
		return nil
	}
	items := ps.ext.refresh()
	ps.RefreshInstalled()
	return items
}

// Extensions returns the current snapshot of managed on-demand extensions.
func (ps *PluginPageState) Extensions() []ExtensionItemView {
	if ps == nil || ps.ext == nil {
		return nil
	}
	return ps.ext.items.Peek()
}

// CheckExtensionUpdates fetches the latest extension catalog and flags available updates.
func (ps *PluginPageState) CheckExtensionUpdates(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	mgr := ps.w.deps.ExtMan
	if mgr == nil {
		err := errors.New(i18n.T("settings.plugin.extUnavailable"))
		ps.ext.errMsg.Set(err.Error())
		return err
	}
	catalog, warn := mgr.Catalog(ctx)
	ps.ext.mu.Lock()
	ps.ext.catalog = catalog
	ps.ext.mu.Unlock()
	items := ps.ext.refresh()

	if warn != nil {
		ps.ext.errMsg.Set(i18n.Tf("settings.plugin.extCatalogErr", map[string]any{"err": warn.Error()}))
		return warn
	}
	ps.ext.errMsg.Set("")
	updates := 0
	for _, it := range items {
		if it.HasUpdate {
			updates++
		}
	}
	if updates > 0 {
		ps.ext.status.Set(i18n.Tf("settings.plugin.extUpdatesAvailable", map[string]any{"count": updates}))
	} else {
		ps.ext.status.Set(i18n.T("settings.plugin.extUpToDate"))
	}
	return nil
}

// InstallExtension installs or updates a managed extension by ID from the catalog.
func (ps *PluginPageState) InstallExtension(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	mgr := ps.w.deps.ExtMan
	if mgr == nil {
		err := errors.New(i18n.T("settings.plugin.extUnavailable"))
		ps.ext.errMsg.Set(err.Error())
		return err
	}

	ps.ext.mu.Lock()
	ps.ext.busy[id] = true
	ps.ext.progress[id] = i18n.T("settings.plugin.extPreparing")
	cat := ps.ext.catalog
	ps.ext.mu.Unlock()
	ps.postMain(func() {
		ps.ext.errMsg.Set("")
		ps.ext.refresh()
	})
	defer func() {
		ps.ext.mu.Lock()
		delete(ps.ext.busy, id)
		delete(ps.ext.progress, id)
		ps.ext.mu.Unlock()
		ps.postMain(func() { ps.ext.refresh() })
	}()

	desc, err := cat.Select(id, mgr.Platform(), mgr.AppVersion(), mgr.ABI())
	if err != nil {
		if fetched, fetchErr := mgr.Catalog(ctx); fetchErr == nil {
			ps.ext.mu.Lock()
			ps.ext.catalog = fetched
			ps.ext.mu.Unlock()
			desc, err = fetched.Select(id, mgr.Platform(), mgr.AppVersion(), mgr.ABI())
		}
	}
	if err != nil {
		ps.postMain(func() { ps.ext.errMsg.Set(err.Error()) })
		return err
	}

	_, previousErr := mgr.Installed(id)
	installed, err := mgr.Install(ctx, desc, func(done, total int64) {
		msg := i18n.Tf("settings.network.ytdlpDownloadedMB", map[string]any{
			"mb": fmt.Sprintf("%.1f", float64(done)/(1024*1024)),
		})
		if total > 0 {
			msg = i18n.Tf("settings.network.ytdlpDownloadingPct", map[string]any{
				"pct":   fmt.Sprintf("%.0f", float64(done)*100/float64(total)),
				"done":  fmt.Sprintf("%.1f", float64(done)/(1024*1024)),
				"total": fmt.Sprintf("%.1f", float64(total)/(1024*1024)),
			})
		}
		ps.ext.mu.Lock()
		ps.ext.progress[id] = msg
		ps.ext.mu.Unlock()
		ps.postMain(func() { ps.ext.refresh() })
	})
	if err != nil {
		ps.postMain(func() { ps.ext.errMsg.Set(err.Error()) })
		return err
	}

	ps.ext.mu.Lock()
	if installed.Deferred {
		ps.ext.deferred[id] = true
	} else {
		delete(ps.ext.deferred, id)
	}
	ps.ext.mu.Unlock()
	ps.postMain(func() {
		if installed.Deferred {
			ps.ext.status.Set(i18n.Tf("settings.plugin.extDeferred", map[string]any{"name": extensionDisplayName(id)}))
		} else {
			ps.ext.status.Set(i18n.Tf("settings.plugin.extInstalledMsg", map[string]any{"name": extensionDisplayName(id), "version": installed.Descriptor.Version}))
		}
		ps.ext.errMsg.Set("")
		ps.ext.refresh()
		if errors.Is(previousErr, fs.ErrNotExist) && !installed.Deferred && ps.w.deps.Plugins != nil {
			_ = ps.w.deps.Plugins.Enable(id)
		}
		ps.RefreshInstalled()
		if ps.w.deps.OnExtensionsChanged != nil {
			ps.w.deps.OnExtensionsChanged()
		}
	})
	return nil
}

// ImportExtensionZip matches a local .zip archive against the extension catalog and installs it offline.
func (ps *PluginPageState) ImportExtensionZip(ctx context.Context, archivePath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	mgr := ps.w.deps.ExtMan
	if mgr == nil {
		err := errors.New(i18n.T("settings.plugin.extUnavailable"))
		ps.ext.errMsg.Set(err.Error())
		return err
	}
	ps.ext.mu.Lock()
	cat := ps.ext.catalog
	ps.ext.mu.Unlock()

	desc, err := mgr.MatchArchiveDescriptor(cat, archivePath)
	if err != nil {
		if fetched, fetchErr := mgr.Catalog(ctx); fetchErr == nil {
			ps.ext.mu.Lock()
			ps.ext.catalog = fetched
			ps.ext.mu.Unlock()
			desc, err = mgr.MatchArchiveDescriptor(fetched, archivePath)
		}
	}
	if err != nil {
		ps.postMain(func() {
			ps.ext.errMsg.Set(i18n.Tf("settings.plugin.extImportErr", map[string]any{"err": err.Error()}))
		})
		return err
	}
	return ps.ImportExtensionZipWithDescriptor(ctx, desc, archivePath)
}

// ImportExtensionZipWithDescriptor installs a local .zip archive using a known trusted descriptor.
func (ps *PluginPageState) ImportExtensionZipWithDescriptor(ctx context.Context, desc extman.Descriptor, archivePath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	mgr := ps.w.deps.ExtMan
	if mgr == nil {
		err := errors.New(i18n.T("settings.plugin.extUnavailable"))
		ps.ext.errMsg.Set(err.Error())
		return err
	}
	_, previousErr := mgr.Installed(desc.ID)
	installed, err := mgr.InstallFromFile(ctx, desc, archivePath)
	if err != nil {
		ps.postMain(func() {
			ps.ext.errMsg.Set(i18n.Tf("settings.plugin.extImportErr", map[string]any{"err": err.Error()}))
		})
		return err
	}
	ps.ext.mu.Lock()
	if installed.Deferred {
		ps.ext.deferred[desc.ID] = true
	} else {
		delete(ps.ext.deferred, desc.ID)
	}
	ps.ext.mu.Unlock()
	ps.postMain(func() {
		ps.ext.status.Set(i18n.Tf("settings.plugin.extInstalledMsg", map[string]any{"name": extensionDisplayName(desc.ID), "version": installed.Descriptor.Version}))
		ps.ext.errMsg.Set("")
		ps.ext.refresh()
		if errors.Is(previousErr, fs.ErrNotExist) && !installed.Deferred && ps.w.deps.Plugins != nil {
			_ = ps.w.deps.Plugins.Enable(desc.ID)
		}
		ps.RefreshInstalled()
		if ps.w.deps.OnExtensionsChanged != nil {
			ps.w.deps.OnExtensionsChanged()
		}
	})
	return nil
}

// RemoveExtension uninstalls a managed extension by ID.
func (ps *PluginPageState) RemoveExtension(id string) error {
	mgr := ps.w.deps.ExtMan
	if mgr == nil {
		err := errors.New(i18n.T("settings.plugin.extUnavailable"))
		ps.ext.errMsg.Set(err.Error())
		return err
	}
	if err := mgr.Remove(id); err != nil && !errors.Is(err, fs.ErrNotExist) {
		ps.ext.errMsg.Set(err.Error())
		return err
	}
	ps.ext.mu.Lock()
	delete(ps.ext.deferred, id)
	ps.ext.mu.Unlock()
	ps.ext.status.Set(i18n.Tf("settings.plugin.extRemovedMsg", map[string]any{"name": extensionDisplayName(id)}))
	ps.ext.errMsg.Set("")
	ps.ext.refresh()
	ps.RefreshInstalled()
	if ps.w.deps.OnExtensionsChanged != nil {
		ps.w.deps.OnExtensionsChanged()
	}
	return nil
}

func extensionDisplayName(id string) string {
	switch id {
	case extman.YTDLP:
		return i18n.T("settings.plugin.ext.ytdlp.name")
	case extman.HDRScopes:
		return i18n.T("settings.plugin.ext.hdrScopes.name")
	default:
		return id
	}
}

func extensionDisplayDesc(id string) string {
	switch id {
	case extman.YTDLP:
		return i18n.T("settings.plugin.ext.ytdlp.desc")
	case extman.HDRScopes:
		return i18n.T("settings.plugin.ext.hdrScopes.desc")
	default:
		return ""
	}
}

func (w *SettingsWindow) renderExtensionStoreActions(rc *renderCtx) {
	ps := w.pluginState
	es := ps.ext
	if w.deps.ExtMan == nil {
		return
	}
	ui.Button(i18n.T("settings.plugin.extInstallZip")).
		Label(i18n.T("settings.plugin.extInstallZip")).
		Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
		Disabled(func() bool { return w.deps.ExtMan == nil }).
		OnClick(func() {
			if !mygo.App.IsReady() {
				return
			}
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent:  w.Window(),
					Title:   i18n.T("settings.plugin.extInstallZipTitle"),
					Filters: []mygo.FileFilter{{Name: i18n.T("settings.plugin.extZipFilter"), Extensions: []string{"zip"}}},
				})
				if err != nil || len(paths) == 0 || paths[0] == "" {
					return
				}
				_ = ps.ImportExtensionZip(context.Background(), paths[0])
			}()
		})

	ui.Button(func() string {
		if es.checking.Get() {
			return i18n.T("settings.plugin.extChecking")
		}
		return i18n.T("settings.plugin.extCheckUpdates")
	}).
		Label(i18n.T("settings.plugin.extCheckUpdates")).
		Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
		Disabled(func() bool { return es.checking.Get() || w.deps.ExtMan == nil }).
		OnClick(func() {
			if es.checking.Peek() {
				return
			}
			es.checking.Set(true)
			if !mygo.App.IsReady() {
				_ = ps.CheckExtensionUpdates(context.Background())
				es.checking.Set(false)
				return
			}
			go func() {
				_ = ps.CheckExtensionUpdates(context.Background())
				ps.postMain(func() { es.checking.Set(false) })
			}()
		})
}
