package settings

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	pluginSortDefault = "default"
	pluginSortStars   = "stars"
	pluginSortName    = "name"
)

// PluginPageState manages installed plugins, the built-in Plugin Store catalog,
// and batched GitHub repository star counts.
type PluginPageState struct {
	w            *SettingsWindow
	installed    *ui.Signal[[]*plugin.ManagedPlugin]
	storeEntries *ui.Signal[[]plugin.StoreEntry]
	repoStars    *ui.Signal[map[string]int]
	storeLoading *ui.Signal[bool]
	starsLoading *ui.Signal[bool]
	storeQuery   *ui.Signal[string]
	storeFilter   *ui.Signal[int]             // 0 = All, 1 = Official
	storeSort     *ui.Signal[string]          // default, stars, name
	installingIDs *ui.Signal[map[string]bool] // active concurrent installs by plugin ID
	githubOpen    *ui.Signal[bool]
	githubURL    *ui.Signal[string]
	statusMsg    *ui.Signal[string]
	errorMsg     *ui.Signal[string]
	ext          *extmanPageState

	fetchMu       sync.Mutex
	storeLoaded   bool
	starsLoadedAt time.Time

	postMu sync.Mutex
	uiCtx  *ui.Context
}

func newPluginPageState(w *SettingsWindow) *PluginPageState {
	ps := &PluginPageState{
		w:            w,
		installed:    ui.NewSignalFunc([]*plugin.ManagedPlugin{}, nil),
		storeEntries: ui.NewSignalFunc([]plugin.StoreEntry{}, nil),
		repoStars:    ui.NewSignalFunc(map[string]int{}, nil),
		storeLoading: ui.NewSignal(false),
		starsLoading: ui.NewSignal(false),
		storeQuery:   ui.NewSignal(""),
		storeFilter:   ui.NewSignal(0),
		storeSort:     ui.NewSignal(pluginSortDefault),
		installingIDs: ui.NewSignalFunc(map[string]bool{}, nil),
		githubOpen:    ui.NewSignal(false),
		githubURL:    ui.NewSignal(""),
		statusMsg:    ui.NewSignal(""),
		errorMsg:     ui.NewSignal(""),
	}
	ps.ext = newExtmanPageState(w)
	ps.RefreshInstalled()
	return ps
}

func (ps *PluginPageState) bindUIContext(c *ui.Context) {
	if c == nil {
		return
	}
	ps.postMu.Lock()
	ps.uiCtx = c
	ps.postMu.Unlock()
	ui.OnCleanup(func() {
		ps.postMu.Lock()
		if ps.uiCtx == c {
			ps.uiCtx = nil
		}
		ps.postMu.Unlock()
	})
}

func (ps *PluginPageState) postMain(fn func()) {
	ps.postMu.Lock()
	c := ps.uiCtx
	ps.postMu.Unlock()
	if c != nil {
		c.Post(fn)
		return
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
		return
	}
	ps.postMu.Lock()
	defer ps.postMu.Unlock()
	fn()
}

// RefreshInstalled snapshots installed plugins from plugin.Manager sorted by name.
func (ps *PluginPageState) RefreshInstalled() {
	if ps.w.deps.Plugins == nil {
		ps.installed.Set(nil)
		return
	}
	list := ps.w.deps.Plugins.Plugins()
	slices.SortFunc(list, func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(strings.ToLower(a.Manifest.Name), strings.ToLower(b.Manifest.Name))
	})
	ps.installed.Set(list)
	if ps.w.libraryState != nil {
		ps.w.libraryState.RefreshStats()
	}
}

// FetchStore loads the remote IINA plugin catalog using plugin.StoreClient.
func (ps *PluginPageState) FetchStore(ctx context.Context) ([]plugin.StoreEntry, error) {
	if ps.w.deps.PluginStore == nil {
		return nil, errors.New("plugin store client unavailable")
	}
	entries, err := ps.w.deps.PluginStore.Fetch(ctx)
	if entries != nil {
		ps.storeEntries.Set(entries)
		ps.fetchMu.Lock()
		ps.storeLoaded = true
		ps.fetchMu.Unlock()
	}
	return entries, err
}

// FetchStars loads GitHub star counts for catalog and installed GitHub plugins
// and merges them into the live stars map.
func (ps *PluginPageState) FetchStars(ctx context.Context) (map[string]int, error) {
	store := ps.w.deps.PluginStore
	if store == nil {
		return nil, errors.New("plugin store client unavailable")
	}
	repos := ps.collectGitHubRepos()
	if len(repos) == 0 {
		return map[string]int{}, nil
	}
	fetched, err := store.FetchGitHubStars(ctx, repos)
	if len(fetched) > 0 {
		merged := make(map[string]int, len(ps.repoStars.Peek())+len(fetched))
		maps.Copy(merged, ps.repoStars.Peek())
		maps.Copy(merged, fetched)
		ps.repoStars.Set(merged)
		ps.fetchMu.Lock()
		ps.starsLoadedAt = time.Now()
		ps.fetchMu.Unlock()
	}
	return fetched, err
}

