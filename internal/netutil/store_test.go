package netutil_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func TestOfflineCatalog(t *testing.T) {
	t.Run("user sees official plugins when the online catalog is unavailable", func(t *testing.T) {
		// Given the active proxy cannot connect to the catalog host.
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "destination unavailable", http.StatusServiceUnavailable)
		}))
		defer proxy.Close()
		t.Cleanup(netutil.BindProxyPreference(func() string { return proxy.URL }))
		// When the user opens Plugin Store.
		entries, warning := plugin.FetchStoreCatalog(t.Context())
		// Then the outage is reported and the official entries are still available.
		if warning == nil || !strings.Contains(warning.Error(), "showing built-in IINA plugins") {
			t.Fatalf("expected an offline catalog warning, got %v", warning)
		}
		for id, repo := range map[string]string{
			"io.iina.ytdl": "iina/plugin-online-media", "io.iina.opensub": "iina/plugin-opensub", "io.iina.user-script": "iina/plugin-userscript",
		} {
			if !slices.ContainsFunc(entries, func(entry plugin.StoreEntry) bool {
				return entry.ID == id && entry.URL == "https://github.com/"+repo
			}) {
				t.Errorf("missing official plugin %s (%s)", id, repo)
			}
		}
	})
}
