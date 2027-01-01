package harness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/anthropic"
	"github.com/nexmoe/BeePlayer/internal/ai/azure"
	"github.com/nexmoe/BeePlayer/internal/ai/copilot"
	"github.com/nexmoe/BeePlayer/internal/ai/deepseek"
	"github.com/nexmoe/BeePlayer/internal/ai/google"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/openai"
	"github.com/nexmoe/BeePlayer/internal/ai/openaicompat"
	"github.com/nexmoe/BeePlayer/internal/ai/openrouter"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
	"github.com/nexmoe/BeePlayer/internal/harness/modelcaps"
)

func BuiltinPresets() []ProviderConfig {
	var out []ProviderConfig
	for _, p := range [][4]string{
		{"openai", "OpenAI Responses", "https://api.openai.com/v1", "gpt-5"},
		{"openai-chat", "OpenAI Chat Completions", "https://api.openai.com/v1", "gpt-4o"},
		{"anthropic", "Anthropic", "https://api.anthropic.com/v1", "claude-sonnet-4-6"},
		{"google", "Google Gemini", "https://generativelanguage.googleapis.com/v1beta", "gemini-2.5-flash"},
		{"deepseek", "DeepSeek", deepseek.DefaultBaseURL, "deepseek-chat"},
		{"openrouter", "OpenRouter", openrouter.DefaultBaseURL, ""},
		{"github-copilot", "GitHub Copilot", "https://api.githubcopilot.com", ""},
		{"azure", "Azure OpenAI", "", ""},
		{"ollama", "Ollama", "http://127.0.0.1:11434/v1", ""},
		{"lm-studio", "LM Studio", "http://127.0.0.1:1234/v1", ""},
		{"openai-compatible", "OpenAI Compatible", "", ""},
		{"custom", "Custom", "", ""},
	} {
		out = append(out, ProviderConfig{ID: p[0], Kind: ProviderBYOK, PresetID: p[0], Name: p[1], BaseURL: p[2], ModelID: p[3], SortOrder: len(out)})
	}
	return out
}
func (s *Service) BuiltinPresets() []ProviderConfig { return BuiltinPresets() }
func preset(p ProviderConfig) string {
	name := p.PresetID
	if name == "" {
		name = p.ID
	}
	if p.Kind == ProviderACPCLI {
		if strings.HasPrefix(p.ID, "cli-") && !strings.HasPrefix(name, "cli-") {
			return p.ID
		}
		if !strings.HasPrefix(name, "cli-") {
			return "cli-" + name
		}
		return name
	}
	switch name {
	case "gemini":
		return "google"
	case "openai-responses", "responses":
		return "openai"
	case "chat-completions", "openai-chat-completions":
		return "openai-chat"
	case "openaicompat":
		return "openai-compatible"
	}
	return name
}

func endpoint(p ProviderConfig) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		for _, v := range BuiltinPresets() {
			if v.ID == preset(p) {
				base = v.BaseURL
				break
			}
		}
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid provider base URL")
	}
	return base, nil
}

