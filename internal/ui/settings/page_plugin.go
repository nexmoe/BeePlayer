package settings

import (
	"context"
	"errors"
	"fmt"
	"image"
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
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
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
	pluginCardMinWidth  = 268
	pluginGridGap       = 12
)

// PluginPageState manages installed plugins, the built-in Plugin Store catalog,
// and GitHub repository statistics (stars, downloads, versions, forks, updates).
type PluginPageState struct {
	w                  *SettingsWindow
	installed          *ui.Signal[[]*plugin.ManagedPlugin]
	storeEntries       *ui.Signal[[]plugin.StoreEntry]
	repoStars          *ui.Signal[map[string]int]
	repoStats          *ui.Signal[map[string]plugin.GitHubRepoStats]
	storeLoading       *ui.Signal[bool]
	starsLoading       *ui.Signal[bool]
	storeQuery         *ui.Signal[string]
	storeCategory      *ui.Signal[int]
	storeFilter        *ui.Signal[int]             // 0 = All, 1 = Official
	storeSort          *ui.Signal[string]          // default, downloads, stars, updated, name
	installingIDs      *ui.Signal[map[string]bool] // active concurrent installs by plugin ID
	builtinSourcesOpen *ui.Signal[bool]
	detailsOpen        *ui.Signal[bool]
	detailsTarget      *ui.Signal[*pluginDialogTarget]
	detailsError       *ui.Signal[string]
	githubOpen         *ui.Signal[bool]
	githubURL          *ui.Signal[string]
	statusMsg          *ui.Signal[string]
	errorMsg           *ui.Signal[string]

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
}

func newPluginPageState(w *SettingsWindow) *PluginPageState {
	ps := &PluginPageState{
		w:                  w,
		installed:          ui.NewSignalFunc([]*plugin.ManagedPlugin{}, nil),
		storeEntries:       ui.NewSignalFunc([]plugin.StoreEntry{}, nil),
		repoStars:          ui.NewSignalFunc(map[string]int{}, nil),
		repoStats:          ui.NewSignalFunc(map[string]plugin.GitHubRepoStats{}, nil),
		storeLoading:       ui.NewSignal(false),
		starsLoading:       ui.NewSignal(false),
		storeQuery:         ui.NewSignal(""),
		storeFilter:        ui.NewSignal(0),
		storeCategory:      ui.NewSignal(0),
		storeSort:          ui.NewSignal(pluginSortDefault),
		installingIDs:      ui.NewSignalFunc(map[string]bool{}, nil),
		builtinSourcesOpen: ui.NewSignal(false),
		detailsOpen:        ui.NewSignal(false),
		detailsTarget:      ui.NewSignal(&pluginDialogTarget{}),
		detailsError:       ui.NewSignal(""),
		githubOpen:         ui.NewSignal(false),
		githubURL:          ui.NewSignal(""),
		statusMsg:          ui.NewSignal(""),
		errorMsg:           ui.NewSignal(""),
		pageSheetOpen:      ui.NewSignal(false),
		pageSheetTitle:     ui.NewSignal(""),
		pageSheetPlugin:    ui.NewSignal(""),
		pageSheetPath:      ui.NewSignal(""),
		pageSheetIsPrefs:   ui.NewSignal(false),
		pageSheetHost:      ui.NewSignal[*pluginui.WebViewSurfaceHost](nil),
		pageSheetWebView:   ui.NewSignal[*mygo.WebView](nil),
		pageSheetErr:       ui.NewSignal(""),
		permDiffOpen:       ui.NewSignal(false),
		permDiffPluginID:   ui.NewSignal(""),
		permDiffResult:     ui.NewSignalFunc(plugin.PermissionDiff{}, nil),
	}
	if w.deps.PluginStore != nil {
		ps.storeEntries.Set(w.deps.PluginStore.StoreCatalog())
	}
	ps.RefreshInstalled()
	return ps
}

func (ps *PluginPageState) postMain(fn func()) {
	// Plugin sections remount after each install. Dispatch through the window
	// so their cleanup cannot detach the next operation from the UI thread.
	if ps.w.postMainAsync(fn) {
		return
	}
	ps.postMu.Lock()
	defer ps.postMu.Unlock()
	fn()
}

func (ps *PluginPageState) notifyStatus(msg string) {
	ps.statusMsg.Set(msg)
	if msg != "" {
		ps.w.toastSuccess(msg)
	}
}

func (ps *PluginPageState) notifyError(msg string) {
	ps.errorMsg.Set(msg)
	if msg != "" {
		ps.w.toastError(msg)
	}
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
	loc := i18n.Locale()
	slices.SortFunc(list, func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(
			strings.ToLower(a.Text(loc, a.Manifest.Name)),
			strings.ToLower(b.Text(loc, b.Manifest.Name)),
		)
	})
	ps.installed.Set(list)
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
				ps.notifyError(err.Error())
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
	err := ps.installLocalArchive(archivePath)
	if err != nil {
		ps.ShowError(err.Error())
		return err
	}
	return nil
}

func (ps *PluginPageState) installLocalArchive(archivePath string) error {
	manager := ps.w.deps.Plugins
	if manager == nil {
		return errors.New("plugin manager unavailable")
	}
	installed, _, err := manager.InstallOrUpgradePackage(archivePath)
	return ps.finishPluginInstall(installed, plugin.OriginLocal, err)
}

// ShowError displays an error toast on the Plugins settings page.
func (ps *PluginPageState) ShowError(msg string) {
	ps.postMain(func() {
		ps.notifyError(msg)
	})
}

func (ps *PluginPageState) installStoreEntry(ctx context.Context, entry plugin.StoreEntry) error {
	if entry.Bundle == "" {
		return ps.InstallFromURL(ctx, entry.URL)
	}
	installed, err := ps.w.deps.PluginStore.InstallBundled(ctx, entry.ID, ps.w.deps.Plugins)
	return ps.finishPluginInstall(installed, plugin.OriginStore, err)
}

