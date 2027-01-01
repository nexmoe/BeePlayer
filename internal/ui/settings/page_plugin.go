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
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	pluginSortDefault   = "default"
	pluginSortDownloads = "downloads"
	pluginSortStars     = "stars"
	pluginSortUpdated   = "updated"
	pluginSortName      = "name"
)

// PluginPageState manages installed plugins, the built-in Plugin Store catalog,
// and GitHub repository statistics (stars, downloads, versions, forks, updates).
type PluginPageState struct {
	w              *SettingsWindow
	installed      *ui.Signal[[]*plugin.ManagedPlugin]
	builtinCatalog *ui.Signal[[]*plugin.ManagedPlugin]
	storeEntries   *ui.Signal[[]plugin.StoreEntry]
	repoStars      *ui.Signal[map[string]int]
	repoStats      *ui.Signal[map[string]plugin.GitHubRepoStats]
	storeLoading   *ui.Signal[bool]
	starsLoading   *ui.Signal[bool]
	storeQuery     *ui.Signal[string]
	storeCategory  *ui.Signal[int]
	storeFilter    *ui.Signal[int]             // 0 = All, 1 = Official
	storeSort      *ui.Signal[string]          // default, downloads, stars, updated, name
	installingIDs  *ui.Signal[map[string]bool] // active concurrent installs by plugin ID
	githubOpen     *ui.Signal[bool]
	githubURL      *ui.Signal[string]
	statusMsg      *ui.Signal[string]
	errorMsg       *ui.Signal[string]
	ext            *extmanPageState

	pageSheetOpen    *ui.Signal[bool]
	pageSheetTitle   *ui.Signal[string]
	pageSheetPlugin  *ui.Signal[string]
	pageSheetPath    *ui.Signal[string]
	pageSheetIsPrefs *ui.Signal[bool]
	pageSheetHost    *ui.Signal[*pluginui.WebViewSurfaceHost]
	pageSheetWebView *ui.Signal[*mygo.WebView]
	pageSheetErr     *ui.Signal[string]

	permDiffOpen      *ui.Signal[bool]
	permDiffPluginID  *ui.Signal[string]
	permDiffResult    *ui.Signal[plugin.PermissionDiff]
	permDiffOnApprove func()

	fetchMu       sync.Mutex
	storeLoaded   bool
	starsLoadedAt time.Time

	postMu sync.Mutex
	uiCtx  *ui.Context
}

func newPluginPageState(w *SettingsWindow) *PluginPageState {
	ps := &PluginPageState{
		w:                w,
		installed:        ui.NewSignalFunc([]*plugin.ManagedPlugin{}, nil),
		builtinCatalog:   ui.NewSignalFunc([]*plugin.ManagedPlugin{}, nil),
		storeEntries:     ui.NewSignalFunc([]plugin.StoreEntry{}, nil),
		repoStars:        ui.NewSignalFunc(map[string]int{}, nil),
		repoStats:        ui.NewSignalFunc(map[string]plugin.GitHubRepoStats{}, nil),
		storeLoading:     ui.NewSignal(false),
		starsLoading:     ui.NewSignal(false),
		storeQuery:       ui.NewSignal(""),
		storeFilter:      ui.NewSignal(0),
		storeCategory:    ui.NewSignal(0),
		storeSort:        ui.NewSignal(pluginSortDefault),
		installingIDs:    ui.NewSignalFunc(map[string]bool{}, nil),
		githubOpen:       ui.NewSignal(false),
		githubURL:        ui.NewSignal(""),
		statusMsg:        ui.NewSignal(""),
		errorMsg:         ui.NewSignal(""),
		pageSheetOpen:    ui.NewSignal(false),
		pageSheetTitle:   ui.NewSignal(""),
		pageSheetPlugin:  ui.NewSignal(""),
		pageSheetPath:    ui.NewSignal(""),
		pageSheetIsPrefs: ui.NewSignal(false),
		pageSheetHost:    ui.NewSignal[*pluginui.WebViewSurfaceHost](nil),
		pageSheetWebView: ui.NewSignal[*mygo.WebView](nil),
		pageSheetErr:     ui.NewSignal(""),
		permDiffOpen:     ui.NewSignal(false),
		permDiffPluginID: ui.NewSignal(""),
		permDiffResult:   ui.NewSignalFunc(plugin.PermissionDiff{}, nil),
	}
	ps.ext = newExtmanPageState(w)
	if w.deps.PluginStore != nil {
		ps.storeEntries.Set(slices.Clone(w.deps.PluginStore.BundledEntries))
	}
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
		if ps.w != nil {
			ps.w.invalidatePages()
		}
		return
	}
	list := ps.w.deps.Plugins.Plugins()
	slices.SortFunc(list, func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(strings.ToLower(a.Manifest.Name), strings.ToLower(b.Manifest.Name))
	})
	ps.installed.Set(list)
	ps.builtinCatalog.Set(ps.w.deps.Plugins.BuiltinPlugins())
	if ps.w.libraryState != nil {
		ps.w.libraryState.RefreshStats()
	}
	if ps.w != nil {
		ps.w.invalidatePages()
	}
}

// FetchStore loads the configured BeePlayer plugin catalog using plugin.StoreClient.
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

// FetchStars loads GitHub repository metadata (including star counts, forks,
// license, and last updated timestamp) for catalog and installed GitHub plugins.
func (ps *PluginPageState) FetchStars(ctx context.Context) (map[string]int, error) {
	store := ps.w.deps.PluginStore
	if store == nil {
		return nil, errors.New("plugin store client unavailable")
	}
	repos := ps.collectGitHubRepos()
	if len(repos) == 0 {
		return map[string]int{}, nil
	}
	fetched, err := store.FetchGitHubRepoMetadata(ctx, repos)
	if len(fetched) > 0 {
		ps.mergeRepoStats(fetched)
	}
	stars := make(map[string]int, len(fetched))
	for k, v := range fetched {
		if v.HasStars {
			stars[k] = v.Stars
		}
	}
	return stars, err
}

// FetchRepoStats loads full GitHub repository metadata (stars, forks, license,
// updated timestamp) and release statistics (download counts, latest release
// version) for catalog and installed GitHub plugins.
func (ps *PluginPageState) FetchRepoStats(ctx context.Context) (map[string]plugin.GitHubRepoStats, error) {
	store := ps.w.deps.PluginStore
	if store == nil {
		return nil, errors.New("plugin store client unavailable")
	}
	repos := ps.collectGitHubRepos()
	if len(repos) == 0 {
		return map[string]plugin.GitHubRepoStats{}, nil
	}
	meta, metaErr := store.FetchGitHubRepoMetadata(ctx, repos)
	if len(meta) > 0 {
		ps.mergeRepoStats(meta)
	}
	if ctx.Err() != nil {
		return ps.repoStats.Peek(), ctx.Err()
	}
	releaseRepos := ps.collectGitHubReposForReleases()
	rel, relErr := store.FetchGitHubReleaseStats(ctx, releaseRepos)
	if len(rel) > 0 {
		ps.mergeRepoStats(rel)
	}
	return plugin.MergeGitHubRepoStats(meta, rel), errors.Join(metaErr, relErr)
}

