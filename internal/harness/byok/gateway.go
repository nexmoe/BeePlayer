// Adapted from Alma server-go/internal/{providers/fetch,turns/runner}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package byok

import (
	"context"
	"errors"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/ai/providerutils"
	"github.com/nexmoe/BeePlayer/internal/harness/byok/internal/jsonx"
	"github.com/nexmoe/BeePlayer/internal/harness/shared"
)

const MaxSteps = maxSteps
const AnthropicBeta = anthropicBetaHeader

type Model struct {
	ID     string                     `json:"id"`
	Name   string                     `json:"name"`
	Format string                     `json:"apiFormat,omitempty"`
	Caps   shared.CapabilityOverrides `json:"caps"`
}

// Parse the allowlisted fields only. A remote model catalog must never
// supply local request headers, extra body parameters or key routes.
func Models(raw []byte, id, key, base string) ([]Model, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return nil, err
	}
	root, ok := jsonx.AsObject(v)
	if !ok {
		return nil, errors.New("invalid model catalog")
	}
	magpie := IsMagpieProvider(id, key, base)
	var models []Model
	seen := map[string]bool{}
	for _, field := range []string{"data", "models"} {
		list, _ := root.Val(field).([]any)
		for _, entry := range list {
			m, ok := jsonx.AsObject(entry)
			if !ok {
				continue
			}
			name, _ := m.Val("id").(string)
			if name == "" {
				name, _ = m.Val("name").(string)
				name = strings.TrimPrefix(name, "models/")
				m = m.Clone()
				m.Delete("name")
			}
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			hints := applyGatewayModelHints(jsonx.NewObject(), m, magpie)
			info := Model{ID: name, Name: gatewayModelName(m, name), Format: GatewayModelAPIFormat(m, magpie)}
			caps := &info.Caps
			if cw, ok := hints.Val("contextWindow").(float64); ok && cw >= 1000 && cw <= 16000000 {
				n := int(cw)
				caps.ContextWindow = &n
			}
			if mo, ok := hints.Val("maxOutputTokens").(float64); ok && mo >= 1 && mo <= 16000000 {
				n := int(mo)
				caps.MaxOutputTokens = &n
			}
			if val, ok := hints.Val("reasoning").(bool); ok {
				caps.Reasoning = &val
			}
			if levels, ok := hints.Val("reasoningLevels").([]any); ok && len(levels) > 0 {
				var list []shared.ThinkingLevel
				for _, level := range levels {
					list = append(list, shared.ThinkingLevel(level.(string)))
				}
				caps.ThinkingLevels = &list
			}
			if val, ok := m.Val("tool_call").(bool); ok {
				caps.Tools = &val
			} else if hints.Val("functionCalling") == true || saysTakesTools(m) {
				yes := true
				caps.Tools = &yes
			}
			if takesImages(m) {
				yes := true
				caps.Vision = &yes
			}
			models = append(models, info)
		}
	}
	if len(models) == 0 {
		return nil, errors.New("provider returned no models")
	}
	return models, nil
}

func (m Model) APIFormat(format string) string {
	model := jsonx.NewObject()
	model.Set("id", m.ID)
	model.Set("apiFormat", m.Format)
	return CustomAPIFormat(format, false, []any{model}, m.ID)
}

func Window(declared, rejected, accepted int) int {
	store := jsonx.NewObject()
	ApplyRejection(store, "m", float64(rejected), 0)
	ApplyAcceptance(store, "m", float64(accepted), 0)
	entry, _ := jsonx.AsObject(store.Val("m"))
	w, _ := EffectiveContextWindow(map[string]*jsonx.Object{"m": entry}, "m", float64(declared))
	return int(w)
}

func ChatFetch(model string, next providerutils.FetchFunc) providerutils.FetchFunc {
	return rawStreamUsageFallback(CacheControlFallback(RefusedParams(model, next)))
}

func Wrap(m provider.LanguageModel) provider.LanguageModel {
	return withDSMLToolCalls(withThinkTags(m))
}

func TestModel(kind string) string { return defaultTestModel(kind) }

// The Test button exercises the selected model, even for relays with no /models.
func Probe(ctx context.Context, model provider.LanguageModel) error {
	limit, retries := 16, 0
	_, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
		Model: model, PromptOptions: ai.PromptOptions{Messages: []ai.ModelMessage{ai.UserMessage("Hi")}},
		CallSettings: ai.CallSettings{MaxOutputTokens: &limit}, MaxRetries: &retries})
	return err
}
