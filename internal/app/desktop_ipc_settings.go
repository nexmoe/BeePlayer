package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

func (a *Application) desktopSettingsCall(ctx context.Context, req ipc.DevRequest) (any, bool, error) {
	switch req.Method {
	case "settings_pages":
		res, err := a.mcpSettingsPages()
		return res, true, err
	case "settings_list":
		res, err := a.mcpSettingsList(req)
		return res, true, err
	case "settings_get":
		res, err := a.mcpSettingsGet(req)
		return res, true, err
	case "settings_set":
		res, err := a.mcpSettingsSet(req)
		return res, true, err
	case "settings_reset":
		res, err := a.mcpSettingsReset(req)
		return res, true, err
	case "settings_export":
		res, err := a.mcpSettingsExport(req)
		return res, true, err
	case "settings_import":
		res, err := a.mcpSettingsImport(req)
		return res, true, err
	case "settings_storage_get":
		res, err := a.mcpSettingsStorageGet()
		return res, true, err
	case "settings_storage_set":
		res, err := a.mcpSettingsStorageSet(req)
		return res, true, err
	case "settings_cache_clear":
		res, err := a.mcpSettingsCacheClear(req)
		return res, true, err
	case "settings_keybinds_list":
		res, err := a.mcpSettingsKeybindsList()
		return res, true, err
	case "settings_keybinds_get":
		res, err := a.mcpSettingsKeybindsGet(req)
		return res, true, err
	case "settings_keybinds_manage":
		res, err := a.mcpSettingsKeybindsManage(req)
		if err == nil {
			a.syncChanged(syncv2.DomainSettings)
		}
		return res, true, err
	case "settings_filters_list":
		res, err := a.mcpSettingsFiltersList(req)
		return res, true, err
	case "settings_filters_manage":
		res, err := a.mcpSettingsFiltersManage(req)
		return res, true, err
	case "settings_associations_get":
		res, err := a.mcpSettingsAssociationsGet()
		return res, true, err
	case "settings_associations_set":
		res, err := a.mcpSettingsAssociationsSet(req)
		return res, true, err
	case "settings_secrets_status":
		res, err := a.mcpSettingsSecretsStatus()
		return res, true, err
	case "settings_secret_set":
		res, err := a.mcpSettingsSecretSet(req)
		if err == nil {
			a.syncChanged(syncv2.DomainSecrets)
		}
		return res, true, err
	case "settings_secret_test":
		res, err := a.mcpSettingsSecretTest(ctx, req)
		return res, true, err
	case "settings_sync":
		if !config.CloudSyncFeatureEnabled {
			return nil, false, nil
		}
		res, err := a.mcpSettingsCloudSync(ctx, req)
		return res, true, err
	case "settings_ai_providers_list":
		res, err := a.mcpSettingsAIProvidersList(ctx, req)
		return res, true, err
	case "settings_ai_provider_manage":
		res, err := a.mcpSettingsAIProviderManage(ctx, req)
		if err == nil {
			a.syncChanged(syncv2.DomainSecrets)
		}
		return res, true, err
	case "settings_mcp_servers_list":
		res, err := a.mcpSettingsMCPServersList(ctx)
		return res, true, err
	case "settings_mcp_server_manage":
		res, err := a.mcpSettingsMCPServerManage(ctx, req)
		return res, true, err
	case "settings_ai_skills_list":
		res, err := a.mcpSettingsAISkillsList(ctx)
		return res, true, err
	case "settings_ai_skill_manage":
		res, err := a.mcpSettingsAISkillManage(ctx, req)
		return res, true, err
	default:
		return nil, false, nil
	}
}

func (a *Application) settingEntryRow(meta config.KeyMeta) desktopRow {
	overridden := a.Config.HasOverride(meta.Key)
	row := desktopRow{
		"key":        meta.Key,
		"category":   meta.Category,
		"type":       meta.Type,
		"overridden": overridden,
	}
	if meta.ReadOnly {
		row["readOnly"] = true
	}
	if meta.Secret {
		row["secret"] = true
		row["hasValue"] = strings.TrimSpace(a.Config.String(meta.Key)) != ""
		return row
	}
	val := a.Config.Get(meta.Key)
	row["value"] = val
	if def, ok := config.DefaultValue(meta.Key); ok {
		row["defaultValue"] = def
	}
	if len(meta.Enum) > 0 {
		row["enum"] = meta.Enum
		cur := a.Config.Int(meta.Key)
		for _, opt := range meta.Enum {
			if opt.Value == cur {
				row["enumCode"] = opt.Code
				row["enumLabel"] = opt.Label
				break
			}
		}
	}
	if len(meta.StringEnum) > 0 {
		row["stringEnum"] = meta.StringEnum
	}
	return row
}

func (a *Application) mcpSettingsPages() (any, error) {
	metas := config.AllKeyMetas()
	totals := map[string]int{}
	modified := map[string]int{}
	for _, m := range metas {
		totals[m.Category]++
		if a.Config.HasOverride(m.Key) {
			modified[m.Category]++
		}
	}
	cats := config.AllCategories()
	pages := make([]desktopRow, 0, len(cats)+1)
	for _, c := range cats {
		pages = append(pages, desktopRow{
			"id":            c.ID,
			"description":   c.Description,
			"totalKeys":     totals[c.ID],
			"modifiedCount": modified[c.ID],
		})
	}
	pages = append(pages, desktopRow{
		"id":          "ai",
		"description": "AI Assistant providers, models, external MCP servers and skills (use settings_ai_* and settings_mcp_* tools)",
	})
	return desktopRow{
		"pages":         pages,
		"totalKeys":     len(metas),
		"modifiedCount": len(a.Config.Overrides()),
	}, nil
}

