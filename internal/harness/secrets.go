package harness

import (
	"bytes"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const aiSecretService = "io.beeplayer.app.ai"

// SecretStore holds BYOK and MCP credentials separately from the agent database.
// Get returns fs.ErrNotExist for a missing ref. Delete is idempotent.
type SecretStore interface {
	Set(ref string, data []byte) error
	Get(ref string) ([]byte, error)
	Delete(ref string) error
}

// OSKeychainSecrets holds credentials in the OS keychain through MyGo.
type OSKeychainSecrets struct{}

func (OSKeychainSecrets) Set(ref string, data []byte) error {
	if ref == "" || len(data) == 0 {
		return fs.ErrInvalid
	}
	return mygo.Secrets.Service(aiSecretService).Set(ref, data)
}

func (OSKeychainSecrets) Get(ref string) ([]byte, error) {
	if ref == "" {
		return nil, fs.ErrInvalid
	}
	data, err := mygo.Secrets.Service(aiSecretService).Get(ref)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, fs.ErrNotExist
	}
	return data, err
}

func (OSKeychainSecrets) Delete(ref string) error {
	if ref == "" {
		return fs.ErrInvalid
	}
	return mygo.Secrets.Service(aiSecretService).Delete(ref)
}

// MemorySecrets is a goroutine-safe, zero-value-ready store for headless use.
type MemorySecrets struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func (s *MemorySecrets) Set(ref string, data []byte) error {
	if ref == "" || len(data) == 0 {
		return fs.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		s.data = make(map[string][]byte)
	}
	s.data[ref] = bytes.Clone(data)
	return nil
}

func (s *MemorySecrets) Get(ref string) ([]byte, error) {
	if ref == "" {
		return nil, fs.ErrInvalid
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.data[ref]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return bytes.Clone(data), nil
}

func (s *MemorySecrets) Delete(ref string) error {
	if ref == "" {
		return fs.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, ref)
	return nil
}

// RedactSecrets replaces literal occurrences of nonempty values, preferring
// longer matches at the same position when one secret is a prefix of another.
func RedactSecrets(text string, values []string) string {
	values = slices.Clone(values)
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(values))
	for _, value := range values {
		if value != "" {
			pairs = append(pairs, value, "[REDACTED]")
		}
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

var (
	_ SecretStore = OSKeychainSecrets{}
	_ SecretStore = (*MemorySecrets)(nil)
)