func (ps *PluginPageState) mergeRepoStats(fetched map[string]plugin.GitHubRepoStats) {
	if len(fetched) == 0 {
		return
	}
	mergedStats := plugin.MergeGitHubRepoStats(ps.repoStats.Peek(), fetched)
	ps.repoStats.Set(mergedStats)

	mergedStars := make(map[string]int, len(ps.repoStars.Peek())+len(fetched))
	maps.Copy(mergedStars, ps.repoStars.Peek())
	for k, v := range mergedStats {
		if v.HasStars {
			mergedStars[k] = v.Stars
		}
	}
	ps.repoStars.Set(mergedStars)
	ps.fetchMu.Lock()
	ps.starsLoadedAt = time.Now()
	ps.fetchMu.Unlock()
}

func (ps *PluginPageState) collectGitHubRepos() []string {
	return collectGitHubReposFrom(ps.installed.Peek(), ps.storeEntries.Peek())
}

func (ps *PluginPageState) collectGitHubReposForReleases() []string {
	return collectGitHubReposForReleasesFrom(ps.installed.Peek(), ps.storeEntries.Peek())
}

func collectGitHubReposFrom(installed []*plugin.ManagedPlugin, entries []plugin.StoreEntry) []string {
	repos := make([]string, 0, len(entries)+len(installed))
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
	for _, e := range entries {
		if slug, ok := plugin.GitHubRepoSlug(e.URL); ok {
			repos = append(repos, slug)
		}
	}
	return repos
}

// collectGitHubReposForReleasesFrom prioritizes installed plugins and skips
// store entries that already provide pre-aggregated download counts in the catalog.
func collectGitHubReposForReleasesFrom(installed []*plugin.ManagedPlugin, entries []plugin.StoreEntry) []string {
	repos := make([]string, 0, len(entries)+len(installed))
	catalogHasDownloads := make(map[string]bool, len(entries))
	for _, e := range entries {
		if slug, ok := plugin.GitHubRepoSlug(e.URL); ok && e.Downloads != nil {
			catalogHasDownloads[strings.ToLower(slug)] = true
		}
	}
	for _, p := range installed {
		if p == nil {
			continue
		}
		if slug, ok := plugin.GitHubRepoSlug(p.Manifest.GHRepo); ok && !catalogHasDownloads[strings.ToLower(slug)] {
			repos = append(repos, slug)
		} else if slug, ok := plugin.GitHubRepoSlug(p.Manifest.Author.URL); ok && !catalogHasDownloads[strings.ToLower(slug)] {
			repos = append(repos, slug)
		}
	}
	for _, e := range entries {
		if e.Downloads != nil {
			continue
		}
		if slug, ok := plugin.GitHubRepoSlug(e.URL); ok {
			repos = append(repos, slug)
		}
	}
	return repos
}

// EnsureStoreLoaded kicks off an asynchronous catalog + stats load once when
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

func (ps *PluginPageState) refreshStoreAsync(forceStats bool) {
	store := ps.w.deps.PluginStore
	if store == nil {
		return
	}
	// Snapshot UI signals on the caller (UI) thread so the background goroutine
	// never races with postMain or reads stale empty storeEntries before postMain executes.
	installedSnap := slices.Clone(ps.installed.Peek())
	existingEntriesSnap := slices.Clone(ps.storeEntries.Peek())

	go func() {
		ps.postMain(func() {
			ps.storeLoading.Set(true)
			ps.errorMsg.Set("")
		})
		entries, err := store.Fetch(context.Background())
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

		if !store.CanFetchGitHubStars() {
			return
		}
		ps.fetchMu.Lock()
		fresh := !forceStats && !ps.starsLoadedAt.IsZero() && time.Since(ps.starsLoadedAt) < 10*time.Minute
		ps.fetchMu.Unlock()
		if fresh {
			return
		}

		activeEntries := entries
		if len(activeEntries) == 0 {
			activeEntries = existingEntriesSnap
		}
		repos := collectGitHubReposFrom(installedSnap, activeEntries)
		if len(repos) == 0 {
			return
		}
		ps.postMain(func() { ps.starsLoading.Set(true) })

		// Phase 1: fast batched search request for stars, forks, license & updated date.
		meta, _ := store.FetchGitHubRepoMetadata(context.Background(), repos)
		if len(meta) > 0 {
			ps.postMain(func() {
				ps.mergeRepoStats(meta)
			})
		}

		// Phase 2: bounded release requests (with automatic ungh.cc fallback on GitHub
		// rate limit) streamed progressively so download counts appear immediately.
		releaseRepos := collectGitHubReposForReleasesFrom(installedSnap, activeEntries)
		_, _ = store.FetchGitHubReleaseStatsStream(context.Background(), releaseRepos, func(batch map[string]plugin.GitHubRepoStats) {
			if len(batch) == 0 {
				return
			}
			ps.postMain(func() {
				ps.mergeRepoStats(batch)
			})
		})
		ps.postMain(func() {
			ps.starsLoading.Set(false)
		})
	}()
}

// InstallLocal installs or upgrades a local .beeplugin archive
// into PluginsDir, registers it in the running plugin.Manager, and enables it.
func (ps *PluginPageState) InstallLocal(archivePath string) error {
	if manager := ps.w.deps.Plugins; manager != nil {
		installed, _, err := manager.InstallOrUpgradePackage(archivePath)
		if installed != nil {
			ps.pluginInstalled(installed.Root)
		}
		if err != nil {
			ps.ShowError(err.Error())
			return err
		}
		return nil
	}
	if ps.w.deps.PluginsDir == "" {
		err := errors.New("plugins directory is not configured")
		ps.ShowError(err.Error())
		return err
	}
	dest, err := plugin.InstallPlugin(archivePath, ps.w.deps.PluginsDir)
	if err != nil {
		ps.ShowError(err.Error())
		return err
	}
	ps.pluginInstalled(dest)
	return nil
}

// ShowError displays an error banner on the Plugins settings page.
func (ps *PluginPageState) ShowError(msg string) {
	ps.postMain(func() {
		ps.errorMsg.Set(msg)
	})
}

// InstallFromURL installs a package from a GitHub repository or archive URL.
func (ps *PluginPageState) installStoreEntry(ctx context.Context, entry plugin.StoreEntry) error {
	if entry.Bundle == "" {
		return ps.InstallFromURL(ctx, entry.URL)
	}
	installed, err := ps.w.deps.PluginStore.InstallBundled(ctx, entry.ID, ps.w.deps.Plugins)
	if installed != nil {
		ps.pluginInstalled(installed.Root)
	}
	return err
}