func (a *Application) mcpSettingsList(req ipc.DevRequest) (any, error) {
	var p struct {
		Category     string `json:"category"`
		Query        string `json:"query"`
		ModifiedOnly bool   `json:"modifiedOnly"`
		Offset       int    `json:"offset"`
		Limit        int    `json:"limit"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Offset < 0 || p.Limit < 0 || p.Limit > 100 {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments or page size (maximum 100)")
	}
	if p.Limit == 0 {
		p.Limit = 30
	}
	metas := config.AllKeyMetas()
	filtered := make([]config.KeyMeta, 0, len(metas))
	for _, m := range metas {
		if p.Category != "" && !strings.EqualFold(m.Category, p.Category) {
			continue
		}
		if p.ModifiedOnly && !a.Config.HasOverride(m.Key) {
			continue
		}
		if p.Query != "" {
			var parts []string
			parts = append(parts, m.Key, m.Category, m.Type)
			for _, e := range m.Enum {
				parts = append(parts, e.Code, e.Label)
			}
			parts = append(parts, m.StringEnum...)
			if !storeEntryMatchesQuery(p.Query, strings.Join(parts, " ")) {
				continue
			}
		}
		filtered = append(filtered, m)
	}
	return desktopPage(filtered, ipc.DesktopParams{Offset: p.Offset, Limit: p.Limit}, "settings", a.settingEntryRow), nil
}

func (a *Application) mcpSettingsGet(req ipc.DevRequest) (any, error) {
	var p struct {
		Key  string   `json:"key"`
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	keys := make([]string, 0, len(p.Keys)+1)
	if p.Key != "" {
		keys = append(keys, p.Key)
	}
	keys = append(keys, p.Keys...)
	if len(keys) == 0 {
		return nil, errors.New("ERR_INVALID_REQUEST: provide key or keys")
	}
	seen := map[string]bool{}
	items := make([]desktopRow, 0, len(keys))
	values := desktopRow{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		meta, ok := config.LookupKeyMeta(k)
		if !ok {
			return nil, fmt.Errorf("ERR_INVALID_REQUEST: unknown preference key %q", k)
		}
		row := a.settingEntryRow(meta)
		items = append(items, row)
		if meta.Secret {
			values[k] = desktopRow{"secret": true, "hasValue": row["hasValue"]}
		} else {
			values[k] = row["value"]
		}
	}
	return desktopRow{"settings": items, "values": values}, nil
}

func (a *Application) mcpSettingsSet(req ipc.DevRequest) (any, error) {
	var p struct {
		Values map[string]any `json:"values"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if len(p.Values) == 0 {
		return nil, errors.New("ERR_INVALID_REQUEST: values object must not be empty")
	}
	// Validate every key before mutating so partial failures never occur.
	resolved := make(map[config.Key]any, len(p.Values))
	sortedKeys := make([]string, 0, len(p.Values))
	for k := range p.Values {
		sortedKeys = append(sortedKeys, k)
	}
	slices.Sort(sortedKeys)
	for _, k := range sortedKeys {
		val, err := config.ResolvePreferenceValue(k, p.Values[k])
		if err != nil {
			return nil, err
		}
		resolved[k] = val
	}
	updated := make([]desktopRow, 0, len(sortedKeys))
	for _, k := range sortedKeys {
		if err := a.Config.Set(k, resolved[k]); err != nil {
			return nil, err
		}
		meta, _ := config.LookupKeyMeta(k)
		updated = append(updated, a.settingEntryRow(meta))
	}
	return desktopRow{"ok": true, "updated": updated}, nil
}

func (a *Application) mcpSettingsReset(req ipc.DevRequest) (any, error) {
	var p struct {
		Keys     []string `json:"keys"`
		Category string   `json:"category"`
		All      bool     `json:"all"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	modes := 0
	if len(p.Keys) > 0 {
		modes++
	}
	if p.Category != "" {
		modes++
	}
	if p.All {
		modes++
	}
	if modes != 1 {
		return nil, errors.New("ERR_INVALID_REQUEST: specify exactly one of keys, category or all=true")
	}
	if p.All {
		resetKeys, err := a.Config.ResetNonProtected()
		if err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "resetKeys": resetKeys, "count": len(resetKeys)}, nil
	}
	var targets []config.Key
	if len(p.Keys) > 0 {
		for _, k := range p.Keys {
			meta, ok := config.LookupKeyMeta(k)
			if !ok {
				return nil, fmt.Errorf("ERR_INVALID_REQUEST: unknown preference key %q", k)
			}
			if meta.ReadOnly {
				return nil, fmt.Errorf("ERR_PERMISSION_MISSING: preference %q can only be changed directly in Settings UI", k)
			}
			targets = append(targets, k)
		}
	} else {
		validCat := false
		for _, c := range config.AllCategories() {
			if strings.EqualFold(c.ID, p.Category) {
				validCat = true
				break
			}
		}
		if !validCat {
			return nil, fmt.Errorf("ERR_INVALID_REQUEST: unknown settings category %q", p.Category)
		}
		for _, meta := range config.AllKeyMetas() {
			if strings.EqualFold(meta.Category, p.Category) && !meta.ReadOnly && a.Config.HasOverride(meta.Key) {
				targets = append(targets, meta.Key)
			}
		}
	}
	if err := a.Config.ResetKeys(targets); err != nil {
		return nil, err
	}
	return desktopRow{"ok": true, "resetKeys": targets, "count": len(targets)}, nil
}

func (a *Application) mcpSettingsExport(req ipc.DevRequest) (any, error) {
	var p struct {
		Category string `json:"category"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	overrides := a.Config.Overrides()
	values := desktopRow{}
	for k, raw := range overrides {
		meta, ok := config.LookupKeyMeta(k)
		if !ok || meta.ReadOnly || meta.Secret {
			continue
		}
		if p.Category != "" && !strings.EqualFold(meta.Category, p.Category) {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) == nil {
			values[k] = v
		}
	}
	return desktopRow{"values": values, "count": len(values)}, nil
}

func (a *Application) mcpSettingsImport(req ipc.DevRequest) (any, error) {
	var p struct {
		Values     map[string]any `json:"values"`
		ResetFirst bool           `json:"resetFirst"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if len(p.Values) == 0 && !p.ResetFirst {
		return nil, errors.New("ERR_INVALID_REQUEST: values must not be empty")
	}
	sortedKeys := make([]string, 0, len(p.Values))
	for k := range p.Values {
		sortedKeys = append(sortedKeys, k)
	}
	slices.Sort(sortedKeys)
	resolved := make(map[config.Key]any, len(sortedKeys))
	for _, k := range sortedKeys {
		val, err := config.ResolvePreferenceValue(k, p.Values[k])
		if err != nil {
			return nil, err
		}
		resolved[k] = val
	}
	if p.ResetFirst {
		if _, err := a.Config.ResetNonProtected(); err != nil {
			return nil, err
		}
	}
	for _, k := range sortedKeys {
		if err := a.Config.Set(k, resolved[k]); err != nil {
			return nil, err
		}
	}
	return desktopRow{"ok": true, "importedKeys": sortedKeys, "count": len(sortedKeys), "resetFirst": p.ResetFirst}, nil
}

func dirSizeBytesSafe(dir string) int64 {
	if dir == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func clearDirContentsSafe(dir string) error {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *Application) pluginTempCacheDirs() []string {
	return []string{
		filepath.Join(a.dataDir, "plugins", ".tmp"),
		filepath.Join(a.dataDir, "plugin-tmp"),
	}
}

func (a *Application) cacheStats() desktopRow {
	var thumbBytes, subBytes, artworkBytes, pluginTempBytes int64
	if a.CacheManager != nil {
		if n, err := a.CacheManager.SizeBytes(); err == nil {
			thumbBytes = n
		}
	}
	subBytes = dirSizeBytesSafe(a.subtitleCacheDir())
	if a.Library != nil && a.Library.Artwork != nil {
		if n, err := a.Library.Artwork.SizeBytes(); err == nil {
			artworkBytes = n
		}
	} else {
		artworkBytes = dirSizeBytesSafe(filepath.Join(a.dataDir, "artwork"))
	}
	for _, dir := range a.pluginTempCacheDirs() {
		pluginTempBytes += dirSizeBytesSafe(dir)
	}
	segmentBytes := player.StreamDiskCache(a.Config).Bytes()
	return desktopRow{
		"thumbnailsBytes":     thumbBytes,
		"subtitlesBytes":      subBytes,
		"artworkBytes":        artworkBytes,
		"pluginTempBytes":     pluginTempBytes,
		"streamSegmentsBytes": segmentBytes,
		"totalBytes":          thumbBytes + subBytes + artworkBytes + pluginTempBytes + segmentBytes,
	}
}

func (a *Application) mcpSettingsStorageGet() (any, error) {
	kinds := config.AllStorageFolderKinds()
	folders := make([]desktopRow, 0, len(kinds))
	for _, kind := range kinds {
		folderKey, alongsideKey, _ := config.StorageFolderKeys(kind)
		row := desktopRow{
			"kind":       string(kind),
			"key":        folderKey,
			"configured": a.Config.String(folderKey),
			"effective":  config.ConfiguredStorageFolder(a.Config, kind),
			"default":    config.DefaultStorageFolder(kind),
			"overridden": a.Config.HasOverride(folderKey),
		}
		if alongsideKey != "" {
			row["supportsAlongsideMedia"] = true
			row["alongsideMediaKey"] = alongsideKey
			row["alongsideMedia"] = a.Config.Bool(alongsideKey)
		}
		folders = append(folders, row)
	}
	return desktopRow{
		"folders": folders,
		"caches":  a.cacheStats(),
	}, nil
}

func (a *Application) mcpSettingsStorageSet(req ipc.DevRequest) (any, error) {
	var p struct {
		Kind           string  `json:"kind"`
		Path           *string `json:"path"`
		AlongsideMedia *bool   `json:"alongsideMedia"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if p.Kind == "" || (p.Path == nil && p.AlongsideMedia == nil) {
		return nil, errors.New("ERR_INVALID_REQUEST: kind and at least one of path or alongsideMedia are required")
	}
	kind := config.StorageFolderKind(p.Kind)
	if err := config.SetStorageFolder(a.Config, kind, p.Path, p.AlongsideMedia); err != nil {
		return nil, err
	}
	folderKey, alongsideKey, _ := config.StorageFolderKeys(kind)
	out := desktopRow{
		"ok":         true,
		"kind":       string(kind),
		"configured": a.Config.String(folderKey),
		"effective":  config.ConfiguredStorageFolder(a.Config, kind),
		"default":    config.DefaultStorageFolder(kind),
	}
	if alongsideKey != "" {
		out["alongsideMedia"] = a.Config.Bool(alongsideKey)
	}
	return out, nil
}

func (a *Application) mcpSettingsCacheClear(req ipc.DevRequest) (any, error) {
	var p struct {
		Target string `json:"target"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Target == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: target is required")
	}
	before := a.cacheStats()
	clearArtwork := func() error {
		if a.Library != nil && a.Library.Artwork != nil {
			return a.Library.Artwork.Clear()
		}
		return clearDirContentsSafe(filepath.Join(a.dataDir, "artwork"))
	}
	clearPluginTemp := func() error {
		var errs []error
		for _, base := range a.pluginTempCacheDirs() {
			entries, err := os.ReadDir(base)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, e := range entries {
				full := filepath.Join(base, e.Name())
				if e.IsDir() {
					errs = append(errs, clearDirContentsSafe(full))
				} else {
					errs = append(errs, os.Remove(full))
				}
			}
		}
		return errors.Join(errs...)
	}
	var err error
	switch p.Target {
	case "all":
		var errs []error
		if a.CacheManager != nil {
			errs = append(errs, a.CacheManager.Clear())
		}
		errs = append(errs, clearDirContentsSafe(a.subtitleCacheDir()))
		errs = append(errs, clearArtwork())
		errs = append(errs, clearPluginTemp())
		errs = append(errs, player.StreamDiskCache(a.Config).Clear())
		err = errors.Join(errs...)
	case "thumbnails":
		if a.CacheManager != nil {
			err = a.CacheManager.Clear()
		}
	case "subtitles":
		err = clearDirContentsSafe(a.subtitleCacheDir())
	case "artwork":
		err = clearArtwork()
	case "pluginTemp":
		err = clearPluginTemp()
	case "streamSegments":
		err = player.StreamDiskCache(a.Config).Clear()
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: target must be all, thumbnails, subtitles, artwork, pluginTemp or streamSegments")
	}
	if err != nil {
		return nil, err
	}
	after := a.cacheStats()
	reclaimed := before["totalBytes"].(int64) - after["totalBytes"].(int64)
	if reclaimed < 0 {
		reclaimed = 0
	}
	return desktopRow{
		"ok":             true,
		"target":         p.Target,
		"reclaimedBytes": reclaimed,
		"caches":         after,
	}, nil
}

func (a *Application) mcpSettingsKeybindsList() (any, error) {
	if a.Keybinds == nil {
		return nil, errors.New("keybind manager unavailable")
	}
	names, err := a.Keybinds.Names()
	if err != nil {
		return nil, err
	}
	active := a.Config.String(config.KeyCurrentInputConfigName)
	profiles := make([]desktopRow, 0, len(names))
	for _, name := range names {
		profiles = append(profiles, desktopRow{
			"profile": name,
			"builtin": keybind.IsBuiltin(name),
			"active":  name == active,
		})
	}
	return desktopRow{"activeProfile": active, "profiles": profiles}, nil
}

func (a *Application) mcpSettingsKeybindsGet(req ipc.DevRequest) (any, error) {
	var p struct {
		Profile string `json:"profile"`
		Query   string `json:"query"`
		Offset  int    `json:"offset"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Offset < 0 || p.Limit < 0 || p.Limit > 100 {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments or page size (maximum 100)")
	}
	if p.Limit == 0 {
		p.Limit = 30
	}
	if a.Keybinds == nil {
		return nil, errors.New("keybind manager unavailable")
	}
	active := a.Config.String(config.KeyCurrentInputConfigName)
	profile := keybind.CanonicalProfileName(cmp.Or(p.Profile, active, keybind.BeePlayerDefault))
	mappings, err := a.Keybinds.LoadForPlatform(profile, runtime.GOOS)
	if err != nil {
		return nil, err
	}
	conflicts := keybind.FindConflicts(mappings)
	filtered := make([]keybind.KeyMapping, 0, len(mappings))
	for _, m := range mappings {
		if p.Query != "" {
			haystack := strings.Join([]string{m.RawKey, m.NormalizedKey, m.RawAction, m.Comment, m.Section}, " ")
			if !storeEntryMatchesQuery(p.Query, haystack) {
				continue
			}
		}
		filtered = append(filtered, m)
	}
	page := desktopPage(filtered, ipc.DesktopParams{Offset: p.Offset, Limit: p.Limit}, "mappings", func(m keybind.KeyMapping) desktopRow {
		row := desktopRow{
			"key":           m.RawKey,
			"normalizedKey": m.NormalizedKey,
			"command":       m.RawAction,
			"appCommand":        m.IsAppCommand,
		}
		if m.Comment != "" {
			row["comment"] = m.Comment
		}
		if m.Section != "" {
			row["section"] = m.Section
		}
		return row
	})
	page["profile"] = profile
	page["active"] = profile == active
	page["builtin"] = keybind.IsBuiltin(profile)
	page["conflictCount"] = len(conflicts)
	return page, nil
}

func (a *Application) mcpSettingsKeybindsManage(req ipc.DevRequest) (any, error) {
	var p struct {
		Action  string `json:"action"`
		Profile string `json:"profile"`
		Source  string `json:"source"`
		Key     string `json:"key"`
		Command string `json:"command"`
		Comment string `json:"comment"`
		AppCommand       *bool `json:"appCommand"`
		LegacyAppCommand bool  "json:\"isI\x49NA\""
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if a.Keybinds == nil {
		return nil, errors.New("keybind manager unavailable")
	}
	if p.Profile == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: profile is required")
	}
	p.Profile = keybind.CanonicalProfileName(p.Profile)
	switch p.Action {
	case "select":
		if _, err := a.Keybinds.Load(p.Profile); err != nil {
			return nil, err
		}
		if err := a.Config.Set(config.KeyCurrentInputConfigName, p.Profile); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "activeProfile": p.Profile}, nil
	case "duplicate":
		src := keybind.CanonicalProfileName(cmp.Or(p.Source, a.Config.String(config.KeyCurrentInputConfigName), keybind.BeePlayerDefault))
		if err := a.Keybinds.Duplicate(src, p.Profile); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "source": src, "profile": p.Profile}, nil
	case "set_binding":
		if strings.TrimSpace(p.Key) == "" || strings.TrimSpace(p.Command) == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: key and command are required")
		}
		if keybind.IsBuiltin(p.Profile) {
			return nil, errors.New("ERR_INVALID_REQUEST: built-in profile is read-only; duplicate it to a custom profile first")
		}
		mappings, err := a.Keybinds.Load(p.Profile)
		if errors.Is(err, os.ErrNotExist) {
			mappings = nil
		} else if err != nil {
			return nil, err
		}
		norm := keybind.NormalizeKey(p.Key)
		appCommand := p.LegacyAppCommand
		if p.AppCommand != nil {
			appCommand = *p.AppCommand
		}
		entry := keybind.KeyMapping{
			RawKey:        p.Key,
			NormalizedKey: norm,
			RawAction:     p.Command,
			Comment:       p.Comment,
			IsAppCommand:  appCommand,
		}
		replaced := false
		for i := range mappings {
			if mappings[i].NormalizedKey == norm && mappings[i].Section == "" {
				mappings[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			mappings = append(mappings, entry)
		}
		if err := a.Keybinds.Save(p.Profile, mappings); err != nil {
			return nil, err
		}
		conflicts := keybind.FindConflicts(mappings)
		return desktopRow{"ok": true, "profile": p.Profile, "key": p.Key, "normalizedKey": norm, "command": p.Command, "replaced": replaced, "conflictCount": len(conflicts)}, nil
	case "remove_binding":
		if strings.TrimSpace(p.Key) == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: key is required")
		}
		if keybind.IsBuiltin(p.Profile) {
			return nil, errors.New("ERR_INVALID_REQUEST: built-in profile is read-only")
		}
		mappings, err := a.Keybinds.Load(p.Profile)
		if err != nil {
			return nil, err
		}
		norm := keybind.NormalizeKey(p.Key)
		before := len(mappings)
		mappings = slices.DeleteFunc(mappings, func(m keybind.KeyMapping) bool {
			return m.NormalizedKey == norm || strings.EqualFold(m.RawKey, p.Key)
		})
		if err := a.Keybinds.Save(p.Profile, mappings); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "profile": p.Profile, "removedCount": before - len(mappings)}, nil
	case "delete":
		if keybind.IsBuiltin(p.Profile) {
			return nil, errors.New("ERR_INVALID_REQUEST: built-in profile cannot be deleted")
		}
		if err := a.Keybinds.Delete(p.Profile); err != nil {
			return nil, err
		}
		if a.Config.String(config.KeyCurrentInputConfigName) == p.Profile {
			_ = a.Config.Set(config.KeyCurrentInputConfigName, keybind.BeePlayerDefault)
		}
		return desktopRow{"ok": true, "deleted": p.Profile, "activeProfile": a.Config.String(config.KeyCurrentInputConfigName)}, nil
	case "import":
		if !filepath.IsAbs(p.Path) {
			return nil, errors.New("ERR_INVALID_REQUEST: absolute .conf file path required")
		}
		if err := a.Keybinds.Import(p.Profile, p.Path); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "profile": p.Profile, "importedFrom": p.Path}, nil
	case "export":
		if !filepath.IsAbs(p.Path) {
			return nil, errors.New("ERR_INVALID_REQUEST: absolute output path required")
		}
		if err := a.Keybinds.Export(p.Profile, p.Path); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "profile": p.Profile, "exportedTo": p.Path}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: unsupported keybind action")
	}
}

