package netutil_test

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (t catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return t(r)
}

func TestDefaultCatalogMakesNoLegacyRequest(t *testing.T) {
	var calls atomic.Int32
	client := plugin.StoreClient{Client: &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, nil
	})}}
	entries, err := client.Fetch(t.Context())
	if err != nil || len(entries) != 0 || calls.Load() != 0 {
		t.Fatal(entries, err, calls.Load())
	}
}
