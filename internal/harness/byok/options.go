// Adapted from Alma server-go/internal/turns/{runner,rawcustom}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package byok

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai/providerutils"
	"github.com/nexmoe/BeePlayer/internal/harness/byok/internal/jsonx"
)

// Options are supplied only by the user and stored alongside the key in
// the OS credential store. Gateway /models entries never populate these.
type Options struct {
	APIFormat              string            `json:"apiFormat,omitempty"`
	UseMaxCompletionTokens bool              `json:"useMaxCompletionTokens,omitempty"`
	CustomHeaders          map[string]string `json:"customHeaders,omitempty"`
	AvailableModels        []ModelOptions    `json:"availableModels,omitempty"`
	KeyRoutes              []KeyRoute        `json:"keyRoutes,omitempty"`
}

type ModelOptions struct {
	ID            string            `json:"id"`
	CustomHeaders map[string]string `json:"customHeaders,omitempty"`
	ExtraBody     map[string]any    `json:"extraBody,omitempty"`
}

type KeyRoute struct {
	ID            string   `json:"id"`
	APIKey        string   `json:"apiKey"`
	Models        []string `json:"models,omitempty"`
	ModelPatterns []string `json:"modelPatterns,omitempty"`
}

func ParseOptions(raw string) (*Options, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	errInvalid := errors.New("invalid provider options JSON")
	var o Options
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || !strings.HasPrefix(strings.TrimSpace(raw), "{") || dec.Decode(&o) != nil {
		return nil, errInvalid
	}
	switch o.APIFormat {
	case "", "openai-chat", "openai-responses", "anthropic":
	default:
		return nil, errors.New("invalid custom provider API format")
	}
	seen := map[string]bool{}
	for _, r := range o.KeyRoutes {
		id := strings.TrimSpace(r.ID)
		if id == "" || seen[id] || strings.TrimSpace(r.APIKey) == "" || len(r.Models)+len(r.ModelPatterns) == 0 {
			return nil, errors.New("invalid model key route")
		}
		seen[id] = true
	}
	if _, err := validateHeaders(parseCustomHeaders(toJSON(o.CustomHeaders))); err != nil {
		return nil, err
	}
	seen = map[string]bool{}
	for _, m := range o.AvailableModels {
		if m.ID == "" || seen[m.ID] {
			return nil, errors.New("invalid provider model overrides")
		}
		seen[m.ID] = true
		if _, err := validateHeaders(parseCustomHeaders(toJSON(m.CustomHeaders))); err != nil {
			return nil, err
		}
	}
	return &o, nil
}

func validateHeaders(h []headerEntry) (map[string]string, error) {
	out, err := sdkHeaders(h)
	if err != nil {
		return nil, errors.New("invalid custom headers")
	}
	for k := range out {
		switch k {
		case "host", "content-length", "connection", "transfer-encoding", "proxy-authorization", "upgrade", "trailer":
			return nil, errors.New("unsupported transport header")
		}
	}
	return out, nil
}

// All arguments originate in validated JSON or typed string maps.
func toJSON(v any) string { raw, _ := json.Marshal(v); return string(raw) }
func (o *Options) Key(model, fallback string) string {
	if o != nil && len(o.KeyRoutes) > 0 {
		if route := keyRouteFor(toJSON(o.KeyRoutes), model); route != nil && route.apiKey != "" {
			return route.apiKey
		}
	}
	return fallback
}

func (o *Options) Secrets(key string) []string {
	out := []string{key}
	if keys := SplitAPIKeys(key); len(keys) > 1 {
		out = append(out, keys...)
	}
	if o == nil {
		return out
	}
	for _, r := range o.KeyRoutes {
		out = append(out, SplitAPIKeys(r.APIKey)...)
	}
	headers := func(h map[string]string) {
		for k, v := range h {
			if sessionPlaceholder.MatchString(v) {
				continue
			}
			name := strings.ToLower(k)
			if len(v) >= 8 || strings.Contains(name, "auth") || strings.Contains(name, "key") || strings.Contains(name, "token") {
				out = append(out, v, strings.TrimPrefix(v, "Bearer "))
			}
		}
	}
	headers(o.CustomHeaders)
	for _, m := range o.AvailableModels {
		headers(m.CustomHeaders)
	}
	return out
}

func (o *Options) Format() string {
	if o == nil {
		return ""
	}
	return o.APIFormat
}

func (o *Options) Request(base, model, thread string, chat bool, fetch providerutils.FetchFunc) (map[string]string, providerutils.FetchFunc, error) {
	var entry *jsonx.Object
	var headers []headerEntry
	if o != nil {
		headers = parseCustomHeaders(toJSON(o.CustomHeaders))
		for _, m := range o.AvailableModels {
			if model != "" && m.ID == model {
				entry = jsonx.NewObject()
				entry.Set("customHeaders", toJSON(m.CustomHeaders))
				entry.Set("extraBody", toJSON(m.ExtraBody))
				break
			}
		}
	}
	headers = withSessionHeaders(modelHeaders(entry, headers), base, thread)
	h, err := validateHeaders(headers)
	if err != nil {
		return nil, nil, err
	}
	fetch = withModelExtraBody(entry, withCustomUserAgent(headers, fetch))
	if chat && o != nil && o.UseMaxCompletionTokens {
		// The SDK already canonicalizes headers to lowercase before
		// spreading. Keep the same names when rewriting max_tokens, or
		// mixed-case Authorization and session headers get appended twice.
		for i := range headers {
			headers[i].name = asciiLower(headers[i].name)
		}
		fetch = withMaxCompletionTokens(fetch, headers)
	}
	return h, fetch, nil
}