func (a *Application) mcpSettingsFiltersList(req ipc.DevRequest) (any, error) {
	var p struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	kind := cmp.Or(p.Kind, "all")
	out := desktopRow{}
	if kind == "all" || kind == "video" {
		saved, _ := a.Filters.List(config.VideoFilters)
		out["video"] = saved
		out["videoPresets"] = config.FilterPresets(config.VideoFilters)
	}
	if kind == "all" || kind == "audio" {
		saved, _ := a.Filters.List(config.AudioFilters)
		out["audio"] = saved
		out["audioPresets"] = config.FilterPresets(config.AudioFilters)
	}
	return out, nil
}

func (a *Application) mcpSettingsFiltersManage(req ipc.DevRequest) (any, error) {
	var p struct {
		Kind         string            `json:"kind"`
		Action       string            `json:"action"`
		Name         string            `json:"name"`
		Preset       string            `json:"preset"`
		Params       map[string]string `json:"params"`
		FilterString string            `json:"filterString"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	var fk config.FilterKind
	switch p.Kind {
	case "video":
		fk = config.VideoFilters
	case "audio":
		fk = config.AudioFilters
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: kind must be video or audio")
	}
	saved, _ := a.Filters.List(fk)
	switch p.Action {
	case "clear":
		if err := a.Filters.Set(fk, []model.SavedFilter{}); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "kind": p.Kind, "filters": []model.SavedFilter{}}, nil
	case "remove":
		if p.Name == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: name is required to remove a filter")
		}
		before := len(saved)
		saved = slices.DeleteFunc(saved, func(f model.SavedFilter) bool { return f.Name == p.Name })
		if err := a.Filters.Set(fk, saved); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "kind": p.Kind, "removedCount": before - len(saved), "filters": saved}, nil
	case "add":
		filterStr := strings.TrimSpace(p.FilterString)
		name := strings.TrimSpace(p.Name)
		if p.Preset != "" {
			var found *config.FilterPreset
			for _, pr := range config.FilterPresets(fk) {
				if pr.ID == p.Preset {
					cp := pr
					found = &cp
					break
				}
			}
			if found == nil {
				return nil, fmt.Errorf("ERR_INVALID_REQUEST: unknown filter preset %q", p.Preset)
			}
			built, err := found.Build(p.Params)
			if err != nil {
				return nil, err
			}
			filterStr = built.StringFormat()
			if name == "" {
				name = found.Label
			}
		}
		if name == "" || filterStr == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: provide preset or both name and filterString")
		}
		entry := model.SavedFilter{Name: name, FilterString: filterStr}
		replaced := false
		for i := range saved {
			if saved[i].Name == name {
				saved[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			saved = append(saved, entry)
		}
		if err := a.Filters.Set(fk, saved); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "kind": p.Kind, "filter": entry, "replaced": replaced, "filters": saved}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: action must be add, remove or clear")
	}
}

func (a *Application) mcpSettingsAssociationsGet() (any, error) {
	assoc := config.ReadFileAssociations(a.Config)
	known := config.AllKnownAssociationExtensions(assoc.CustomExtensions)
	return desktopRow{
		"extensions":           assoc.Extensions,
		"customExtensions":     assoc.CustomExtensions,
		"iconStyle":            assoc.IconStyle,
		"openDialogExtensions": assoc.OpenDialogExtensions,
		"folderContextMenu":    assoc.FolderContextMenu,
		"showPlaylistMenu":     assoc.ShowPlaylistMenu,
		"showPlayMenu":         assoc.ShowPlayMenu,
		"autoPlay": desktopRow{
			"video":   assoc.AutoPlay.Video,
			"audio":   assoc.AutoPlay.Audio,
			"audioCD": assoc.AutoPlay.AudioCD,
			"vcd":     assoc.AutoPlay.VCD,
			"svcd":    assoc.AutoPlay.SVCD,
			"dvd":     assoc.AutoPlay.DVD,
			"bluRay":  assoc.AutoPlay.BluRay,
		},
		"knownExtensionCount": len(known),
	}, nil
}

func (a *Application) mcpSettingsAssociationsSet(req ipc.DevRequest) (any, error) {
	var p struct {
		Extensions        *[]string `json:"extensions"`
		IconStyle         *string   `json:"iconStyle"`
		FolderContextMenu *bool     `json:"folderContextMenu"`
		ShowPlaylistMenu  *bool     `json:"showPlaylistMenu"`
		ShowPlayMenu      *bool     `json:"showPlayMenu"`
		AutoPlay          *struct {
			Video   *bool `json:"video"`
			Audio   *bool `json:"audio"`
			AudioCD *bool `json:"audioCD"`
			VCD     *bool `json:"vcd"`
			SVCD    *bool `json:"svcd"`
			DVD     *bool `json:"dvd"`
			BluRay  *bool `json:"bluRay"`
		} `json:"autoPlay"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	assoc := config.ReadFileAssociations(a.Config)
	if p.Extensions != nil {
		assoc.Extensions = *p.Extensions
	}
	if p.IconStyle != nil {
		assoc.IconStyle = *p.IconStyle
	}
	if p.FolderContextMenu != nil {
		assoc.FolderContextMenu = *p.FolderContextMenu
	}
	if p.ShowPlaylistMenu != nil {
		assoc.ShowPlaylistMenu = *p.ShowPlaylistMenu
	}
	if p.ShowPlayMenu != nil {
		assoc.ShowPlayMenu = *p.ShowPlayMenu
	}
	if p.AutoPlay != nil {
		if p.AutoPlay.Video != nil {
			assoc.AutoPlay.Video = *p.AutoPlay.Video
		}
		if p.AutoPlay.Audio != nil {
			assoc.AutoPlay.Audio = *p.AutoPlay.Audio
		}
		if p.AutoPlay.AudioCD != nil {
			assoc.AutoPlay.AudioCD = *p.AutoPlay.AudioCD
		}
		if p.AutoPlay.VCD != nil {
			assoc.AutoPlay.VCD = *p.AutoPlay.VCD
		}
		if p.AutoPlay.SVCD != nil {
			assoc.AutoPlay.SVCD = *p.AutoPlay.SVCD
		}
		if p.AutoPlay.DVD != nil {
			assoc.AutoPlay.DVD = *p.AutoPlay.DVD
		}
		if p.AutoPlay.BluRay != nil {
			assoc.AutoPlay.BluRay = *p.AutoPlay.BluRay
		}
	}
	if err := config.WriteFileAssociations(a.Config, assoc); err != nil {
		return nil, err
	}
	return a.mcpSettingsAssociationsGet()
}

func (a *Application) secretConfigured(key string) bool {
	if a.Secrets == nil {
		return false
	}
	v, err := a.Secrets.Get(key)
	return err == nil && len(v) > 0
}

func (a *Application) mcpSettingsSecretsStatus() (any, error) {
	return desktopRow{
		"tmdb": desktopRow{
			"configured":     a.secretConfigured(config.TMDBAPIKeySecret),
			"mirrorUrl":      a.Config.String(config.KeyTmdbMirrorURL),
			"imageMirrorUrl": a.Config.String(config.KeyTmdbImageMirrorURL),
		},
		"omdb": desktopRow{
			"configured": a.secretConfigured(config.OMDBAPIKeySecret),
			"mirrorUrl":  a.Config.String(config.KeyOmdbMirrorURL),
		},
		"assrt": desktopRow{
			"configured": a.secretConfigured("assrt.token") || strings.TrimSpace(a.Config.String(config.KeyAssrtToken)) != "",
		},
		"opensubtitles": desktopRow{
			"configured": a.secretConfigured("opensubtitles.password"),
			"username":   a.Config.String(config.KeyOpenSubUsername),
		},
	}, nil
}

func (a *Application) mcpSettingsSecretSet(req ipc.DevRequest) (any, error) {
	var p struct {
		Service string `json:"service"`
		Secret  string `json:"secret"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Service == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: service is required")
	}
	var err error
	switch p.Service {
	case "tmdb":
		err = a.SetTMDBAPIKey(p.Secret)
	case "omdb":
		err = a.SetOMDbAPIKey(p.Secret)
	case "assrt":
		if p.Secret == "" {
			if derr := a.Secrets.Delete("assrt.token"); derr != nil && !errors.Is(derr, mygo.ErrSecretNotFound) {
				err = derr
			}
			_ = a.Config.Set(config.KeyAssrtToken, nil)
		} else {
			err = a.Secrets.Set("assrt.token", []byte(p.Secret))
		}
		if err == nil {
			a.resetOnlineSubtitleSources(subtitle.AssrtID)
		}
	case "opensubtitles":
		if p.Secret == "" {
			if derr := a.Secrets.Delete("opensubtitles.password"); derr != nil && !errors.Is(derr, mygo.ErrSecretNotFound) {
				err = derr
			}
		} else {
			err = a.Secrets.Set("opensubtitles.password", []byte(p.Secret))
		}
		if err == nil {
			a.resetOnlineSubtitleSources(subtitle.OpenSubID)
		}
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: service must be tmdb, omdb, assrt or opensubtitles")
	}
	if err != nil {
		return nil, err
	}
	return desktopRow{
		"ok":         true,
		"service":    p.Service,
		"configured": strings.TrimSpace(p.Secret) != "",
	}, nil
}

func (a *Application) mcpSettingsSecretTest(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Service   string `json:"service"`
		APIKey    string `json:"apiKey"`
		MirrorURL string `json:"mirrorUrl"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Service == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: service is required")
	}
	switch p.Service {
	case "tmdb":
		res, err := a.TestTMDBKey(ctx, p.APIKey, p.MirrorURL)
		if err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "service": "tmdb", "result": res}, nil
	case "omdb":
		res, err := a.TestOMDbKey(ctx, p.APIKey, p.MirrorURL)
		if err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "service": "omdb", "result": res}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: service must be tmdb or omdb")
	}
}