func (ps *PluginPageState) collectGitHubRepos() []string {
	entries := ps.storeEntries.Peek()
	installed := ps.installed.Peek()
	repos := make([]string, 0, len(entries)+len(installed))
	for _, e := range entries {
		if slug, ok := plugin.GitHubRepoSlug(e.URL); ok {
			repos = append(repos, slug)
		}
	}
	for _, p := range installed {
		if p == nil {
			continue
		}
		if slug, ok := plugin.GitHubRepoSlug(p.Manifest.GHRepo); ok {
			repos = append(repos, slug)
		} else if slug, ok := plugin.GitHubRepoSlug(p.Manifest.Author.URL); ok {
			repos = append(repos, slug)
		}
	}
	return repos
}

// EnsureStoreLoaded kicks off an asynchronous catalog + stars load once when
// the user first visits the Plugins page in a running app.
func (ps *PluginPageState) EnsureStoreLoaded() {
	ps.fetchMu.Lock()
	if ps.storeLoaded {
		ps.fetchMu.Unlock()
		return
	}
	ps.storeLoaded = true
	ps.fetchMu.Unlock()
	ps.refreshStoreAsync(false)
}

func (ps *PluginPageState) refreshStoreAsync(forceStars bool) {
	if ps.w.deps.PluginStore == nil {
		return
	}
	go func() {
		ps.postMain(func() {
			ps.storeLoading.Set(true)
			ps.errorMsg.Set("")
		})
		entries, err := ps.w.deps.PluginStore.Fetch(context.Background())
		ps.postMain(func() {
			ps.storeLoading.Set(false)
			if entries != nil {
				ps.storeEntries.Set(entries)
			} else {
				ps.fetchMu.Lock()
				ps.storeLoaded = false
				ps.fetchMu.Unlock()
			}
			if err != nil {
				ps.errorMsg.Set(err.Error())
			} else {
				ps.errorMsg.Set("")
			}
		})

		store := ps.w.deps.PluginStore
		if store == nil || !store.CanFetchGitHubStars() {
			return
		}
		ps.fetchMu.Lock()
		fresh := !forceStars && !ps.starsLoadedAt.IsZero() && time.Since(ps.starsLoadedAt) < 10*time.Minute
		ps.fetchMu.Unlock()
		if fresh {
			return
		}

		repos := ps.collectGitHubRepos()
		if len(repos) == 0 {
			return
		}
		ps.postMain(func() { ps.starsLoading.Set(true) })
		fetched, _ := store.FetchGitHubStars(context.Background(), repos)
		ps.postMain(func() {
			ps.starsLoading.Set(false)
			if len(fetched) > 0 {
				merged := make(map[string]int, len(ps.repoStars.Peek())+len(fetched))
				maps.Copy(merged, ps.repoStars.Peek())
				maps.Copy(merged, fetched)
				ps.repoStars.Set(merged)
				ps.fetchMu.Lock()
				ps.starsLoadedAt = time.Now()
				ps.fetchMu.Unlock()
			}
		})
	}()
}

// InstallLocal installs a local .iinaplgz archive into PluginsDir.
func (ps *PluginPageState) InstallLocal(archivePath string) error {
	if ps.w.deps.PluginsDir == "" {
		return errors.New("plugins directory is not configured")
	}
	dest, err := plugin.InstallPlugin(archivePath, ps.w.deps.PluginsDir)
	if err != nil {
		return err
	}
	ps.pluginInstalled(dest)
	return nil
}

// InstallFromURL installs a package from a GitHub repository or archive URL.
func (ps *PluginPageState) InstallFromURL(ctx context.Context, rawURL string) error {
	store := ps.w.deps.PluginStore
	if store == nil {
		store = &plugin.StoreClient{}
	}
	var dest string
	var err error
	if manager := ps.w.deps.Plugins; manager != nil {
		dest, err = store.InstallManaged(ctx, rawURL, manager)
	} else {
		dest, err = store.Install(ctx, rawURL, ps.w.deps.PluginsDir)
	}
	if err != nil {
		return err
	}
	ps.pluginInstalled(dest)
	return nil
}

func (ps *PluginPageState) isInstalling(id string) bool {
	if id == "" {
		return false
	}
	return ps.installingIDs.Get()[id]
}

func (ps *PluginPageState) beginInstall(id string) bool {
	if id == "" {
		return false
	}
	cur := ps.installingIDs.Peek()
	if cur[id] {
		return false
	}
	next := make(map[string]bool, len(cur)+1)
	maps.Copy(next, cur)
	next[id] = true
	ps.installingIDs.Set(next)
	return true
}

func (ps *PluginPageState) endInstall(id string) {
	if id == "" {
		return
	}
	cur := ps.installingIDs.Peek()
	if !cur[id] {
		return
	}
	next := make(map[string]bool, max(0, len(cur)-1))
	for k, v := range cur {
		if k != id && v {
			next[k] = true
		}
	}
	ps.installingIDs.Set(next)
}

func (ps *PluginPageState) pluginInstalled(dest string) {
	ps.postMain(func() {
		ps.statusMsg.Set(i18n.Tf("settings.plugin.statusInstalled", map[string]any{"dest": dest}))
		ps.errorMsg.Set("")
		if ps.w.deps.OnPluginsChanged != nil {
			ps.w.deps.OnPluginsChanged()
		}
		ps.RefreshInstalled()
	})
}

// Uninstall disables a plugin and removes its installed bundle directory.
func (ps *PluginPageState) Uninstall(p *plugin.ManagedPlugin) error {
	if err := ps.uninstall(p); err != nil {
		return err
	}
	if ps.w.deps.OnPluginsChanged != nil {
		ps.w.deps.OnPluginsChanged()
	}
	ps.RefreshInstalled()
	ps.statusMsg.Set(i18n.Tf("settings.plugin.statusUninstalled", map[string]any{"name": p.Manifest.Name}))
	return nil
}