func (s *Service) ListProviders(ctx context.Context) ([]ProviderConfig, error) {
	return s.Store.ListProviders(ctx)
}
func (s *Service) SaveProvider(ctx context.Context, p ProviderConfig, plainSecret string) error {
	return s.saveProvider(ctx, p, plainSecret, nil)
}
func (s *Service) ApplySyncedProvider(ctx context.Context, p ProviderConfig, plainSecret string) error {
	if raw, ok := strings.CutPrefix(plainSecret, credentialMarker); ok {
		var value struct {
			Key     string          `json:"apiKey"`
			Options json.RawMessage `json:"options"`
		}
		if json.Unmarshal([]byte(raw), &value) != nil || len(value.Options) == 0 {
			return fs.ErrInvalid
		}
		if err := p.SetGatewayOptions(string(value.Options)); err != nil {
			return err
		}
		plainSecret = value.Key
	}
	return s.saveProvider(ctx, p, plainSecret, "sync")
}
func (s *Service) saveProvider(ctx context.Context, p ProviderConfig, plainSecret string, eventData any) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	if p.Kind == "" {
		p.Kind = ProviderBYOK
	}
	if p.ID == "" || strings.Contains(p.ID, "/") {
		return fs.ErrInvalid
	}
	if p.Kind == ProviderBYOK {
		if _, err := endpoint(p); err != nil {
			return err
		}
	}
	old, err := s.Store.GetProvider(ctx, p.ID)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	p.SecretRef = old.SecretRef
	p.UpdatedAt = time.Now()
	replaceSecret := plainSecret != "" || p.options != nil
	if !replaceSecret && old.SecretRef != "" && !sameEndpoint(p, old) {
		return errors.New("enter an API key to change the provider endpoint")
	}
	if replaceSecret {
		plainSecret, err = s.mergeCredentials(&p, old, plainSecret)
		if err != nil {
			return err
		}
		for _, credential := range p.options.Secrets(plainSecret) {
			if credential == "" {
				continue
			}
			for _, field := range []string{p.ID, p.BaseURL, p.Name, p.CLICommand, p.ModelID, p.PresetID} {
				if strings.Contains(field, credential) {
					return errors.New("credential in public provider settings")
				}
			}
		}
		raw := []byte(plainSecret)
		p.SecretRef = "provider." + rand.Text()
		if p.options != nil {
			if !p.customProvider() {
				return errors.New("invalid gateway configuration")
			}
			p.SecretRef = optionsPrefix + rand.Text()
			raw, err = json.Marshal(keychainValue{plainSecret, p.options})
			if err != nil {
				return errors.New("invalid gateway configuration")
			}
			raw = append([]byte(credentialMarker), raw...)
		}
		if err = s.secrets.Set(p.SecretRef, raw); err != nil {
			return errors.New("could not store provider credential")
		}
	}
	p.catalog = nil
	if modelSource(p) == modelSource(old) {
		p.catalog = old.catalog
	}
	if err = s.Store.PutProvider(ctx, p); err != nil {
		if replaceSecret {
			_ = s.secrets.Delete(p.SecretRef)
		}
		return safeError(err, plainSecret)
	}
	s.vision.Forget(p.ID + "/" + p.ModelID)
	if modelSource(old) != modelSource(p) {
		s.clearCachedModels(p.ID)
	}
	if old.SecretRef != "" && old.SecretRef != p.SecretRef {
		if err = safeError(s.secrets.Delete(old.SecretRef), plainSecret); err != nil {
			return err
		}
	}
	s.Events.publish(Event{Type: "providers.updated", Data: eventData})
	return nil
}
func (s *Service) DeleteProvider(ctx context.Context, id string) error {
	return s.deleteProvider(ctx, id, nil)
}
func (s *Service) DeleteSyncedProvider(ctx context.Context, id string) error {
	err := s.deleteProvider(ctx, id, "sync")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
func (s *Service) deleteProvider(ctx context.Context, id string, eventData any) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	p, err := s.Store.GetProvider(ctx, id)
	if err != nil {
		return err
	}
	if err = s.Store.DeleteProvider(ctx, id); err != nil {
		return err
	}
	s.clearCachedModels(id)
	if p.SecretRef != "" {
		if err = safeError(s.secrets.Delete(p.SecretRef)); err != nil {
			return err
		}
	}
	s.Events.publish(Event{Type: "providers.updated", Data: eventData})
	return nil
}
func (p ProviderConfig) selectedModel() byok.Model {
	for _, m := range p.catalog {
		if m.ID == p.ModelID {
			return m
		}
	}
	return byok.Model{ID: p.ModelID}
}
func (p ProviderConfig) protocol() string {
	kind := preset(p)
	switch kind {
	case "custom", "openai-compatible":
		switch p.selectedModel().APIFormat(p.options.Format()) {
		case "openai-responses":
			return "openai"
		case "anthropic":
			return "anthropic"
		}
	}
	return kind
}

func EffectiveModelCapabilities(p ProviderConfig) ModelCapabilities {
	base := modelcaps.Merge(modelcaps.Lookup(preset(p), p.ModelID), p.selectedModel().Caps)
	return modelcaps.Merge(base, p.Caps)
}
func (s *Service) EffectiveModelCapabilities(p ProviderConfig) ModelCapabilities {
	return EffectiveModelCapabilities(p)
}