func (a *Application) mcpSettingsCloudSync(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct{ Action, Path, Passphrase, RecoveryKey string }
	if json.Unmarshal(req.Params, &p) != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if err := a.ensureMediaPlatform(); err != nil {
		return nil, err
	}
	m := a.SyncV2
	switch p.Action {
	case "status":
		return desktopRow{"enabled": m.online(), "encrypted": m.HasEncryptionKey(), "domains": m.enabled(), "status": m.Status()}, nil
	case "sync":
		if err := m.SyncNow(ctx); err != nil {
			return nil, err
		}
		return desktopRow{"synced": true, "status": m.Status()}, nil
	case "export_backup", "import_backup":
		if strings.TrimSpace(p.Path) == "" || !strings.EqualFold(filepath.Ext(p.Path), ".beebackup") || (p.Passphrase == "") == (p.RecoveryKey == "") {
			return nil, errors.New("ERR_INVALID_REQUEST: supply a .beebackup path and exactly one passphrase or recoveryKey")
		}
		key := syncv2.BackupKeyMaterial{Passphrase: p.Passphrase}
		if p.RecoveryKey != "" {
			raw, err := syncv2.ParseRecoveryKey(p.RecoveryKey)
			if err != nil {
				return nil, err
			}
			defer clear(raw)
			key.RecoveryKey = raw
		}
		op := m.ExportBackupToPath
		if p.Action == "import_backup" {
			op = m.ImportBackupFromPath
		}
		if err := op(ctx, p.Path, key); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "path": p.Path}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: unsupported sync action")
	}
}