func (ps *PluginPageState) uninstall(p *plugin.ManagedPlugin) error {
	if p == nil {
		return errors.New("plugin is nil")
	}
	if ps.w.deps.Plugins != nil && p.Enabled {
		if err := ps.w.deps.Plugins.Disable(p.Manifest.Identifier); err != nil {
			return err
		}
	}
	if !p.IsExternal && p.Root != "" {
		if err := os.RemoveAll(p.Root); err != nil {
			return err
		}
	}
	return nil
}

func (w *SettingsWindow) buildPagePlugin() *Page {
	return &Page{
		ID:              PagePlugin,
		Title:           i18n.T("settings.plugin.title"),
		Icon:            "plugins",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PagePlugin, "Installed Plugins"),
				Title: i18n.T("settings.plugin.sec.installedStore"),
				Items: []*Item{
					CustomRow(i18n.T("settings.plugin.manage"),
						i18n.T("settings.plugin.manageDesc"),
						func(rc *renderCtx) { w.renderPluginActionsCard(rc) },
						"plugin store", "iinaplgz", "github", "stars", "repository", "permissions", "devtool", "reload", "uninstall",
					).WithIcon("plugins"),
				},
			},
			w.buildExtensionsSection(),
			{
				ID:    sectionID(PagePlugin, "Browser Extensions"),
				Title: i18n.T("settings.utilities.sec.browserExt"),
				Items: []*Item{
					CustomRow(i18n.T("settings.utilities.browserTitle"),
						i18n.T("settings.utilities.browserDesc"),
						func(rc *renderCtx) {
							ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
								ui.Button(i18n.T("settings.utilities.safariExt")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://beeplayer.org") }()
								})
								ui.Button(i18n.T("settings.utilities.chromeStore")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://chrome.google.com/webstore") }()
								})
								ui.Button(i18n.T("settings.utilities.firefoxAddons")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://addons.mozilla.org") }()
								})
							})
						},
						"browser", "extension", "safari", "chrome", "firefox",
					).WithIcon("external-link"),
				},
			},
			{
				ID:        sectionID(PagePlugin, "Installed Grid"),
				Frameless: true,
				Items: []*Item{
					{
						Render: func(rc *renderCtx) { w.renderInstalledPluginsSection(rc) },
					},
				},
			},
			{
				ID:        sectionID(PagePlugin, "Plugin Store"),
				Frameless: true,
				Items: []*Item{
					{
						Render: func(rc *renderCtx) { w.renderPluginStoreSection(rc) },
					},
				},
			},
		},
	}
}

func (w *SettingsWindow) renderPluginActionsCard(rc *renderCtx) {
	ps := w.pluginState
	ps.bindUIContext(ui.Current())

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Action buttons + compact live counts
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("settings.plugin.installGitHub")).
					Style(
						kubaiPrimaryBtnStyle(rc.sc),
						s.Align(s.Center),
						s.Gap(6),
					).
					OnClick(func() {
						ps.githubURL.Set("")
						ps.githubOpen.Set(true)
					}).
					Children(func() {
						githubMarkIconView(13, s.Dynamic(func() s.Attr {
							return s.TextColor(rc.sc().primaryText)
						}))
						ui.Text(i18n.T("settings.plugin.installGitHub")).Role(ui.RoleNone).Style(
							s.FontSize(12.5),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().primaryText) }),
						)
					})

				ui.Button(i18n.T("settings.plugin.installLocal")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Parent:  w.Window(),
							Title:   i18n.T("settings.plugin.installLocalTitle"),
							Filters: []mygo.FileFilter{{Name: i18n.T("settings.plugin.installLocalTitle"), Extensions: []string{"iinaplgz"}}},
						})
						if err != nil || len(paths) == 0 {
							return
						}
						err = ps.InstallLocal(paths[0])
						if err != nil {
							ps.postMain(func() { ps.errorMsg.Set(err.Error()) })
						}
					}()
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Badge(func() string {
					return i18n.Tf("settings.plugin.installedCount", map[string]any{"count": len(ps.installed.Get())})
				}).Style(
					s.Height(22),
					s.Padding(0, 8),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if len(ps.installed.Get()) > 0 {
							return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
						}
						return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
					}),
				)

				ui.Show(func() bool { return len(ps.storeEntries.Get()) > 0 }, func() {
					ui.Badge(func() string {
						return i18n.Tf("settings.plugin.inStoreCount", map[string]any{"count": len(ps.storeEntries.Get())})
					}).Style(kubaiBadgeStyle(rc.sc, ""))
				})
			})
		})

		// Status / error banners
		ui.Show(func() bool { return ps.statusMsg.Get() != "" }, func() {
			renderPluginBanner(rc, ps.statusMsg, false, func() { ps.statusMsg.Set("") })
		})
		ui.Show(func() bool { return ps.errorMsg.Get() != "" }, func() {
			renderPluginBanner(rc, ps.errorMsg, true, func() { ps.errorMsg.Set("") })
		})
	})

	// Modal: Install from GitHub URL / repo
	studio.Dialog(ps.githubOpen, func() studio.Colors { return toStudioColors(rc.sc()) }, func(panel ui.Element) {
		panel.Label(i18n.T("settings.plugin.githubModalTitle")).Style(s.Width(430), s.Padding(20), s.Gap(12))
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			githubMarkIconView(16, s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }))
			ui.Text(i18n.T("settings.plugin.githubModalTitle")).Style(s.FontSize(15), s.FontWeight(s.Semibold))
		})
		ui.Text(i18n.T("settings.plugin.githubModalDesc")).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
			return s.TextColor(rc.sc().textSecondary)
		}))
		ui.TextInput(ps.githubURL).
			Placeholder(i18n.T("settings.plugin.githubModalPlaceholder")).
			Label(i18n.T("settings.plugin.githubModalTitle")).
			Style(s.Width(s.Fill), kubaiInputStyle(rc.sc)).
			Focus()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(i18n.T("common.cancel")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { ps.githubOpen.Set(false) })
			ui.PrimaryButton(i18n.T("common.install")).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				raw := ps.githubURL.Peek()
				ps.githubOpen.Set(false)
				go func() {
					err := ps.InstallFromURL(context.Background(), raw)
					if err != nil {
						ps.postMain(func() { ps.errorMsg.Set(err.Error()) })
					}
				}()
			})
		})
	})
}

