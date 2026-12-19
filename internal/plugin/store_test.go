package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStore(t *testing.T) {
	t.Run("user reads a catalog in IINA format", func(t *testing.T) {
		// Given an HTTP server publishing the IINA catalog format.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"id":"org.example.test","name":"Test","url":"https://github.com/example/test","desc":"Description"}]`))
		}))
		defer srv.Close()
		// When the client fetches the catalog.
		entries, err := (StoreClient{URL: srv.URL, Client: srv.Client()}).Fetch(context.Background())
		// Then the plugin's identity and description are available.
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].ID != "org.example.test" || entries[0].Description != "Description" {
			t.Fatalf("unexpected catalog: %#v", entries)
		}
	})
}