// InstallFromURL installs a package from a GitHub repository or archive URL.
func (ps *PluginPageState) InstallFromURL(ctx context.Context, rawURL string) error {
	store := ps.w.deps.PluginStore
	if store == nil {
		store = &plugin.StoreClient{}
	}
	installed, err := store.InstallManaged(ctx, rawURL, ps.w.deps.Plugins)
	return ps.finishPluginInstall(installed, plugin.OriginStore, err)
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

func (ps *PluginPageState) finishPluginInstall(installed *plugin.ManagedPlugin, origin plugin.InstallOrigin, err error) error {
	if installed == nil {
		return err
	}
	_ = ps.w.deps.Plugins.SetInstallOrigin(installed.Manifest.Identifier, origin)
	if err == nil && !installed.Enabled {
		err = fmt.Errorf("could not enable plugin %s", installed.Manifest.Identifier)
	}
	ps.postMain(func() {
		if err == nil {
			ps.errorMsg.Set("")
			ps.notifyStatus(i18n.Tf("settings.plugin.statusInstalled", map[string]any{"dest": installed.Root}))
		}
		if ps.w.deps.OnPluginsChanged != nil {
			ps.w.deps.OnPluginsChanged()
		}
		ps.RefreshInstalled()
	})
	return err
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
	ps.notifyStatus(i18n.Tf("settings.plugin.statusUninstalled", map[string]any{"name": p.Text(i18n.Locale(), p.Manifest.Name)}))
	return nil
}

func (ps *PluginPageState) uninstall(p *plugin.ManagedPlugin) error {
	if p == nil {
		return errors.New("plugin is nil")
	}
	if p.Builtin {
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
				ID:        sectionID(PagePlugin, "Plugins"),
				Frameless: true,
				Items: []*Item{
					{
						Title:       i18n.T("settings.plugin.installedHeading"),
						Description: i18n.T("settings.plugin.manageDesc"),
						Keywords: []string{
							"plugin store", "beeplugin", "github", "stars", "repository",
							"permissions", "devtool", "reload", "uninstall", "manage plugins",
							"extensions", "yt-dlp", "HDR Scopes", "built-in",
							i18n.T("settings.plugin.storeHeading"),
							i18n.T("settings.plugin.store.ytdlp.name"),
							i18n.T("settings.plugin.store.hdrScopes.name"),
						},
						Render: func(rc *renderCtx) { w.renderPluginsBrowserSection(rc) },
					},
				},
			},
			{
				ID:        sectionID(PagePlugin, "UI Slots & Overrides"),
				Frameless: true,
				Items: []*Item{
					{
						Title:       i18n.T("settings.plugin.developerMode"),
						Description: i18n.T("settings.plugin.developerModeDesc"),
						PrefKey:     config.KeyPluginDeveloperMode,
						Keywords:    []string{"MCP", "Agent", "IPC", "dev"},
					},
					{
						Title:    settingsText("UI Slots & Overrides", "UI 槽位与覆盖"),
						Keywords: []string{"protected chrome", "conflict"},
						Render:   w.renderPluginDeveloperAndSlotsSection,
					},
				},
			},
		},
	}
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

func partitionInstalledPlugins(list []*plugin.ManagedPlugin, locale string) (manageable, builtinSources []*plugin.ManagedPlugin) {
	for _, p := range list {
		if p == nil {
			continue
		}
		if p.Builtin && !p.CanToggle() {
			builtinSources = append(builtinSources, p)
		} else {
			manageable = append(manageable, p)
		}
	}
	nameCmp := func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(
			strings.ToLower(a.Text(locale, a.Manifest.Name)),
			strings.ToLower(b.Text(locale, b.Manifest.Name)),
		)
	}
	slices.SortFunc(manageable, func(a, b *plugin.ManagedPlugin) int {
		if a.Builtin != b.Builtin {
			if !a.Builtin {
				return -1
			}
			return 1
		}
		return nameCmp(a, b)
	})
	slices.SortFunc(builtinSources, nameCmp)
	return manageable, builtinSources
}

func pluginIconWellBg(sc kubaiColors) s.Color {
	if sc.dark {
		return s.RGBA(255, 255, 255, 0.075)
	}
	return s.RGBA(15, 23, 42, 0.055)
}

func installedPluginIcon(plug *plugin.ManagedPlugin, entry *plugin.StoreEntry) image.Image {
	if entry != nil {
		return entry.InstalledIcon(plug)
	}
	return plug.IconImage()
}

func storeEntryIconName(entry plugin.StoreEntry) string {
	id := entry.ID
	switch {
	case id == extman.YTDLP:
		return "download"
	case id == extman.HDRScopes:
		return "gauge"
	case strings.HasPrefix(id, "io.beeplayer.source."):
		kind := strings.TrimPrefix(id, "io.beeplayer.source.")
		switch kind {
		case "local":
			return "folder"
		case "s3":
			return "hard-drive"
		case "jellyfin", "emby", "plex", "fnos":
			return "play"
		default:
			return "server"
		}
	case entry.EffectiveCategory() == plugin.CategoryScraper:
		return "sparkles"
	case entry.EffectiveCategory() == plugin.CategorySource:
		return "globe"
	case strings.EqualFold(strings.TrimSpace(entry.Compatibility), "beeplayer"):
		return "sparkles"
	default:
		return "plug"
	}
}

func pluginIconName(plug *plugin.ManagedPlugin) string {
	if plug == nil {
		return "plug"
	}
	id := plug.Manifest.Identifier
	switch {
	case id == plugin.StudioID:
		return "sparkles"
	case plug.Development || plug.IsExternal:
		return "file-code"
	default:
		return storeEntryIconName(plugin.StoreEntry{ID: id, Category: string(plug.EffectiveCategory())})
	}
}

func renderPluginQuietActionBtn(rc *renderCtx, icon, text, label, tooltip string, disabled any, onClick func()) ui.Element {
	btn := ui.ButtonBase().
		Label(label).
		OnClick(onClick).
		Style(
			s.Height(28),
			s.MinHeight(28),
			s.Padding(0, 10),
			s.Radius(14),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(5),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.textSecondary),
					s.Hover(s.Background(sc.hoverBg), s.TextColor(sc.textPrimary)),
					s.Pressed(s.Background(sc.pressedBg), s.TextColor(sc.textPrimary)),
				)
			}),
		)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	if disabled != nil {
		switch d := disabled.(type) {
		case bool:
			btn.Disabled(d)
		case func() bool:
			btn.Disabled(d)
		case *ui.Signal[bool]:
			if d != nil {
				btn.Disabled(d)
			}
		}
	}
	btn.Children(func() {
		if icon != "" {
			kubaiLineIconView(icon, 13, 1.75, func(bool) s.Color { return rc.sc().textSecondary })
		}
		ui.Text(text).Role(ui.RoleNone).Style(
			s.FontSize(12),
			s.FontWeight(s.Medium),
			s.SingleLine(true),
		)
	})
	return btn
}