func renderPluginBanner(rc *renderCtx, msg *ui.Signal[string], isErr bool, onDismiss func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(8, 10, 8, 12),
		s.Radius(8),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.Gap(8),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if isErr {
				return s.Of(s.Background(sc.danger.Alpha(0.08)), s.BorderColor(sc.danger.Alpha(0.28)))
			}
			return s.Of(s.Background(sc.positive.Alpha(0.08)), s.BorderColor(sc.positive.Alpha(0.28)))
		}),
	).Children(func() {
		ui.Text(msg).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.FontSize(11.5),
			s.FontWeight(s.Medium),
			s.LineHeight(1.35),
			s.Dynamic(func() s.Attr {
				if isErr {
					return s.TextColor(rc.sc().danger)
				}
				return s.TextColor(rc.sc().positive)
			}),
		)
		ui.ButtonBase().
			Label(i18n.T("settings.plugin.dismissNotice")).
			OnClick(onDismiss).
			Style(
				s.Width(20),
				s.Height(20),
				s.Radius(10),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr { return s.Hover(s.Background(rc.sc().hoverBg)) }),
			).Children(func() {
			kubaiLineIconView("circle-x", 13, 1.75, kubaiSubtleIconColor)
		})
	})
}

func (w *SettingsWindow) renderInstalledPluginsSection(rc *renderCtx) {
	ps := w.pluginState
	c := ui.Current()
	post := ps.postMain

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(8),
			s.Padding(0, 0, 0, settingsCardInnerRailX),
		).Children(func() {
			ui.Text(i18n.T("settings.plugin.installedHeading")).Style(
				s.FontSize(12),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(0.3),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
			ui.Badge(func() string {
				return strconv.Itoa(len(ps.installed.Get()))
			}).Style(kubaiBadgeStyle(rc.sc, ""))
		})

		ui.Dynamic(func() {
			list := ps.installed.Get()
			if len(list) == 0 {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(12, 16),
					s.Radius(12),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Gap(10),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					kubaiPageIconView("plugins", 18, nil)
					ui.Text(i18n.T("settings.plugin.noInstalled")).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(12),
						s.LineHeight(1.4),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})
				return
			}

			storeByID := make(map[string]plugin.StoreEntry, len(ps.storeEntries.Get()))
			for _, e := range ps.storeEntries.Get() {
				storeByID[e.ID] = e
			}

			ui.Box().
				Role(ui.RoleNone).
				Label("Installed Plugins Grid").
				Style(
					s.Width(s.Fill),
					s.Columns(s.RepeatAutoFill(s.Fr(1).Min(268))),
					s.Gap(12),
					s.Align(s.Stretch),
					s.JustifyItems(s.Stretch),
				).Children(func() {
				for _, item := range list {
					plug := item
					rawRepo := installedPluginRepo(plug, storeByID)
					w.renderInstalledPluginCard(rc, c, post, plug, rawRepo)
				}
			})
		})
	})
}

func installedPluginRepo(plug *plugin.ManagedPlugin, storeByID map[string]plugin.StoreEntry) string {
	if plug == nil {
		return ""
	}
	if strings.TrimSpace(plug.Manifest.GHRepo) != "" {
		return plug.Manifest.GHRepo
	}
	if entry, ok := storeByID[plug.Manifest.Identifier]; ok && entry.URL != "" {
		return entry.URL
	}
	if _, ok := plugin.GitHubRepoSlug(plug.Manifest.Author.URL); ok {
		return plug.Manifest.Author.URL
	}
	return ""
}

