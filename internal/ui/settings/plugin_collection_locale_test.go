package settings

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func TestLocalizedCollectionList(t *testing.T) {
	// Surface: Settings / plugin collections. The saved preference is shared with the JS provider.
	t.Run("user can find the chart settings group in each supported language", func(t *testing.T) {
		// Given a plugin with an ungrouped settings page, when the interface language
		// changes, then the containing group uses the same language as the page.
		for lang, want := range map[string]string{"zh-Hans": "插件设置", "ja": "プラグイン設定", "ko": "플러그인 설정", "en": "Plugin Settings"} {
			if got := pluginSettingsGroup(lang); got != want {
				t.Errorf("%s: %q != %q", lang, got, want)
			}
		}
	})
	t.Run("user switches languages without losing the selected charts, styles or custom names", func(t *testing.T) {
		// Given a plugin with different default charts for each language.
		dir := t.TempDir()
		const id = "org.example.charts"
		writeTestPluginBundle(t, dir, id+plugin.PackageExtension, map[string]any{
			"beeplayerApiVersion": 2, "identifier": id, "name": "Charts", "version": "1.0.0",
			"author": map[string]string{"name": "Example"}, "entry": "index.js",
			"i18n": map[string]string{"defaultLocale": "en", "dir": "locales"},
			"preferenceDefaults": map[string]any{"charts": []any{
				map[string]any{"collection": "movies", "label": "$t:movies"},
				map[string]any{"collection": "tv", "label": "$t:tv"},
				map[string]any{"collection": "anime", "label": "$t:anime"},
			}},
		}, map[string]string{
			"locales/en.json": `{"defaults":"movies\ntv","movies":"Movies","tv":"TV Shows","anime":"Anime"}`,
			"locales/ja.json": `{"defaults":"anime\nmovies","movies":"映画","tv":"ドラマ","anime":"アニメ"}`,
		})
		mgr, err := plugin.NewManager(dir, plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		plug := mgr.Plugin(id)
		if plug == nil {
			t.Fatal("missing plugin")
		}
		item := plugin.SettingsItem{Type: "collection-list", Key: "home", Default: "$t:defaults", CollectionList: &plugin.CollectionListConfig{PresetsKey: "charts"}}
		en := resolveCollectionListSpec(plug, item, "en")
		ja := resolveCollectionListSpec(plug, item, "ja")
		fresh := map[string]any{item.Key: item.Default}
		// When the user changes the style, renames a chart and switches languages.
		rows := initialCollectionList(fresh, item.Key, en)
		if len(rows) != 2 || rows[0].Label != "Movies" || rows[1].Label != "TV Shows" {
			t.Fatalf("English defaults = %+v", rows)
		}
		rows[0].Presentation = "shelf"
		rows[1].Label = "For me | 今夜"
		saved := map[string]any{item.Key: serializeCollectionList(rows, en)}
		// Then the customized lineup is preserved and only the unedited label follows Japanese.
		got := initialCollectionList(saved, item.Key, ja)
		if len(got) != 2 || got[0].Label != "映画" || got[0].Presentation != "shelf" || got[1].Label != "For me | 今夜" {
			t.Fatalf("custom lineup = %+v", got)
		}
		reset := initialCollectionList(fresh, item.Key, ja)
		if len(reset) != 2 || reset[0].Label != "アニメ" || reset[1].Label != "映画" {
			t.Fatalf("Japanese defaults = %+v", reset)
		}
		if got := initialCollectionList(map[string]any{item.Key: ""}, item.Key, ja); len(got) != 0 {
			t.Fatalf("explicitly cleared charts came back: %+v", got)
		}
	})
}
