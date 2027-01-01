package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/ytdlp"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func (a *Application) pluginStore() *plugin.StoreClient {
	if a.PluginStore != nil {
		return a.PluginStore
	}
	return sourceplugin.Store()
}

func translateStoreText(raw string) string {
	if key, ok := strings.CutPrefix(raw, "$t:"); ok {
		return i18n.T(key)
	}
	return raw
}

func storeEntryMatchesQuery(query, haystack string) bool {
	haystack = strings.ToLower(haystack)
	for _, token := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(haystack, token) {
			return false
		}
	}
	return true
}

func (a *Application) pluginSummaryRow(pl *plugin.ManagedPlugin, locale string) desktopRow {
	key := pl.Manifest.Identifier
	instances := []string{}
	if a.Plugins.GlobalInstance(key) != nil {
		instances = append(instances, "global")
	}
	if hub := a.Plugins.StateHub(key); hub != nil {
		for _, label := range a.Players.ListPlayerLabels() {
			for _, i := range a.Plugins.PlayerInstances(label) {
				if i.StateHub() == hub {
					instances = append(instances, label)
				}
			}
		}
	}
	row := desktopRow{
		"pluginId":            key,
		"identifier":          key,
		"name":                pl.Text(locale, pl.Manifest.Name),
		"description":         pl.Text(locale, pl.Manifest.Description),
		"version":             pl.Manifest.Version,
		"apiVersion":          pl.Manifest.BeePlayerAPIVersion,
		"category":            string(pl.EffectiveCategory()),
		"state":               pl.State,
		"installed":           true,
		"canUninstall":        pl.CanUninstall(),
		"compatibility":       pl.Compatibility,
		"optionalPermissions": pl.Manifest.OptionalPermissions,
		"grantedPermissions":  a.Plugins.GrantedPermissions(key),
		"pendingVersion":      a.Plugins.PendingUpdate(key),
		"builtin":             pl.Builtin,
		"isExternal":          pl.IsExternal,
		"development":         pl.Development,
		"instances":           instances,
		"permissions":         pl.Manifest.Permissions,
		"hasSettings":         pl.Manifest.SettingsSchema != nil || len(pl.Manifest.PreferenceDefaults) > 0 || pl.Manifest.PreferencesPage != "",
	}
	if pl.Manifest.Author.Name != "" {
		row["author"] = pl.Manifest.Author.Name
	}
	if pl.Manifest.GHRepo != "" {
		row["ghRepo"] = pl.Manifest.GHRepo
	}
	return row
}

func (a *Application) desktopPluginCall(ctx context.Context, req ipc.DevRequest) (any, bool, error) {
	switch req.Method {
	case "plugin_store_list":
		res, err := a.mcpPluginStoreList(ctx, req)
		return res, true, err
	case "plugin_store_get":
		res, err := a.mcpPluginStoreGet(ctx, req)
		return res, true, err
	case "plugin_install":
		res, err := a.mcpPluginInstall(ctx, req)
		return res, true, err
	case "plugin_get":
		res, err := a.mcpPluginGet(req)
		return res, true, err
	case "plugin_activate":
		res, err := a.mcpPluginActivate(req)
		return res, true, err
	case "plugin_uninstall":
		res, err := a.mcpPluginUninstall(req)
		return res, true, err
	case "plugin_settings_get":
		res, err := a.mcpPluginSettingsGet(req)
		return res, true, err
	case "plugin_settings_set":
		res, err := a.mcpPluginSettingsSet(req)
		return res, true, err
	case "plugin_commands":
		res, err := a.mcpPluginCommands(req)
		return res, true, err
	case "plugin_command_run":
		res, err := a.mcpPluginCommandRun(ctx, req)
		return res, true, err
	case "plugin_surface_action":
		res, err := a.mcpPluginSurfaceAction(ctx, req)
		return res, true, err
	case "plugin_tools_list":
		res, err := a.mcpPluginToolsList(req)
		return res, true, err
	case "plugin_tool_call":
		res, err := a.mcpPluginToolCall(ctx, req)
		return res, true, err
	case "plugin_skills_list":
		res, err := a.mcpPluginSkillsList(req)
		return res, true, err
	case "plugin_skill_read":
		res, err := a.mcpPluginSkillRead(req)
		return res, true, err
	case "plugin_search":
		res, err := a.mcpPluginSearch(ctx, req)
		return res, true, err
	case "plugin_source_add":
		res, err := a.mcpPluginSourceAdd(ctx, req)
		return res, true, err
	case "plugin_source_update":
		res, err := a.mcpPluginSourceUpdate(ctx, req)
		return res, true, err
	case "plugin_source_delete":
		res, err := a.mcpPluginSourceDelete(ctx, req)
		return res, true, err
	case "catalog_list":
		res, err := a.mcpCatalogList(ctx, req)
		return res, true, err
	case "catalog_browse":
		res, err := a.mcpCatalogBrowse(ctx, req)
		return res, true, err
	case "catalog_detail":
		res, err := a.mcpCatalogDetail(ctx, req)
		return res, true, err
	case "catalog_play":
		res, err := a.mcpCatalogPlay(ctx, req)
		return res, true, err
	case "plugin_themes_list":
		res, err := a.mcpPluginThemesList(req)
		return res, true, err
	case "plugin_theme_select":
		res, err := a.mcpPluginThemeSelect(req)
		return res, true, err
	case "plugin_slot_override":
		res, err := a.mcpPluginSlotOverride(req)
		return res, true, err
	case "plugin_windows_list":
		res, err := a.mcpPluginWindowsList(req)
		return res, true, err
	case "plugin_window_control":
		res, err := a.mcpPluginWindowControl(ctx, req)
		return res, true, err
	case "plugin_shaders_list":
		res, err := a.mcpPluginShadersList(req)
		return res, true, err
	case "plugin_shader_control":
		res, err := a.mcpPluginShaderControl(req)
		return res, true, err
	case "plugin_providers_list":
		res, err := a.mcpPluginProvidersList(ctx, req)
		return res, true, err
	case "plugin_scraper_search":
		res, err := a.mcpPluginScraperSearch(ctx, req)
		return res, true, err
	case "plugin_danmaku_query":
		res, err := a.mcpPluginDanmakuQuery(ctx, req)
		return res, true, err
	case "plugin_pack":
		res, err := a.mcpPluginPack(req)
		return res, true, err
	case "plugin_scaffold":
		res, err := a.mcpPluginScaffold(req)
		return res, true, err
	default:
		return nil, false, nil
	}
}

type storeEntryItem struct {
	entry         plugin.StoreEntry
	bundledSource bool
}

func (a *Application) loadStoreEntries(ctx context.Context, includeBundledSources bool) ([]storeEntryItem, error) {
	store := a.pluginStore()
	entries, err := store.FetchFor(ctx, a.Plugins)
	seen := make(map[string]bool, len(entries)+8)
	out := make([]storeEntryItem, 0, len(entries)+4)
	for _, e := range entries {
		seen[e.ID] = true
		out = append(out, storeEntryItem{entry: e})
	}
	if includeBundledSources {
		for _, e := range sourceplugin.BundledPackages().StoreCatalog() {
			if seen[e.ID] {
				continue
			}
			seen[e.ID] = true
			out = append(out, storeEntryItem{entry: e, bundledSource: true})
		}
	}
	return out, err
}

func resolveStoreStats(entry plugin.StoreEntry, fetched map[string]plugin.GitHubRepoStats) plugin.GitHubRepoStats {
	st := entry.FallbackStats()
	if slug, ok := plugin.GitHubRepoSlug(entry.URL); ok {
		if remote, exists := fetched[strings.ToLower(slug)]; exists {
			st = st.Merge(remote)
		}
	}
	return st
}

func (a *Application) formatStoreEntryRow(item storeEntryItem, installed *plugin.ManagedPlugin, st plugin.GitHubRepoStats) desktopRow {
	e, report := a.pluginStore().Recommend(item.entry, a.Plugins)
	name := translateStoreText(e.Name)
	view := e.Presentation(i18n.Locale())
	row := desktopRow{
		"pluginId":           e.ID,
		"name":               name,
		"description":        view.Description,
		"screenshotCount":    view.ScreenshotCount,
		"category":           string(e.EffectiveCategory()),
		"official":           e.IsOfficial(),
		"bundled":            e.Bundle != "",
		"bundledSource":      item.bundledSource,
		"compatibility":      report,
		"recommendedVersion": e.Version,
		"installed":          installed != nil,
	}
	if view.Changelog != "" {
		row["changelog"] = view.Changelog
	}
	if view.PublishedAt != "" {
		row["publishedAt"] = view.PublishedAt
	}
	if len(e.Capabilities) > 0 {
		row["capabilities"] = e.Capabilities
	}
	if e.URL != "" {
		row["url"] = e.URL
		if disp := plugin.RepoDisplayAddress(e.URL); disp != "" {
			row["repoDisplay"] = disp
		}
	}
	if e.Version != "" {
		row["version"] = e.Version
	}
	if author := cmp.Or(strings.TrimSpace(e.Author), st.Author); author != "" {
		row["author"] = author
	}
	if st.HasStars {
		row["stars"] = st.Stars
	}
	if st.HasDownloads {
		row["downloads"] = st.Downloads
	}
	if st.HasForks {
		row["forks"] = st.Forks
	}
	if st.License != "" {
		row["license"] = st.License
	}
	if !st.UpdatedAt.IsZero() {
		row["updatedAt"] = st.UpdatedAt.UTC().Format(time.RFC3339)
	}
	latest := cmp.Or(st.LatestVersion, e.Version)
	if latest != "" {
		row["latestVersion"] = latest
	}
	if installed != nil {
		row["installedVersion"] = installed.Manifest.Version
		row["state"] = installed.State
		if (report.Status == "compatible" || report.Status == "degraded") && plugin.IsNewerVersion(e.Version, installed.Manifest.Version) {
			row["updateAvailable"] = true
		} else {
			row["updateAvailable"] = false
		}
	}
	return row
}