func (w *SettingsWindow) renderInstalledPluginCard(rc *renderCtx, c *ui.Context, post func(func()), plug *plugin.ManagedPlugin, rawRepo string) {
	ps := w.pluginState
	enSig := ui.NewSignal(plug.Enabled)
	busy := ui.NewSignal(false)
	ui.Watch(enSig.Get, func(on, prev bool) {
		if on == prev || w.deps.Plugins == nil || busy.Peek() {
			return
		}
		busy.Set(true)
		go func() {
			var err error
			if on {
				err = w.deps.Plugins.Enable(plug.Manifest.Identifier)
			} else {
				err = w.deps.Plugins.Disable(plug.Manifest.Identifier)
			}
			post(func() {
				if err != nil {
					ps.errorMsg.Set(err.Error())
				} else if w.deps.OnPluginsChanged != nil {
					w.deps.OnPluginsChanged()
				}
				ps.RefreshInstalled()
				busy.Set(false)
			})
		}()
	})

	ui.Column().
		Role(ui.RoleNone).
		Label("Installed Card " + plug.Manifest.Identifier).
		Style(
			pluginGridCardStyle(rc.sc),
		).Children(func() {
		// Header: Title + version + Dev + Enable toggle
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(plug.Manifest.Name).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.MinWidth(0),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				ui.Badge("v" + plug.Manifest.Version).Style(kubaiCompactBadgeStyle(rc.sc, ""))
				if plug.IsExternal {
					ui.Badge(i18n.T("settings.plugin.devBadge")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
				}
			})
			ui.Switch(enSig, "").Label(i18n.Tf("settings.plugin.enableItem", map[string]any{"name": plug.Manifest.Name})).Disabled(busy)
		})

		// Repo chip + stars OR author/id fallback
		if rawRepo != "" {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start)).Children(func() {
					renderRepoLinkChip(rc, c, rawRepo)
				})
				renderStarPill(rc, ps, rawRepo)
			})
		} else {
			meta := plug.Manifest.Identifier
			if plug.Manifest.Author.Name != "" {
				meta = plug.Manifest.Author.Name + " · " + meta
			}
			ui.Text(meta).Style(
				s.FontSize(11),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		}

		// Description body
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(34)).Children(func() {
			desc := strings.TrimSpace(plug.Manifest.Description)
			if desc == "" {
				desc = i18n.T("settings.plugin.noDesc")
			}
			ui.Text(desc).Style(
				s.FontSize(12),
				s.LineHeight(1.45),
				s.MaxLines(3),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					if strings.TrimSpace(plug.Manifest.Description) == "" {
						return s.TextColor(rc.sc().textMuted)
					}
					return s.TextColor(rc.sc().textSecondary)
				}),
			)
		})

		// Permissions
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true)).Children(func() {
			if len(plug.Manifest.Permissions) == 0 {
				ui.Badge(i18n.T("settings.plugin.sandboxed")).Style(kubaiCompactBadgeStyle(rc.sc, ""))
			}
			for _, perm := range plug.Manifest.Permissions {
				ui.Badge(perm).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
			}
		})

		// Hairline + footer actions
		ui.Divider().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			return s.Background(rc.sc().hairline)
		}))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Button(i18n.T("common.reload")).
					Label(i18n.Tf("settings.plugin.reloadItem", map[string]any{"name": plug.Manifest.Name})).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					Disabled(func() bool { return !enSig.Get() || busy.Get() }).
					OnClick(func() {
						if w.deps.Plugins != nil {
							busy.Set(true)
							go func() {
								err := w.deps.Plugins.Reload(plug.Manifest.Identifier)
								post(func() {
									busy.Set(false)
									if err != nil {
										ps.errorMsg.Set(err.Error())
									} else {
										ps.statusMsg.Set(i18n.Tf("settings.plugin.statusReloaded", map[string]any{"name": plug.Manifest.Name}))
										if w.deps.OnPluginsChanged != nil {
											w.deps.OnPluginsChanged()
										}
									}
									ps.RefreshInstalled()
								})
							}()
						}
					})
				ui.Button(i18n.T("settings.plugin.devTool")).
					Label(i18n.Tf("settings.plugin.devToolItem", map[string]any{"name": plug.Manifest.Name})).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						if w.deps.Actions.OpenPluginDevTool != nil {
							w.deps.Actions.OpenPluginDevTool(plug.Manifest.Identifier)
						}
					})
			})
			ui.Button(i18n.T("common.uninstall")).
				Label(i18n.Tf("settings.plugin.uninstallItem", map[string]any{"name": plug.Manifest.Name})).
				Disabled(busy).
				Style(kubaiCompactDangerBtnStyle(rc.sc)).
				OnClick(func() {
					busy.Set(true)
					go func() {
						err := ps.uninstall(plug)
						post(func() {
							busy.Set(false)
							if err != nil {
								ps.errorMsg.Set(err.Error())
								return
							}
							if w.deps.OnPluginsChanged != nil {
								w.deps.OnPluginsChanged()
							}
							ps.RefreshInstalled()
							ps.statusMsg.Set(i18n.Tf("settings.plugin.statusUninstalled", map[string]any{"name": plug.Manifest.Name}))
						})
					}()
				})
		})
	})
}