func formatAIProviderRow(svc *harness.Service, p harness.ProviderConfig) desktopRow {
	row := desktopRow{
		"id":         p.ID,
		"name":       p.Name,
		"kind":       string(p.Kind),
		"presetId":   p.PresetID,
		"baseUrl":    p.BaseURL,
		"modelId":    p.ModelID,
		"enabled":    p.Enabled,
		"hasSecret":  p.SecretRef != "",
		"sortOrder":  p.SortOrder,
		"cliCommand": p.CLICommand,
	}
	if cached := svc.CachedModels(p.ID); len(cached) > 0 {
		row["cachedModelCount"] = len(cached)
	}
	return row
}

func (a *Application) mcpSettingsAIProvidersList(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		IncludePresets bool `json:"includePresets"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	svc, err := a.EnsureAgent()
	if err != nil {
		return nil, err
	}
	list, err := svc.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]desktopRow, 0, len(list))
	for _, prov := range list {
		rows = append(rows, formatAIProviderRow(svc.Service, prov))
	}
	out := desktopRow{"providers": rows}
	if p.IncludePresets {
		presets := svc.BuiltinPresets()
		presetRows := make([]desktopRow, 0, len(presets))
		for _, pr := range presets {
			presetRows = append(presetRows, desktopRow{
				"id":       pr.ID,
				"name":     pr.Name,
				"presetId": pr.PresetID,
				"baseUrl":  pr.BaseURL,
				"modelId":  pr.ModelID,
			})
		}
		out["presets"] = presetRows
	}
	return out, nil
}

func (a *Application) mcpSettingsAIProviderManage(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Action     string `json:"action"`
		ID         string `json:"id"`
		Name       string `json:"name"`
		Kind       string `json:"kind"`
		PresetID   string `json:"presetId"`
		BaseURL    string `json:"baseUrl"`
		ModelID    string `json:"modelId"`
		CLICommand string `json:"cliCommand"`
		APIKey     string `json:"apiKey"`
		Enabled    *bool  `json:"enabled"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	svc, err := a.EnsureAgent()
	if err != nil {
		return nil, err
	}
	switch p.Action {
	case "sync_clis":
		clis, err := svc.SyncLocalCLIs(ctx)
		if err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "clis": clis}, nil
	case "save":
		if p.ID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: id is required")
		}
		enabled := true
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		cfg := harness.ProviderConfig{
			ID:         p.ID,
			Name:       cmp.Or(p.Name, p.ID),
			Kind:       harness.ProviderKind(cmp.Or(p.Kind, string(harness.ProviderBYOK))),
			PresetID:   cmp.Or(p.PresetID, p.ID),
			BaseURL:    p.BaseURL,
			ModelID:    p.ModelID,
			CLICommand: p.CLICommand,
			Enabled:    enabled,
		}
		if err := svc.SaveProvider(ctx, cfg, p.APIKey); err != nil {
			return nil, err
		}
		list, _ := svc.ListProviders(ctx)
		for _, item := range list {
			if item.ID == p.ID {
				return desktopRow{"ok": true, "provider": formatAIProviderRow(svc.Service, item)}, nil
			}
		}
		return desktopRow{"ok": true, "id": p.ID}, nil
	case "delete":
		if p.ID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: id is required")
		}
		if err := svc.DeleteProvider(ctx, p.ID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "deleted": p.ID}, nil
	case "test":
		if p.ID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: id is required")
		}
		var cfg harness.ProviderConfig
		found := false
		if list, err := svc.ListProviders(ctx); err == nil {
			for _, item := range list {
				if item.ID == p.ID {
					cfg = item
					found = true
					break
				}
			}
		}
		if !found {
			cfg = harness.ProviderConfig{
				ID:       p.ID,
				Name:     cmp.Or(p.Name, p.ID),
				Kind:     harness.ProviderKind(cmp.Or(p.Kind, string(harness.ProviderBYOK))),
				PresetID: cmp.Or(p.PresetID, p.ID),
				BaseURL:  p.BaseURL,
				ModelID:  p.ModelID,
			}
		}
		if err := svc.TestProvider(ctx, cfg, p.APIKey); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "id": p.ID}, nil
	case "fetch_models":
		if p.ID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: id is required")
		}
		models, err := svc.FetchModels(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "id": p.ID, "models": models, "count": len(models)}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: action must be save, delete, test, fetch_models or sync_clis")
	}
}

