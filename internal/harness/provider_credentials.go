package harness

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/harness/byok"
)

const (
	optionsPrefix = "provider.byok."
	// Sync carries the opaque value without its machine-specific keychain
	// reference. Keep the envelope identifiable there too.
	credentialMarker = "BeePlayer-BYOK-v1\x00"
)

// A blank edit retains the current options. An empty object clears them.
// Only a keychain reference is visible to settings, events and SQLite.
func (p *ProviderConfig) SetGatewayOptions(raw string) error {
	opts, err := byok.ParseOptions(raw)
	if err != nil {
		return err
	}
	if opts != nil && !p.customProvider() {
		return errors.New("gateway options require a custom provider")
	}
	p.options = opts
	return nil
}

func (p ProviderConfig) customProvider() bool {
	return p.Kind == ProviderBYOK && (preset(p) == "custom" || preset(p) == "openai-compatible")
}

type keychainValue struct {
	Key     string        `json:"apiKey"`
	Options *byok.Options `json:"options"`
}

func (s *Service) secret(p *ProviderConfig) (string, error) {
	if p.SecretRef == "" {
		return "", nil
	}
	raw, err := s.secrets.Get(p.SecretRef)
	unavailable := errors.New("provider API key unavailable")
	if err != nil {
		return "", unavailable
	}
	if !strings.HasPrefix(p.SecretRef, optionsPrefix) {
		return string(raw), nil
	}
	var v keychainValue
	if !p.customProvider() || !strings.HasPrefix(string(raw), credentialMarker) || json.Unmarshal(raw[len(credentialMarker):], &v) != nil || v.Options == nil {
		return "", unavailable
	}
	p.options = v.Options
	return v.Key, nil
}

func sameEndpoint(a, b ProviderConfig) bool {
	return a.Kind == b.Kind && a.BaseURL == b.BaseURL && preset(a) == preset(b)
}

// Only load preserved fields from a trusted database record for the same
// endpoint. Never resolve a credential reference supplied by the form.
func (s *Service) mergeCredentials(p *ProviderConfig, old ProviderConfig, key string) (string, error) {
	if old.SecretRef == "" {
		return key, nil
	}
	if !sameEndpoint(*p, old) {
		if key == "" {
			return "", errors.New("enter an API key to change the provider endpoint")
		}
		return key, nil
	}
	if key == "" || (p.options == nil && strings.HasPrefix(old.SecretRef, optionsPrefix)) {
		previous, err := s.secret(&old)
		if err != nil {
			return "", err
		}
		if key == "" {
			key = previous
		}
		if p.options == nil {
			p.options = old.options
		}
	}
	return key, nil
}