func (w *SettingsWindow) renderPluginStoreSection(rc *renderCtx) {
	ps := w.pluginState
	c := ui.Current()
	ps.bindUIContext(c)

	sortValues := []string{pluginSortDefault, pluginSortStars, pluginSortName}
	sortLabels := map[string]string{
		pluginSortDefault: i18n.T("settings.plugin.sortFeatured"),
		pluginSortStars:   i18n.T("settings.plugin.sortStars"),
		pluginSortName:    i18n.T("settings.plugin.sortName"),
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Section Header: Title + live count + Sort + Refresh
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.Wrap(true),
			s.Padding(0, 0, 0, settingsCardInnerRailX),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("settings.plugin.storeHeading")).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.3),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				ui.Show(func() bool { return len(ps.storeEntries.Get()) > 0 }, func() {
					ui.Badge(func() string {
						total := len(ps.storeEntries.Get())
						shown := len(ps.filteredStoreEntries(false))
						if shown == total {
							return i18n.Tf("settings.plugin.storeCount", map[string]any{"count": total})
						}
						return i18n.Tf("settings.plugin.storeFilteredCount", map[string]any{"shown": shown, "total": total})
					}).Style(kubaiBadgeStyle(rc.sc, ""))
				})
				ui.Show(ps.starsLoading, func() {
					ui.Text(i18n.T("settings.plugin.syncingStars")).Style(
						s.FontSize(11),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.SelectNamed(ps.storeSort, sortValues, func(v string) string {
					if lbl, ok := sortLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("settings.plugin.sortLabel")).Style(s.MinWidth(124), kubaiSelectStyle(rc.sc))

				ui.Button(func() string {
					if ps.storeLoading.Get() {
						return i18n.T("common.refreshing")
					}
					return i18n.T("common.refresh")
				}).Label(i18n.T("settings.plugin.refreshStore")).Style(kubaiSecondaryBtnStyle(rc.sc)).Disabled(ps.storeLoading).OnClick(func() {
					ps.refreshStoreAsync(true)
				})
			})
		})

		// Search + Filter Toolbar (aligned directly with card grid edges)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
			w.renderStoreSearchField(rc)

			seg := ui.Segmented(ps.storeFilter, i18n.T("common.all"), i18n.T("settings.plugin.filterOfficial"))
			seg.Label(i18n.T("settings.plugin.filterLabel")).Style(kubaiSegmentedStyle(rc.sc), s.NoShrink(true))
			seg.Choice(0).Style(kubaiSegmentItemStyle(rc.sc))
			seg.Choice(1).Style(kubaiSegmentItemStyle(rc.sc))
		})

		// Store Grid / Loading / Empty states
		ui.Dynamic(func() {
			all := ps.storeEntries.Get()
			if ps.storeLoading.Get() && len(all) == 0 {
				renderStoreLoadingGrid(rc)
				return
			}
			if len(all) == 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(28, 20),
					s.Radius(12),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Gap(10),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					kubaiPageIconView("plugins", 26, nil)
					ui.Text(i18n.T("settings.plugin.storeBrowseTitle")).Style(
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					ui.Text(i18n.T("settings.plugin.storeBrowseDesc")).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
					ui.PrimaryButton(i18n.T("settings.plugin.loadStore")).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
						ps.refreshStoreAsync(true)
					})
				})
				return
			}

			sortMode := ps.storeSort.Get()
			shown := ps.filteredStoreEntries(sortMode == pluginSortStars)
			if len(shown) == 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(28, 20),
					s.Radius(12),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					kubaiPageIconView("search", 24, nil)
					ui.Text(i18n.T("settings.plugin.noMatching")).Style(
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					ui.Text(i18n.T("settings.plugin.noMatchingDesc")).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
					ui.Button(i18n.T("settings.plugin.clearFilters")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
						ps.storeQuery.Set("")
						ps.storeFilter.Set(0)
					})
				})
				return
			}

			installedIDs := make(map[string]bool)
			for _, p := range ps.installed.Get() {
				installedIDs[p.Manifest.Identifier] = true
			}

			ui.Box().
				Role(ui.RoleNone).
				Label("Plugin Store Grid").
				Style(
					s.Width(s.Fill),
					s.Columns(s.RepeatAutoFill(s.Fr(1).Min(268))),
					s.Gap(12),
					s.Align(s.Stretch),
					s.JustifyItems(s.Stretch),
				).Children(func() {
				for _, item := range shown {
					entry := item
					already := installedIDs[entry.ID]
					w.renderStorePluginCard(rc, c, entry, already)
				}
			})
		})
	})
}

func (ps *PluginPageState) filteredStoreEntries(sortByStars bool) []plugin.StoreEntry {
	all := ps.storeEntries.Get()
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(ps.storeQuery.Get())))
	onlyOfficial := ps.storeFilter.Get() == 1
	sortMode := ps.storeSort.Get()

	var stars map[string]int
	if sortByStars || sortMode == pluginSortStars {
		stars = ps.repoStars.Get()
	}

	out := make([]plugin.StoreEntry, 0, len(all))
	for _, e := range all {
		if onlyOfficial && !e.IsOfficial() {
			continue
		}
		if len(tokens) > 0 {
			hay := strings.ToLower(e.Name + " " + e.ID + " " + e.Description + " " + e.URL)
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(hay, tok) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, e)
	}

	switch sortMode {
	case pluginSortStars:
		slices.SortStableFunc(out, func(a, b plugin.StoreEntry) int {
			sa, ha := lookupRepoStars(stars, a.URL)
			sb, hb := lookupRepoStars(stars, b.URL)
			if ha != hb {
				if ha {
					return -1
				}
				return 1
			}
			if sa != sb {
				return sb - sa
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	case pluginSortName:
		slices.SortStableFunc(out, func(a, b plugin.StoreEntry) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	}
	return out
}

func (w *SettingsWindow) renderStoreSearchField(rc *renderCtx) {
	ps := w.pluginState
	const (
		iconLeft    = 9
		textPadLeft = 33
	)
	inp := ui.TextInput(ps.storeQuery).
		Search().
		Placeholder(i18n.T("settings.plugin.searchPlaceholder")).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			return true
		})
	inp.Label(i18n.T("settings.plugin.searchStore"))
	inp.Style(
		s.Grow(1),
		s.MinWidth(200),
		s.Height(34),
		s.MinHeight(34),
		s.Padding(6, 26, 6, textPadLeft),
		s.Radius(10),
		s.BorderWidth(1),
		s.FontSize(12.5),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.wellBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.wellHoverBg), s.BorderColor(sc.wellHoverBorder)),
				s.Focused(s.Background(sc.wellFocusBg), s.BorderColor(sc.ring)),
			)
		}),
	)
	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(iconLeft),
				s.Width(18),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			kubaiLineIconView("search", 15, 1.65, kubaiSubtleIconColor)
		})
		ui.Show(func() bool { return ps.storeQuery.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(7),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("settings.plugin.clearSearch")).
					OnClick(func() {
						ps.storeQuery.Set("")
						inp.Focus()
					}).
					Style(
						s.Width(18),
						s.Height(18),
						s.Radius(9),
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
		})
	})
}