func (a *Application) mcpPluginStoreList(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Query                 string `json:"query"`
		Category              string `json:"category"`
		Official              *bool  `json:"official"`
		Installed             *bool  `json:"installed"`
		IncludeBundledSources bool   `json:"includeBundledSources"`
		IncludeStats          bool   `json:"includeStats"`
		Sort                  string `json:"sort"`
		Offset                int    `json:"offset"`
		Limit                 int    `json:"limit"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Offset < 0 || p.Limit < 0 || p.Limit > 100 {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments or page size (maximum 100)")
	}
	if p.Limit == 0 {
		p.Limit = 30
	}
	items, fetchErr := a.loadStoreEntries(ctx, p.IncludeBundledSources)
	if fetchErr != nil && len(items) == 0 {
		return nil, fetchErr
	}
	installedMap := make(map[string]*plugin.ManagedPlugin)
	for _, pl := range a.Plugins.Plugins() {
		installedMap[pl.Manifest.Identifier] = pl
	}

	var fetchedStats map[string]plugin.GitHubRepoStats
	var statsWarning string
	needStats := p.IncludeStats || p.Sort == "stars" || p.Sort == "downloads" || p.Sort == "updated"
	if needStats && a.pluginStore().CanFetchGitHubStars() {
		repos := make([]string, 0, len(items))
		for _, it := range items {
			if slug, ok := plugin.GitHubRepoSlug(it.entry.URL); ok {
				repos = append(repos, slug)
			}
		}
		if len(repos) > 0 {
			var statsErr error
			fetchedStats, statsErr = a.pluginStore().FetchGitHubRepoStats(ctx, repos)
			if statsErr != nil {
				statsWarning = statsErr.Error()
			}
		}
	}

	wantCat := plugin.NormalizeCategory(p.Category)
	if p.Category != "" && wantCat == "" {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: category must be one of %s", strings.Join(plugin.CategoryFilters(), ", "))
	}

	filtered := make([]storeEntryItem, 0, len(items))
	for _, it := range items {
		e := it.entry
		cat := e.EffectiveCategory()
		if !cat.MatchesFilter(wantCat) {
			continue
		}
		if p.Official != nil && e.IsOfficial() != *p.Official {
			continue
		}
		_, isInstalled := installedMap[e.ID]
		if p.Installed != nil && isInstalled != *p.Installed {
			continue
		}
		name := translateStoreText(e.Name)
		if p.Query != "" {
			selected, _ := a.pluginStore().Recommend(e, a.Plugins)
			desc := selected.Presentation(i18n.Locale()).Description
			haystack := strings.Join([]string{
				name, e.ID, desc, e.URL, e.Author, e.License, string(cat), strings.Join(e.Capabilities, " "),
			}, " ")
			if !storeEntryMatchesQuery(p.Query, haystack) {
				continue
			}
		}
		filtered = append(filtered, it)
	}

	switch p.Sort {
	case "", "default":
	case "downloads":
		slices.SortStableFunc(filtered, func(x, y storeEntryItem) int {
			sx, sy := resolveStoreStats(x.entry, fetchedStats), resolveStoreStats(y.entry, fetchedStats)
			if sx.HasDownloads != sy.HasDownloads {
				if sx.HasDownloads {
					return -1
				}
				return 1
			}
			if sx.Downloads != sy.Downloads {
				return sy.Downloads - sx.Downloads
			}
			if sx.Stars != sy.Stars {
				return sy.Stars - sx.Stars
			}
			return strings.Compare(strings.ToLower(translateStoreText(x.entry.Name)), strings.ToLower(translateStoreText(y.entry.Name)))
		})
	case "stars":
		slices.SortStableFunc(filtered, func(x, y storeEntryItem) int {
			sx, sy := resolveStoreStats(x.entry, fetchedStats), resolveStoreStats(y.entry, fetchedStats)
			if sx.HasStars != sy.HasStars {
				if sx.HasStars {
					return -1
				}
				return 1
			}
			if sx.Stars != sy.Stars {
				return sy.Stars - sx.Stars
			}
			return strings.Compare(strings.ToLower(translateStoreText(x.entry.Name)), strings.ToLower(translateStoreText(y.entry.Name)))
		})
	case "updated":
		slices.SortStableFunc(filtered, func(x, y storeEntryItem) int {
			sx, sy := resolveStoreStats(x.entry, fetchedStats), resolveStoreStats(y.entry, fetchedStats)
			hx, hy := !sx.UpdatedAt.IsZero(), !sy.UpdatedAt.IsZero()
			if hx != hy {
				if hx {
					return -1
				}
				return 1
			}
			if hx && !sx.UpdatedAt.Equal(sy.UpdatedAt) {
				if sx.UpdatedAt.After(sy.UpdatedAt) {
					return -1
				}
				return 1
			}
			return strings.Compare(strings.ToLower(translateStoreText(x.entry.Name)), strings.ToLower(translateStoreText(y.entry.Name)))
		})
	case "name":
		slices.SortStableFunc(filtered, func(x, y storeEntryItem) int {
			return strings.Compare(strings.ToLower(translateStoreText(x.entry.Name)), strings.ToLower(translateStoreText(y.entry.Name)))
		})
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: sort must be default, downloads, stars, updated or name")
	}

	page := desktopPage(filtered, ipc.DesktopParams{Offset: p.Offset, Limit: p.Limit}, "entries", func(it storeEntryItem) desktopRow {
		return a.formatStoreEntryRow(it, installedMap[it.entry.ID], resolveStoreStats(it.entry, fetchedStats))
	})
	if fetchErr != nil {
		page["catalogWarning"] = fetchErr.Error()
	}
	if statsWarning != "" {
		page["statsWarning"] = statsWarning
	}
	return page, nil
}

func (a *Application) mcpPluginStoreGet(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID     string `json:"pluginId"`
		IncludeStats *bool  `json:"includeStats"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId is required")
	}
	items, err := a.loadStoreEntries(ctx, true)
	if err != nil && len(items) == 0 {
		return nil, err
	}
	var found *storeEntryItem
	for i := range items {
		if items[i].entry.ID == id {
			found = &items[i]
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: store plugin %q not found", id)
	}
	var fetchedStats map[string]plugin.GitHubRepoStats
	var statsWarning string
	includeStats := p.IncludeStats == nil || *p.IncludeStats
	if includeStats && found.entry.URL != "" && a.pluginStore().CanFetchGitHubStars() {
		if slug, ok := plugin.GitHubRepoSlug(found.entry.URL); ok {
			var statsErr error
			fetchedStats, statsErr = a.pluginStore().FetchGitHubRepoStats(ctx, []string{slug})
			if statsErr != nil {
				statsWarning = statsErr.Error()
			}
		}
	}
	row := a.formatStoreEntryRow(*found, a.Plugins.Plugin(id), resolveStoreStats(found.entry, fetchedStats))
	if statsWarning != "" {
		row["statsWarning"] = statsWarning
	}
	return row, nil
}

