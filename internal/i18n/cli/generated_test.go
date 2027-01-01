package cli

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratedCatalog(t *testing.T) {
	t.Run("user gets current terminal translations even when keys change or are removed", func(t *testing.T) {
		// Given the source catalogs, before the CLI applies its English fallback.
		paths, err := filepath.Glob("../locales/*.json")
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) != len(messages) {
			t.Fatal("stale CLI languages: run go generate ./internal/i18n/cli")
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			// When extracting the messages shipped in the standalone CLI.
			want := map[string]string{}
			for k, v := range raw {
				if strings.HasPrefix(k, "cli.") {
					var s string
					if err := json.Unmarshal(v, &s); err != nil {
						t.Fatal(err)
					}
					want[k] = s
				}
			}
			// Then no added, removed or edited key can be hidden by fallback.
			locale := strings.TrimSuffix(filepath.Base(path), ".json")
			if !maps.Equal(want, messages[locale]) {
				t.Errorf("%s: stale CLI translations: run go generate ./internal/i18n/cli", locale)
			}
		}
	})
}