func renderPluginOriginBadge(rc *renderCtx, plug *plugin.ManagedPlugin, inStore bool) {
	if plug == nil {
		return
	}
	origin := plug.EffectiveOrigin()
	if origin == plugin.OriginStore && !plug.Builtin && !plug.Development && !plug.IsExternal && !inStore {
		origin = plugin.OriginLocal
	}
	switch origin {
	case plugin.OriginDev:
		ui.Badge(i18n.T("settings.plugin.originDev")).
			Label("Plugin Origin Dev "+plug.Manifest.Identifier).
			Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
	case plugin.OriginLocal:
		ui.Badge(i18n.T("settings.plugin.originLocal")).
			Label("Plugin Origin Local "+plug.Manifest.Identifier).
			Style(kubaiCompactBadgeStyle(rc.sc, "warning"), s.NoShrink(true))
	case plugin.OriginBuiltin:
		ui.Badge(i18n.T("settings.plugin.builtinBadge")).
			Style(kubaiCompactBadgeStyle(rc.sc, ""), s.NoShrink(true))
	}
}

func renderPluginInstalledStatusBadge(rc *renderCtx, id string, enabled bool) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Plugin Installed Badge "+id).
		Style(
			s.Height(20),
			s.Padding(0, 7.5),
			s.Radius(9999),
			s.Align(s.Center),
			s.Gap(3.5),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if enabled {
					return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
				}
				return s.Of(s.Background(sc.positive.Alpha(0.09)), s.TextColor(sc.positive.Alpha(0.82)))
			}),
		).Children(func() {
		kubaiLineIconView("check", 10.5, 2.2, func(bool) s.Color {
			if enabled {
				return rc.sc().positive
			}
			return rc.sc().positive.Alpha(0.82)
		})
		ui.Text(i18n.T("common.installed")).Style(
			s.FontSize(10.5),
			s.FontWeight(s.Semibold),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if enabled {
					return s.TextColor(rc.sc().positive)
				}
				return s.TextColor(rc.sc().positive.Alpha(0.82))
			}),
		)
	})
}

func pluginInstalledCardHighlight(rc *renderCtx, installed, enabled bool) s.Attr {
	if !installed {
		return s.Attr{}
	}
	return s.Of(
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			var border, hover s.Color
			switch {
			case enabled && sc.dark:
				border, hover = sc.positive.Alpha(0.32), sc.positive.Alpha(0.48)
			case enabled:
				border, hover = sc.positive.Alpha(0.36), sc.positive.Alpha(0.52)
			case sc.dark:
				border, hover = sc.positive.Alpha(0.18), sc.positive.Alpha(0.30)
			default:
				border, hover = sc.positive.Alpha(0.22), sc.positive.Alpha(0.34)
			}
			return s.Of(
				s.BorderColor(border),
				s.Hover(s.BorderColor(hover)),
			)
		}),
	)
}

func (w *SettingsWindow) renderInstallActionsMenu(rc *renderCtx) {
	ps := w.pluginState
	post := ps.postMain
	open := ui.NewSignal(false)
	btn := ui.ButtonBase().
		Label(i18n.T("settings.plugin.installMenu")).
		Style(
			kubaiCompactPrimaryBtnStyle(rc.sc),
			s.Height(28),
			s.MinHeight(28),
			s.Padding(0, 12),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(5),
			s.NoShrink(true),
		).
		OnClick(func() { open.Set(!open.Peek()) }).
		Children(func() {
			kubaiLineIconView("plus", 12.5, 2.0, func(bool) s.Color { return rc.sc().primaryText })
			ui.Text(i18n.T("settings.plugin.installMenu")).Role(ui.RoleNone).Style(
				s.FontSize(12),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().primaryText) }),
			)
		})

	menuItem := func(icon, title, tooltip string, disabled func() bool, onClick func()) {
		row := ui.ButtonBase().
			Label(title).
			OnClick(func() {
				open.Set(false)
				onClick()
			}).
			Style(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(8),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(9),
				s.Cursor(s.CursorPointer),
				ui.Animate(settingsRowTransition),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(
						s.Background(s.Transparent),
						s.TextColor(sc.textPrimary),
						s.Hover(s.Background(sc.hoverBg)),
						s.Pressed(s.Background(sc.pressedBg)),
					)
				}),
			)
		if tooltip != "" {
			row.Tooltip(tooltip)
		}
		if disabled != nil {
			row.Disabled(disabled)
		}
		row.Children(func() {
			if icon == "github" {
				githubMarkIconView(13.5, s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }))
			} else {
				kubaiLineIconView(icon, 13.5, 1.8, func(bool) s.Color { return rc.sc().textSecondary })
			}
			ui.Text(title).Role(ui.RoleNone).Style(
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
			)
		})
	}

	ui.PopoverBase(btn, open, func(panel ui.Element) {
		panel.Label("Install Plugin Menu").Style(
			studio.PopoverPanelStyle(func() studio.Colors { return toStudioColors(rc.sc()) }, 232),
			s.Padding(6),
			s.Gap(2),
		).Children(func() {
			menuItem("github", i18n.T("settings.plugin.installGitHub"), "", nil, func() {
				ps.githubURL.Set("")
				ps.githubOpen.Set(true)
			})
			menuItem("download", i18n.T("settings.plugin.installLocal"), "", nil, func() {
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Parent:  w.Window(),
						Title:   i18n.T("settings.plugin.installLocalTitle"),
						Filters: []mygo.FileFilter{{Name: i18n.T("settings.plugin.installLocalTitle"), Extensions: []string{"beeplugin"}}},
					})
					if err != nil || len(paths) == 0 {
						return
					}
					preview, err := plugin.InspectPackage(paths[0])
					ps.postMain(func() {
						if err != nil {
							ps.notifyError(err.Error())
							return
						}
						w.OpenLocalPluginDialog(preview)
					})
				}()
			})
			menuItem("folder-open", i18n.T("settings.plugin.loadDev"), i18n.T("settings.plugin.loadDevHint"),
				func() bool { return w.deps.Plugins == nil || w.deps.Plugins.SafeMode },
				func() {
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
								ps.notifyError(err.Error())
								return
							}
							ps.errorMsg.Set("")
							ps.notifyStatus(i18n.Tf("settings.plugin.loadedDev", map[string]any{"name": loaded.Manifest.Name}))
							ps.RefreshInstalled()
							if w.deps.OnPluginsChanged != nil {
								w.deps.OnPluginsChanged()
							}
						})
					}()
				},
			)
		})
	})
}