func (a *Application) mcpPluginInstall(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string `json:"pluginId"`
		URL      string `json:"url"`
		Path     string `json:"path"`
		Preview  bool   `json:"preview"`
		SHA256   string `json:"sha256"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	sources := 0
	for _, s := range []string{id, p.URL, p.Path} {
		if strings.TrimSpace(s) != "" {
			sources++
		}
	}
	if sources != 1 {
		return nil, errors.New("ERR_INVALID_REQUEST: provide exactly one of pluginId, url or path")
	}
	if a.Plugins.SafeMode {
		return nil, errors.New("ERR_PERMISSION_MISSING: cannot install plugins in safe mode")
	}
	store := a.pluginStore()
	var plan *plugin.InstallPlan
	var err error
	switch {
	case id != "":
		items, fetchErr := a.loadStoreEntries(ctx, true)
		for _, item := range items {
			if item.entry.ID != id {
				continue
			}
			if item.bundledSource {
				store = sourceplugin.BundledPackages()
			}
			plan, err = store.Prepare(ctx, item.entry, a.Plugins)
			break
		}
		if plan == nil && err == nil {
			if fetchErr != nil {
				return nil, fetchErr
			}
			return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: plugin %q not found in store", id)
		}
	case p.URL != "":
		plan, err = store.Prepare(ctx, plugin.StoreEntry{URL: p.URL}, a.Plugins)
	case p.Path != "":
		if !filepath.IsAbs(p.Path) || !strings.EqualFold(filepath.Ext(p.Path), plugin.PackageExtension) {
			return nil, errors.New("ERR_INVALID_REQUEST: absolute .beeplugin archive path required")
		}
		plan, err = plugin.PrepareLocal(p.Path, a.Plugins)
	}
	if err != nil {
		return nil, err
	}
	defer plan.Close()
	if p.Preview {
		view := plan.Presentation(i18n.Locale())
		return desktopRow{"description": view.Description, "changelog": view.Changelog, "screenshotCount": view.ScreenshotCount, "pluginId": plan.Manifest.Identifier, "version": plan.Manifest.Version, "sha256": plan.SHA256,
			"compatibility": plan.Compatibility, "addedPermissions": plan.AddedPermissions, "addedDomains": plan.AddedDomains,
			"lostFeatures": plan.LostFeatures, "featuresKnown": plan.FeaturesKnown, "dependencies": plan.Dependencies,
			"needsApproval": plan.NeedsApproval}, nil
	}
	if p.SHA256 != "" && !strings.EqualFold(p.SHA256, plan.SHA256) {
		return nil, plugin.ErrPackageMismatch
	}
	// The MCP client can confirm the exact initial archive. Changes to existing
	// permissions and multi-package approvals stay in the native review UI.
	first := a.Plugins.Plugin(plan.Manifest.Identifier) == nil
	reviewed := first && p.SHA256 != "" && len(plan.Dependencies) == 0
	installed, upgraded, err := plan.Apply(ctx, reviewed)
	if errors.Is(err, plugin.ErrUpdateQueued) {
		return desktopRow{"queued": true, "pluginId": plan.Manifest.Identifier, "version": plan.Manifest.Version}, nil
	}
	if errors.Is(err, plugin.ErrApprovalRequired) {
		return nil, fmt.Errorf("%s: %w (for a fresh install use preview=true and confirm the sha256)", plugin.ERR_PERMISSION_MISSING, err)
	}
	if err != nil {
		return nil, err
	}
	a.pluginHosts.onUI(a.pluginsChanged)
	if installed == nil {
		return desktopRow{"ok": true, "upgraded": upgraded}, nil
	}
	row := a.pluginSummaryRow(installed, i18n.Locale())
	row["upgraded"] = upgraded
	row["allowedDomains"] = installed.Manifest.AllowedDomains
	return row, nil
}

func (a *Application) mcpPluginGet(req ipc.DevRequest) (any, error) {
	id := req.PluginID
	if id == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId is required")
	}
	pl := a.Plugins.Plugin(id)
	if pl == nil {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: plugin %q not found", id)
	}
	locale := i18n.Locale()
	row := a.pluginSummaryRow(pl, locale)
	view := pl.Presentation(locale)
	row["screenshotCount"] = view.ScreenshotCount
	if view.Changelog != "" {
		row["changelog"] = view.Changelog
	}
	perms := make([]desktopRow, 0, len(pl.Manifest.Permissions))
	for _, name := range pl.Manifest.Permissions {
		spec, ok := plugin.LookupPermission(name)
		pRow := desktopRow{"name": name}
		if ok {
			pRow["level"] = fmt.Sprintf("L%d", spec.Level)
			pRow["description"] = spec.Description
		}
		perms = append(perms, pRow)
	}
	row["permissionDetails"] = perms
	row["allowedDomains"] = pl.Manifest.AllowedDomains
	row["activationEvents"] = pl.Manifest.ActivationEvents
	row["dependencies"] = pl.Manifest.Dependencies
	row["requiredExtensions"] = pl.Manifest.RequiredExtensions
	row["authorDetails"] = pl.Manifest.Author
	if pl.Manifest.PreferencesPage != "" {
		row["preferencesPage"] = pl.Manifest.PreferencesPage
	}
	if pl.Manifest.HelpPage != "" {
		row["helpPage"] = pl.Manifest.HelpPage
	}
	if pl.Manifest.SettingsSchema != nil {
		row["settingsSchema"] = localizeSettingsSchema(pl, pl.Manifest.SettingsSchema, locale)
	}
	row["contributes"] = pl.Manifest.Contributes

	// Live runtime capabilities registered by this plugin.
	caps := desktopRow{}
	if providerID, requiresKey := pl.ProviderInfo(); providerID != "" {
		row["requiresKey"] = requiresKey
		row["providerId"] = providerID
		row["providerActive"] = a.Plugins.Active(id)
		if pl.EffectiveCategory() == plugin.CategoryScraper {
			caps["scraperProviders"] = []string{providerID}
		}
	}
	var sourceIDs []string
	for _, b := range a.pluginHosts.list(id, "source") {
		sourceIDs = append(sourceIDs, b.key)
	}
	if len(sourceIDs) > 0 {
		caps["sources"] = sourceIDs
	}
	var cmdIDs []string
	for _, b := range a.pluginHosts.list(id, "command") {
		cmdIDs = append(cmdIDs, b.key)
	}
	if len(cmdIDs) > 0 {
		caps["commands"] = cmdIDs
	}
	var toolNames []string
	for _, b := range a.pluginHosts.list(id, "tool") {
		toolNames = append(toolNames, b.key)
	}
	if len(toolNames) > 0 {
		caps["tools"] = toolNames
	}
	if skills := a.PluginAgentSkills()[id]; len(skills) > 0 {
		names := make([]string, 0, len(skills))
		for _, sk := range skills {
			names = append(names, cmp.Or(sk.Name, sk.ID))
		}
		caps["skills"] = names
	}
	var themeIDs []string
	if a.PluginThemes != nil {
		for _, t := range a.PluginThemes.Presets() {
			if t.PluginID == id {
				themeIDs = append(themeIDs, t.ID)
			}
		}
	}
	if len(themeIDs) > 0 {
		caps["themes"] = themeIDs
	}
	var sduiIDs []string
	if a.PluginSDUI != nil {
		for _, snap := range a.PluginSDUI.Snapshot() {
			if snap.PluginID == id {
				sduiIDs = append(sduiIDs, snap.SurfaceID)
			}
		}
	}
	if len(sduiIDs) > 0 {
		caps["sduiSurfaces"] = sduiIDs
	}
	var webIDs []string
	if a.PluginSurfaces != nil {
		for _, snap := range a.PluginSurfaces.Snapshot() {
			if snap.PluginID == id {
				webIDs = append(webIDs, snap.SurfaceID)
			}
		}
	}
	if len(webIDs) > 0 {
		caps["webSurfaces"] = webIDs
	}
	var windowIDs []string
	if a.PluginWindows != nil {
		for _, w := range a.PluginWindows.Windows() {
			if w.Spec.PluginID == id {
				windowIDs = append(windowIDs, w.Spec.ID)
			}
		}
	}
	if len(windowIDs) > 0 {
		caps["windows"] = windowIDs
	}
	var shaderIDs []string
	for _, b := range a.pluginHosts.list(id, "shader") {
		shaderIDs = append(shaderIDs, b.key)
	}
	if len(shaderIDs) > 0 {
		caps["shaders"] = shaderIDs
	}
	var detailIDs []string
	for _, b := range a.pluginHosts.list(id, "detail") {
		detailIDs = append(detailIDs, b.key)
	}
	if len(detailIDs) > 0 {
		caps["detailSections"] = detailIDs
	}
	var collectionIDs []string
	for _, b := range a.pluginHosts.list(id, "collection") {
		collectionIDs = append(collectionIDs, b.key)
	}
	if len(collectionIDs) > 0 {
		caps["collections"] = collectionIDs
	}
	var transcriptIDs []string
	for _, b := range a.pluginHosts.list(id, "transcript") {
		transcriptIDs = append(transcriptIDs, b.key)
	}
	if len(transcriptIDs) > 0 {
		caps["transcriptProviders"] = transcriptIDs
	}
	if a.Subtitles != nil {
		var subIDs []string
		for _, sp := range a.Subtitles.Providers() {
			if a.subtitleOwner(sp.ID()) == id {
				subIDs = append(subIDs, sp.ID())
			}
		}
		if len(subIDs) > 0 {
			caps["subtitleProviders"] = subIDs
		}
	}
	row["capabilities"] = caps
	return row, nil
}

func (a *Application) mcpPluginActivate(req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string `json:"pluginId"`
		Event    string `json:"event"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" && p.Event == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: provide pluginId or event")
	}
	if a.Plugins.SafeMode {
		return nil, errors.New("ERR_PERMISSION_MISSING: cannot activate plugins in safe mode")
	}
	if id != "" {
		pl := a.Plugins.Plugin(id)
		if pl == nil {
			return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: plugin %q not found", id)
		}
		if err := a.Plugins.ActivateOnDemand(id); err != nil {
			return nil, err
		}
	}
	if p.Event != "" {
		if err := a.Plugins.TriggerActivation(p.Event); err != nil {
			return nil, err
		}
	}
	a.pluginHosts.onUI(a.pluginsChanged)
	out := desktopRow{"ok": true}
	if id != "" {
		out["pluginId"] = id
		out["state"] = a.Plugins.State(id)
	}
	if p.Event != "" {
		out["event"] = p.Event
	}
	return out, nil
}