func (ps *PluginPageState) InstallFromURL(ctx context.Context, rawURL string) error {
	store := ps.w.deps.PluginStore
	if store == nil {
		store = &plugin.StoreClient{}
	}
	var dest string
	var err error
	if manager := ps.w.deps.Plugins; manager != nil {
		dest, err = store.InstallManaged(ctx, rawURL, manager)
		if err == nil {
			for _, p := range manager.Plugins() {
				if p.Root == dest && !p.Enabled {
					_ = manager.Enable(p.Manifest.Identifier)
					break
				}
			}
		}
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
	if p.Builtin {
		if p.OnDemand {
			return ps.RemoveExtension(p.Manifest.Identifier)
		}
		if p.Manifest.Identifier == plugin.StudioID {
			return errors.New(i18n.T("settings.plugin.builtinBadge"))
		}
		return errors.New(i18n.T("settings.plugin.builtinSourceReady"))
	}
	if p.Development {
		_, err := ps.w.deps.Plugins.UnloadDevelopment(p.Manifest.Identifier)
		return err
	}
	if ps.w.deps.Plugins != nil && !p.IsExternal {
		return ps.w.deps.Plugins.Uninstall(p.Manifest.Identifier)
	}
	if ps.w.deps.Plugins != nil && p.Enabled {
		return ps.w.deps.Plugins.Disable(p.Manifest.Identifier)
	}
	if !p.IsExternal && p.Root != "" {
		return os.RemoveAll(p.Root)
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
				ID:        sectionID(PagePlugin, "Installed Plugins"),
				Frameless: true,
				Items: []*Item{
					{
						Title:       i18n.T("settings.plugin.installedHeading"),
						Description: i18n.T("settings.plugin.manageDesc"),
						Keywords: []string{
							"plugin store", "beeplugin", "github", "stars", "repository",
							"permissions", "devtool", "reload", "uninstall", "manage plugins",
						},
						Render: func(rc *renderCtx) { w.renderInstalledPluginsSection(rc) },
					},
					{
						Title:       i18n.T("settings.plugin.developerMode"),
						Description: i18n.T("settings.plugin.developerModeDesc"),
						PrefKey:     config.KeyPluginDeveloperMode,
						Keywords:    []string{"MCP", "Agent", "IPC", "dev"},
						Render: func(rc *renderCtx) {
							devItem := SwitchRow(w.deps.Config, config.KeyPluginDeveloperMode, i18n.T("settings.plugin.developerMode"), i18n.T("settings.plugin.developerModeDesc"), "MCP", "Agent", "IPC", "dev").WithIcon("code")
							if rc.embedded {
								studio.SoftCard("Developer Mode Card", func() studio.Colors { return toStudioColors(rc.sc()) }, s.Attr{}, func() {
									cardRC := *rc
									cardRC.iconColumn = true
									devItem.Render(&cardRC)
								})
								return
							}
							devItem.Render(rc)
						},
					},
				},
			},
			{
				ID:        sectionID(PagePlugin, "Plugin Store"),
				Frameless: true,
				Items: []*Item{
					{
						Title:    i18n.T("settings.plugin.storeHeading"),
						Keywords: []string{"extensions", "yt-dlp", "HDR Scopes", "beeplugin", "built-in", i18n.T("settings.plugin.sec.extensions")},
						Render:   func(rc *renderCtx) { w.renderPluginStoreSection(rc) },
					},
				},
			},
			{
				ID:        sectionID(PagePlugin, "UI Slots & Overrides"),
				Frameless: true,
				Items: []*Item{
					{
						Title:    settingsText("UI Slots & Overrides", "UI 槽位与覆盖"),
						Keywords: []string{"protected chrome", "conflict"},
						Render:   w.renderUISlotsOverridesView,
					},
				},
			},
		},
	}
}

func renderPluginBanner(rc *renderCtx, msg *ui.Signal[string], isErr bool, onDismiss func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(10, 12, 10, 14),
		s.Radius(12),
		s.BorderWidth(0),
		s.Align(s.Center),
		s.Gap(8),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if isErr {
				return s.Background(sc.danger.Alpha(0.12))
			}
			return s.Background(sc.positive.Alpha(0.12))
		}),
	).Children(func() {
		ui.Text(msg).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.FontSize(12.5),
			s.FontWeight(s.Medium),
			s.LineHeight(1.4),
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
				s.Width(24),
				s.Height(24),
				s.Radius(12),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr { return s.Hover(s.Background(rc.sc().hoverBg)) }),
			).Children(func() {
			kubaiLineIconView("circle-x", 14, 1.75, kubaiSubtleIconColor)
		})
	})
}

func renderPluginCardContainer(rc *renderCtx, label string, body func()) {
	scFn := func() studio.Colors { return toStudioColors(rc.sc()) }
	if rc != nil && rc.embedded {
		studio.SoftCard(label, scFn, s.Attr{}, body)
		return
	}
	studio.StudioCard(label, scFn, studioCardLightShadowAttr(rc.sc), body)
}

func renderPluginSectionHeading(rc *renderCtx, title string) {
	if rc != nil && rc.embedded {
		ui.Text(title).Style(
			s.FontSize(14),
			s.FontWeight(s.Semibold),
			s.LetterSpacing(-0.1),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)
		return
	}
	ui.Text(title).Style(
		s.FontSize(12),
		s.FontWeight(s.Semibold),
		s.LetterSpacing(0.3),
		s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
	)
}

func pluginSectionHeaderPad(rc *renderCtx) s.Attr {
	if rc != nil && rc.embedded {
		return s.Padding(0)
	}
	return s.Padding(0, 0, 0, settingsCardInnerRailX)
}

func pluginHairlineBg(rc *renderCtx) s.Color {
	sc := rc.sc()
	if rc != nil && rc.embedded {
		if sc.dark {
			return s.RGBA(255, 255, 255, 0.06)
		}
		return s.RGBA(0, 0, 0, 0.055)
	}
	return sc.hairline
}

func studioCardLightShadowAttr(colors func() kubaiColors) s.Attr {
	return s.Dynamic(func() s.Attr {
		sc := colors()
		if sc.dark {
			return s.Attr{}
		}
		return s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow})
	})
}