func (w *SettingsWindow) renderPluginsBrowserSection(rc *renderCtx) {
	ps := w.pluginState
	c := ui.Current()

	sortValues := []string{pluginSortDefault, pluginSortDownloads, pluginSortStars, pluginSortUpdated, pluginSortName}
	sortLabels := map[string]string{
		pluginSortDefault:   i18n.T("settings.plugin.sortFeatured"),
		pluginSortDownloads: i18n.T("settings.plugin.sortDownloads"),
		pluginSortStars:     i18n.T("settings.plugin.sortStars"),
		pluginSortUpdated:   i18n.T("settings.plugin.sortUpdated"),
		pluginSortName:      i18n.T("settings.plugin.sortName"),
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		// Single unified top bar: flat underline tabs on left, minimal refresh + install menu on right
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
			s.BorderWidth(0, 0, 1, 0),
			s.Dynamic(func() s.Attr { return s.BorderColor(pluginHairlineBg(rc)) }),
		).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.ScrollX)).Children(func() {
				studio.Tabs(
					ps.storeCategory,
					[]string{
						i18n.T("common.all"),
						i18n.T("settings.plugin.tabInstalled"),
						i18n.T("settings.plugin.catSource"),
						i18n.T("settings.plugin.catScraper"),
						i18n.T("settings.plugin.catPlayback"),
					},
					studio.TabUnderline,
					func() studio.Colors { return toStudioColors(rc.sc()) },
				).Label(i18n.T("settings.plugin.storeCategory")).Style(s.Height(38), s.Gap(20))
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Padding(0, 0, 6, 0), s.NoShrink(true)).Children(func() {
				pluginCardIconButton(rc, i18n.T("settings.plugin.refreshStore"), "rotate-cw", func() {
					ps.refreshStoreAsync(true)
				}).Disabled(ps.storeLoading)
				w.renderInstallActionsMenu(rc)
			})
		})

		// Single unified Search + Filter toolbar
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			w.renderStoreSearchField(rc)
			ui.Show(func() bool { return ps.storeCategory.Get() != storeTabInstalled }, func() {
				seg := settingsSegmented(rc, ps.storeFilter, i18n.T("common.all"), i18n.T("settings.plugin.filterOfficial"))
				seg.Label(i18n.T("settings.plugin.filterLabel")).Style(s.Height(36), s.MinHeight(36), s.Radius(18), s.NoShrink(true))
				item := s.Of(s.Height(30), s.MinHeight(30), s.Padding(0, 12), s.Radius(15))
				seg.Choice(0).Style(item)
				seg.Choice(1).Style(item)
				settingsSelectNamed(rc, ps.storeSort, sortValues, func(v string) string { return sortLabels[v] }).
					Label(i18n.T("settings.plugin.sortLabel")).Style(s.MinWidth(116), s.Height(36), s.MinHeight(36), s.Radius(18), s.NoShrink(true))
			})
		})

		// Single unified content surface (swipe left/right on mobile to switch category tabs)
		contentCol := ui.Column().Role(ui.RoleNone).Label("Plugins Browser Content").Style(s.Width(s.Fill), s.Gap(settingsSectionCardGap))
		studio.AttachTabIndexSwipe(
			contentCol,
			ps.storeCategory,
			func() int { return 5 },
			func() bool { return platform.IsMobile() || rc.isCompact() },
			nil,
		)
		contentCol.Children(func() {
			ui.Dynamic(func() {
				tab := ps.storeCategory.Get()
				query := strings.TrimSpace(ps.storeQuery.Get())
				locale := i18n.Locale()

				installedList := ps.installed.Get()
				installedByID := make(map[string]*plugin.ManagedPlugin, len(installedList))
				for _, p := range installedList {
					if p != nil {
						installedByID[p.Manifest.Identifier] = p
					}
				}
				storeEntries := ps.storeEntries.Get()
				storeByID := make(map[string]plugin.StoreEntry, len(storeEntries))
				for _, e := range storeEntries {
					storeByID[e.ID] = e
				}

				matchesInstalled := func(p *plugin.ManagedPlugin) bool {
					if p == nil {
						return false
					}
					if query == "" {
						return true
					}
					cat := p.EffectiveCategory()
					hay := p.Text(locale, p.Manifest.Name) + " " + p.Manifest.Identifier + " " + p.Text(locale, p.Manifest.Description) + " " + p.Manifest.Author.Name + " " + string(cat) + " " + pluginCategoryLabel(cat) + " " + string(p.EffectiveOrigin())
					return storeMatches(query, hay)
				}

				if tab == storeTabInstalled {
					manageable, builtinSources := partitionInstalledPlugins(installedList, locale)
					var ordered []*plugin.ManagedPlugin
					for _, p := range manageable {
						if matchesInstalled(p) {
							ordered = append(ordered, p)
						}
					}
					for _, p := range builtinSources {
						if matchesInstalled(p) {
							ordered = append(ordered, p)
						}
					}

					if len(ordered) == 0 {
						renderPluginCardContainer(rc, "", func() {
							if query != "" {
								w.renderNoMatchingPluginsCard(rc, query, tab)
								return
							}
							emptystate.Render(emptystate.Config{
								Illustration: emptystate.PluginsIllustration(),
								Title:        i18n.T("settings.plugin.noInstalled"),
								Colors:       settingsEmptyStatePalette(rc.sc),
								Compact:      true,
							})
						})
						return
					}

					ui.Box().Role(ui.RoleNone).Label("Installed Plugins Grid").Style(pluginGridStyle()).Children(func() {
						for _, plug := range ordered {
							var storeEntry *plugin.StoreEntry
							if entry, ok := storeByID[plug.Manifest.Identifier]; ok {
								storeEntry = &entry
							}
							w.renderInstalledPluginCard(rc, plug, installedPluginRepo(plug, storeByID[plug.Manifest.Identifier].URL), storeEntry)
						}
					})
					return
				}

				entries := ps.filteredStoreEntriesForCategory(tab, true)
				entryIDs := make(map[string]bool, len(entries))
				for _, e := range entries {
					entryIDs[e.ID] = true
				}

				// Include built-in plugins (Studio & built-in sources) and any local/dev-only
				// installed plugins matching the active category & Official filter.
				onlyOfficial := ps.storeFilter.Get() == 1
				manageable, builtinSources := partitionInstalledPlugins(installedList, locale)
				var extraInstalled []*plugin.ManagedPlugin
				appendExtra := func(list []*plugin.ManagedPlugin) {
					for _, p := range list {
						if p == nil || entryIDs[p.Manifest.Identifier] {
							continue
						}
						if !storeCategoryMatches(tab, p.EffectiveCategory()) {
							continue
						}
						if onlyOfficial && !p.Builtin {
							continue
						}
						if !matchesInstalled(p) {
							continue
						}
						extraInstalled = append(extraInstalled, p)
					}
				}
				appendExtra(manageable)
				appendExtra(builtinSources)

				if len(entries) == 0 && len(extraInstalled) == 0 {
					if ps.storeLoading.Get() {
						renderStoreLoadingGrid(rc)
						return
					}
					renderPluginCardContainer(rc, "", func() {
						w.renderNoMatchingPluginsCard(rc, query, tab)
					})
					return
				}

				ui.Box().Role(ui.RoleNone).Label("Plugin Store Grid").Style(pluginGridStyle()).Children(func() {
					for _, entry := range entries {
						installedPlug := installedByID[entry.ID]
						present := installedPlug != nil
						update := present && entry.Bundle != "" && plugin.IsNewerVersion(entry.Version, installedPlug.Manifest.Version)
						w.renderStorePluginCard(rc, c, entry, installedPlug, update)
					}
					for _, plug := range extraInstalled {
						var storeEntry *plugin.StoreEntry
						if entry, ok := storeByID[plug.Manifest.Identifier]; ok {
							storeEntry = &entry
						}
						w.renderInstalledPluginCard(rc, plug, installedPluginRepo(plug, storeByID[plug.Manifest.Identifier].URL), storeEntry)
					}
				})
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
						ps.postMain(func() { ps.notifyError(err.Error()) })
					}
				}()
			})
		},
	})
}