func (a *Application) mcpPluginUninstall(req ipc.DevRequest) (any, error) {
	id := req.PluginID
	if id == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId is required")
	}
	pl := a.Plugins.Plugin(id)
	if pl == nil {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: plugin %q not found", id)
	}
	if !pl.CanUninstall() {
		return nil, errors.New("ERR_PERMISSION_MISSING: built-in plugins cannot be uninstalled")
	}
	if pl.Development {
		return nil, errors.New("ERR_INVALID_REQUEST: linked development plugins must be detached with plugin_unload_dev")
	}
	if err := a.Plugins.Uninstall(id); err != nil {
		return nil, err
	}
	a.pluginHosts.onUI(a.pluginsChanged)
	return desktopRow{"pluginId": id, "uninstalled": true}, nil
}

func localizeSettingsSchema(pl *plugin.ManagedPlugin, schema *plugin.SettingsSchema, locale string) *plugin.SettingsSchema {
	if schema == nil {
		return nil
	}
	out := *schema
	out.Page.Title = pl.Text(locale, out.Page.Title)
	out.Sections = make([]plugin.SettingsSection, len(schema.Sections))
	for i, sec := range schema.Sections {
		sec.Title = pl.Text(locale, sec.Title)
		sec.Items = make([]plugin.SettingsItem, len(schema.Sections[i].Items))
		for j, item := range schema.Sections[i].Items {
			item.Title = pl.Text(locale, item.Title)
			item.Description = pl.Text(locale, item.Description)
			item.Placeholder = pl.Text(locale, item.Placeholder)
			item.LinkLabel = pl.Text(locale, item.LinkLabel)
			sec.Items[j] = item
		}
		out.Sections[i] = sec
	}
	return &out
}

func (a *Application) mcpPluginSettingsGet(req ipc.DevRequest) (any, error) {
	id := req.PluginID
	if id == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId is required")
	}
	pl := a.Plugins.Plugin(id)
	if pl == nil {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: plugin %q not found", id)
	}
	values, err := a.Plugins.PreferencesSnapshot(id)
	if err != nil {
		return nil, err
	}
	secretStatus := map[string]bool{}
	if pl.Manifest.SettingsSchema != nil && a.Secrets != nil {
		for _, sec := range pl.Manifest.SettingsSchema.Sections {
			for _, item := range sec.Items {
				if item.Type == "secret" && item.Key != "" {
					val, err := a.Secrets.Get("plugin:" + id + ":" + item.Key)
					secretStatus[item.Key] = err == nil && len(val) > 0
				}
			}
		}
	}
	out := desktopRow{
		"pluginId": id,
		"values":   values,
	}
	if len(secretStatus) > 0 {
		out["secretKeys"] = secretStatus
	}
	if pl.Manifest.SettingsSchema != nil {
		out["schema"] = localizeSettingsSchema(pl, pl.Manifest.SettingsSchema, i18n.Locale())
	}
	if len(pl.Manifest.PreferenceDefaults) > 0 {
		out["defaults"] = pl.Manifest.PreferenceDefaults
	}
	return out, nil
}

func (a *Application) mcpPluginSettingsSet(req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string            `json:"pluginId"`
		Values   map[string]any    `json:"values"`
		Secrets  map[string]string `json:"secrets"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId is required")
	}
	if len(p.Values) == 0 && len(p.Secrets) == 0 {
		return nil, errors.New("ERR_INVALID_REQUEST: provide values and/or secrets to update")
	}
	pl := a.Plugins.Plugin(id)
	if pl == nil {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: plugin %q not found", id)
	}
	updatedKeys := make([]string, 0, len(p.Values))
	defer func() {
		if len(updatedKeys) > 0 {
			a.syncChanged(syncv2.DomainPluginsReview)
		}
	}()
	for _, key := range slices.Sorted(func(yield func(string) bool) {
		for k := range p.Values {
			if !yield(k) {
				return
			}
		}
	}) {
		if err := a.Plugins.SetPreference(id, key, p.Values[key]); err != nil {
			return nil, err
		}
		updatedKeys = append(updatedKeys, key)
	}
	secretUpdated := make([]string, 0, len(p.Secrets))
	if len(p.Secrets) > 0 {
		if a.Secrets == nil {
			return nil, errors.New("secrets store unavailable")
		}
		for _, key := range slices.Sorted(func(yield func(string) bool) {
			for k := range p.Secrets {
				if !yield(k) {
					return
				}
			}
		}) {
			if key == "" || strings.ContainsRune(key, 0) {
				return nil, errors.New("ERR_INVALID_REQUEST: invalid secret key")
			}
			val := p.Secrets[key]
			secretRef := "plugin:" + id + ":" + key
			if val == "" {
				if err := a.Secrets.Delete(secretRef); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
					return nil, err
				}
			} else {
				a.Plugins.RegisterSecret(id, val)
				if err := a.Secrets.Set(secretRef, []byte(val)); err != nil {
					return nil, err
				}
			}
			secretUpdated = append(secretUpdated, key)
		}
	}
	if id == ytdlp.ID {
		a.refreshResolver()
	}
	a.pluginHosts.onUI(func() {
		if w := a.WelcomeWindow; w != nil {
			w.RefreshPluginLayout()
		}
	})
	snapshot, err := a.Plugins.PreferencesSnapshot(id)
	if err != nil {
		return nil, err
	}
	out := desktopRow{
		"pluginId":    id,
		"updatedKeys": updatedKeys,
		"values":      snapshot,
	}
	if len(secretUpdated) > 0 {
		out["secretKeysUpdated"] = secretUpdated
	}
	return out, nil
}

func (a *Application) mcpPluginCommands(req ipc.DevRequest) (any, error) {
	filterID := req.PluginID
	locale := i18n.Locale()
	type cmdKey struct{ pluginID, cmdID string }
	seen := map[cmdKey]desktopRow{}
	order := []cmdKey{}

	// 1. Static manifest commands from available plugins.
	for _, pl := range a.Plugins.Plugins() {
		pid := pl.Manifest.Identifier
		if !pl.Available() || (filterID != "" && pid != filterID) {
			continue
		}
		for _, c := range pl.Manifest.Contributes.Commands {
			cid := cmp.Or(c.ID, c.Name)
			if cid == "" {
				continue
			}
			k := cmdKey{pid, cid}
			if _, exists := seen[k]; !exists {
				order = append(order, k)
			}
			seen[k] = desktopRow{
				"pluginId":    pid,
				"commandId":   cid,
				"title":       pl.Text(locale, cmp.Or(c.Title, c.Label, cid)),
				"accelerator": c.DefaultShortcut,
				"registered":  a.pluginHosts.find(pid, "command", cid, "global") != nil,
				"pluginState": pl.State,
			}
		}
	}
	// 2. Dynamically registered runtime commands.
	for _, b := range a.pluginHosts.list(filterID, "command") {
		k := cmdKey{b.call.PluginID, b.key}
		if row, exists := seen[k]; exists {
			row["registered"] = true
			continue
		}
		title := b.key
		if m, ok := b.data.(map[string]any); ok {
			if t := str(m["title"]); t != "" {
				title = t
			}
		}
		order = append(order, k)
		seen[k] = desktopRow{
			"pluginId":    b.call.PluginID,
			"commandId":   b.key,
			"title":       title,
			"registered":  true,
			"pluginState": a.Plugins.State(b.call.PluginID),
		}
	}
	slices.SortFunc(order, func(x, y cmdKey) int {
		return cmp.Or(strings.Compare(x.pluginID, y.pluginID), strings.Compare(x.cmdID, y.cmdID))
	})
	rows := make([]desktopRow, 0, len(order))
	for _, k := range order {
		rows = append(rows, seen[k])
	}
	return desktopRow{"commands": rows}, nil
}

func (a *Application) mcpPluginCommandRun(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID  string         `json:"pluginId"`
		CommandID string         `json:"commandId"`
		Payload   map[string]any `json:"payload"`
		Player    string         `json:"player"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" || p.CommandID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId and commandId are required")
	}
	pl := a.Plugins.Plugin(id)
	if pl == nil || !pl.Available() {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: available plugin %q not found", id)
	}
	if a.Plugins.State(id) == plugin.StateReadyLazy {
		_ = a.Plugins.TriggerActivation("onCommand:" + p.CommandID)
		if a.Plugins.State(id) == plugin.StateReadyLazy {
			if err := a.Plugins.ActivateOnDemand(id); err != nil {
				return nil, err
			}
		}
	}
	instance := cmp.Or(p.Player, "global")
	trace := plugin.NewTraceID()
	res, err := a.pluginHosts.dispatch(ctx, pluginui.ActionEvent{
		PluginID: id,
		Action:   p.CommandID,
		TraceID:  trace,
		Payload:  p.Payload,
	}, instance)
	if err != nil {
		return nil, err
	}
	logs := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, TraceID: trace})
	return desktopRow{
		"pluginId":  id,
		"commandId": p.CommandID,
		"traceId":   trace,
		"result":    res,
		"logs":      logs,
		"logCount":  len(logs),
	}, nil
}