func (w *SettingsWindow) renderInstalledPluginsSection(rc *renderCtx) {
	ps := w.pluginState
	c := ui.Current()
	ps.bindUIContext(c)
	post := ps.postMain

	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		// Section Header Row: Title + live count badge on left, Install actions on right
		ui.Row().Style(
			s.Width(s.Fill),
			pluginSectionHeaderPad(rc),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.Wrap(true),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				renderPluginSectionHeading(rc, i18n.T("settings.plugin.installedHeading"))
				ui.Badge(func() string {
					return strconv.Itoa(len(ps.installed.Get()))
				}).Style(
					s.Height(20),
					s.Padding(0, 8),
					s.Radius(9999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if len(ps.installed.Get()) > 0 {
							return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
						}
						return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
					}),
				)
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Button(i18n.T("settings.plugin.loadDev")).
					Tooltip(i18n.T("settings.plugin.loadDevHint")).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					Disabled(func() bool { return w.deps.Plugins == nil || w.deps.Plugins.SafeMode }).
					OnClick(func() {
						go func() {
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: w.Window(), Title: i18n.T("settings.plugin.loadDevTitle"), Directory: true})
							if err == nil && len(paths) == 0 {
								return
							}
							var loaded *plugin.ManagedPlugin
							if err == nil {
								loaded, err = w.deps.Plugins.LoadDevelopment(paths[0])
							}
							post(func() {
								if err != nil {
									ps.errorMsg.Set(err.Error())
									return
								}
								ps.errorMsg.Set("")
								ps.statusMsg.Set(i18n.Tf("settings.plugin.loadedDev", map[string]any{"name": loaded.Manifest.Name}))
								ps.RefreshInstalled()
								if w.deps.OnPluginsChanged != nil {
									w.deps.OnPluginsChanged()
								}
							})
						}()
					})
				ui.Button(i18n.T("settings.plugin.installLocal")).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						go func() {
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Parent:  w.Window(),
								Title:   i18n.T("settings.plugin.installLocalTitle"),
								Filters: []mygo.FileFilter{{Name: i18n.T("settings.plugin.installLocalTitle"), Extensions: []string{"beeplugin", "iinaplgz"}}},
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

				ui.ButtonBase().
					Label(i18n.T("settings.plugin.installGitHub")).
					Style(
						kubaiCompactPrimaryBtnStyle(rc.sc),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(6),
					).
					OnClick(func() {
						ps.githubURL.Set("")
						ps.githubOpen.Set(true)
					}).
					Children(func() {
						githubMarkIconView(12.5, s.Dynamic(func() s.Attr {
							return s.TextColor(rc.sc().primaryText)
						}))
						ui.Text(i18n.T("settings.plugin.installGitHub")).Role(ui.RoleNone).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().primaryText) }),
						)
					})
			})
		})

		// Status / error banners (0px height when empty)
		ui.Show(func() bool { return ps.statusMsg.Get() != "" }, func() {
			renderPluginBanner(rc, ps.statusMsg, false, func() { ps.statusMsg.Set("") })
		})
		ui.Show(func() bool { return ps.errorMsg.Get() != "" }, func() {
			renderPluginBanner(rc, ps.errorMsg, true, func() { ps.errorMsg.Set("") })
		})

		// Unified full-width card (borderless SoftCard in embedded mode; StudioCard in standalone)
		renderPluginCardContainer(rc, "Installed Plugins Card", func() {
			ui.Dynamic(func() {
				list := ps.installed.Get()
				if len(list) == 0 {
					emptystate.Render(emptystate.Config{
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("settings.plugin.noInstalled"),
						Colors:       settingsEmptyStatePalette(rc.sc),
						Compact:      true,
					})
					return
				}

				storeByID := make(map[string]plugin.StoreEntry, len(ps.storeEntries.Get()))
				for _, e := range ps.storeEntries.Get() {
					storeByID[e.ID] = e
				}

				for i, item := range list {
					if i > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Padding(0, 18)).Children(func() {
							ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
								return s.Background(pluginHairlineBg(rc))
							}))
						})
					}
					plug := item
					rawRepo := installedPluginRepo(plug, storeByID)
					var storeEntry *plugin.StoreEntry
					if e, ok := storeByID[plug.Manifest.Identifier]; ok {
						copyEntry := e
						storeEntry = &copyEntry
					}
					w.renderInstalledPluginRow(rc, c, post, plug, rawRepo, storeEntry)
				}
			})
		})
	})

	// Modal: Install from GitHub URL / repo
	studioColors := func() studio.Colors { return toStudioColors(rc.sc()) }
	studio.ModalDialog(ps.githubOpen, studioColors, studio.DialogOptions{
		Label:    i18n.T("settings.plugin.githubModalTitle"),
		Title:    i18n.T("settings.plugin.githubModalTitle"),
		Subtitle: i18n.T("settings.plugin.githubModalDesc"),
		Leading: func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(36),
					s.Height(36),
					s.Radius(18),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						bg, _, _ := studio.PillSurfaceColors(studioColors())
						return s.Background(bg)
					}),
				).Children(func() {
				githubMarkIconView(17, s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }))
			})
		},
		ShowClose: true,
		Width:     450,
		Body: func() {
			studio.TextInput(ps.githubURL, studioColors).
				Placeholder(i18n.T("settings.plugin.githubModalPlaceholder")).
				Label(i18n.T("settings.plugin.githubModalTitle")).
				Style(s.Width(s.Fill)).
				Focus()
		},
		Footer: func() {
			studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, studioColors, func() {
				ps.githubOpen.Set(false)
			})
			studio.Button(i18n.T("common.install"), studio.ButtonPrimary, studioColors, func() {
				raw := ps.githubURL.Peek()
				ps.githubOpen.Set(false)
				go func() {
					err := ps.InstallFromURL(context.Background(), raw)
					if err != nil {
						ps.postMain(func() { ps.errorMsg.Set(err.Error()) })
					}
				}()
			})
		},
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

func (w *SettingsWindow) renderInstalledPluginRow(rc *renderCtx, c *ui.Context, post func(func()), plug *plugin.ManagedPlugin, rawRepo string, storeEntry *plugin.StoreEntry) {
	ps := w.pluginState
	name := func() string { return plug.Text(i18n.Locale(), plug.Manifest.Name) }
	description := func() string { return plug.Text(i18n.Locale(), plug.Manifest.Description) }
	enSig := ui.NewSignal(plug.Enabled)
	busy := ui.NewSignal(false)
	initialized := false
	ui.Watch(enSig.Get, func(on, prev bool) {
		if !initialized {
			initialized = true
			return
		}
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
				} else {
					ps.pluginChanged(plug)
				}
				ps.RefreshInstalled()
				busy.Set(false)
			})
		}()
	})

	ui.Column().
		Role(ui.RoleNone).
		Label("Installed Card "+plug.Manifest.Identifier).
		Style(
			s.Width(s.Fill),
			s.Padding(16, 18),
			s.Gap(10),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc != nil && rc.embedded {
					if sc.dark {
						return s.Hover(s.Background(s.RGBA(255, 255, 255, 0.035)))
					}
					return s.Hover(s.Background(s.RGBA(0, 0, 0, 0.025)))
				}
				return s.Hover(s.Background(sc.hoverBg))
			}),
		).Children(func() {
		// Row 1: Title + version + Dev + repo chip + stars/downloads on left, Switch on right
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Text(name).Style(
					s.FontSize(14),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				ui.Badge("v" + plug.Manifest.Version).Style(kubaiCompactBadgeStyle(rc.sc, ""))
				if plug.Builtin {
					ui.Badge(i18n.T("settings.plugin.builtinBadge")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
				}
				if plug.IsExternal {
					ui.Badge(i18n.T("settings.plugin.devBadge")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
				}
				if rawRepo != "" {
					renderRepoLinkChip(rc, c, rawRepo)
					renderStarPill(rc, ps, rawRepo, storeEntry)
					renderDownloadPill(rc, ps, rawRepo, plug.Manifest.Identifier, storeEntry)
				} else if storeEntry != nil {
					renderStarPill(rc, ps, "", storeEntry)
					renderDownloadPill(rc, ps, "", plug.Manifest.Identifier, storeEntry)
				}
				if rawRepo == "" && plug.Manifest.Author.Name != "" {
					ui.Text(plug.Manifest.Author.Name).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				}
			})
			if plug.Enabled && plug.Manifest.SettingsSchema != nil {
				ui.Button(settingsText("Plugin Settings", "插件设置")).
					Label(settingsText("Plugin Settings ", "插件设置 ")+name()).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
					Disabled(busy).
					OnClick(func() {
						if id := w.schemaPageID(plug.Manifest.Identifier); id != "" {
							w.searchQuery.Set("")
							w.SelectPage(id)
						}
					})
			}
			if plug.CanToggle() {
				settingsSwitch(rc, enSig, "").Label(i18n.Tf("settings.plugin.enableItem", map[string]any{"name": name()})).Disabled(busy)
			}
		})

		// Subtle metadata line for installed plugin (author, forks, license, updated time)
		renderPluginMetaRow(rc, ps, rawRepo, storeEntry, plug.Manifest.Author.Name, plug.Manifest.Version, true)

		// Row 2: Description
		desc := strings.TrimSpace(description())
		if desc == "" {
			desc = i18n.T("settings.plugin.noDesc")
		}
		ui.Text(desc).Style(
			s.FontSize(12),
			s.LineHeight(1.45),
			s.MaxLines(2),
			s.Ellipsis("…"),
			s.Dynamic(func() s.Attr {
				if strings.TrimSpace(description()) == "" {
					return s.TextColor(rc.sc().textMuted)
				}
				return s.TextColor(rc.sc().textSecondary)
			}),
		)

		if plug.Builtin && !plug.OnDemand {
			return
		}
		if plug.OnDemand {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				ui.Button(i18n.T("common.uninstall")).
					Label(i18n.Tf("settings.plugin.uninstallItem", map[string]any{"name": name()})).
					Style(kubaiCompactDangerBtnStyle(rc.sc)).Disabled(busy).OnClick(func() {
					busy.Set(true)
					go func() {
						err := ps.Uninstall(plug)
						post(func() {
							busy.Set(false)
							if err != nil {
								ps.ShowError(err.Error())
							}
						})
					}()
				})
			})
			return
		}

		// Row 3: Tiered Permissions (L0-L4) on left, Preferences / Help / Reload / DevTool / Uninstall on right
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Wrap(true)).Children(func() {
				if len(plug.Manifest.Permissions) == 0 {
					ui.Badge(i18n.T("settings.plugin.sandboxed")).Style(kubaiCompactBadgeStyle(rc.sc, ""))
				}
				for _, perm := range plug.Manifest.Permissions {
					spec, known := plugin.LookupPermission(perm)
					tone := permissionTone(spec.Level)
					tip := fmt.Sprintf("L%d", spec.Level)
					if known && spec.Description != "" {
						tip = fmt.Sprintf("L%d — %s", spec.Level, spec.Description)
					}
					ui.Badge(fmt.Sprintf("%s · L%d", perm, spec.Level)).
						Label(fmt.Sprintf("Permission %s L%d", perm, spec.Level)).
						Tooltip(tip).
						Style(kubaiCompactBadgeStyle(rc.sc, tone))
				}
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true), s.NoShrink(true)).Children(func() {
				if strings.TrimSpace(plug.Manifest.PreferencesPage) != "" {
					ui.Button(settingsText("Preferences", "偏好设置")).
						Label(settingsText("Preferences ", "偏好设置 ") + name()).
						Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
						OnClick(func() {
							ps.openPluginPageSheet(plug, plug.Manifest.PreferencesPage, true)
						})
				}
				if strings.TrimSpace(plug.Manifest.HelpPage) != "" {
					ui.Button(settingsText("Help", "帮助")).
						Label(settingsText("Help ", "帮助 ") + name()).
						Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
						OnClick(func() {
							ps.openPluginHelpPage(c, plug)
						})
				}
				ui.Button(i18n.T("common.reload")).
					Label(i18n.Tf("settings.plugin.reloadItem", map[string]any{"name": name()})).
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
										ps.statusMsg.Set(i18n.Tf("settings.plugin.statusReloaded", map[string]any{"name": name()}))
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
					Label(i18n.Tf("settings.plugin.devToolItem", map[string]any{"name": name()})).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
					OnClick(func() {
						if w.deps.Actions.OpenPluginDevTool != nil {
							w.deps.Actions.OpenPluginDevTool(plug.Manifest.Identifier)
						}
					})
				label := i18n.T("common.uninstall")
				accessible := i18n.Tf("settings.plugin.uninstallItem", map[string]any{"name": name()})
				if plug.Development {
					label = i18n.T("settings.plugin.unloadDev")
					accessible = label + " " + name()
				}
				ui.Button(label).
					Label(accessible).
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
								if plug.Development {
									ps.statusMsg.Set(i18n.T("settings.plugin.unloadedDev"))
								} else {
									ps.statusMsg.Set(i18n.Tf("settings.plugin.statusUninstalled", map[string]any{"name": name()}))
								}
							})
						}()
					})
			})
		})
	})
}

