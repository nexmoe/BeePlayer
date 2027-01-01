package agentpane

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

// Model refs include the provider ID, so two providers offering a model with
// the same name can keep different reasoning settings.
type modelPreferences struct {
	Last    string                           `json:"last"`
	Efforts map[string]harness.ThinkingLevel `json:"efforts,omitempty"`
}

func (a *Workspace) modelPreferences() modelPreferences {
	var prefs modelPreferences
	if cfg := a.host.Preferences; cfg != nil {
		_ = cfg.JSON(config.KeyAgentModelPreferences, &prefs)
	}
	return prefs
}

// Only an explicit selection changes the default for other chats and windows.
func (a *Workspace) chooseModel(ref string, level harness.ThinkingLevel) {
	if ref == "" {
		return
	}
	a.setModel(ref, level)
	level = a.selectedThinking.Peek()
	if cfg := a.host.Preferences; cfg != nil {
		prefs := a.modelPreferences()
		prefs.Last = ref
		if level == "" {
			delete(prefs.Efforts, ref)
		} else {
			if prefs.Efforts == nil {
				prefs.Efforts = make(map[string]harness.ThinkingLevel)
			}
			prefs.Efforts[ref] = level
		}
		_ = cfg.Set(config.KeyAgentModelPreferences, prefs)
	}
	if svc, tid := a.service(), a.activeThreadID.Peek(); svc != nil && tid != "" {
		_ = svc.Store.SetThreadModel(context.Background(), tid, ref, level)
	}
}

// An existing thread owns its selection, including an explicit default
// effort. New chats and threads with a disabled provider use the last choice.
func (a *Workspace) restoreModel(ref string, level harness.ThinkingLevel) {
	prefs := a.modelPreferences()
	resolved := a.resolveModelRef(ref, prefs.Last)
	if resolved != ref || ref == "" {
		level = prefs.Efforts[resolved]
	}
	a.setModel(resolved, level)
}

func (a *Workspace) resolveModelRef(thread, saved string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	match := func(p harness.ProviderConfig, model string) string {
		model = cmp.Or(model, p.ModelID)
		if p.Kind == harness.ProviderACPCLI && (model == "" || model == "default") {
			model = "default"
			if models := a.providerModels[p.ID]; len(models) > 0 && models[0].ID != "" {
				model = models[0].ID
			}
		}
		return formatModelRef(p.ID, model)
	}
	threadProvider, threadModel, _ := strings.Cut(thread, "/")
	savedID, savedModel, _ := strings.Cut(saved, "/")
	var fallback string
	for _, p := range a.providers {
		if !p.Enabled {
			continue
		}
		switch {
		case p.ID == threadProvider:
			return match(p, threadModel)
		case p.ID == savedID:
			fallback = match(p, savedModel)
		case fallback == "":
			fallback = match(p, "")
		}
	}
	return fallback
}

func (a *Workspace) setModel(ref string, level harness.ThinkingLevel) {
	a.selectedModelRef.Set(ref)
	if level != "" && !slices.Contains(normalizeThinkingLevels(a.activeModelCapabilities()), level) {
		level = ""
	}
	a.selectedThinking.Set(level)
}

func (a *Workspace) activeModelCapabilities() harness.ModelCapabilities {
	if p, info, ok := a.activeProviderAndModelInfo(); ok {
		caps := harness.EffectiveModelCapabilities(p)
		if len(info.ThinkingEffort) > 0 {
			var levels []harness.ThinkingLevel
			for _, eff := range info.ThinkingEffort {
				if lvl := parseThinkingEffort(eff); lvl != "" && !slices.Contains(levels, lvl) {
					levels = append(levels, lvl)
				}
			}
			if len(levels) > 0 {
				caps.Reasoning = true
				caps.ThinkingLevels = levels
			}
		}
		return caps
	}
	return harness.ModelCapabilities{
		Vision:         true,
		Tools:          true,
		Reasoning:      true,
		ThinkingLevels: []harness.ThinkingLevel{harness.ThinkingOff, harness.ThinkingLow, harness.ThinkingMedium, harness.ThinkingHigh, harness.ThinkingMax},
	}
}