func (a *Application) mcpPluginSurfaceAction(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID  string         `json:"pluginId"`
		SurfaceID string         `json:"surfaceId"`
		Action    string         `json:"action"`
		Payload   map[string]any `json:"payload"`
		Player    string         `json:"player"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" || p.SurfaceID == "" || p.Action == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId, surfaceId and action are required")
	}
	pl := a.Plugins.Plugin(id)
	if pl == nil || !pl.Available() {
		return nil, fmt.Errorf("ERR_PLUGIN_UNKNOWN: available plugin %q not found", id)
	}
	instance := cmp.Or(p.Player, "global")
	trace := plugin.NewTraceID()
	res, err := a.pluginHosts.dispatch(ctx, pluginui.ActionEvent{
		PluginID:  id,
		SurfaceID: p.SurfaceID,
		Action:    p.Action,
		TraceID:   trace,
		Payload:   p.Payload,
	}, instance)
	if err != nil {
		return nil, err
	}
	logs := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, TraceID: trace})
	return desktopRow{
		"pluginId":  id,
		"surfaceId": p.SurfaceID,
		"action":    p.Action,
		"traceId":   trace,
		"result":    res,
		"logs":      logs,
		"logCount":  len(logs),
	}, nil
}

func shortPluginToolName(key string) string {
	if strings.HasPrefix(key, "plugin__") {
		if idx := strings.LastIndex(key, "__"); idx >= 0 && idx+2 < len(key) {
			return key[idx+2:]
		}
	}
	return key
}

func (a *Application) mcpPluginToolsList(req ipc.DevRequest) (any, error) {
	filterID := req.PluginID
	bindings := a.pluginHosts.list(filterID, "tool")
	rows := make([]desktopRow, 0, len(bindings))
	for _, b := range bindings {
		spec := object(b.data)
		row := desktopRow{
			"pluginId":    b.call.PluginID,
			"name":        b.key,
			"shortName":   shortPluginToolName(b.key),
			"description": str(spec["description"]),
		}
		if params := spec["parameters"]; params != nil {
			row["parameters"] = params
		}
		if ro, ok := spec["readOnly"].(bool); ok {
			row["readOnly"] = ro
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(x, y desktopRow) int {
		return cmp.Or(strings.Compare(str(x["pluginId"]), str(y["pluginId"])), strings.Compare(str(x["name"]), str(y["name"])))
	})
	return desktopRow{"tools": rows}, nil
}

func (a *Application) mcpPluginToolCall(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID  string         `json:"pluginId"`
		ToolName  string         `json:"toolName"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if p.ToolName == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: toolName is required")
	}
	var match *pluginBinding
	var shortMatches []*pluginBinding
	for _, b := range a.pluginHosts.list(id, "tool") {
		if b.key == p.ToolName {
			match = b
			break
		}
		if shortPluginToolName(b.key) == p.ToolName {
			shortMatches = append(shortMatches, b)
		}
	}
	if match == nil {
		if len(shortMatches) == 1 {
			match = shortMatches[0]
		} else if len(shortMatches) > 1 {
			return nil, fmt.Errorf("ERR_INVALID_REQUEST: ambiguous toolName %q; specify pluginId or full tool name", p.ToolName)
		}
	}
	if match == nil {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: plugin tool %q not found", p.ToolName)
	}
	args := p.Arguments
	if args == nil {
		args = map[string]any{}
	}
	res, err := match.invoke(ctx, args)
	if err != nil {
		return nil, err
	}
	return desktopRow{
		"pluginId": match.call.PluginID,
		"toolName": match.key,
		"result":   res,
	}, nil
}

func (a *Application) mcpPluginSkillsList(req ipc.DevRequest) (any, error) {
	filterID := req.PluginID
	skillsMap := a.PluginAgentSkills()
	rows := []desktopRow{}
	for pid, list := range skillsMap {
		if filterID != "" && pid != filterID {
			continue
		}
		for _, sk := range list {
			name := cmp.Or(sk.Name, sk.ID)
			row := desktopRow{
				"pluginId": pid,
				"name":     name,
				"path":     sk.Path,
			}
			if title := cmp.Or(sk.Title, sk.Label); title != "" {
				row["title"] = title
			}
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(x, y desktopRow) int {
		return cmp.Or(strings.Compare(str(x["pluginId"]), str(y["pluginId"])), strings.Compare(str(x["name"]), str(y["name"])))
	})
	return desktopRow{"skills": rows}, nil
}

func (a *Application) mcpPluginSkillRead(req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string `json:"pluginId"`
		Name     string `json:"name"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" || p.Name == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId and name are required")
	}
	content, err := a.ReadPluginSkill(id, p.Name)
	if err != nil {
		return nil, err
	}
	return desktopRow{"pluginId": id, "name": p.Name, "content": content}, nil
}

func (a *Application) mcpPluginSearch(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Query    string `json:"query"`
		PluginID string `json:"pluginId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if strings.TrimSpace(p.Query) == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: query is required")
	}
	filterID := cmp.Or(p.PluginID, req.PluginID)
	groups := a.searchPluginProviders(ctx, p.Query, filterID)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]desktopRow, 0, len(groups))
	for _, g := range groups {
		items := make([]desktopRow, 0, len(g.Items))
		for _, it := range g.Items {
			row := desktopRow{
				"id":       it.ID,
				"title":    it.Title,
				"subtitle": it.Subtitle,
			}
			if it.Badge != "" {
				row["badge"] = it.Badge
			}
			if it.Icon != "" {
				row["icon"] = it.Icon
			}
			if it.MediaID != "" {
				row["mediaId"] = it.MediaID
			}
			if it.Route != "" {
				row["route"] = it.Route
			}
			if it.Action != "" {
				row["action"] = it.Action
			}
			if len(it.Payload) > 0 {
				row["payload"] = it.Payload
			}
			items = append(items, row)
		}
		out = append(out, desktopRow{
			"pluginId": g.PluginID,
			"title":    g.Title,
			"status":   g.status,
			"items":    items,
		})
	}
	return desktopRow{"query": p.Query, "groups": out}, nil
}

func (a *Application) mcpPluginSourceAdd(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID   string            `json:"pluginId"`
		ProviderID string            `json:"providerId"`
		Name       string            `json:"name"`
		Config     map[string]string `json:"config"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId is required")
	}
	row, err := a.AddVFSSource(ctx, welcome.SourceConfig{
		Kind:         welcome.SourcePlugin,
		Name:         p.Name,
		PluginID:     id,
		ProviderKey:  p.ProviderID,
		PluginFields: p.Config,
	})
	if err != nil {
		return nil, err
	}
	cfg, _ := sourceSettings(row)
	return desktopRow{
		"sourceId":   row.ID,
		"pluginId":   cfg.PluginID,
		"providerId": cfg.ProviderKey,
		"name":       row.Name,
		"kind":       row.Kind,
		"autoScan":   row.ScanEnabled,
	}, nil
}

func (a *Application) mcpPluginSourceUpdate(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		SourceID string            `json:"sourceId"`
		Name     string            `json:"name"`
		Config   map[string]string `json:"config"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if p.SourceID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: sourceId is required")
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	existing, err := a.LibraryDB.GetSource(ctx, p.SourceID)
	if err != nil {
		return nil, err
	}
	if existing.Kind != string(vfs.SourcePlugin) {
		return nil, errors.New("ERR_INVALID_REQUEST: source is not a plugin source")
	}
	cfg, err := sourceSettings(existing)
	if err != nil {
		return nil, err
	}
	if p.Name != "" {
		cfg.Name = p.Name
	}
	if p.Config != nil {
		if cfg.PluginFields == nil {
			cfg.PluginFields = make(map[string]string, len(p.Config))
		}
		for k, v := range p.Config {
			cfg.PluginFields[k] = v
		}
	}
	updated, err := a.UpdateVFSSource(ctx, p.SourceID, cfg)
	if err != nil {
		return nil, err
	}
	outCfg, _ := sourceSettings(updated)
	return desktopRow{
		"sourceId":   updated.ID,
		"pluginId":   outCfg.PluginID,
		"providerId": outCfg.ProviderKey,
		"name":       updated.Name,
		"kind":       updated.Kind,
		"autoScan":   updated.ScanEnabled,
	}, nil
}