func (ps *PluginPageState) pluginChanged(plug *plugin.ManagedPlugin) {
	if plug.Builtin && ps.w.deps.OnBuiltinPluginChanged != nil {
		ps.w.deps.OnBuiltinPluginChanged(plug.Manifest.Identifier)
	} else if ps.w.deps.OnPluginsChanged != nil {
		ps.w.deps.OnPluginsChanged()
	}
}

func storeMatches(query, values string) bool {
	values = strings.ToLower(values)
	for _, token := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(values, token) {
			return false
		}
	}
	return true
}

func (w *SettingsWindow) renderPluginStoreSection(rc *renderCtx) {
	ps := w.pluginState
	c := ui.Current()
	ps.bindUIContext(c)

	sortValues := []string{pluginSortDefault, pluginSortDownloads, pluginSortStars, pluginSortUpdated, pluginSortName}
	sortLabels := map[string]string{
		pluginSortDefault:   i18n.T("settings.plugin.sortFeatured"),
		pluginSortDownloads: i18n.T("settings.plugin.sortDownloads"),
		pluginSortStars:     i18n.T("settings.plugin.sortStars"),
		pluginSortUpdated:   i18n.T("settings.plugin.sortUpdated"),
		pluginSortName:      i18n.T("settings.plugin.sortName"),
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true), pluginSectionHeaderPad(rc)).Children(func() {
			renderPluginSectionHeading(rc, i18n.T("settings.plugin.storeHeading"))
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				w.renderExtensionStoreActions(rc)
				ui.Button(i18n.T("common.refresh")).Label(i18n.T("settings.plugin.refreshStore")).
					Style(kubaiCompactSecondaryBtnStyle(rc.sc)).Disabled(ps.storeLoading).
					OnClick(func() { ps.refreshStoreAsync(true) })
			})
		})
		settingsSegmented(rc, ps.storeCategory, i18n.T("common.all"), i18n.T("settings.plugin.storeBuiltin"),
			i18n.T("settings.plugin.storeOnDemand"), i18n.T("settings.plugin.storeThirdParty")).
			Label(i18n.T("settings.plugin.storeCategory"))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			w.renderStoreSearchField(rc)
			ui.Show(func() bool { return ps.storeCategory.Get() == 0 || ps.storeCategory.Get() == 3 }, func() {
				seg := settingsSegmented(rc, ps.storeFilter, i18n.T("common.all"), i18n.T("settings.plugin.filterOfficial"))
				seg.Label(i18n.T("settings.plugin.filterLabel")).Style(s.Height(36), s.MinHeight(36), s.Radius(18), s.NoShrink(true))
				item := s.Of(s.Height(30), s.MinHeight(30), s.Padding(0, 12), s.Radius(15))
				seg.Choice(0).Style(item)
				seg.Choice(1).Style(item)
				settingsSelectNamed(rc, ps.storeSort, sortValues, func(v string) string { return sortLabels[v] }).
					Label(i18n.T("settings.plugin.sortLabel")).Style(s.MinWidth(116), s.Height(36), s.MinHeight(36), s.Radius(18), s.NoShrink(true))
			})
		})
		ui.Show(func() bool { return ps.ext.status.Get() != "" }, func() {
			renderPluginBanner(rc, ps.ext.status, false, func() { ps.ext.status.Set("") })
		})
		ui.Show(func() bool { return ps.ext.errMsg.Get() != "" }, func() {
			renderPluginBanner(rc, ps.ext.errMsg, true, func() { ps.ext.errMsg.Set("") })
		})
		ui.Dynamic(func() {
			category, query, locale := ps.storeCategory.Get(), ps.storeQuery.Get(), i18n.Locale()
			packages := make(map[string]ExtensionItemView)
			for _, it := range ps.ext.items.Get() {
				packages[it.ID] = it
			}
			var builtins []*plugin.ManagedPlugin
			for _, p := range ps.builtinCatalog.Get() {
				inCategory := category == 0 || category == 1 || category == 2 && p.OnDemand
				if inCategory && storeMatches(query, p.Text(locale, p.Manifest.Name)+" "+p.Text(locale, p.Manifest.Description)+" "+p.Manifest.Identifier) {
					builtins = append(builtins, p)
				}
			}
			var entries []plugin.StoreEntry
			if category == 0 || category == 3 {
				entries = ps.filteredStoreEntries(true)
			}
			if len(builtins)+len(entries) == 0 {
				if ps.storeLoading.Get() {
					renderStoreLoadingGrid(rc)
					return
				}
				ui.Text(i18n.T("settings.plugin.noMatching")).Style(s.TextColor(rc.sc().textMuted))
				return
			}
			installedVersions := make(map[string]string)
			for _, p := range ps.installed.Get() {
				installedVersions[p.Manifest.Identifier] = p.Manifest.Version
			}
			ui.Box().Role(ui.RoleNone).Label("Plugin Store Grid").Style(
				s.Width(s.Fill), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(268))), s.Gap(12), s.Align(s.Stretch), s.JustifyItems(s.Stretch),
			).Children(func() {
				for _, p := range builtins {
					w.renderBuiltinStoreCard(rc, p, packages[p.Manifest.Identifier])
				}
				for _, entry := range entries {
					installed, present := installedVersions[entry.ID]
					w.renderStorePluginCard(rc, c, entry, present, entry.Bundle != "" && present && plugin.IsNewerVersion(entry.Version, installed))
				}
			})
		})
	})
}