func sanitizeMCPServerConfig(cfg map[string]any) map[string]any {
	if len(cfg) == 0 {
		return nil
	}
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		switch strings.ToLower(k) {
		case "env", "headers":
			if m, ok := v.(map[string]any); ok {
				keys := make([]string, 0, len(m))
				for mk := range m {
					keys = append(keys, mk)
				}
				slices.Sort(keys)
				out[k+"Keys"] = keys
			}
		default:
			out[k] = v
		}
	}
	return out
}

func (a *Application) mcpSettingsMCPServersList(ctx context.Context) (any, error) {
	svc, err := a.EnsureAgent()
	if err != nil {
		return nil, err
	}
	list, err := svc.ListMCPServers(ctx)
	if err != nil {
		return nil, err
	}
	snaps := svc.ListMCPSnapshots()
	snapByID := make(map[string]desktopRow, len(snaps))
	for _, s := range snaps {
		snapByID[s.Name] = desktopRow{
			"connected":     s.Connected,
			"transport":     s.Type,
			"approvalMode":  string(s.ApprovalMode),
			"toolCount":     len(s.Tools),
			"resourceCount": len(s.Resources),
		}
	}
	rows := make([]desktopRow, 0, len(list))
	for _, srv := range list {
		row := desktopRow{
			"id":           srv.ID,
			"name":         srv.Name,
			"transport":    srv.Transport,
			"approvalMode": srv.ApprovalMode,
			"enabled":      srv.Enabled,
			"config":       sanitizeMCPServerConfig(srv.Config),
		}
		if st, ok := snapByID[srv.ID]; ok {
			row["runtime"] = st
		}
		rows = append(rows, row)
	}
	return desktopRow{
		"servers":        rows,
		"builtinRuntime": snapByID[harness.BeePlayerMCPServerID],
	}, nil
}

