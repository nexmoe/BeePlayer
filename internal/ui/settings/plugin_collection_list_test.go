package settings

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func testCollectionListSpec() collectionListSpec {
	return collectionListSpec{
		presets: []pluginCollectionItem{
			{ID: "trending", Collection: "hot_series", Label: "Trending Now", Presentation: "ranking", Default: true},
			{ID: "boxoffice", Collection: "box_office", Label: "In Theaters", Presentation: "ranking", Default: true},
			{Collection: "hot_movies", Label: "Top Movies", Presentation: "ranking", Default: true},
			{ID: "anime", Collection: "hot_anime", Label: "Top Anime", Presentation: "ranking", Default: true},
			{Collection: "hot_variety", Label: "Top Variety", Presentation: "ranking", Default: true},
			{Collection: "korean_picks", Label: "Korean Picks", Presentation: "ranking"},
			{Collection: "weekly_best", Label: "Weekly Best", Presentation: "ranking"},
		},
		presentations: []string{"ranking", "shelf"},
		maxItems:      55,
		idPattern:     defaultCollectionIDPattern,
		linkPattern:   regexp.MustCompile(`^https://lists\.example\.org/collections/([\w-]+)/?(?:[?#][^\s]*)?$`),
		allowCustom:   true,
	}
}

func TestCollectionListParseAndSerialize(t *testing.T) {
	spec := testCollectionListSpec()
	raw := strings.Join([]string{
		"https://lists.example.org/collections/WeekendList/?ref=share | Weekend Picks",
		"korean_picks | Korean Picks | shelf",
		"weekly_best | Best | Curated | shelf",
		"hot_series | Trending | Featured",
		"hot_variety",
		"category:movies | Movies | shelf",
		"WeekendList | Duplicate",
		"https://other.example.net/collections/invalid",
	}, "\n")

	got := parseCollectionList(raw, spec)
	want := []pluginCollectionItem{
		{ID: "col-WeekendList", Collection: "WeekendList", Label: "Weekend Picks", Presentation: "ranking"},
		{ID: "col-korean_picks", Collection: "korean_picks", Label: "Korean Picks", Presentation: "shelf"},
		{ID: "col-weekly_best", Collection: "weekly_best", Label: "Best | Curated", Presentation: "shelf"},
		{ID: "trending", Collection: "hot_series", Label: "Trending | Featured", Presentation: "ranking"},
		{ID: "col-hot_variety", Collection: "hot_variety", Label: "Top Variety", Presentation: "ranking"},
	}
	if len(got) != len(want) {
		t.Fatalf("parseCollectionList len = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	serialized := serializeCollectionList(got, spec)
	roundTrip := parseCollectionList(serialized, spec)
	if len(roundTrip) != len(want) {
		t.Fatalf("roundTrip len = %d, want %d", len(roundTrip), len(want))
	}
	for i := range want {
		if roundTrip[i] != want[i] {
			t.Fatalf("roundTrip row %d = %+v, want %+v", i, roundTrip[i], want[i])
		}
	}
}

func TestCollectionListMaxItemsLimit(t *testing.T) {
	spec := testCollectionListSpec()
	lines := make([]string, 0, 62)
	for i := range 62 {
		lines = append(lines, fmt.Sprintf("custom_%02d | Custom %d | ranking", i, i))
	}
	got := parseCollectionList(strings.Join(lines, "\n"), spec)
	if len(got) != spec.maxItems {
		t.Fatalf("len(got) = %d, want %d", len(got), spec.maxItems)
	}
}

func TestCollectionListInitialDefaults(t *testing.T) {
	spec := testCollectionListSpec()

	fresh := initialCollectionList(map[string]any{}, "homeLists", spec)
	wantFresh := [][2]string{
		{"hot_series", "ranking"},
		{"box_office", "ranking"},
		{"hot_movies", "ranking"},
		{"hot_anime", "ranking"},
		{"hot_variety", "ranking"},
	}
	if len(fresh) != len(wantFresh) {
		t.Fatalf("fresh len = %d, want %d", len(fresh), len(wantFresh))
	}
	for i, w := range wantFresh {
		if fresh[i].Collection != w[0] || fresh[i].Presentation != w[1] {
			t.Fatalf("fresh[%d] = %s/%s, want %s/%s", i, fresh[i].Collection, fresh[i].Presentation, w[0], w[1])
		}
	}

	custom := initialCollectionList(map[string]any{"homeLists": "weekly_best | My Picks | shelf"}, "homeLists", spec)
	if len(custom) != 1 || custom[0].Collection != "weekly_best" || custom[0].Label != "My Picks" || custom[0].Presentation != "shelf" {
		t.Fatalf("unexpected custom list: %+v", custom)
	}
	if empty := initialCollectionList(map[string]any{"homeLists": ""}, "homeLists", spec); len(empty) != 0 {
		t.Fatalf("explicitly cleared list should remain empty, got %+v", empty)
	}
}

func TestCollectionListSettingsUIInteractions(t *testing.T) {
	spec := testCollectionListSpec()
	anyPresets := make([]any, 0, len(spec.presets))
	for _, p := range spec.presets {
		anyPresets = append(anyPresets, map[string]any{
			"id":           p.ID,
			"collection":   p.Collection,
			"label":        p.Label,
			"presentation": p.Presentation,
			"default":      p.Default,
		})
	}

	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	writeTestPluginBundle(t, pluginsDir, "org.example.catalog.beeplugin", map[string]any{
		"beeplayerApiVersion": 2,
		"name":                "Example Catalog",
		"identifier":          "org.example.catalog",
		"version":             "1.0.0",
		"author":              map[string]any{"name": "Example Author"},
		"entry":               "main.js",
		"permissions":         []string{"beeplayer-source", "ui-slots"},
		"settingsSchema": map[string]any{
			"page": map[string]any{"id": "example-catalog", "title": "Example Catalog"},
			"sections": []any{
				map[string]any{
					"id":    "lists",
					"title": "Home Lists",
					"items": []any{
						map[string]any{
							"type":        "collection-list",
							"key":         "homeLists",
							"title":       "Shown on Home",
							"description": "Manage Home lists.",
							"collectionList": map[string]any{
								"presetsKey":      "listPresets",
								"presentations":   []string{"ranking", "shelf"},
								"maxItems":        55,
								"linkPattern":     `^https://lists\.example\.org/collections/([\w-]+)/?(?:[?#][^\s]*)?$`,
								"allowCustom":     true,
								"addLabel":        "Add list",
								"customLabel":     "Add by link",
								"linkPlaceholder": "Collection link",
								"namePlaceholder": "List name",
							},
						},
					},
				},
			},
		},
		"preferenceDefaults": map[string]any{
			"listPresets": anyPresets,
		},
	}, nil)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.PrepareInstalled("org.example.catalog"); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	store, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := store.Set(config.KeyAppLanguage, "en"); err != nil {
		t.Fatalf("Set language: %v", err)
	}

	var savedValue string
	var saveCount int
	w := New(SettingsDeps{
		Config:     store,
		Plugins:    mgr,
		PluginsDir: pluginsDir,
		OnPluginSettingChanged: func(pluginID, key string, value any) error {
			if pluginID == "org.example.catalog" && key == "homeLists" {
				savedValue, _ = value.(string)
				saveCount++
			}
			return nil
		},
	})
	w.SelectPage("example-catalog")

	tt := ui.NewTester(w.View(), 1080, 760)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{"Trending Now", "In Theaters", "Top Movies", "Top Anime", "Top Variety"} {
		if !tt.HasText(want) {
			t.Fatalf("expected default list %q on screen, texts=%v", want, tt.Texts())
		}
	}

	// Toggle presentation from ranking -> shelf.
	if err := tt.Click("Show Trending Now as Poster"); err != nil {
		t.Fatalf("click shelf toggle: %v", err)
	}
	tt.Frame()
	if saveCount == 0 || !strings.Contains(savedValue, "hot_series | Trending Now | shelf") {
		t.Fatalf("expected hot_series saved with shelf presentation, got saveCount=%d value=%q", saveCount, savedValue)
	}

	// Open Add panel and add Korean Picks.
	if err := tt.Click("Add list"); err != nil {
		t.Fatalf("click Add list: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add Korean Picks"); err != nil {
		t.Fatalf("click Add Korean Picks: %v", err)
	}
	tt.Frame()
	if !strings.Contains(savedValue, "korean_picks | Korean Picks | ranking") {
		t.Fatalf("expected korean_picks saved after adding preset, got %q", savedValue)
	}

	// Move Top Anime up.
	if err := tt.Click("Move up Top Anime"); err != nil {
		t.Fatalf("click Move up Top Anime: %v", err)
	}
	tt.Frame()
	lines := strings.Split(savedValue, "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[2], "hot_anime |") {
		t.Fatalf("expected hot_anime at index 2 after moving up, got %q", savedValue)
	}

	// Remove Top Variety.
	if err := tt.Click("Remove Top Variety"); err != nil {
		t.Fatalf("click Remove Top Variety: %v", err)
	}
	tt.Frame()
	if strings.Contains(savedValue, "hot_variety") {
		t.Fatalf("expected hot_variety removed, got %q", savedValue)
	}
}