func (w *SettingsWindow) renderBuiltinStoreCard(rc *renderCtx, p *plugin.ManagedPlugin, item ExtensionItemView) {
	ps := w.pluginState
	id, locale := p.Manifest.Identifier, i18n.Locale()
	name := p.Text(locale, p.Manifest.Name)
	desc := p.Text(locale, p.Manifest.Description)
	if item.Progress != "" {
		desc = item.Progress
	}
	ui.Column().Role(ui.RoleNone).Label("Store Card " + id).Style(pluginGridCardStyle(rc)).Children(func() {
		ui.Text(name).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(rc.sc().textPrimary))
		ui.Text(desc).Style(s.Grow(1), s.MinHeight(40), s.FontSize(12.5), s.LineHeight(1.48), s.MaxLines(3), s.TextColor(rc.sc().textSecondary))
		ui.Divider().Style(s.Width(s.Fill), s.Background(pluginHairlineBg(rc)))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(8)).Children(func() {
			tag := "settings.plugin.builtinBadge"
			if p.OnDemand {
				tag = "settings.plugin.storeOnDemand"
			}
			ui.Badge(i18n.T(tag)).Style(kubaiCompactBadgeStyle(rc.sc, "brand"))
			if !p.CanToggle() {
				ui.Text(i18n.T("settings.plugin.builtinSourceReady")).Style(s.FontSize(12), s.TextColor(rc.sc().positive))
				return
			}
			if p.Installed && !item.HasUpdate {
				status := "common.installed"
				if !p.Enabled {
					status = "settings.plugin.builtinDisabled"
				}
				ui.Badge(i18n.T(status)).Style(kubaiCompactBadgeStyle(rc.sc, "positive"))
				return
			}
			title := i18n.T("common.install")
			if item.HasUpdate {
				title = i18n.T("settings.network.ytdlpUpdate")
			}
			action := "settings.plugin.installItem"
			if item.HasUpdate {
				action = "settings.plugin.extUpdateLabel"
			}
			ui.PrimaryButton(title).Label(i18n.Tf(action, map[string]any{"name": name})).
				Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
				Disabled(func() bool { return item.Busy || ps.isInstalling(id) || w.deps.ExtMan == nil }).
				OnClick(func() {
					if !ps.beginInstall(id) {
						return
					}
					install := func() {
						err := ps.InstallExtension(context.Background(), id)
						ps.postMain(func() {
							ps.endInstall(id)
							if err != nil {
								ps.ShowError(err.Error())
								return
							}
							ps.RefreshInstalled()
							ps.pluginChanged(p)
						})
					}
					if mygo.App.IsReady() {
						go install()
					} else {
						install()
					}
				})
		})
	})
}