func (a *Application) mcpSettingsMCPServerManage(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Action       string         `json:"action"`
		ID           string         `json:"id"`
		Name         string         `json:"name"`
		Transport    string         `json:"transport"`
		ServerConfig map[string]any `json:"serverConfig"`
		ApprovalMode string         `json:"approvalMode"`
		Enabled      *bool          `json:"enabled"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	if p.ID == "" {
		return nil, errors.New("ERR_INVALID_REQUEST: id is required")
	}
	if p.ID == harness.BeePlayerMCPServerID {
		return nil, errors.New("ERR_PERMISSION_MISSING: MCP server is managed by BeePlayer")
	}
	svc, err := a.EnsureAgent()
	if err != nil {
		return nil, err
	}
	switch p.Action {
	case "save":
		enabled := true
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		cfg := harness.MCPServerConfig{
			ID:           p.ID,
			Name:         cmp.Or(p.Name, p.ID),
			Transport:    p.Transport,
			Config:       p.ServerConfig,
			ApprovalMode: p.ApprovalMode,
			Enabled:      enabled,
		}
		if err := svc.SaveMCPServer(ctx, cfg); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "id": p.ID, "enabled": enabled}, nil
	case "delete":
		if err := svc.DeleteMCPServer(ctx, p.ID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "deleted": p.ID}, nil
	case "connect":
		if err := svc.ConnectMCP(ctx, p.ID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "id": p.ID, "connected": true}, nil
	case "reconnect":
		if err := svc.ReconnectMCP(ctx, p.ID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "id": p.ID, "connected": true}, nil
	case "disconnect":
		if err := svc.DisconnectMCP(p.ID); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "id": p.ID, "connected": false}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: action must be save, delete, connect, reconnect or disconnect")
	}
}

func (a *Application) mcpSettingsAISkillsList(ctx context.Context) (any, error) {
	svc, err := a.EnsureAgent()
	if err != nil {
		return nil, err
	}
	prefs, _ := svc.ListSkillPrefs(ctx)
	prefMap := make(map[string]harness.SkillPref, len(prefs))
	for _, pr := range prefs {
		prefMap[pr.SkillName] = pr
	}
	skills := svc.ListSkills()
	rows := make([]desktopRow, 0, len(skills))
	for _, sk := range skills {
		enabled := true
		showInSidebar := true
		if pr, ok := prefMap[sk.Name]; ok {
			enabled = pr.Enabled
			showInSidebar = pr.ShowInSidebar
		}
		rows = append(rows, desktopRow{
			"name":          sk.Name,
			"description":   sk.Description,
			"source":        sk.Source,
			"enabled":       enabled,
			"showInSidebar": showInSidebar,
		})
	}
	return desktopRow{
		"sharedSkillsEnabled": svc.SharedSkillsEnabled(),
		"skills":              rows,
	}, nil
}

func (a *Application) mcpSettingsAISkillManage(ctx context.Context, req ipc.DevRequest) (any, error) {
	var p struct {
		Action        string `json:"action"`
		Name          string `json:"name"`
		Content       string `json:"content"`
		Enabled       *bool  `json:"enabled"`
		ShowInSidebar *bool  `json:"showInSidebar"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: invalid arguments")
	}
	svc, err := a.EnsureAgent()
	if err != nil {
		return nil, err
	}
	switch p.Action {
	case "set_shared":
		if p.Enabled == nil {
			return nil, errors.New("ERR_INVALID_REQUEST: enabled is required for set_shared")
		}
		if err := svc.SetSharedSkillsEnabled(*p.Enabled); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "sharedSkillsEnabled": svc.SharedSkillsEnabled()}, nil
	case "save":
		if p.Name == "" || p.Content == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: name and content are required")
		}
		if err := svc.SaveSkill(p.Name, p.Content); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "name": p.Name}, nil
	case "delete":
		if p.Name == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: name is required")
		}
		if err := svc.DeleteSkill(p.Name); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "deleted": p.Name}, nil
	case "reset":
		if p.Name == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: name is required")
		}
		if err := svc.ResetSkill(p.Name); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "reset": p.Name}, nil
	case "set_pref":
		if p.Name == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: name is required")
		}
		enabled := true
		show := true
		if prefs, err := svc.ListSkillPrefs(ctx); err == nil {
			for _, pr := range prefs {
				if pr.SkillName == p.Name {
					enabled, show = pr.Enabled, pr.ShowInSidebar
					break
				}
			}
		}
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		if p.ShowInSidebar != nil {
			show = *p.ShowInSidebar
		}
		if err := svc.SetSkillPref(ctx, harness.SkillPref{
			SkillName:     p.Name,
			Enabled:       enabled,
			ShowInSidebar: show,
		}); err != nil {
			return nil, err
		}
		return desktopRow{"ok": true, "name": p.Name, "enabled": enabled, "showInSidebar": show}, nil
	default:
		return nil, errors.New("ERR_INVALID_REQUEST: action must be save, delete, reset, set_pref or set_shared")
	}
}
