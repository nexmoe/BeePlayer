package agentpane

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

func (a *Workspace) refreshMetadataSync(svc *agent.Service) {
	if svc == nil {
		return
	}
	ctx := context.Background()
	allSkills := svc.ListSkills()
	prefs, _ := svc.ListSkillPrefs(ctx)
	// Preferences already come in (sort_order, skill_name) order. In the
	// switcher, pinned skills precede the other available skills.
	byName := make(map[string]harness.SkillPref, len(prefs))
	var pinned []string
	for _, pref := range prefs {
		byName[pref.SkillName] = pref
		if pref.SkillName != "overview" && pref.Enabled && pref.ShowInSidebar {
			pinned = append(pinned, pref.SkillName)
		}
	}
	if len(prefs) == 0 {
		pinned = defaultSkillTabs()
	}
	seen := make(map[string]bool, len(allSkills))
	for _, name := range pinned {
		seen[name] = true
	}
	var extra []string
	for _, skill := range allSkills {
		name := skill.Name
		if name == "overview" || seen[name] {
			continue
		}
		if pref, ok := byName[name]; ok && !pref.Enabled {
			continue
		}
		seen[name] = true
		extra = append(extra, name)
	}
	order := func(name string) int {
		if pref, ok := byName[name]; ok {
			return pref.SortOrder
		}
		return 10000
	}
	slices.SortFunc(extra, func(a, b string) int {
		return cmp.Or(cmp.Compare(order(a), order(b)), cmp.Compare(a, b))
	})
	enabled := slices.Concat(pinned, extra)

	a.mu.Lock()
	a.allSkills = allSkills
	a.pinnedSkills = pinned
	a.enabledSkills = enabled
	a.mu.Unlock()

	a.refreshProvidersFromService(svc)
	a.dispatch(func() {
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (a *Workspace) refreshProvidersFromService(svc *agent.Service) {
	if svc == nil {
		return
	}
	ctx := context.Background()
	providers, _ := svc.ListProviders(ctx)
	if !svc.SupportsLocalCLIs() {
		providers = slices.DeleteFunc(providers, func(p harness.ProviderConfig) bool {
			return p.Kind == harness.ProviderACPCLI
		})
	}
	modelsMap := make(map[string][]acpcli.ModelInfo, len(providers))
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		if p.Kind == harness.ProviderACPCLI {
			modelsMap[p.ID] = svc.InstantCLIModels(p.ID)
		} else if cached := svc.CachedModels(p.ID); len(cached) > 0 {
			modelsMap[p.ID] = cached
		}
	}

	a.mu.Lock()
	if a.closed || a.svc != svc {
		a.mu.Unlock()
		return
	}
	a.providers = providers
	a.providerModels = modelsMap
	a.mu.Unlock()

	a.dispatch(func() {
		a.restoreModel(a.selectedModelRef.Peek(), a.selectedThinking.Peek())
		a.providersRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (a *Workspace) hasEnabledProvider() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, p := range a.providers {
		if p.Enabled {
			return true
		}
	}
	return false
}

func (a *Workspace) activeProviderConfig() (harness.ProviderConfig, bool) {
	ref := a.selectedModelRef.Peek()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if ref != "" {
		pid, mid, _ := strings.Cut(ref, "/")
		for _, p := range a.providers {
			if p.ID == pid && p.Enabled {
				cp := p
				if mid != "" {
					cp.ModelID = mid
				}
				return cp, true
			}
		}
	}
	for _, p := range a.providers {
		if p.Enabled {
			return p, true
		}
	}
	return harness.ProviderConfig{}, false
}

func (a *Workspace) activeProviderAndModelInfo() (harness.ProviderConfig, acpcli.ModelInfo, bool) {
	p, ok := a.activeProviderConfig()
	if !ok {
		return harness.ProviderConfig{}, acpcli.ModelInfo{}, false
	}
	a.mu.RLock()
	models := a.providerModels[p.ID]
	a.mu.RUnlock()
	for _, m := range models {
		if m.ID == p.ModelID {
			return p, m, true
		}
	}
	return p, acpcli.ModelInfo{ID: p.ModelID, Name: p.ModelID}, true
}

func (a *Workspace) syncLocalCLIsAsync() {
	svc, err := a.ensureService()
	if err != nil || svc == nil || !svc.SupportsLocalCLIs() {
		return
	}
	a.mu.Lock()
	if a.closed || a.svc != svc || a.autoSyncedOnce {
		a.mu.Unlock()
		return
	}
	a.autoSyncedOnce = true
	a.mu.Unlock()

	a.dispatch(func() {
		if a.service() == svc {
			a.scanningCLIs.Set(true)
		}
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		clis, _ := svc.SyncLocalCLIs(ctx)
		a.mu.Lock()
		current := !a.closed && a.svc == svc
		if current {
			a.discoveredCLIs = clis
		}
		a.mu.Unlock()
		if !current {
			return
		}
		if !a.host.Post(func() {
			if a.service() != svc {
				return
			}
			a.refreshProvidersFromService(svc)
			a.scanningCLIs.Set(false)
			a.providersRev.Update(func(v uint64) uint64 { return v + 1 })
		}) {
			a.providersDirty.Store(true)
		}
	}()
}

// probePlaceholderCLIModels kicks off deduplicated background FetchModels for
// any enabled ACP CLI that currently only exposes the placeholder "default" entry.
func (a *Workspace) probePlaceholderCLIModels() {
	svc := a.service()
	if svc == nil {
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	var toProbe []string
	for _, p := range a.providers {
		if !p.Enabled || p.Kind != harness.ProviderACPCLI {
			continue
		}
		if a.probingProviders[p.ID] || a.probedProviders[p.ID] {
			continue
		}
		models := svc.InstantCLIModels(p.ID)
		if len(models) == 0 || (len(models) == 1 && models[0].ID == "default") {
			a.probingProviders[p.ID] = true
			a.probedProviders[p.ID] = true
			toProbe = append(toProbe, p.ID)
		}
	}
	a.mu.Unlock()

	for _, pid := range toProbe {
		providerID := pid
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = svc.FetchModels(ctx, providerID)
			a.mu.Lock()
			delete(a.probingProviders, providerID)
			closed := a.closed
			a.mu.Unlock()
			if !closed {
				if !a.host.Post(func() {
					a.refreshProvidersFromService(svc)
				}) {
					a.providersDirty.Store(true)
				}
			}
		}()
	}
}

func formatModelRef(providerID, modelID string) string {
	if providerID == "" {
		return modelID
	}
	if modelID == "" {
		return providerID
	}
	return providerID + "/" + modelID
}
