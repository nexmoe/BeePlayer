package sourceplugin_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestStoreSourcePackages(t *testing.T) {
	// Before installation the package supplies the icon and description.
	entries := sourceplugin.Store().StoreCatalog()
	for _, kind := range sourceplugin.StoreSourceKinds() {
		t.Run(string(kind), func(t *testing.T) {
			id := "io.beeplayer.source." + string(kind)
			idx := slices.IndexFunc(entries, func(e plugin.StoreEntry) bool { return e.ID == id })
			if idx < 0 {
				t.Fatal("missing Store entry")
			}
			e := entries[idx]
			m := e.Manifest
			if !e.Official || !e.EffectiveCategory().IsSource() || m == nil || m.EffectiveCategory() != e.EffectiveCategory() || e.SHA256 == "" ||
				m.Identifier != id || m.Name != e.Name || m.Version != e.Version || m.Description != e.Description {
				t.Fatal("catalog and package disagree")
			}
			if art := e.IconImage(); m.Icon == "" || art == nil || art.Bounds().Dx() != art.Bounds().Dy() {
				t.Fatal("package is missing square artwork")
			}
			for _, locale := range []string{"en", "zh-Hans", "ja", "ko"} {
				desc := e.Presentation(locale).Description
				if desc == "" || desc == strings.TrimPrefix(m.Description, "$t:") {
					t.Errorf("missing description for %s", locale)
				}
			}
			// A compatible host must supply this exact adapter, even for
			// a brand that uses a common transport such as WebDAV or SMB.
			h := plugin.HostProfile{APIs: []int{2}, NativeSources: []string{"io.beeplayer.source." + string(vfs.SourceWebDAV)}}
			if r := plugin.Evaluate(*m, h); r.Status != "blocked" || len(r.Issues) == 0 || r.Issues[0].Path != "nativeSources" {
				t.Fatal("missing adapter did not block installation", r)
			}
			h.NativeSources = []string{id}
			if r := plugin.Evaluate(*m, h); r.Status != "compatible" {
				t.Fatal("host cannot activate its own Store package", r)
			}
		})
	}
}
