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
			name:  "explicit media-server category",
			entry: StoreEntry{ID: "org.example.srv", Category: "media-server"},
			want:  CategoryMediaServer,
		},
		{
			name:  "explicit scraper category",
			entry: StoreEntry{ID: "io.beeplayer.scraper.bilibili-pgc", Category: "scraper"},
			want:  CategoryScraper,
		},
		{
			name:  "online video from IPTV capability",
			entry: StoreEntry{ID: "org.example.foo", Capabilities: []string{"iptv"}},
			want:  CategoryOnline,
		},
		{
			name:  "online video from yt-dlp id",
			entry: StoreEntry{ID: extman.YTDLP},
			want:  CategoryOnline,
		},
		{
			name:  "media server from jellyfin repo",
			entry: StoreEntry{ID: "test.media.jellyfin", Name: "Jellyfin"},
			want:  CategoryMediaServer,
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
	subtitlePlug := &ManagedPlugin{Manifest: Manifest{Identifier: "org.test.sub", SubProviders: []map[string]string{{"id": ":demo", "name": "Demo"}}}}
	if got := subtitlePlug.EffectiveCategory(); got != CategorySubtitle {
		t.Fatalf("subtitle provider plugin = %q, want %q", got, CategorySubtitle)
	}
	studioPlug := &ManagedPlugin{Manifest: Manifest{Identifier: StudioID}}
	if got := studioPlug.EffectiveCategory(); got != CategoryPlayback {
		t.Fatalf("studio plugin = %q, want %q", got, CategoryPlayback)
	}
}

func TestPluginCategoryCompatibility(t *testing.T) {
	for _, tc := range []struct {
		id, category string
		want         PluginCategory
	}{
		{"io.beeplayer.source.ugreen", "source", CategoryNAS},
		{"io.beeplayer.source.zspace", "source", CategoryNAS},
		{"io.beeplayer.source.qnap", "", CategoryNAS},
		{"io.beeplayer.source.emby", "", CategoryMediaServer},
		{"io.beeplayer.source.nextcloud", "sources", CategoryCloud},
		{"io.beeplayer.source.netflix", "source", CategoryOnline},
		{extman.YTDLP, "source", CategoryOnline},
		{"org.beeplayer.charts", "source", CategoryOnline},
		{"io.beeplayer.source.smb", "protocol", CategorySource},
		{"example.source.adapter", "source", CategorySource},
		{"example.source.adapter", " NAS ", CategoryNAS},
		{"example.source.adapter", "cloud", CategoryCloud},
		{"example.source.adapter", "online", CategoryOnline},
		{"example.source.adapter", "scraper", CategoryScraper},
		{"example.source.adapter", "subtitle", CategorySubtitle},
		{"example.source.adapter", "subtitles", CategorySubtitle},
		{"io.beeplayer.subtitle.shooter", "", CategorySubtitle},
	} {
		m := Manifest{Identifier: tc.id, Category: tc.category}
		entry := StoreEntry{ID: tc.id, Manifest: &m}
		preview := &PackagePreview{Manifest: m}
		installed := &ManagedPlugin{Manifest: m}
		for _, got := range []PluginCategory{entry.EffectiveCategory(), preview.EffectiveCategory(), installed.EffectiveCategory()} {
			if got != tc.want {
				t.Errorf("%s (%q) got %q, want %q", tc.id, tc.category, got, tc.want)
			}
		}
	}
	// Older catalogs can still provide a broad source classification.
	e := StoreEntry{Category: "source", Manifest: &Manifest{Category: "cloud"}}
	if got := e.EffectiveCategory(); got != CategoryCloud {
		t.Errorf("catalog lost the finer manifest category: %q", got)
	}
	e.Category = "nas"
	if got := e.EffectiveCategory(); got != CategoryNAS {
		t.Errorf("explicit catalog category lost precedence: %q", got)
	}
}