func (w *SettingsWindow) renderNoMatchingPluginsCard(rc *renderCtx, query string, tab int) {
	ps := w.pluginState
	ui.Column().Style(s.Width(s.Fill), s.Padding(24, 18), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(i18n.T("settings.plugin.noMatching")).Style(
			s.FontSize(13.5),
			s.FontWeight(s.Semibold),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)
		ui.Text(i18n.T("settings.plugin.noMatchingDesc")).Style(
			s.FontSize(12),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
		)
		if strings.TrimSpace(query) != "" || ps.storeFilter.Get() != 0 || tab != storeAll {
			ui.Button(i18n.T("settings.plugin.clearFilters")).
				Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
				OnClick(func() {
					ps.storeQuery.Set("")
					ps.storeFilter.Set(0)
					ps.storeCategory.Set(storeAll)
				})
		}
	})
}

func installedPluginRepo(plug *plugin.ManagedPlugin, storeURL string) string {
	if plug == nil {
		return ""
	}
	if strings.TrimSpace(plug.Manifest.GHRepo) != "" {
		return plug.Manifest.GHRepo
	}
	if storeURL != "" {
		return storeURL
	}
	if _, ok := plugin.GitHubRepoSlug(plug.Manifest.Author.URL); ok {
		return plug.Manifest.Author.URL
	}
	return ""
}

func (w *SettingsWindow) renderBuiltinSourcesDisclosure(rc *renderCtx, sources []*plugin.ManagedPlugin, locale string, defaultExpanded bool) {
	ps := w.pluginState
	names := make([]string, 0, len(sources))
	for _, p := range sources {
		names = append(names, p.Text(locale, p.Manifest.Name))
	}
	preview := strings.Join(names, " · ")
	title := settingsText("Built-in Sources", "内置媒体源")

	renderPluginCardContainer(rc, "Built-in Sources Card", func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.ButtonBase().
				Label(title).
				OnClick(func() { ps.builtinSourcesOpen.Set(!ps.builtinSourcesOpen.Peek()) }).
				Style(
					s.Width(s.Fill),
					s.MinHeight(46),
					s.Padding(10, 16),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(12),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						return s.Hover(s.Background(rc.sc().hoverBg))
					}),
				).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Box().Role(ui.RoleNone).Style(
						s.Width(28),
						s.Height(28),
						s.Radius(8),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							return s.Background(pluginIconWellBg(rc.sc()))
						}),
					).Children(func() {
						kubaiLineIconView("layers", 14, 1.75, func(bool) s.Color { return rc.sc().textSecondary })
					})
					ui.Text(title).Role(ui.RoleNone).Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					ui.Badge(strconv.Itoa(len(sources))).Style(kubaiCompactBadgeStyle(rc.sc, ""), s.Height(19), s.NoShrink(true))
					ui.Show(func() bool { return !(defaultExpanded || ps.builtinSourcesOpen.Get()) }, func() {
						ui.Text(preview).Role(ui.RoleNone).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(12),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
						)
					})
				})

				ui.Box().Role(ui.RoleNone).Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Dynamic(func() {
						icon := "chevron-right"
						if defaultExpanded || ps.builtinSourcesOpen.Get() {
							icon = "chevron-down"
						}
						kubaiLineIconView(icon, 14, 1.85, func(bool) s.Color { return rc.sc().textMuted })
					})
				})
			})

			ui.Show(func() bool { return defaultExpanded || ps.builtinSourcesOpen.Get() }, func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(0, 16)).Children(func() {
						ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
							return s.Background(pluginHairlineBg(rc))
						}))
					})
					gridLabel := "Built-in Sources Grid"
					if defaultExpanded {
						gridLabel = "Installed Plugins Grid"
					}
					ui.Box().
						Role(ui.RoleNone).
						Label(gridLabel).
						Style(
							s.Width(s.Fill),
							s.Padding(12, 16, 14, 16),
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(208))),
							s.Gap(8),
							s.Align(s.Stretch),
							s.JustifyItems(s.Stretch),
						).Children(func() {
						for _, plug := range sources {
							w.renderBuiltinSourceTile(rc, plug, locale)
						}
					})
				})
			})
		})
	})
}