func (a *Application) mcpPluginSourceDelete(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		SourceID string `json:"sourceId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.SourceID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: sourceId is required")
	}
	if err := a.DeleteVFSSource(ctx, p.SourceID); err != nil {
		return nil, err
	}
	return desktopRow{"sourceId": p.SourceID, "deleted": true}, nil
}

func (a *Application) mcpCatalogList(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string `json:"pluginId"`
		SourceID string `json:"sourceId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	filterPlugin := cmp.Or(p.PluginID, req.PluginID)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	sources := lib.CatalogSources()
	rows := make([]desktopRow, 0, len(sources))
	for _, src := range sources {
		if p.SourceID != "" && src.ID != p.SourceID {
			continue
		}
		pid, providerKey, _ := strings.Cut(src.Provider, "/")
		pid, _ = url.PathUnescape(pid)
		providerKey, _ = url.PathUnescape(providerKey)
		if filterPlugin != "" && pid != filterPlugin {
			continue
		}
		rows = append(rows, desktopRow{
			"sourceId":   src.ID,
			"pluginId":   pid,
			"providerId": providerKey,
			"name":       src.Name,
			"browse":     src.Browse,
			"search":     src.Search,
			"revision":   src.Revision,
			"schema":     src.Schema,
		})
	}
	return desktopRow{"catalogs": rows}, nil
}

func catalogCardRow(c welcome.MediaCard) desktopRow {
	row := desktopRow{
		"catalogId":   c.ID,
		"itemId":      c.CatalogItemID,
		"sourceId":    c.SourceID,
		"title":       c.Title,
		"kind":        string(c.Kind),
		"year":        c.Year,
		"rating":      c.Rating,
		"live":        c.Live,
		"hasArtwork":  c.PosterKey != "",
		"hasBackdrop": c.BackdropKey != "",
		"watched":     c.Watched,
		"favorite":    c.Favorite,
	}
	if link := catalogMediaLink(c); link != "" {
		row["detailUrl"] = link
	}
	if len(c.ExternalTargets) > 0 {
		row["externalOnly"] = true
	}
	if c.Subtitle != "" {
		row["subtitle"] = c.Subtitle
	}
	if c.OriginalTitle != "" {
		row["originalTitle"] = c.OriginalTitle
	}
	if c.Overview != "" {
		row["overview"] = c.Overview
	}
	if len(c.Genres) > 0 {
		row["genres"] = c.Genres
	}
	if len(c.Countries) > 0 {
		row["countries"] = c.Countries
	}
	if c.Status != "" {
		row["status"] = c.Status
	}
	if c.PluginLibrary != nil {
		row["library"] = c.PluginLibrary
	}
	return row
}

func (a *Application) mcpCatalogBrowse(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		SourceID string            `json:"sourceId"`
		Category string            `json:"category"`
		Genre    string            `json:"genre"`
		Region   string            `json:"region"`
		Year     int               `json:"year"`
		Filters  map[string]string `json:"filters"`
		Sort     string            `json:"sort"`
		Query    string            `json:"query"`
		Cursor   string            `json:"cursor"`
		Limit    int               `json:"limit"`
		Refresh  bool              `json:"refresh"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.SourceID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: sourceId is required")
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if _, _, active := a.activeCatalog(p.SourceID); !active {
		if err := a.prepareExistingSource(ctx, p.SourceID); err != nil {
			return nil, err
		}
	}
	var filters map[string][]string
	if len(p.Filters) > 0 {
		filters = make(map[string][]string, len(p.Filters))
		for k, v := range p.Filters {
			if v != "" {
				filters[k] = []string{v}
			}
		}
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	page, err := lib.CatalogPage(ctx, p.SourceID, vfs.CatalogQueryRequest{
		Category: p.Category,
		Genre:    p.Genre,
		Region:   p.Region,
		Year:     p.Year,
		Filters:  filters,
		Sort:     p.Sort,
		Query:    p.Query,
		Cursor:   p.Cursor,
		Limit:    p.Limit,
	}, p.Refresh)
	if err != nil {
		return nil, err
	}
	items := make([]desktopRow, 0, len(page.Items))
	for _, card := range page.Items {
		items = append(items, catalogCardRow(card))
	}
	out := desktopRow{
		"sourceId": p.SourceID,
		"items":    items,
	}
	if page.NextCursor != "" {
		out["nextCursor"] = page.NextCursor
	}
	if len(page.Facets.Genres)+len(page.Facets.Regions)+len(page.Facets.Years)+len(page.Facets.Filters) > 0 {
		out["facets"] = page.Facets
	}
	return out, nil
}

func (a *Application) ensureCatalogHeader(ctx context.Context, catalogID, sourceID, itemID string) (string, string, error) {
	lib := welcomeLibrary{welcomeBridge{app: a}}
	if catalogID == "" {
		if sourceID == "" || itemID == "" {
			return "", "", errors.New("ERR_INVALID_REQUEST: provide catalogId or both sourceId and itemId")
		}
		if _, _, active := a.activeCatalog(sourceID); !active {
			if err := a.prepareExistingSource(ctx, sourceID); err != nil {
				return "", "", err
			}
		}
		_, src, active := a.activeCatalog(sourceID)
		if !active {
			return "", "", fmt.Errorf("ERR_INVALID_REQUEST: source %q is not an active catalog", sourceID)
		}
		catalogID = library.CatalogItemID(sourceID, itemID)
		lib.RestoreCatalogHeader(welcome.MediaCard{
			ID:              catalogID,
			CatalogID:       catalogID,
			CatalogItemID:   itemID,
			SourceID:        sourceID,
			CatalogRevision: src.Revision,
		})
		return catalogID, sourceID, nil
	}
	if view, ok := lib.catalogView(catalogID); ok {
		return catalogID, view.record.SourceID, nil
	}
	if sourceID != "" && itemID != "" {
		if _, _, active := a.activeCatalog(sourceID); !active {
			if err := a.prepareExistingSource(ctx, sourceID); err != nil {
				return "", "", err
			}
		}
		if _, src, active := a.activeCatalog(sourceID); active && library.CatalogItemID(sourceID, itemID) == catalogID {
			lib.RestoreCatalogHeader(welcome.MediaCard{
				ID:              catalogID,
				CatalogID:       catalogID,
				CatalogItemID:   itemID,
				SourceID:        sourceID,
				CatalogRevision: src.Revision,
			})
			return catalogID, sourceID, nil
		}
	}
	return catalogID, sourceID, nil
}

func (a *Application) mcpCatalogDetail(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		CatalogID string `json:"catalogId"`
		SourceID  string `json:"sourceId"`
		ItemID    string `json:"itemId"`
		Season    int    `json:"season"`
		Cursor    string `json:"cursor"`
		Refresh   bool   `json:"refresh"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	catalogID, _, err := a.ensureCatalogHeader(ctx, p.CatalogID, p.SourceID, p.ItemID)
	if err != nil {
		return nil, err
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	detailPage, err := lib.CatalogDetailSeason(ctx, catalogID, p.Season, p.Cursor, "", p.Refresh)
	if err != nil {
		return nil, err
	}
	d := detailPage.Detail
	row := catalogCardRow(d.MediaCard)
	row["tagline"] = d.Tagline
	row["directors"] = d.Directors
	row["cast"] = d.Cast
	row["episodeCount"] = d.EpisodeCount
	if d.RemotePath != "" {
		row["defaultPath"] = d.RemotePath
	}
	if d.Resolution != "" {
		row["resolution"] = d.Resolution
	}
	if d.HDRFormat != "" {
		row["hdrFormat"] = d.HDRFormat
	}
	if d.AudioFormat != "" {
		row["audioFormat"] = d.AudioFormat
	}
	if len(d.Versions) > 0 {
		versions := make([]desktopRow, 0, len(d.Versions))
		for _, v := range d.Versions {
			versions = append(versions, desktopRow{
				"versionId": v.ID,
				"label":     v.Label,
				"path":      v.Path,
			})
		}
		row["versions"] = versions
	}
	if len(d.Seasons) > 0 {
		seasons := make([]desktopRow, 0, len(d.Seasons))
		for _, s := range d.Seasons {
			eps := make([]desktopRow, 0, len(s.Episodes))
			for _, ep := range s.Episodes {
				epRow := desktopRow{
					"episodeId": ep.ID,
					"season":    ep.SeasonNum,
					"episode":   ep.EpisodeNum,
					"title":     ep.Title,
					"path":      ep.RemotePath,
					"watched":   ep.Watched,
				}
				if len(ep.Versions) > 0 {
					routes := make([]string, 0, len(ep.Versions))
					for _, v := range ep.Versions {
						routes = append(routes, v.Label)
					}
					epRow["routes"] = routes
				}
				eps = append(eps, epRow)
			}
			seasons = append(seasons, desktopRow{"season": s.Number, "episodes": eps})
		}
		row["seasons"] = seasons
	}
	if detailPage.NextCursor != "" {
		row["nextCursor"] = detailPage.NextCursor
	}
	if detailPage.UnavailableReason != "" {
		row["unavailableReason"] = detailPage.UnavailableReason
	}
	return row, nil
}

func (a *Application) mcpCatalogPlay(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		CatalogID string `json:"catalogId"`
		SourceID  string `json:"sourceId"`
		ItemID    string `json:"itemId"`
		Path      string `json:"path"`
		Route     string `json:"route"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	catalogID, sourceID, err := a.ensureCatalogHeader(ctx, p.CatalogID, p.SourceID, p.ItemID)
	if err != nil {
		return nil, err
	}
	if _, src, ok := a.activeCatalog(sourceID); ok && src.ExternalOnly {
		return nil, errors.New("ERR_EXTERNAL_ONLY: external_only")
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	path := p.Path
	if path == "" || sourceID == "" {
		detailPage, err := lib.CatalogDetail(ctx, catalogID, "", "", false)
		if err != nil {
			return nil, err
		}
		if sourceID == "" {
			sourceID = detailPage.Detail.SourceID
		}
		if path == "" {
			path = detailPage.Detail.RemotePath
			if path == "" && detailPage.Detail.ResumeEpisode != nil {
				path = detailPage.Detail.ResumeEpisode.RemotePath
			}
			if path == "" && len(detailPage.Detail.Seasons) > 0 && len(detailPage.Detail.Seasons[0].Episodes) > 0 {
				path = detailPage.Detail.Seasons[0].Episodes[0].RemotePath
			}
			if path == "" && len(detailPage.Detail.Versions) > 0 {
				path = detailPage.Detail.Versions[0].Path
			}
		}
	}
	if sourceID == "" || path == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: no playable path found for catalog item")
	}
	rawURL := catalogPlayURL(catalogID, sourceID, path, p.Route)
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	playCtx, err := a.catalogPlaybackContext(ctx, u)
	if err != nil {
		return nil, err
	}
	if err := a.PlayVFS(playCtx, sourceID, path); err != nil {
		return nil, err
	}
	out := desktopRow{"ok": true, "catalogId": catalogID, "sourceId": sourceID, "path": path}
	if p.Route != "" {
		out["route"] = p.Route
	}
	return out, nil
}

func (a *Application) mcpPluginThemesList(req ipc.DevRequest) (any, error) {
	if a.PluginThemes == nil {
		return desktopRow{"activeThemeId": "", "themes": []desktopRow{}}, nil
	}
	filterID := req.PluginID
	activeID := a.PluginThemes.ActiveThemeID()
	presets := a.PluginThemes.Presets()
	rows := make([]desktopRow, 0, len(presets))
	for _, t := range presets {
		if filterID != "" && t.PluginID != filterID {
			continue
		}
		rows = append(rows, desktopRow{
			"themeId":  t.ID,
			"pluginId": t.PluginID,
			"label":    t.Label,
			"base":     t.Base,
			"active":   t.ID == activeID,
		})
	}
	return desktopRow{"activeThemeId": activeID, "themes": rows, "overridesEnabled": a.PluginThemes.OverridesEnabled(), "layout": a.PluginThemes.Layout()}, nil
}

func (a *Application) mcpPluginThemeSelect(req ipc.DevRequest) (any, error) {
	var p struct {
		ThemeID string `json:"themeId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if a.PluginThemes == nil {
		return nil, errors.New("plugin theme manager unavailable")
	}
	var selection config.PluginThemeSelection
	if p.ThemeID != "" {
		for _, preset := range a.PluginThemes.Presets() {
			if preset.ID == p.ThemeID && (req.PluginID == "" || preset.PluginID == req.PluginID) {
				selection = config.PluginThemeSelection{PluginID: preset.PluginID, ThemeID: p.ThemeID}
				break
			}
		}
		if selection.ThemeID == "" {
			return nil, fmt.Errorf("theme preset %q not found", p.ThemeID)
		}
	}
	if a.Config != nil {
		var value any
		if p.ThemeID != "" {
			value = selection
		}
		if err := a.Config.Set(config.KeyPluginTheme, value); err != nil {
			return nil, err
		}
	}
	if err := a.PluginThemes.SelectOwnedTheme(selection.PluginID, selection.ThemeID); err != nil {
		return nil, err
	}
	return desktopRow{"ok": true, "activeThemeId": a.PluginThemes.ActiveThemeID()}, nil
}

