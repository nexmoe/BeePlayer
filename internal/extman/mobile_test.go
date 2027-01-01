package extman

import (
	"errors"
	"testing"
)

func TestMobileExtensions(t *testing.T) {
	for _, target := range []string{"ios-arm64", "android-arm64"} {
		t.Run("user opens extensions on "+target, func(t *testing.T) {
			// Given an extension catalog and a mobile target.
			m, err := NewManager(Options{Platform: target})
			if err != nil {
				t.Fatal(err)
			}
			// When browsing extensions and attempting to install a binary.
			cat, err := m.Catalog(t.Context())
			if err != nil || len(cat.Extensions) != 0 {
				t.Fatalf("mobile catalog: %d entries, %v", len(cat.Extensions), err)
			}
			// Then no binary is available even from an explicit file.
			if _, err := m.InstallFromFile(t.Context(), Descriptor{}, ""); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("install error %v", err)
			}
			if _, err := m.MatchArchiveDescriptor(cat, ""); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("match error %v", err)
			}
			if err := m.Remove(YTDLP); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("remove error %v", err)
			}
			if updates, err := m.CheckUpdates(t.Context()); len(updates) != 0 || err != nil {
				t.Fatalf("updates: %v %v", updates, err)
			}
		})
	}
}