func (w *SettingsWindow) renderBuiltinSourceTile(rc *renderCtx, plug *plugin.ManagedPlugin, locale string) {
	name := plug.Text(locale, plug.Manifest.Name)
	desc := strings.TrimSpace(plug.Text(locale, plug.Manifest.Description))
	version := formatVersionTag(plug.Manifest.Version)

	ui.Row().
		Role(ui.RoleNone).
		Label("Installed Card "+plug.Manifest.Identifier).
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(9, 11),
			s.Radius(10),
			s.Align(s.Center),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				bg, _, _ := studio.PillSurfaceColors(toStudioColors(sc))
				return s.Background(bg)
			}),
		).Children(func() {
		ui.Box().Role(ui.RoleNone).Style(
			s.Width(28),
			s.Height(28),
			s.Radius(8),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if sc.dark {
					return s.Background(s.RGBA(255, 255, 255, 0.06))
				}
				return s.Background(s.RGBA(15, 23, 42, 0.045))
			}),
		).Children(func() {
			kubaiLineIconView(pluginIconName(plug), 13.5, 1.75, func(bool) s.Color { return rc.sc().textSecondary })
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(name).Tooltip(name).Style(
					s.MinWidth(0),
					s.FontSize(12.5),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				if version != "" {
					ui.Text(version).Style(
						s.FontSize(10.5),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				}
			})
			if desc != "" {
				ui.Text(desc).Tooltip(desc).Style(
					s.FontSize(11.5),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			}
		})
	})
}

func (w *SettingsWindow) renderInstalledPluginCard(rc *renderCtx, plug *plugin.ManagedPlugin, rawRepo string, storeEntry *plugin.StoreEntry) {
	ps := w.pluginState
	locale := i18n.Locale()
	name := plug.Text(locale, plug.Manifest.Name)
	desc := strings.TrimSpace(plug.Text(locale, plug.Manifest.Description))
	hasDescription := desc != ""
	if !hasDescription {
		desc = i18n.T("settings.plugin.noDesc")
	}
	author := strings.TrimSpace(plug.Manifest.Author.Name)
	if plug.Builtin && author == "BeePlayer" {
		author = ""
	}
	hasSettings := plug.Enabled && plug.Manifest.SettingsSchema != nil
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
			ps.postMain(func() {
				if err != nil {
					ps.notifyError(err.Error())
				} else if w.deps.OnPluginsChanged != nil {
					w.deps.OnPluginsChanged()
				}
				ps.RefreshInstalled()
				busy.Set(false)
			})
		}()
	})

	version := formatVersionTag(plug.Manifest.Version)
	var metaParts []string
	if version != "" {
		metaParts = append(metaParts, version)
	}
	if rawRepo == "" && author != "" {
		metaParts = append(metaParts, author)
	}
	metaLine := strings.Join(metaParts, " · ")

	ui.Column().
		Role(ui.RoleNone).
		Label("Installed Card "+plug.Manifest.Identifier).
		OnClick(func() { w.OpenPluginDialog(plug.Manifest.Identifier) }).
		Style(
			pluginGridCardStyle(rc),
			pluginInstalledCardHighlight(rc, !plug.Builtin, plug.Enabled),
			s.Cursor(s.CursorPointer),
		).Children(func() {
		// Zone 1 — Unified Header: 30×30 icon well + Title + concise subtitle + top-right actions/switch
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Box().Role(ui.RoleNone).Style(
				s.Width(30),
				s.Height(30),
				s.Radius(8),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					if enSig.Get() {
						return s.Background(sc.brand.Alpha(0.13))
					}
					return s.Background(pluginIconWellBg(sc))
				}),
			).Children(func() {
				if studio.RenderPluginIcon(installedPluginIcon(plug, storeEntry), plug.Manifest.Identifier, 30, 8) {
					return
				}
				kubaiLineIconView(pluginIconName(plug), 14, 1.8, func(bool) s.Color {
					sc := rc.sc()
					if enSig.Get() {
						return sc.brand
					}
					return sc.textMuted
				})
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1.5)).Children(func() {
				ui.Text(name).Tooltip(name).Style(
					s.MinWidth(0),
					s.FontSize(14),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				if metaLine != "" {
					ui.Text(metaLine).Tooltip(metaLine).Style(pluginCardMetadataStyle(rc))
				}
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
				if !plug.Builtin {
					renderPluginInstalledStatusBadge(rc, plug.Manifest.Identifier, plug.Enabled)
				}
				if hasSettings {
					pluginCardIconButton(rc, settingsText("Plugin Settings ", "插件设置 ")+name, "settings", func() {
						if id := w.schemaPageID(plug.Manifest.Identifier); id != "" {
							w.searchQuery.Set("")
							w.SelectPage(id)
						}
					}).Disabled(busy)
				}
			})
		})

		// Zone 2 — Body: Description (grows cleanly to align card footers across grid row)
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(38)).Children(func() {
			ui.Text(desc).Tooltip(desc).Style(
				s.FontSize(12.5),
				s.LineHeight(1.48),
				s.MaxLines(3),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					if !hasDescription {
						return s.TextColor(rc.sc().textMuted)
					}
					return s.TextColor(rc.sc().textSecondary)
				}),
			)
		})

		// Zone 3 — Unified Footer: Category + Install Origin tags left, Switch or Built-in Ready right
		ui.Divider().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			return s.Background(pluginHairlineBg(rc))
		}))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Badge(pluginCategoryLabel(plug.EffectiveCategory())).Style(kubaiCompactBadgeStyle(rc.sc, ""), s.NoShrink(true))
				if plug.CanToggle() {
					renderPluginOriginBadge(rc, plug, storeEntry != nil)
				}
			})
			if plug.CanToggle() {
				settingsSwitch(rc, enSig, "").Label(i18n.Tf("settings.plugin.enableItem", map[string]any{"name": name})).Disabled(busy)
			} else {
				ui.Row().Tooltip(i18n.T("settings.plugin.builtinSourceReady")).Style(
					s.Height(26),
					s.Padding(0, 10),
					s.Radius(9999),
					s.Align(s.Center),
					s.Gap(4.5),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.positive.Alpha(0.13)), s.TextColor(sc.positive))
					}),
				).Children(func() {
					kubaiLineIconView("check", 11.5, 2.1, func(bool) s.Color { return rc.sc().positive })
					ui.Text(i18n.T("settings.plugin.builtinBadge")).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().positive) }),
					)
				})
			}
		})
	})
}

