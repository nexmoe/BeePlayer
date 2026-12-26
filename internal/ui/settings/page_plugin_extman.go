package settings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

var managedExtensionIDs = []string{
	extman.YTDLP,
	extman.Drives,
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
			if inst, err := mgr.Installed(id); err == nil {
				item.Installed = true
				item.InstalledVersion = inst.Descriptor.Version
				item.ABI = inst.Descriptor.ABI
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
	return ps.ext.refresh()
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
	if ps.w.deps.OnExtensionsChanged != nil {
		ps.w.deps.OnExtensionsChanged()
	}
	return nil
}

func extensionDisplayName(id string) string {
	switch id {
	case extman.YTDLP:
		return i18n.T("settings.plugin.ext.ytdlp.name")
	case extman.Drives:
		return i18n.T("settings.plugin.ext.drives.name")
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
	case extman.Drives:
		return i18n.T("settings.plugin.ext.drives.desc")
	case extman.HDRScopes:
		return i18n.T("settings.plugin.ext.hdrScopes.desc")
	default:
		return ""
	}
}

func extensionIconName(id string) string {
	switch id {
	case extman.YTDLP:
		return "download"
	case extman.Drives:
		return "server"
	case extman.HDRScopes:
		return "gauge"
	default:
		return "toolbox"
	}
}

func (w *SettingsWindow) buildExtensionsSection() *Section {
	return &Section{
		ID:    sectionID(PagePlugin, "Extensions"),
		Title: i18n.T("settings.plugin.sec.extensions"),
		Items: []*Item{
			CustomRow(
				"",
				"",
				func(rc *renderCtx) { w.renderExtensionsCardBody(rc) },
				"extensions", "extman", "yt-dlp", "drives", "openlist", "hdr-scopes", "zip", "offline",
				extman.YTDLP, extman.Drives, extman.HDRScopes,
				i18n.T("settings.plugin.extManage"),
				i18n.T("settings.plugin.extManageDesc"),
				i18n.T("settings.plugin.ext.ytdlp.name"),
				i18n.T("settings.plugin.ext.drives.name"),
				i18n.T("settings.plugin.ext.hdrScopes.name"),
			).WithFullWidth(),
		},
	}
}

func (w *SettingsWindow) renderExtensionsCardBody(rc *renderCtx) {
	ps := w.pluginState
	es := ps.ext
	ps.bindUIContext(ui.Current())

	lookup := func(id string) ExtensionItemView {
		for _, it := range es.items.Get() {
			if it.ID == id {
				return it
			}
		}
		return ExtensionItemView{ID: id, ABI: 1}
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Compact header bar: summary + Check Updates + Install from .zip…
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
				kubaiLineIconView("toolbox", 15, 1.65, kubaiMutedIconColor)
				ui.Text(i18n.T("settings.plugin.extManageDesc")).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(11.5),
					s.LineHeight(1.35),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.Button(i18n.T("settings.plugin.extInstallZip")).
					Label(i18n.T("settings.plugin.extInstallZip")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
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
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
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
			})
		})

		ui.Show(func() bool { return es.status.Get() != "" }, func() {
			renderPluginBanner(rc, es.status, false, func() { es.status.Set("") })
		})
		ui.Show(func() bool { return es.errMsg.Get() != "" }, func() {
			renderPluginBanner(rc, es.errMsg, true, func() { es.errMsg.Set("") })
		})

		// Full-width single-column Kubai Studio list rows separated by 1 DIP hairline dividers
		ui.Column().
			Role(ui.RoleNone).
			Label("Managed Extensions List").
			Style(
				s.Width(s.Fill),
				s.Radius(10),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
			for i, extID := range managedExtensionIDs {
				id := extID
				title := extensionDisplayName(id)
				desc := extensionDisplayDesc(id)

				if i > 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(0, 14, 0, 58)).Children(func() {
						ui.Divider().
							Role(ui.RoleNone).
							Label("Extension Hairline " + id).
							Style(s.Dynamic(func() s.Attr {
								return s.Background(rc.sc().hairline)
							}))
					})
				}

				ui.Row().
					Role(ui.RoleNone).
					Label("Extension Row " + id).
					Style(
						s.Width(s.Fill),
						s.Padding(12, 14),
						s.Align(s.Center),
						s.Gap(12),
						ui.Animate(settingsRowTransition),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(rc.sc().hoverBg))
						}),
					).
					Children(func() {
						// Left: 32x32 rounded tileSurface icon box with centered Kubai line icon
						ui.Box().
							Role(ui.RoleNone).
							Label("Extension Icon " + id).
							Style(
								s.Width(32),
								s.Height(32),
								s.Radius(8),
								s.BorderWidth(1),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
								}),
							).Children(func() {
							kubaiLineIconView(extensionIconName(id), 16, 1.65, kubaiMutedIconColor)
						})

						// Middle: Bold name + version/ABI & status pills on line 1, clear full description on line 2
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
								ui.Text(title).Style(
									s.FontSize(13),
									s.FontWeight(s.Semibold),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
								)

								ui.Badge(func() string {
									it := lookup(id)
									if it.Installed && it.InstalledVersion != "" {
										return fmt.Sprintf("v%s · ABI %d", it.InstalledVersion, it.ABI)
									}
									return fmt.Sprintf("ABI %d", it.ABI)
								}).Style(kubaiBadgeStyle(rc.sc, ""), s.Height(20), s.FontSize(11), s.Padding(0, 7))

								ui.Badge(func() string {
									it := lookup(id)
									switch {
									case it.Busy:
										return i18n.T("win.subChooser.downloading")
									case it.HasUpdate:
										return i18n.T("settings.plugin.extStatusUpdate")
									case it.Installed:
										return i18n.T("common.installed")
									default:
										return i18n.T("common.notInstalled")
									}
								}).Style(
									s.Height(20),
									s.Padding(0, 7),
									s.Radius(999),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.FontSize(11),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.Dynamic(func() s.Attr {
										sc := rc.sc()
										it := lookup(id)
										switch {
										case it.HasUpdate:
											return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
										case it.Installed:
											return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
										default:
											return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
										}
									}),
								)
							})

							ui.Text(func() string {
								it := lookup(id)
								if it.Progress != "" {
									return it.Progress
								}
								if it.Deferred {
									return i18n.T("settings.plugin.extDeferredHint")
								}
								return desc
							}).Style(
								s.FontSize(11.5),
								s.LineHeight(1.4),
								s.Dynamic(func() s.Attr {
									it := lookup(id)
									if it.Progress != "" {
										return s.TextColor(rc.sc().brand)
									}
									return s.TextColor(rc.sc().textSecondary)
								}),
							)
						})

						// Right: crisp primary Install/Update and danger Remove buttons
						ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
							ui.Show(func() bool {
								it := lookup(id)
								return !it.Installed || it.HasUpdate
							}, func() {
								ui.PrimaryButton(func() string {
									if lookup(id).HasUpdate {
										return i18n.T("settings.network.ytdlpUpdate")
									}
									return i18n.T("common.install")
								}).
									Label(func() string {
										if lookup(id).HasUpdate {
											return i18n.Tf("settings.plugin.extUpdateLabel", map[string]any{"name": title})
										}
										return i18n.Tf("settings.plugin.extInstallLabel", map[string]any{"name": title})
									}).
									Style(kubaiPrimaryBtnStyle(rc.sc), s.Height(28), s.MinHeight(28), s.Padding(0, 12), s.FontSize(12)).
									Disabled(func() bool {
										it := lookup(id)
										return it.Busy || w.deps.ExtMan == nil
									}).
									OnClick(func() {
										if !mygo.App.IsReady() {
											_ = ps.InstallExtension(context.Background(), id)
											return
										}
										go func() {
											_ = ps.InstallExtension(context.Background(), id)
										}()
									})
							})

							ui.Show(func() bool { return lookup(id).Installed }, func() {
								ui.Button(i18n.T("common.remove")).
									Label(i18n.Tf("settings.plugin.extRemoveLabel", map[string]any{"name": title})).
									Style(kubaiDangerBtnStyle(rc.sc), s.Height(28), s.MinHeight(28), s.Padding(0, 10), s.FontSize(12)).
									Disabled(func() bool { return lookup(id).Busy || w.deps.ExtMan == nil }).
									OnClick(func() {
										_ = ps.RemoveExtension(id)
									})
							})
						})
					})
			}
		})
	})
}