// languageModel always passes the explicit key and URL to avoid picking up
// credentials or endpoint overrides from the parent shell.
func (s *Service) languageModel(p ProviderConfig, key, threadID string, watch *byok.Watch) (provider.LanguageModel, error) {
	base, err := endpoint(p)
	if err != nil {
		return nil, err
	}
	id := p.ModelID
	if id == "" {
		return nil, errors.New("model not found: select a model")
	}
	protocol := p.protocol()
	fetch := watch.Fetch(byok.WithMultiKeyRotation(s.http.Do))
	var headers map[string]string
	if p.customProvider() {
		headers, fetch, err = p.options.Request(base, id, threadID, protocol == preset(p), fetch)
		if err != nil {
			return nil, err
		}
	}
	key = strings.Join(byok.SplitAPIKeys(p.options.Key(id, key)), ",")
	switch protocol {
	case "openai", "openai-chat":
		if protocol == "openai" {
			fetch = byok.RefusedParams(id, fetch)
		} else {
			fetch = byok.ChatFetch(id, fetch)
		}
		a := openai.New(openai.Settings{APIKey: &key, BaseURL: base, Fetch: fetch, Headers: headers})
		if protocol == "openai-chat" {
			return a.Chat(id), nil
		}
		return a.Responses(id), nil
	case "anthropic":
		if !p.customProvider() {
			headers = map[string]string{"anthropic-beta": byok.AnthropicBeta}
		}
		a, err := anthropic.New(anthropic.Settings{APIKey: &key, BaseURL: &base, Fetch: fetch, Headers: headers})
		if err != nil {
			return nil, err
		}
		return a.Messages(id), nil
	case "google":
		return google.New(google.Settings{BaseURL: base, APIKey: &key, Fetch: fetch}).LanguageModel(id), nil
	case "azure":
		return azure.New(azure.Settings{BaseURL: base, APIKey: &key, Fetch: fetch}).LanguageModel(id), nil
	case "deepseek":
		return deepseek.New(deepseek.Settings{BaseURL: base, APIKey: &key, Fetch: fetch}).LanguageModel(id), nil
	case "openrouter":
		return openrouter.New(openrouter.Settings{BaseURL: base, APIKey: &key, Fetch: fetch}).LanguageModel(id), nil
	case "github-copilot":
		return copilot.New(copilot.Settings{BaseURL: base, APIKey: key, Fetch: fetch}).LanguageModel(id), nil
	case "openai-compatible", "custom", "ollama", "lm-studio":
		return openaicompat.New(openaicompat.Settings{Name: preset(p), BaseURL: base, APIKey: key, IncludeUsage: true, Headers: headers, Fetch: byok.ChatFetch(id, fetch)}).LanguageModel(id), nil
	default:
		return nil, errors.New("unknown provider preset")
	}
}

// The SDK maps normalized reasoning to budgets for older Anthropic and
// Gemini models, adaptive thinking, and DeepSeek's thinking/effort pair.
func configureModel(o *ai.StreamTextOptions, p ProviderConfig, threadID string, level ThinkingLevel) {
	protocol := p.protocol()
	caps := EffectiveModelCapabilities(p)
	if caps.MaxOutputTokens > 0 {
		o.MaxOutputTokens = &caps.MaxOutputTokens
	}
	effort := string(level)
	if level == ThinkingOff {
		effort = "none"
	}
	if level == ThinkingMax {
		effort = "xhigh"
	}
	if !caps.Reasoning && (p.Caps.Reasoning != nil || caps.ContextWindow != 0) {
		effort = ""
	}
	o.Reasoning = effort
	switch protocol {
	case "openai", "openai-chat":
		opts := jsjson.Obj("promptCacheKey", threadID)
		if protocol == "openai" {
			var fields *jsjson.Object
			if level == ThinkingOff {
				fields = byok.ThinkingOffResponses(p.ModelID)
			} else if effort != "" && preset(p) != "openai" {
				fields = byok.ForcedResponsesReasoningOptions(p.ModelID)
			}
			if fields != nil {
				for _, k := range fields.Keys() {
					v, _ := fields.Get(k)
					opts.Set(k, v)
				}
			}
		}
		if protocol == "openai" && effort != "" && effort != "none" {
			opts.Set("reasoningSummary", "auto")
		}
		o.ProviderOptions = provider.ProviderOptions{"openai": opts}
	case "custom", "openai-compatible", "ollama", "lm-studio":
		if level == ThinkingOff {
			if fields := byok.ThinkingOffFields(p.ModelID); fields != nil {
				o.ProviderOptions = provider.ProviderOptions{preset(p): fields}
			}
		}
	case "google":
		if effort != "" && effort != "none" {
			o.ProviderOptions = provider.ProviderOptions{"google": jsjson.Obj("thinkingConfig", jsjson.Obj("includeThoughts", true))}
		}
	case "openrouter":
		if effort != "" {
			o.ProviderOptions = provider.ProviderOptions{"openrouter": jsjson.Obj("reasoning", jsjson.Obj("effort", effort))}
		}
	}
}
func (s *Service) SupportsLocalCLIs() bool { return s.host.SupportsLocalCLIs() }

