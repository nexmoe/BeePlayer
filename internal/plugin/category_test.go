package plugin

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/extman"
)

func TestStoreEntryEffectiveCategory(t *testing.T) {
	cases := []struct {
		name  string
		entry StoreEntry
		want  PluginCategory
	}{
		{
			name:  "explicit source category",
			entry: StoreEntry{ID: "org.example.custom", Category: "source"},
			want:  CategorySource,
		},
		{
			name:  "alias media-server maps to source",
			entry: StoreEntry{ID: "org.example.srv", Category: "media-server"},
			want:  CategorySource,
		},
		{
			name:  "explicit scraper category",
			entry: StoreEntry{ID: "io.beeplayer.scraper.bilibili-pgc", Category: "scraper"},
			want:  CategoryScraper,
		},
		{
			name:  "inferred source from capability",
			entry: StoreEntry{ID: "org.example.foo", Capabilities: []string{"iptv"}},
			want:  CategorySource,
		},
		{
			name:  "inferred source from yt-dlp id",
			entry: StoreEntry{ID: extman.YTDLP},
			want:  CategorySource,
		},
		{
			name:  "inferred source from jellyfin repo",
			entry: StoreEntry{ID: "test.media.jellyfin", Name: "Jellyfin"},
			want:  CategorySource,
		},
		{
			name:  "inferred scraper from id",
			entry: StoreEntry{ID: "io.beeplayer.scraper.demo"},
			want:  CategoryScraper,
		},
		{
			name:  "hdr scopes defaults to playback",
			entry: StoreEntry{ID: extman.HDRScopes},
			want:  CategoryPlayback,
		},
		{
			name:  "danmaku defaults to playback",
			entry: StoreEntry{ID: "com.karappo-yu.danmaku-cosmos", Name: "Danmaku Cosmos"},
			want:  CategoryPlayback,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.entry.EffectiveCategory(); got != tc.want {
				t.Fatalf("EffectiveCategory() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestManagedPluginEffectiveCategory(t *testing.T) {
	sourcePlug := &ManagedPlugin{Manifest: Manifest{Identifier: "org.test.src", Permissions: []string{PermissionBeePlayerSource}}}
	if got := sourcePlug.EffectiveCategory(); got != CategorySource {
		t.Fatalf("source permission plugin = %q, want %q", got, CategorySource)
	}
	scraperPlug := &ManagedPlugin{Manifest: Manifest{Identifier: "org.test.meta", Permissions: []string{PermissionBeePlayerScraper}}}
	if got := scraperPlug.EffectiveCategory(); got != CategoryScraper {
		t.Fatalf("scraper permission plugin = %q, want %q", got, CategoryScraper)
	}
	studioPlug := &ManagedPlugin{Manifest: Manifest{Identifier: StudioID}}
	if got := studioPlug.EffectiveCategory(); got != CategoryPlayback {
		t.Fatalf("studio plugin = %q, want %q", got, CategoryPlayback)
	}
}