func (w *SettingsWindow) renderStorePluginCard(rc *renderCtx, c *ui.Context, entry plugin.StoreEntry, already bool) {
	ps := w.pluginState

	ui.Column().
		Role(ui.RoleNone).
		Label("Store Card " + entry.ID).
		Style(
			pluginGridCardStyle(rc.sc),
		).Children(func() {
		// Header: Title + Stars pill
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(entry.Name).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13.5),
				s.FontWeight(s.Semibold),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
			)
			renderStarPill(rc, ps, entry.URL)
		})

		// Clickable GitHub / Git repository address chip
		if entry.URL != "" {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				renderRepoLinkChip(rc, c, entry.URL)
			})
		}

		// Description body (grows to keep card footers aligned across each grid row)
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(38)).Children(func() {
			desc := strings.TrimSpace(entry.Description)
			if desc == "" {
				desc = i18n.T("settings.plugin.noDesc")
			}
			ui.Text(desc).Style(
				s.FontSize(12),
				s.LineHeight(1.45),
				s.MaxLines(3),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					if strings.TrimSpace(entry.Description) == "" {
						return s.TextColor(rc.sc().textMuted)
					}
					return s.TextColor(rc.sc().textSecondary)
				}),
			)
		})

		// Subtle divider + Footer (Official/ID metadata left, Install/Installed action right)
		ui.Divider().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			return s.Background(rc.sc().hairline)
		}))

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
				if entry.IsOfficial() {
					ui.Badge(i18n.T("settings.plugin.filterOfficial")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
				}
				if entry.ID != "" {
					ui.Text(entry.ID).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(10.5),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				}
			})

			ui.Box().Style(s.NoShrink(true)).Children(func() {
				if already {
					ui.Row().Style(
						s.Height(26),
						s.Padding(0, 9),
						s.Radius(999),
						s.Align(s.Center),
						s.Gap(4),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
						}),
					).Children(func() {
						kubaiLineIconView("check", 12, 2.0, func(bool) s.Color { return rc.sc().positive })
						ui.Text(i18n.T("common.installed")).Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().positive) }),
						)
					})
					return
				}

				ui.PrimaryButton(func() string {
					if ps.isInstalling(entry.ID) {
						return i18n.T("common.installing")
					}
					return i18n.T("common.install")
				}).
					Label(i18n.Tf("settings.plugin.installItem", map[string]any{"name": entry.Name})).
					Disabled(func() bool { return ps.isInstalling(entry.ID) }).
					Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
					OnClick(func() {
						if !ps.beginInstall(entry.ID) {
							return
						}
						go func() {
							err := ps.InstallFromURL(context.Background(), entry.URL)
							ps.postMain(func() {
								ps.endInstall(entry.ID)
								if err != nil {
									ps.errorMsg.Set(err.Error())
								}
							})
						}()
					})
			})
		})
	})
}

func renderRepoLinkChip(rc *renderCtx, c *ui.Context, rawURL string) {
	browseURL := plugin.RepoBrowseURL(rawURL)
	displayAddr := plugin.RepoDisplayAddress(rawURL)
	if displayAddr == "" {
		return
	}
	_, isGH := plugin.GitHubRepoSlug(rawURL)

	btn := ui.ButtonBase().
		Role(ui.RoleLink).
		Label(i18n.Tf("settings.plugin.openTarget", map[string]any{"target": displayAddr})).
		Tooltip(i18n.Tf("settings.plugin.openTarget", map[string]any{"target": browseURL})).
		Style(
			s.MinWidth(0),
			s.MaxWidth(s.Fill),
			s.Padding(3, 7),
			s.Radius(6),
			s.Align(s.Center),
			s.Gap(5),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(
					s.Background(sc.tileSurface),
					s.TextColor(sc.textSecondary),
					s.Hover(s.Background(sc.mutedBg), s.TextColor(sc.textPrimary)),
				)
			}),
		).
		OnClick(func() {
			if browseURL != "" && ui.SafeToOpen(browseURL) && c != nil {
				c.OpenURL(browseURL)
			}
		})

	btn.Children(func() {
		if isGH {
			githubMarkIconView(11.5, s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textSecondary)
			}))
		} else {
			kubaiLineIconView("link", 11.5, 1.75, kubaiMutedIconColor)
		}
		ui.Text(displayAddr).
			Role(ui.RoleNone).
			Style(
				s.MinWidth(0),
				s.FontSize(11),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.Ellipsis("…"),
			)
		kubaiLineIconView("external-link", 10.5, 1.75, kubaiSubtleIconColor)
	})
}