func (s *Service) DiscoverCLIs(ctx context.Context) []acpcli.CLI { return s.host.DiscoverCLIs(ctx) }

type localCLISync struct {
	done chan struct{}
	clis []acpcli.CLI
	err  error
}

// SyncLocalCLIs registers installed agents while preserving existing provider
// settings. Concurrent callers share the same in-progress scan.
func (s *Service) SyncLocalCLIs(ctx context.Context) ([]acpcli.CLI, error) {
	if !s.SupportsLocalCLIs() {
		return nil, nil
	}
	s.cliSyncMu.Lock()
	if scan := s.cliSync; scan != nil {
		s.cliSyncMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-scan.done:
			return slices.Clone(scan.clis), scan.err
		}
	}
	scan := &localCLISync{done: make(chan struct{})}
	s.cliSync = scan
	s.cliSyncMu.Unlock()

	scan.clis = s.DiscoverCLIs(ctx)
	scan.err = s.registerLocalCLIs(ctx, scan.clis)
	s.cliSyncMu.Lock()
	close(scan.done)
	s.cliSync = nil
	s.cliSyncMu.Unlock()
	return slices.Clone(scan.clis), scan.err
}

func (s *Service) registerLocalCLIs(ctx context.Context, clis []acpcli.CLI) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.settings.Lock()
	defer s.settings.Unlock()
	providers, err := s.Store.ListProviders(ctx)
	if err != nil {
		return err
	}
	nextOrder := 0
	existing := make(map[string]bool, len(providers))
	for _, p := range providers {
		existing[p.ID] = true
		nextOrder = max(nextOrder, p.SortOrder+1)
	}
	added := false
	defer func() {
		if added {
			s.Events.publish(Event{Type: "providers.updated"})
		}
	}()
	for _, cli := range clis {
		if existing[cli.ID] || (cli.Path == "" && cli.AdapterPath == "") {
			continue
		}
		model := s.InstantCLIModels(cli.ID)[0]
		if err := s.Store.PutProvider(ctx, ProviderConfig{
			ID: cli.ID, Name: cli.Name, Kind: ProviderACPCLI,
			Enabled: true, ModelID: model.ID, SortOrder: nextOrder,
		}); err != nil {
			return err
		}
		added = true
		nextOrder++
	}
	return nil
}

func (s *Service) loadLocalCLIModels(ctx context.Context) {
	clis, err := s.SyncLocalCLIs(ctx)
	if err != nil {
		return
	}
	for _, cli := range clis {
		if ctx.Err() != nil {
			return
		}
		// Automatic loading uses installed adapters. Explicit FetchModels
		// can still use the regular on-demand launcher.
		if cli.AdapterPath == "" || cli.Login == "unauthenticated" ||
			(cli.ID == "cli-codex" && len(s.codexCatalog.Models(s.host)) > 0) {
			continue
		}
		p, err := s.Store.GetProvider(ctx, cli.ID)
		if err != nil || !p.Enabled || p.Kind != ProviderACPCLI {
			continue
		}
		source := p
		if source.CLICommand == "" {
			source.CLICommand = cli.AdapterPath
		}
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		if models, err := s.fetchModels(probe, &source, ""); err == nil {
			s.cacheModels(probe, p, models)
		}
		cancel()
	}
}

// InstantCLIModels returns the local Codex catalog, a cached probe, or the
// agent's default model. It never starts a subprocess.
func (s *Service) InstantCLIModels(cliID string) []acpcli.ModelInfo {
	switch cliID {
	case "cli-codex":
		if models := s.codexCatalog.Models(s.host); len(models) > 0 {
			return models
		}
	case "cli-claude", "cli-gemini", "cli-agy", "cli-dsh":
	default:
		return nil
	}
	if models := s.CachedModels(cliID); len(models) > 0 {
		return models
	}
	return []acpcli.ModelInfo{{ID: "default", Name: "Default"}}
}

// CachedModels returns a copy of the last successful discovery for a provider.
func (s *Service) CachedModels(providerID string) []acpcli.ModelInfo {
	s.modelsMu.RLock()
	defer s.modelsMu.RUnlock()
	return cloneModels(s.models[providerID])
}

func cloneModels(models []acpcli.ModelInfo) []acpcli.ModelInfo {
	out := slices.Clone(models)
	for i := range out {
		out[i].ThinkingEffort = slices.Clone(out[i].ThinkingEffort)
	}
	return out
}

func modelSource(p ProviderConfig) [5]string {
	return [5]string{string(p.Kind), preset(p), p.BaseURL, p.CLICommand, p.SecretRef}
}