func (ps *PluginPageState) filteredStoreEntries(useStats bool) []plugin.StoreEntry {
	all := ps.storeEntries.Get()
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(ps.storeQuery.Get())))
	onlyOfficial := ps.storeFilter.Get() == 1
	sortMode := ps.storeSort.Get()

	var (
		stars map[string]int
		stats map[string]plugin.GitHubRepoStats
	)
	if useStats || sortMode == pluginSortStars || sortMode == pluginSortDownloads || sortMode == pluginSortUpdated {
		stars = ps.repoStars.Get()
		stats = ps.repoStats.Get()
	}

	out := make([]plugin.StoreEntry, 0, len(all))
	for _, e := range all {
		if onlyOfficial && !e.IsOfficial() {
			continue
		}
		if len(tokens) > 0 {
			hay := strings.ToLower(e.Name + " " + e.ID + " " + storeDescription(e) + " " + e.URL + " " + e.Author + " " + e.License)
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
	case pluginSortDownloads:
		slices.SortStableFunc(out, func(a, b plugin.StoreEntry) int {
			sa := resolvePluginStats(stats, stars, a.URL, &a)
			sb := resolvePluginStats(stats, stars, b.URL, &b)
			if sa.HasDownloads != sb.HasDownloads {
				if sa.HasDownloads {
					return -1
				}
				return 1
			}
			if sa.Downloads != sb.Downloads {
				return sb.Downloads - sa.Downloads
			}
			if sa.HasStars != sb.HasStars {
				if sa.HasStars {
					return -1
				}
				return 1
			}
			if sa.Stars != sb.Stars {
				return sb.Stars - sa.Stars
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	case pluginSortStars:
		slices.SortStableFunc(out, func(a, b plugin.StoreEntry) int {
			sa := resolvePluginStats(stats, stars, a.URL, &a)
			sb := resolvePluginStats(stats, stars, b.URL, &b)
			if sa.HasStars != sb.HasStars {
				if sa.HasStars {
					return -1
				}
				return 1
			}
			if sa.Stars != sb.Stars {
				return sb.Stars - sa.Stars
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	case pluginSortUpdated:
		slices.SortStableFunc(out, func(a, b plugin.StoreEntry) int {
			sa := resolvePluginStats(stats, stars, a.URL, &a)
			sb := resolvePluginStats(stats, stars, b.URL, &b)
			ha := !sa.UpdatedAt.IsZero()
			hb := !sb.UpdatedAt.IsZero()
			if ha != hb {
				if ha {
					return -1
				}
				return 1
			}
			if ha && !sa.UpdatedAt.Equal(sb.UpdatedAt) {
				if sa.UpdatedAt.After(sb.UpdatedAt) {
					return -1
				}
				return 1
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
	searchMinW := float32(150)
	if rc.isCompact() {
		searchMinW = 136
	}
	studio.PillSearchField(ps.storeQuery, func() studio.Colors { return toStudioColors(rc.sc()) }, studio.PillSearchFieldOptions{
		Label:       i18n.T("settings.plugin.searchStore"),
		Placeholder: i18n.T("settings.plugin.searchPlaceholder"),
		ClearLabel:  i18n.T("settings.plugin.clearSearch"),
		ExtraStyle:  s.Of(s.Grow(1), s.MinWidth(searchMinW)),
	})
}

func storeDescription(entry plugin.StoreEntry) string {
	if key, ok := strings.CutPrefix(entry.Description, "$t:"); ok && entry.Bundle != "" {
		return i18n.T(key)
	}
	return entry.Description
}

func (w *SettingsWindow) renderStorePluginCard(rc *renderCtx, c *ui.Context, entry plugin.StoreEntry, already, update bool) {
	ps := w.pluginState
	entryCopy := entry

	ui.Column().
		Role(ui.RoleNone).
		Label("Store Card " + entry.ID).
		Style(
			pluginGridCardStyle(rc),
		).Children(func() {
		// Header: Full-width plugin title
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(entry.Name).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(14),
				s.FontWeight(s.Semibold),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
			)
		})

		// Clickable GitHub / Git repository address chip
		if entry.URL != "" {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				renderRepoLinkChip(rc, c, entry.URL)
			})
		}

		// Headline popularity pills: GitHub Stars & Download count
		renderStoreMetricPills(rc, ps, entryCopy)

		// Description body (grows to keep card footers aligned across each grid row)
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(40)).Children(func() {
			desc := strings.TrimSpace(storeDescription(entry))
			if desc == "" {
				desc = i18n.T("settings.plugin.noDesc")
			}
			ui.Text(desc).Style(
				s.FontSize(12.5),
				s.LineHeight(1.48),
				s.MaxLines(3),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					if strings.TrimSpace(storeDescription(entry)) == "" {
						return s.TextColor(rc.sc().textMuted)
					}
					return s.TextColor(rc.sc().textSecondary)
				}),
			)
		})

		if len(entry.Capabilities) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5), s.Wrap(true)).Children(func() {
				for _, capName := range entry.Capabilities {
					if strings.TrimSpace(capName) == "" {
						continue
					}
					ui.Badge(capName).Style(kubaiCompactBadgeStyle(rc.sc, ""))
				}
			})
		}

		// Subtle repository info strip (latest version, forks, license, updated time)
		renderPluginMetaRow(rc, ps, entry.URL, &entryCopy, "", "", false)

		// Subtle divider + De-cluttered Footer (Official + Compatibility badges left, Install/Installed right)
		ui.Divider().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			return s.Background(pluginHairlineBg(rc))
		}))

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				if entry.IsOfficial() {
					ui.Badge(i18n.T("settings.plugin.filterOfficial")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
				}
				if label, tone := storeCompatibilityBadge(entry); label != "" {
					ui.Badge(label).Style(kubaiCompactBadgeStyle(rc.sc, tone), s.NoShrink(true))
				}
			})

			ui.Box().Style(s.NoShrink(true)).Children(func() {
				if already && !update {
					ui.Row().Style(
						s.Height(30),
						s.Padding(0, 12),
						s.Radius(9999),
						s.Align(s.Center),
						s.Gap(5),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
						}),
					).Children(func() {
						kubaiLineIconView("check", 12.5, 2.1, func(bool) s.Color { return rc.sc().positive })
						ui.Text(i18n.T("common.installed")).Style(
							s.FontSize(12),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().positive) }),
						)
					})
					return
				}

				ui.PrimaryButton(func() string {
					if ps.isInstalling(entry.ID) {
						return i18n.T("common.installing")
					}
					if update {
						return i18n.T("settings.network.ytdlpUpdate")
					}
					return i18n.T("common.install")
				}).
					Label(func() string {
						key := "settings.plugin.installItem"
						if update {
							key = "settings.plugin.extUpdateLabel"
						}
						return i18n.Tf(key, map[string]any{"name": entry.Name})
					}).
					Disabled(func() bool { return ps.isInstalling(entry.ID) }).
					Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
					OnClick(func() {
						if !ps.beginInstall(entry.ID) {
							return
						}
						go func() {
							err := ps.installStoreEntry(context.Background(), entry)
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
			s.Padding(2, 6, 2, 0),
			s.Radius(6),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(5),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.textSecondary),
					s.Hover(s.Background(sc.tileSurface), s.TextColor(sc.textPrimary)),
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

func renderStoreMetricPills(rc *renderCtx, ps *PluginPageState, entry plugin.StoreEntry) {
	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		loading := ps.starsLoading.Get()
		resolved := resolvePluginStats(stats, stars, entry.URL, &entry)
		_, isGH := plugin.GitHubRepoSlug(entry.URL)
		showStars := resolved.HasStars || (isGH && loading)
		showDownloads := resolved.HasDownloads
		if !showStars && !showDownloads {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			if showStars {
				renderStarPillContent(rc, entry.URL, entry.ID, resolved.Stars, resolved.HasStars)
			}
			if showDownloads {
				renderDownloadPillContent(rc, entry.URL, entry.ID, resolved.Downloads)
			}
		})
	})
}

func renderStarPill(rc *renderCtx, ps *PluginPageState, rawURL string, fallback *plugin.StoreEntry) {
	slug, isGH := plugin.GitHubRepoSlug(rawURL)
	if !isGH && (fallback == nil || fallback.Stars == nil) {
		return
	}
	fallbackID := ""
	if fallback != nil {
		fallbackID = fallback.ID
	}

	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		loading := ps.starsLoading.Get()
		resolved := resolvePluginStats(stats, stars, rawURL, fallback)
		if !resolved.HasStars && !(isGH && loading) {
			return
		}
		_ = slug
		renderStarPillContent(rc, rawURL, fallbackID, resolved.Stars, resolved.HasStars)
	})
}

func renderStarPillContent(rc *renderCtx, rawURL, fallbackID string, count int, ready bool) {
	slug, isGH := plugin.GitHubRepoSlug(rawURL)
	accTarget := fallbackID
	if isGH {
		accTarget = slug
	}
	label := "…"
	tip := i18n.T("settings.plugin.loadingStars")
	if ready {
		label = formatStarCount(count)
		tip = i18n.Tf("settings.plugin.starsTooltip", map[string]any{"count": count})
	}

	ui.Row().
		Role(ui.RoleNone).
		Label("Stars "+accTarget).
		Tooltip(tip).
		Style(
			s.Height(24),
			s.Padding(0, 8),
			s.Radius(9999),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Gap(4),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				bg, _, _ := studio.PillSurfaceColors(toStudioColors(rc.sc()))
				return s.Background(bg)
			}),
		).Children(func() {
		starFilledIconView(11, s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if ready {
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
				if ready {
					return s.TextColor(sc.textPrimary)
				}
				return s.TextColor(sc.textMuted)
			}),
		)
	})
}

func renderDownloadPill(rc *renderCtx, ps *PluginPageState, rawURL, fallbackID string, fallback *plugin.StoreEntry) {
	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		resolved := resolvePluginStats(stats, stars, rawURL, fallback)
		if !resolved.HasDownloads {
			return
		}
		renderDownloadPillContent(rc, rawURL, fallbackID, resolved.Downloads)
	})
}

func renderDownloadPillContent(rc *renderCtx, rawURL, fallbackID string, count int) {
	slug, isGH := plugin.GitHubRepoSlug(rawURL)
	accTarget := fallbackID
	if isGH {
		accTarget = slug
	}
	label := formatStarCount(count)
	tip := i18n.Tf("settings.plugin.downloadsTooltip", map[string]any{"count": count})

	ui.Row().
		Role(ui.RoleNone).
		Label("Downloads "+accTarget).
		Tooltip(tip).
		Style(
			s.Height(24),
			s.Padding(0, 8),
			s.Radius(9999),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Gap(4),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				bg, _, _ := studio.PillSurfaceColors(toStudioColors(rc.sc()))
				return s.Background(bg)
			}),
		).Children(func() {
		kubaiLineIconView("download", 11, 1.85, func(bool) s.Color { return rc.sc().brand })
		ui.Text(label).Style(
			s.FontSize(11),
			s.FontWeight(s.Medium),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)
	})
}