func renderPluginPermissionBadges(rc *renderCtx, perms []string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Wrap(true)).Children(func() {
		if len(perms) == 0 {
			ui.Badge(i18n.T("settings.plugin.sandboxed")).Style(kubaiCompactBadgeStyle(rc.sc, ""))
		}
		for _, perm := range perms {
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
}

func (w *SettingsWindow) renderInstalledPluginActions(rc *renderCtx, plug *plugin.ManagedPlugin, name string, busy *ui.Signal[bool]) {
	ps := w.pluginState
	c := ui.Current()
	renderPluginPermissionBadges(rc, plug.Manifest.Permissions)

	ui.Divider().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		return s.Background(pluginHairlineBg(rc))
	}))
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
		if strings.TrimSpace(plug.Manifest.PreferencesPage) != "" {
			ui.Button(settingsText("Preferences", "偏好设置")).
				Label(settingsText("Preferences ", "偏好设置 ") + name).
				Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
				OnClick(func() {
					w.ClosePluginDialog()
					ps.openPluginPageSheet(plug, plug.Manifest.PreferencesPage, true)
				})
		}
		if strings.TrimSpace(plug.Manifest.HelpPage) != "" {
			ui.Button(settingsText("Help", "帮助")).
				Label(settingsText("Help ", "帮助 ") + name).
				Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
				OnClick(func() {
					w.ClosePluginDialog()
					ps.openPluginHelpPage(c, plug)
				})
		}
		ui.Button(i18n.T("common.reload")).
			Label(i18n.Tf("settings.plugin.reloadItem", map[string]any{"name": name})).
			Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
			Disabled(func() bool { return !plug.Enabled || busy.Get() }).
			OnClick(func() {
				if w.deps.Plugins != nil {
					w.ClosePluginDialog()
					busy.Set(true)
					go func() {
						err := w.deps.Plugins.Reload(plug.Manifest.Identifier)
						ps.postMain(func() {
							busy.Set(false)
							if err != nil {
								ps.notifyError(err.Error())
							} else {
								ps.notifyStatus(i18n.Tf("settings.plugin.statusReloaded", map[string]any{"name": name}))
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
			Label(i18n.Tf("settings.plugin.devToolItem", map[string]any{"name": name})).
			Style(kubaiCompactSecondaryBtnStyle(rc.sc)).
			OnClick(func() {
				if w.deps.Actions.OpenPluginDevTool != nil {
					w.ClosePluginDialog()
					w.deps.Actions.OpenPluginDevTool(plug.Manifest.Identifier)
				}
			})
		label := i18n.T("common.uninstall")
		accessible := i18n.Tf("settings.plugin.uninstallItem", map[string]any{"name": name})
		if plug.Development {
			label = i18n.T("settings.plugin.unloadDev")
			accessible = label + " " + name
		}
		ui.Button(label).
			Label(accessible).
			Disabled(busy).
			Style(kubaiCompactDangerBtnStyle(rc.sc)).
			OnClick(func() {
				w.ClosePluginDialog()
				busy.Set(true)
				go func() {
					err := ps.uninstall(plug)
					ps.postMain(func() {
						busy.Set(false)
						if err != nil {
							ps.notifyError(err.Error())
							return
						}
						if w.deps.OnPluginsChanged != nil {
							w.deps.OnPluginsChanged()
						}
						ps.RefreshInstalled()
						if plug.Development {
							ps.notifyStatus(i18n.T("settings.plugin.unloadedDev"))
						} else {
							ps.notifyStatus(i18n.Tf("settings.plugin.statusUninstalled", map[string]any{"name": name}))
						}
					})
				}()
			})
	})
}

func pluginCardIconButton(rc *renderCtx, label, icon string, action func()) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).OnClick(action).
		Style(
			s.Width(28), s.Height(28), s.Radius(14), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(
					s.Background(s.Transparent),
					s.Hover(s.Background(sc.hoverBg)),
					s.Pressed(s.Background(sc.pressedBg)),
				)
			}),
		).Children(func() {
		kubaiLineIconView(icon, 14.5, 1.8, func(bool) s.Color { return rc.sc().textSecondary })
	})
}

const (
	storeAll = iota
	storeTabInstalled
	storeCategorySource
	storeCategoryScraper
	storeCategoryPlayback
)

func pluginCategoryLabel(cat plugin.PluginCategory) string {
	switch cat {
	case plugin.CategorySource:
		return i18n.T("settings.plugin.catSource")
	case plugin.CategoryScraper:
		return i18n.T("settings.plugin.catScraper")
	default:
		return i18n.T("settings.plugin.catPlayback")
	}
}

