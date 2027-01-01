package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func (a *Application) sourcePlugin(id string) *plugin.ManagedPlugin {
	if a.Plugins == nil {
		return nil
	}
	return a.Plugins.Plugin(id)
}

// offerInstalledSource runs on the UI thread after a foreground installation.
// Only registered providers can create a connection. A category or permission
// alone can also describe tools and home-page integrations.
func (a *Application) offerInstalledSource(id string) bool {
	w := a.WelcomeWindow
	if w == nil || a.SafeMode || !a.Plugins.Active(id) {
		return false
	}
	for _, kind := range sourceplugin.StoreSourceKinds() {
		if adapter, active := a.Plugins.NativeSource(kind); active && adapter.Manifest.Identifier == id {
			return w.OpenInstalledSource(kind, nil)
		}
	}
	var providers []welcome.PluginSourceSchema
	seen := make(map[string]bool)
	for _, schema := range a.pluginSourceSchemas() {
		if schema.PluginID != id {
			continue
		}
		meta, err := a.sourceBinding(welcome.SourceConfig{PluginID: id, ProviderKey: schema.ProviderKey})
		if err != nil || seen[meta.key] {
			continue
		}
		if catalog := meta.library.Catalog; catalog != nil && catalog.HomeOnly {
			continue
		}
		seen[meta.key] = true
		providers = append(providers, schema)
	}
	return w.OpenInstalledSource(welcome.SourcePlugin, providers)
}

func bundledSourcePlugin(id string) bool {
	return slices.ContainsFunc(sourceplugin.BundledPackages().BundledEntries, func(entry plugin.StoreEntry) bool { return entry.ID == id })
}

// prepareSourcePlugin is called by user-initiated actions only. Startup,
// indexing, and background scans continue to use the existing configuration.
func (a *Application) prepareSourcePlugin(ctx context.Context, id string) ([]welcome.PluginSourceSchema, error) {
	a.sourcePluginSetup.Lock()
	defer a.sourcePluginSetup.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.SafeMode {
		return nil, errors.New(i18n.T("welcome.sources.pluginSafeMode"))
	}
	changed := false
	defer func() {
		if changed {
			a.pluginHosts.onUI(a.pluginsChanged)
		}
	}()
	p := a.sourcePlugin(id)
	if p != nil && !p.Builtin && !p.IsExternal {
		if _, err := os.Stat(p.Root); errors.Is(err, fs.ErrNotExist) {
			p = nil
		}
	}
	if p == nil {
		if !bundledSourcePlugin(id) {
			return nil, errors.New(i18n.T("welcome.sources.pluginMissing"))
		}
		installed, err := sourceplugin.BundledPackages().InstallBundled(ctx, id, a.Plugins)
		changed = installed != nil
		if err != nil {
			return nil, err
		}
		p = installed
	}
	if err := a.Plugins.ActivateOnDemand(id); err != nil {
		return nil, err
	}
	changed = changed || p.State != plugin.StateActive

	var schemas []welcome.PluginSourceSchema
	for _, schema := range a.pluginSourceSchemas() {
		if schema.PluginID == id {
			schemas = append(schemas, schema)
		}
	}
	if len(schemas) == 0 {
		return nil, errors.New(i18n.T("welcome.sources.pluginNoProvider"))
	}
	return schemas, nil
}

func (a *Application) prepareExistingSource(ctx context.Context, id string) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	row, err := a.LibraryDB.GetSource(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		// A registered provider need not have a persisted configuration yet.
		return nil
	}
	if err != nil || row.Kind != string(vfs.SourcePlugin) {
		return err
	}
	return a.prepareSourceRow(ctx, row)
}

func (a *Application) prepareSourceRow(ctx context.Context, row library.Source) error {
	cfg, err := sourceSettings(row)
	if err != nil || cfg.PluginID == "" {
		return err
	}
	if _, live := a.VFSRegistry.Get(row.ID); live {
		if _, err := a.sourceBinding(cfg); err == nil {
			return nil
		}
	}
	if _, err := a.prepareSourcePlugin(ctx, cfg.PluginID); err != nil {
		return err
	}
	if !a.restorePluginSource(ctx, row) {
		return errors.New(i18n.T("welcome.sources.pluginConnectFailed"))
	}
	a.media.changes.notify()
	return nil
}

func (a *Application) sourceProviderForUse(ctx context.Context, id string) (vfs.Provider, error) {
	if p, ok := a.VFSRegistry.Get(id); !ok || p.Kind() == vfs.SourcePlugin {
		if err := a.prepareExistingSource(ctx, id); err != nil {
			return nil, err
		}
	}
	return a.sourceProvider(ctx, id)
}