func renderPluginMetaRow(rc *renderCtx, ps *PluginPageState, rawURL string, fallback *plugin.StoreEntry, installedAuthor, installedVersion string, isInstalled bool) {
	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		resolved := resolvePluginStats(stats, stars, rawURL, fallback)
		_, isGH := plugin.GitHubRepoSlug(rawURL)

		type metaItem struct {
			icon    string
			text    string
			tooltip string
			accent  bool
		}
		var items []metaItem

		// Latest release version (for store cards, or for installed cards when a newer/different tag is published)
		if ver := formatVersionTag(resolved.LatestVersion); ver != "" {
			if !isInstalled || !samePluginVersion(ver, installedVersion) {
				items = append(items, metaItem{
					text:    ver,
					tooltip: i18n.Tf("settings.plugin.latestVersionTooltip", map[string]any{"version": ver}),
					accent:  isInstalled,
				})
			}
		}

		// Author (when helpful and not already duplicated by github.com/owner/repo)
		author := strings.TrimSpace(installedAuthor)
		if author == "" && !isGH {
			author = strings.TrimSpace(resolved.Author)
		}
		if author != "" && isInstalled && rawRepoPresent(rawURL) {
			items = append(items, metaItem{text: author})
		} else if author != "" && !isInstalled && !isGH {
			items = append(items, metaItem{text: author})
		}

		// Forks
		if resolved.HasForks && resolved.Forks > 0 {
			items = append(items, metaItem{
				icon:    "git-branch",
				text:    formatStarCount(resolved.Forks),
				tooltip: i18n.Tf("settings.plugin.forksTooltip", map[string]any{"count": resolved.Forks}),
			})
		}

		// License
		if lic := strings.TrimSpace(resolved.License); lic != "" {
			items = append(items, metaItem{
				text:    lic,
				tooltip: i18n.Tf("settings.plugin.licenseTooltip", map[string]any{"license": lic}),
			})
		}

		// Last updated
		if !resolved.UpdatedAt.IsZero() {
			dateStr := resolved.UpdatedAt.UTC().Format("2006-01-02")
			items = append(items, metaItem{
				icon:    "clock",
				text:    formatCompactUpdated(resolved.UpdatedAt, time.Now()),
				tooltip: i18n.Tf("settings.plugin.updatedTooltip", map[string]any{"date": dateStr}),
			})
		}

		if len(items) == 0 {
			return
		}

		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(6),
			s.Wrap(true),
		).Children(func() {
			for i, it := range items {
				if i > 0 {
					ui.Text("·").Role(ui.RoleNone).Style(
						s.FontSize(11),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted.Alpha(0.65)) }),
					)
				}
				item := it
				row := ui.Row().Style(s.Align(s.Center), s.Gap(3.5), s.NoShrink(true))
				if item.tooltip != "" {
					row.Tooltip(item.tooltip)
				}
				row.Children(func() {
					if item.icon != "" {
						kubaiLineIconView(item.icon, 10.5, 1.7, kubaiSubtleIconColor)
					}
					ui.Text(item.text).Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							if item.accent {
								return s.TextColor(sc.brand)
							}
							return s.TextColor(sc.textMuted)
						}),
					)
				})
			}
		})
	})
}

func rawRepoPresent(rawURL string) bool {
	return strings.TrimSpace(rawURL) != ""
}

func resolvePluginStats(stats map[string]plugin.GitHubRepoStats, stars map[string]int, rawURL string, fallback *plugin.StoreEntry) plugin.GitHubRepoStats {
	var out plugin.GitHubRepoStats
	if fallback != nil {
		out = fallback.FallbackStats()
	}
	if slug, ok := plugin.GitHubRepoSlug(rawURL); ok {
		key := strings.ToLower(slug)
		if st, exists := stats[key]; exists {
			out = out.Merge(st)
		}
		if !out.HasStars {
			if cnt, exists := stars[key]; exists {
				out.Stars = cnt
				out.HasStars = true
			}
		}
	}
	return out
}

func formatVersionTag(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return "v" + v[1:]
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

func samePluginVersion(a, b string) bool {
	norm := func(v string) string {
		v = strings.TrimSpace(v)
		v = strings.TrimPrefix(v, "v")
		v = strings.TrimPrefix(v, "V")
		return strings.ToLower(v)
	}
	na, nb := norm(a), norm(b)
	return na != "" && na == nb
}

func formatCompactUpdated(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	diff := now.Sub(t)
	if diff < 0 {
		return t.UTC().Format("2006-01-02")
	}
	days := int(diff.Hours() / 24)
	if days <= 0 {
		return i18n.T("settings.plugin.updatedToday")
	}
	if days < 30 {
		return i18n.Tf("settings.plugin.updatedDaysAgo", map[string]any{"days": days})
	}
	if days < 365 {
		months := max(1, days/30)
		return i18n.Tf("settings.plugin.updatedMonthsAgo", map[string]any{"months": months})
	}
	return t.UTC().Format("2006-01")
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
					pluginGridCardStyle(rc),
					s.Height(156),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Width(120), s.Height(14), s.Radius(6), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
						ui.Box().Style(s.Width(44), s.Height(22), s.Radius(9999), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
					})
					ui.Box().Style(s.Width(176), s.Height(16), s.Radius(6), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
					ui.Box().Style(s.Width(s.Fill), s.Height(12), s.Radius(6), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
					ui.Box().Style(s.Width(190), s.Height(12), s.Radius(6), s.Dynamic(func() s.Attr { return s.Background(rc.sc().mutedBg) }))
				})
			}
		})
		ui.Text(i18n.T("settings.plugin.loadingCatalog")).Style(
			s.FontSize(12),
			pluginSectionHeaderPad(rc),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
		)
	})
}

func pluginGridCardStyle(rc *renderCtx) s.Attr {
	if rc != nil && rc.embedded {
		return s.Of(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(16, 18, 14, 18),
			s.Radius(14),
			s.BorderWidth(0),
			s.Gap(10),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if sc.dark {
					return s.Of(
						s.Background(studio.SoftCardBg(toStudioColors(sc))),
						s.Hover(s.Background(s.Hex("#1E1E1E"))),
					)
				}
				return s.Of(
					s.Background(studio.SoftCardBg(toStudioColors(sc))),
					s.Hover(s.Background(s.Hex("#EFEFEF"))),
				)
			}),
		)
	}
	return s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(14, 16, 12, 16),
		s.Radius(12),
		s.BorderWidth(1),
		s.Gap(9),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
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
		s.Height(22),
		s.Padding(0, 8),
		s.Radius(9999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.FontFeatures("tnum"),
		s.Dynamic(func() s.Attr {
			sc := colors()
			switch tone {
			case "brand":
				return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
			case "positive":
				return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
			case "warning":
				return s.Of(s.Background(sc.warning.Alpha(0.14)), s.TextColor(sc.warning))
			case "danger":
				return s.Of(s.Background(sc.danger.Alpha(0.14)), s.TextColor(sc.danger))
			default:
				bg, _, _ := studio.PillSurfaceColors(toStudioColors(sc))
				return s.Of(s.Background(bg), s.TextColor(sc.textSecondary))
			}
		}),
	)
}

func kubaiCompactPrimaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiPrimaryBtnStyle(colors),
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 14),
		s.Radius(9999),
		s.FontSize(12),
	)
}

func kubaiCompactSecondaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiSecondaryBtnStyle(colors),
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 13),
		s.Radius(9999),
		s.FontSize(12),
	)
}

func kubaiCompactDangerBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiDangerBtnStyle(colors),
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 13),
		s.Radius(9999),
		s.FontSize(12),
	)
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
