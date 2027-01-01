package streaming

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestLaunchBoundaries(t *testing.T) {
	// Given these IDs came from an untrusted upstream export, only accept
	// exact tokens. A full URL or URL component must never be interpolated.
	for kind, good := range map[vfs.SourceKind]string{
		vfs.SourceNetflix:    "80057281",
		vfs.SourceAppleTV:    "umc.cmc.1srk2goyh2q2zdxcx605w8vtx",
		vfs.SourceDisneyPlus: "entity-422f6dcc-226f-44e7-98d4-22de69b31cf3",
	} {
		t.Run(string(kind), func(t *testing.T) {
			for _, id := range []string{"", "https://www.netflix.com/title/80057281", "../" + good, good + "#fragment", good + "?redirect=https://invalid.test", good + "%2f..", good + "/other", good + "\n", "entity-422f6dcc", "umc.cmc.", "0"} {
				if page := (work{id: "tv/1", platformID: id}).officialPage(kind, ""); page != "" {
					t.Errorf("%q produced %q", id, page)
				}
			}
		})
	}
}

func TestIndexPosterBoundaries(t *testing.T) {
	t.Run("user gets no remote poster for a missing or malformed IMDb ID", func(t *testing.T) {
		// Given an old favorite or edited metadata without a usable IMDb ID.
		for _, id := range []string{"", "tv/93740", "tt", "tt123/other", "tt123?query", "tt123#fragment", "tt123\n"} {
			// When the card needs artwork, then no request URL can be built.
			if got := PosterURL(id); got != "" {
				t.Errorf("invalid ID %q produced %q", id, got)
			}
		}
	})
}

func TestBundledIndexes(t *testing.T) {
	for kind, load := range indexes {
		idx, err := load()
		if err != nil || len(idx.works) < 100 {
			t.Fatalf("missing %s index: %v", kind, err)
		}
		seen := map[string]bool{}
		for i, w := range idx.works {
			if seen[w.platformID] || idx.byID[w.id] != i || w.imdb != "" && idx.byID[w.imdb] != i {
				t.Fatalf("ambiguous %s mapping for %s", kind, w.id)
			}
			seen[w.platformID] = true
		}
	}
}