func storeCategoryMatches(tab int, cat plugin.PluginCategory) bool {
	switch tab {
	case storeCategorySource:
		return cat == plugin.CategorySource
	case storeCategoryScraper:
		return cat == plugin.CategoryScraper
	case storeCategoryPlayback:
		return cat == plugin.CategoryPlayback
	default:
		return true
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

func (ps *PluginPageState) filteredStoreEntriesForCategory(category int, useStats bool) []plugin.StoreEntry {
	all := ps.storeEntries.Get()
	query := ps.storeQuery.Get()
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
		cat := e.EffectiveCategory()
		if !storeCategoryMatches(category, cat) {
			continue
		}
		if onlyOfficial && !e.IsOfficial() {
			continue
		}
		if e.Bundle != "" {
			e.Name = storeText(e.Name)
			e.Description = storeText(e.Description)
		}
		if query != "" && !storeMatches(query, e.Name+" "+e.ID+" "+e.Description+" "+e.URL+" "+e.Author+" "+e.License+" "+string(cat)+" "+pluginCategoryLabel(cat)) {
			continue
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

func storeText(text string) string {
	if key, ok := strings.CutPrefix(text, "$t:"); ok {
		return i18n.T(key)
	}
	return text
}

func (w *SettingsWindow) renderStorePluginCard(rc *renderCtx, c *ui.Context, entry plugin.StoreEntry, installedPlug *plugin.ManagedPlugin, update bool) {
	ps := w.pluginState
	entryCopy := entry
	already := installedPlug != nil

	ui.Column().
		Role(ui.RoleNone).
		Label("Store Card "+entry.ID).
		OnClick(func() { w.OpenPluginDialog(entry.ID) }).
		Style(
			pluginGridCardStyle(rc),
			pluginInstalledCardHighlight(rc, already, already && installedPlug.Enabled),
			s.Cursor(s.CursorPointer),
		).Children(func() {
		// Zone 1 — Unified Header Block: Matching 30×30 icon well + Title + Repo/Source subtitle
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Box().Role(ui.RoleNone).Style(
				s.Width(30),
				s.Height(30),
				s.Radius(8),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					if already {
						return s.Background(sc.positive.Alpha(0.13))
					}
					if entry.IsOfficial() {
						return s.Background(sc.brand.Alpha(0.11))
					}
					return s.Background(pluginIconWellBg(sc))
				}),
			).Children(func() {
				if studio.RenderPluginIcon(entry.IconImage(), entry.ID, 30, 8) {
					return
				}
				kubaiLineIconView(storeEntryIconName(entry), 14, 1.8, func(bool) s.Color {
					sc := rc.sc()
					if already {
						return sc.positive
					}
					if entry.IsOfficial() {
						return sc.brand
					}
					return sc.textSecondary
				})
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1.5)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(entry.Name).Tooltip(entry.Name).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					if already {
						renderPluginInstalledStatusBadge(rc, entry.ID, installedPlug.Enabled)
					} else if entry.IsOfficial() {
						ui.Badge(i18n.T("settings.plugin.filterOfficial")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.Height(20), s.NoShrink(true))
					}
				})

				if entry.URL != "" {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
						renderRepoLinkChip(rc, c, entry.URL)
					})
				} else if sub := strings.TrimSpace(entry.Author); sub != "" {
					if ver := formatVersionTag(entry.Version); ver != "" {
						sub += " · " + ver
					}
					ui.Text(sub).Style(pluginCardMetadataStyle(rc))
				}
			})
		})

		// Zone 2 — Body: Description + optional capability tags + quiet borderless telemetry
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(38)).Children(func() {
				desc := strings.TrimSpace(entry.Description)
				if desc == "" {
					desc = i18n.T("settings.plugin.noDesc")
				}
				ui.Text(desc).Style(
					s.FontSize(12.5),
					s.LineHeight(1.48),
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

			if len(entry.Capabilities) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Wrap(true)).Children(func() {
					for _, capName := range entry.Capabilities {
						if strings.TrimSpace(capName) == "" {
							continue
						}
						ui.Badge(capName).Style(kubaiCompactBadgeStyle(rc.sc, ""), s.Height(19), s.FontSize(10.5))
					}
				})
			}

			// Compact borderless popularity & repository info strip
			if entry.URL != "" || entry.Downloads != nil || entry.Stars != nil || entry.License != "" || entry.UpdatedAt != "" {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					renderPluginMetricPills(rc, ps, entry.URL, entry.ID, &entryCopy)
					renderPluginMetaRow(rc, ps, entry.URL, &entryCopy, "", "", false)
				})
			}
		})

		// Zone 3 — Calm Footer: Subtle hairline + Compatibility tag left, Install/Installed right
		ui.Divider().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			return s.Background(pluginHairlineBg(rc))
		}))

		ui.Row().Style(s.Width(s.Fill), s.MinHeight(24), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Badge(pluginCategoryLabel(entry.EffectiveCategory())).Style(kubaiCompactBadgeStyle(rc.sc, ""), s.NoShrink(true))
				if already && entry.IsOfficial() {
					ui.Badge(i18n.T("settings.plugin.filterOfficial")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
				}
				if installedPlug != nil && (installedPlug.EffectiveOrigin() == plugin.OriginLocal || installedPlug.EffectiveOrigin() == plugin.OriginDev) {
					renderPluginOriginBadge(rc, installedPlug, true)
				}
				if already && update {
					ui.Badge(i18n.T("common.update")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
				}
				if label, tone := storeCompatibilityBadge(entry); label != "" {
					ui.Badge(label).Style(kubaiCompactBadgeStyle(rc.sc, tone), s.NoShrink(true))
				}
			})

			ui.Box().Role(ui.RoleNone).Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				kubaiLineIconView("chevron-right", 13.5, 1.85, func(bool) s.Color { return rc.sc().textMuted })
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

func renderPluginMetricPills(rc *renderCtx, ps *PluginPageState, rawURL, fallbackID string, fallback *plugin.StoreEntry) {
	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		loading := ps.starsLoading.Get()
		resolved := resolvePluginStats(stats, stars, rawURL, fallback)
		_, isGH := plugin.GitHubRepoSlug(rawURL)
		showStars := resolved.HasStars || (isGH && loading)
		showDownloads := resolved.HasDownloads
		if !showStars && !showDownloads {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
			if showStars {
				renderStarPillContent(rc, rawURL, fallbackID, resolved.Stars, resolved.HasStars)
			}
			if showDownloads {
				renderDownloadPillContent(rc, rawURL, fallbackID, resolved.Downloads)
			}
		})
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
			s.Align(s.Center),
			s.Gap(4),
			s.NoShrink(true),
		).Children(func() {
		starFilledIconView(11.5, s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if ready {
				return s.TextColor(sc.warning)
			}
			return s.TextColor(sc.textMuted)
		}))
		ui.Text(label).Style(
			s.FontSize(11.5),
			s.FontWeight(s.Medium),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if ready {
					return s.TextColor(sc.textSecondary)
				}
				return s.TextColor(sc.textMuted)
			}),
		)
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
			s.Align(s.Center),
			s.Gap(4),
			s.NoShrink(true),
		).Children(func() {
		kubaiLineIconView("download", 11.5, 1.85, func(bool) s.Color { return rc.sc().brand })
		ui.Text(label).Style(
			s.FontSize(11.5),
			s.FontWeight(s.Medium),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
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
				row := ui.Row().Style(s.Align(s.Center), s.Gap(3.5), s.MinWidth(0), s.MaxWidth(s.Fill))
				if item.tooltip != "" {
					row.Tooltip(item.tooltip)
				}
				row.Children(func() {
					if item.icon != "" {
						kubaiLineIconView(item.icon, 10.5, 1.7, kubaiSubtleIconColor)
					}
					ui.Text(item.text).Style(
						s.MinWidth(0),
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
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
			Style(pluginGridStyle()).Children(func() {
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

func pluginGridStyle() s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(pluginCardMinWidth))),
		s.Gap(pluginGridGap),
		s.Align(s.Stretch),
		s.JustifyItems(s.Stretch),
	)
}

func pluginCardMetadataStyle(rc *renderCtx) s.Attr {
	return s.Of(
		s.MinWidth(0),
		s.MaxWidth(s.Fill),
		s.FontSize(11),
		s.FontFeatures("tnum"),
		s.SingleLine(true),
		s.Ellipsis("…"),
		s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
	)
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
