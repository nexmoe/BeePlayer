package plugin

import (
	"fmt"
	"io/fs"
)

// NativeProvider is a host-backed core built-in adapter. Its stable provider ID
// is also used by older libraries, credentials, subtitle preferences and caches.
// Start attaches a single generation and returns its teardown. setActive reports
// whether the adapter is currently enabled and ready to supply results.
type NativeProvider struct {
	Manifest    Manifest
	IconFS      fs.FS
	ProviderID  string
	RequiresKey bool
	Start       func(setActive func(bool)) (release func(), err error)
}

// ProviderInfo is available on host-issued snapshots only. A package cannot
// opt into another provider's native settings or its keychain entries by ID.
func (p *ManagedPlugin) ProviderInfo() (id string, requiresKey bool) {
	if p == nil || p.provider == nil {
		return "", false
	}
	return p.provider.ProviderID, p.provider.RequiresKey
}

func (m *Manager) registerProviders(providers []NativeProvider) error {
	seen := map[string]bool{}
	for _, provider := range providers {
		v := provider.Manifest
		id := v.Identifier
		category := v.EffectiveCategory()
		if !identifierPattern.MatchString(id) || m.plugins[id] != nil ||
			v.globalScript() != "" || provider.Start == nil || provider.ProviderID == "" || seen[provider.ProviderID] ||
			(category != CategoryScraper && category != CategorySubtitle) {
			return fmt.Errorf("invalid or duplicate native provider %q", id)
		}
		seen[provider.ProviderID] = true
		p := m.managed(v, "", false)
		p.Builtin, p.provider = true, &provider
		p.assets = provider.IconFS
		p.icon = embeddedPluginIcon(provider.IconFS, v.Icon)
		m.plugins[id] = p
		m.builtinIDs = append(m.builtinIDs, id)
	}
	return nil
}

// Called before exposing the discovered manager or under activationMu. Never
// call into a provider with the registry lock held (it may read preferences).
func (m *Manager) startProvider(p *ManagedPlugin) error {
	m.mu.Lock()
	id := p.Manifest.Identifier
	if m.closed || p.stopping || m.plugins[id] != p {
		m.mu.Unlock()
		return ErrPlanChanged
	}
	if p.Available() {
		m.mu.Unlock()
		return nil
	}
	p.State = StateReadyLazy
	p.generation++
	generation := p.generation
	p.pending.Add(1)
	m.mu.Unlock()
	defer p.pending.Done()
	release, err := p.provider.Start(func(active bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed || m.plugins[id] != p || generation != p.generation || p.stopping {
			return
		}
		p.State = StateReadyLazy
		if active {
			p.State = StateActive
		}
	})
	m.mu.Lock()
	if m.closed || m.plugins[id] != p || generation != p.generation || p.stopping {
		err = ErrPlanChanged
	} else if err == nil {
		p.staticRelease = release
	} else {
		p.State = StateFaulted
	}
	m.mu.Unlock()
	if err != nil && release != nil {
		release()
	}
	return err
}