func (a *Application) mcpPluginSlotOverride(req ipc.DevRequest) (any, error) {
	var p struct {
		SlotID string `json:"slotId"`
		Winner string `json:"winner"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.SlotID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: slotId is required")
	}
	if a.PluginSlots == nil {
		return nil, errors.New("plugin slot registry unavailable")
	}
	if _, ok := pluginui.LookupSlotSpec(p.SlotID); !ok {
		return nil, fmt.Errorf("%s: unknown slot %q", plugin.ERR_SLOT_UNKNOWN, p.SlotID)
	}
	if p.Winner == "" {
		a.PluginSlots.ResetSlotOverride(p.SlotID)
	} else {
		a.PluginSlots.SetUserReplaceWinner(p.SlotID, p.Winner)
	}
	snap := a.PluginSlots.Snapshot()
	out := desktopRow{
		"ok":        true,
		"slotId":    p.SlotID,
		"winner":    snap.Overrides[p.SlotID],
		"overrides": snap.Overrides,
	}
	if conflict, has := snap.Conflicts[p.SlotID]; has {
		out["conflict"] = conflict
	}
	return out, nil
}

func (a *Application) mcpPluginWindowsList(req ipc.DevRequest) (any, error) {
	filterID := req.PluginID
	windowsList := []desktopRow{}
	if a.PluginWindows != nil {
		for _, w := range a.PluginWindows.Windows() {
			if filterID != "" && w.Spec.PluginID != filterID {
				continue
			}
			windowsList = append(windowsList, desktopRow{
				"windowId":    w.Spec.ID,
				"pluginId":    w.Spec.PluginID,
				"title":       w.Spec.Title,
				"surfaceId":   w.Spec.SurfaceID,
				"style":       string(w.Spec.Style),
				"contentMode": string(w.Spec.ContentMode),
				"visible":     w.Visible,
				"width":       w.Bounds.Width,
				"height":      w.Bounds.Height,
			})
		}
	}
	sduiList := []desktopRow{}
	if a.PluginSDUI != nil {
		for _, s := range a.PluginSDUI.Snapshot() {
			if filterID != "" && s.PluginID != filterID {
				continue
			}
			sduiList = append(sduiList, desktopRow{
				"pluginId":  s.PluginID,
				"surfaceId": s.SurfaceID,
				"revision":  s.Revision,
				"nodeCount": s.NodeCount,
				"lastError": s.LastError,
			})
		}
	}
	webList := []desktopRow{}
	if a.PluginSurfaces != nil {
		for _, s := range a.PluginSurfaces.Snapshot() {
			if filterID != "" && s.PluginID != filterID {
				continue
			}
			webList = append(webList, desktopRow{
				"pluginId":  s.PluginID,
				"surfaceId": s.SurfaceID,
				"asset":     s.Asset,
				"mounted":   s.Mounted,
				"visible":   s.Visible,
			})
		}
	}
	return desktopRow{
		"windows":      windowsList,
		"sduiSurfaces": sduiList,
		"webSurfaces":  webList,
	}, nil
}

func (a *Application) mcpPluginWindowControl(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Action   string `json:"action"`
		WindowID string `json:"windowId"`
		Target   string `json:"target"`
		PluginID string `json:"pluginId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	switch p.Action {
	case "open":
		if p.Target == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: target is required for open action")
		}
		if err := a.devOpen(ctx, id, p.Target); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "action": "open", "target": p.Target}, nil
	case "show", "focus":
		if p.WindowID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: windowId is required")
		}
		if a.PluginWindows == nil {
			return nil, errors.New("plugin window manager unavailable")
		}
		if err := a.PluginWindows.FocusWindow(p.WindowID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "action": p.Action, "windowId": p.WindowID}, nil
	case "hide":
		if p.WindowID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: windowId is required")
		}
		w := a.pluginHosts.window(p.WindowID)
		if w == nil {
			return nil, fs.ErrNotExist
		}
		a.pluginHosts.onUI(w.Hide)
		return desktopRow{"ok": true, "action": "hide", "windowId": p.WindowID}, nil
	case "close":
		if p.WindowID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: windowId is required")
		}
		if a.PluginWindows == nil {
			return nil, errors.New("plugin window manager unavailable")
		}
		a.PluginWindows.ClosePopover(p.WindowID)
		if err := a.PluginWindows.CloseWindow(p.WindowID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "action": "close", "windowId": p.WindowID}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: action must be show, focus, hide, close or open")
	}
}

func (a *Application) mcpPluginShadersList(req ipc.DevRequest) (any, error) {
	filterID := req.PluginID
	bindings := a.pluginHosts.list(filterID, "shader")
	rows := make([]desktopRow, 0, len(bindings))
	for _, b := range bindings {
		rows = append(rows, desktopRow{
			"pluginId": b.call.PluginID,
			"shaderId": b.key,
			"instance": b.call.Instance,
		})
	}
	return desktopRow{"shaders": rows}, nil
}