func (s *Service) clearCachedModels(id string) {
	s.modelsMu.Lock()
	delete(s.models, id)
	s.modelsMu.Unlock()
}

func (s *Service) cacheModels(ctx context.Context, p ProviderConfig, models []acpcli.ModelInfo) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	current, err := s.Store.GetProvider(ctx, p.ID)
	if err != nil || modelSource(current) != modelSource(p) {
		return err
	}
	if current.Kind == ProviderBYOK {
		current.catalog = p.catalog
		if err = s.Store.PutProvider(ctx, current); err != nil {
			return err
		}
	}
	s.modelsMu.Lock()
	if s.models == nil {
		s.models = make(map[string][]acpcli.ModelInfo)
	}
	s.models[p.ID] = cloneModels(models)
	s.modelsMu.Unlock()
	s.Events.publish(Event{Type: "providers.updated"})
	return nil
}

func (s *Service) FetchModels(ctx context.Context, id string) ([]acpcli.ModelInfo, error) {
	p, err := s.Store.GetProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	key, err := s.secret(&p)
	if err != nil {
		return nil, err
	}
	models, err := s.fetchModels(ctx, &p, key)
	if err == nil {
		err = s.cacheModels(ctx, p, models)
	}
	return models, safeError(err, p.options.Secrets(key)...)
}
func (s *Service) TestProvider(ctx context.Context, p ProviderConfig, plainSecret string) error {
	if p.Kind == "" {
		p.Kind = ProviderBYOK
	}
	if p.ID != "" {
		old, err := s.Store.GetProvider(ctx, p.ID)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil {
			if sameEndpoint(p, old) {
				p.catalog = old.catalog
			}
			plainSecret, err = s.mergeCredentials(&p, old, plainSecret)
			if err != nil {
				return err
			}
		}
	}
	if p.Kind == ProviderACPCLI {
		_, err := s.fetchModels(ctx, &p, plainSecret)
		return safeError(err, plainSecret)
	}
	if p.ModelID == "" {
		if len(p.catalog) > 0 {
			p.ModelID = p.catalog[0].ID
		} else {
			p.ModelID = byok.TestModel(preset(p))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	model, err := s.languageModel(p, plainSecret, "", nil)
	if err == nil {
		err = byok.Probe(ctx, model)
	}
	return safeError(err, p.options.Secrets(plainSecret)...)
}

func (s *Service) fetchModels(ctx context.Context, p *ProviderConfig, key string) ([]acpcli.ModelInfo, error) {
	if p.Kind == ProviderACPCLI {
		host, err := s.host.WithAdapter(preset(*p), p.CLICommand)
		if err != nil {
			return nil, err
		}
		return host.ProbeModels(ctx, preset(*p))
	}
	base, err := endpoint(*p)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Alma providers.fetchEachKey. Merge only successful catalogs, keeping
	// the first occurrence of a model. A revoked key must not mask another.
	keys := byok.SplitAPIKeys(key)
	if len(keys) == 0 {
		keys = []string{""}
	}
	secrets := p.options.Secrets(key)
	var firstErr error
	seen := map[string]bool{}
	p.catalog = nil
	for _, k := range keys {
		list, err := s.fetchCatalog(ctx, *p, base, k)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, m := range list {
			m.ID = RedactSecrets(m.ID, secrets)
			m.Name = RedactSecrets(m.Name, secrets)
			if !seen[m.ID] {
				p.catalog = append(p.catalog, m)
				seen[m.ID] = true
			}
		}
	}
	if len(p.catalog) == 0 {
		return nil, firstErr
	}
	return modelChoices(p.catalog), nil
}
func (s *Service) fetchCatalog(ctx context.Context, p ProviderConfig, base, key string) ([]byok.Model, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	switch p.protocol() {
	case "anthropic":
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	case "google":
		req.Header.Set("x-goog-api-key", key)
	case "azure":
		req.Header.Set("api-key", key)
	default:
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	if p.customProvider() {
		headers, _, err := p.options.Request(base, "", "", false, s.http.Do)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("model discovery returned HTTP %d", resp.StatusCode)
	}
	const maxCatalog = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalog+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxCatalog {
		return nil, errors.New("provider model list is too large")
	}
	return byok.Models(raw, p.ID, key, base)
}

func modelChoices(list []byok.Model) []acpcli.ModelInfo {
	models := make([]acpcli.ModelInfo, 0, len(list))
	for _, m := range list {
		models = append(models, acpcli.ModelInfo{ID: m.ID, Name: m.Name})
	}
	return models
}
