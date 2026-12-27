package config

import (
	"bytes"
	"errors"
	"sync"

	"github.com/egoist/mygo"
)

// SecretsStore uses the operating system credential store. When the operating
// system reports that credential storage is unavailable, it uses process memory.
type SecretsStore struct {
	native *mygo.SecretsModule
	mu     sync.RWMutex
	memory map[string][]byte
}

func NewSecretsStore(service string) *SecretsStore {
	native := mygo.Secrets
	if service != "" {
		native = native.Service(service)
	}
	return &SecretsStore{native: &native}
}

// NewMemorySecretsStore is useful for headless runs with no native keychain.
func NewMemorySecretsStore() *SecretsStore { return &SecretsStore{} }

func (s *SecretsStore) Set(key string, value []byte) error {
	if key == "" {
		return errors.New("secret key is required")
	}
	if s.native != nil {
		if err := s.native.Set(key, value); !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memory == nil {
		s.memory = make(map[string][]byte)
	}
	s.memory[key] = bytes.Clone(value)
	return nil
}

func (s *SecretsStore) Get(key string) ([]byte, error) {
	if s.native != nil {
		if value, err := s.native.Get(key); !errors.Is(err, errors.ErrUnsupported) {
			return value, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.memory[key]
	if !ok {
		return nil, mygo.ErrSecretNotFound
	}
	return bytes.Clone(value), nil
}

func (s *SecretsStore) Delete(key string) error {
	if s.native != nil {
		if err := s.native.Delete(key); !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.memory, key)
	return nil
}

// TMDBAPIKeySecret is the keychain entry used by the built-in TMDB scraper.
const TMDBAPIKeySecret = "tmdb.api-key"

// OMDBAPIKeySecret is the keychain entry used by the built-in OMDb scraper.
const OMDBAPIKeySecret = "omdb.api-key"