func (a *Application) mcpPluginShaderControl(req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string `json:"pluginId"`
		ShaderID string `json:"shaderId"`
		Action   string `json:"action"`
		Player   string `json:"player"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	id := cmp.Or(p.PluginID, req.PluginID)
	if id == "" || p.ShaderID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: pluginId and shaderId are required")
	}
	if p.Action != "enable" && p.Action != "disable" {
		return nil, errors.New("ERR_INVALID_REQUEST: action must be enable or disable")
	}
	var match *pluginBinding
	for _, b := range a.pluginHosts.list(id, "shader") {
		if b.key == p.ShaderID {
			match = b
			break
		}
	}
	if match == nil {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: shader %q not found for plugin %q", p.ShaderID, id)
	}
	core := a.pluginHosts.player(plugin.HostCall{Instance: p.Player})
	if core == nil {
		return nil, errors.New("no matching player")
	}
	op := "remove"
	if p.Action == "enable" {
		op = "append"
	}
	if err := core.Command("change-list", []string{"glsl-shaders", op, str(match.data)}); err != nil {
		return nil, err
	}
	return desktopRow{"ok": true, "pluginId": id, "shaderId": p.ShaderID, "action": p.Action, "player": core.Label()}, nil
}

func (a *Application) subtitleOwner(id string) string {
	if rest, ok := strings.CutPrefix(id, "plugin:"); ok {
		owner, _, _ := strings.Cut(rest, ":")
		return owner
	}
	pluginID := "io.beeplayer.subtitle." + strings.TrimPrefix(id, ":")
	if provider, _ := a.Plugins.Plugin(pluginID).ProviderInfo(); provider == id {
		return pluginID
	}
	return ""
}

func (a *Application) mcpPluginProvidersList(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		PluginID string `json:"pluginId"`
		Kind     string `json:"kind"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	filterID := cmp.Or(p.PluginID, req.PluginID)
	kind := cmp.Or(p.Kind, "all")
	want := func(k string) bool { return kind == "all" || kind == k }

	out := desktopRow{}
	if want("scrapers") {
		scrapers := []desktopRow{}
		_ = a.ensureMediaPlatform()
		for _, sp := range a.media.scrapers.List() {
			pid := "io.beeplayer.scraper." + sp.ID()
			if owner, ok := sp.(interface{ PluginID() string }); ok {
				pid = owner.PluginID()
			} else if providerID, _ := a.Plugins.Plugin(pid).ProviderInfo(); providerID != sp.ID() {
				pid = ""
			}
			if filterID != "" && filterID != pid {
				continue
			}
			managed := a.Plugins.Plugin(pid)
			scrapers = append(scrapers, desktopRow{
				"providerId": sp.ID(),
				"pluginId":   pid,
				"name":       sp.Name(),
				"kinds":      sp.Kinds(),
				"builtin":    managed != nil && managed.Builtin,
			})
		}
		out["scrapers"] = scrapers
	}
	if want("danmaku") {
		danmaku := []desktopRow{}
		for _, dp := range a.DanmakuProviders() {
			danmaku = append(danmaku, desktopRow{
				"providerId": dp.ID,
				"name":       dp.Name,
			})
		}
		slices.SortFunc(danmaku, func(x, y desktopRow) int {
			return strings.Compare(str(x["providerId"]), str(y["providerId"]))
		})
		out["danmaku"] = danmaku
	}
	if want("subtitles") {
		subs := []desktopRow{}
		if a.Subtitles != nil {
			for _, sp := range a.Subtitles.Providers() {
				pid := a.subtitleOwner(sp.ID())
				if filterID != "" && pid != filterID {
					continue
				}
				row := desktopRow{
					"providerId": sp.ID(),
					"name":       sp.Name(),
					"origin":     string(sp.Origin()),
				}
				if pid != "" {
					row["pluginId"] = pid
				}
				subs = append(subs, row)
			}
		}
		out["subtitles"] = subs
	}
	if want("transcripts") {
		rows := []desktopRow{}
		for _, b := range a.pluginHosts.list(filterID, "transcript") {
			spec := object(b.data)
			rows = append(rows, desktopRow{
				"pluginId":   b.call.PluginID,
				"providerId": b.key,
				"name":       cmp.Or(str(spec["name"]), b.key),
			})
		}
		out["transcripts"] = rows
	}
	if want("collections") {
		rows := []desktopRow{}
		for _, b := range a.pluginHosts.list(filterID, "collection") {
			rows = append(rows, desktopRow{
				"pluginId":     b.call.PluginID,
				"collectionId": b.key,
				"spec":         b.data,
			})
		}
		out["collections"] = rows
	}
	if want("detailSections") {
		rows := []desktopRow{}
		for _, b := range a.pluginHosts.list(filterID, "detail") {
			sec := b.data.(welcome.DetailSection)
			rows = append(rows, desktopRow{
				"pluginId":  sec.PluginID,
				"sectionId": sec.ID,
				"title":     sec.Title,
				"surfaceId": sec.SurfaceID,
				"mode":      sec.Mode,
			})
		}
		a.media.pluginMu.RLock()
		for _, sec := range a.media.details {
			if filterID != "" {
				continue
			}
			rows = append(rows, desktopRow{
				"sectionId": sec.ID,
				"title":     sec.Title,
			})
		}
		a.media.pluginMu.RUnlock()
		out["detailSections"] = rows
	}
	return out, nil
}

func (a *Application) mcpPluginScraperSearch(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		ProviderID string `json:"providerId"`
		Query      string `json:"query"`
		Kind       string `json:"kind"`
		Year       int    `json:"year"`
		Language   string `json:"language"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if p.ProviderID == "" || strings.TrimSpace(p.Query) == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: providerId and query are required")
	}
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	provider, ok := a.media.scrapers.Get(p.ProviderID)
	if !ok {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: scraper provider %q not found", p.ProviderID)
	}
	kind := p.Kind
	if kind == "" && len(provider.Kinds()) > 0 {
		kind = provider.Kinds()[0]
	}
	candidates, err := provider.Search(ctx, library.ScrapeQuery{
		Title:    p.Query,
		Kind:     kind,
		Year:     p.Year,
		Language: cmp.Or(p.Language, i18n.Locale()),
	})
	if err != nil {
		return nil, err
	}
	rows := make([]desktopRow, 0, len(candidates))
	for _, c := range candidates {
		rows = append(rows, desktopRow{
			"providerId":    p.ProviderID,
			"externalId":    c.ExternalID,
			"title":         c.Title,
			"originalTitle": c.OriginalTitle,
			"year":          c.Year,
			"overview":      c.Overview,
			"hasPoster":     c.PosterURL != "",
		})
	}
	return desktopRow{"providerId": p.ProviderID, "candidates": rows}, nil
}

func (a *Application) mcpPluginDanmakuQuery(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		ProviderID string         `json:"providerId"`
		Action     string         `json:"action"`
		Payload    map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if p.ProviderID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: providerId is required")
	}
	var provider *plugin.DanmakuProvider
	for _, dp := range a.DanmakuProviders() {
		if dp.ID == p.ProviderID {
			cp := dp
			provider = &cp
			break
		}
	}
	if provider == nil {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: danmaku provider %q not found", p.ProviderID)
	}
	payload := p.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	switch p.Action {
	case "match":
		raw, err := provider.Match(ctx, payload)
		if err != nil {
			return nil, err
		}
		var result any
		_ = json.Unmarshal(raw, &result)
		return desktopRow{"providerId": provider.ID, "action": "match", "result": result}, nil
	case "fetch":
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		raw, err := provider.Fetch(ctx, b)
		if err != nil {
			return nil, err
		}
		var result any
		_ = json.Unmarshal(raw, &result)
		return desktopRow{"providerId": provider.ID, "action": "fetch", "result": result}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: action must be match or fetch")
	}
}

func (a *Application) mcpPluginPack(req ipc.DevRequest) (any, error) {
	var p struct {
		Dir string `json:"dir"`
		Out string `json:"out"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if !filepath.IsAbs(p.Dir) || !filepath.IsAbs(p.Out) {
		return nil, errors.New("ERR_INVALID_REQUEST: absolute dir and out paths are required")
	}
	if err := plugin.PackPlugin(p.Dir, p.Out); err != nil {
		return nil, err
	}
	info, err := os.Stat(p.Out)
	if err != nil {
		return nil, err
	}
	return desktopRow{"ok": true, "dir": p.Dir, "out": p.Out, "bytes": info.Size()}, nil
}

func (a *Application) mcpPluginScaffold(req ipc.DevRequest) (any, error) {
	var p struct {
		Dir      string `json:"dir"`
		Name     string `json:"name"`
		Template string `json:"template"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if !filepath.IsAbs(p.Dir) || strings.TrimSpace(p.Name) == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: absolute dir and name are required")
	}
	manifest, err := plugincmd.ScaffoldPlugin(p.Dir, p.Name, p.Template)
	if err != nil {
		return nil, err
	}
	tpl := p.Template
	if tpl == "" {
		tpl = "v2-basic"
	}
	return desktopRow{
		"ok":       true,
		"dir":      p.Dir,
		"pluginId": manifest.Identifier,
		"name":     manifest.Name,
		"version":  manifest.Version,
		"template": tpl,
	}, nil
}