func renderStarPill(rc *renderCtx, ps *PluginPageState, rawURL string) {
	slug, isGH := plugin.GitHubRepoSlug(rawURL)
	if !isGH {
		return
	}
	key := strings.ToLower(slug)

	ui.Dynamic(func() {
		stars := ps.repoStars.Get()
		count, ok := stars[key]
		loading := ps.starsLoading.Get()
		if !ok && !loading {
			return
		}

		label := "…"
		tip := i18n.T("settings.plugin.loadingStars")
		if ok {
			label = formatStarCount(count)
			tip = i18n.Tf("settings.plugin.starsTooltip", map[string]any{"count": count})
		}

		ui.Row().
			Role(ui.RoleNone).
			Label("Stars " + slug).
			Tooltip(tip).
			Style(
				s.Height(22),
				s.Padding(0, 7),
				s.Radius(999),
				s.BorderWidth(1),
				s.Align(s.Center),
				s.Gap(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
			starFilledIconView(11, s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if ok {
					return s.TextColor(sc.warning)
				}
				return s.TextColor(sc.textMuted)
			}))
			ui.Text(label).Style(
				s.FontSize(11),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					if ok {
						return s.TextColor(sc.textPrimary)
					}
					return s.TextColor(sc.textMuted)
				}),
			)
		})
	})
}

func renderStoreLoadingGrid(rc *renderCtx) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("Plugin Store Loading Grid").
			Style(
				s.Width(s.Fill),
				s.Columns(s.RepeatAutoFill(s.Fr(1).Min(268))),
				s.Gap(12),
			).Children(func() {
			for range 4 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Height(148),
					s.Padding(14, 16),
					s.Radius(12),
					s.BorderWidth(1),
					s.Gap(10),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Width(120), s.Height(14), s.Radius(4), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
						ui.Box().Style(s.Width(44), s.Height(20), s.Radius(999), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
					})
					ui.Box().Style(s.Width(176), s.Height(18), s.Radius(6), s.Dynamic(func() s.Attr { return s.Background(rc.sc().tileSurface) }))
					ui.Box().Style(s.Width(s.Fill), s.Height(12), s.Radius(4), s.Dynamic(func() s.Attr { return s.Background(rc.sc().tileSurface) }))
					ui.Box().Style(s.Width(190), s.Height(12), s.Radius(4), s.Dynamic(func() s.Attr { return s.Background(rc.sc().tileSurface) }))
				})
			}
		})
		ui.Text(i18n.T("settings.plugin.loadingCatalog")).Style(
			s.FontSize(12),
			s.Padding(0, 0, 0, settingsCardInnerRailX),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
		)
	})
}

func pluginGridCardStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(14, 16, 12, 16),
		s.Radius(12),
		s.BorderWidth(1),
		s.Gap(9),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if sc.dark {
				return s.Of(
					s.Background(sc.cardBg),
					s.BorderColor(sc.cardBorder),
					s.Hover(s.BorderColor(sc.wellHoverBorder)),
				)
			}
			return s.Of(
				s.Background(sc.cardBg),
				s.BorderColor(sc.cardBorder),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow}),
				s.Hover(s.BorderColor(sc.wellHoverBorder)),
			)
		}),
	)
}

func kubaiCompactBadgeStyle(colors func() kubaiColors, tone string) s.Attr {
	return s.Of(
		s.Height(20),
		s.Padding(0, 7),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.FontSize(10.5),
		s.FontWeight(s.Medium),
		s.FontFeatures("tnum"),
		s.Dynamic(func() s.Attr {
			sc := colors()
			switch tone {
			case "brand":
				return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
			case "positive":
				return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
			case "danger":
				return s.Of(s.Background(sc.danger.Alpha(0.14)), s.TextColor(sc.danger))
			default:
				return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
			}
		}),
	)
}

func kubaiCompactPrimaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiPrimaryBtnStyle(colors),
		s.Height(26),
		s.MinHeight(26),
		s.Padding(0, 11),
		s.Radius(7),
		s.FontSize(12),
	)
}

func kubaiCompactSecondaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiSecondaryBtnStyle(colors),
		s.Height(26),
		s.MinHeight(26),
		s.Padding(0, 10),
		s.Radius(7),
		s.FontSize(12),
	)
}

func kubaiCompactDangerBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiDangerBtnStyle(colors),
		s.Height(26),
		s.MinHeight(26),
		s.Padding(0, 10),
		s.Radius(7),
		s.FontSize(12),
	)
}

func lookupRepoStars(stars map[string]int, rawURL string) (int, bool) {
	if len(stars) == 0 {
		return 0, false
	}
	slug, ok := plugin.GitHubRepoSlug(rawURL)
	if !ok {
		return 0, false
	}
	n, found := stars[strings.ToLower(slug)]
	return n, found
}

func formatStarCount(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 1000000 {
		v := float64(n) / 1000.0
		formatted := fmt.Sprintf("%.1f", v)
		formatted = strings.TrimSuffix(formatted, ".0")
		return formatted + "k"
	}
	v := float64(n) / 1000000.0
	formatted := fmt.Sprintf("%.1f", v)
	formatted = strings.TrimSuffix(formatted, ".0")
	return formatted + "m"
}

func formatExactInt(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
