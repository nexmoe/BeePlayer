package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

func TestNativeManifestAndLocale(t *testing.T) {
	const legacy = `{"identifier":"example.old","name":"Old","version":"1","author":{"name":"A"},"entry":"main.js"}`
	if _, err := ParseManifest(strings.NewReader(legacy)); !errors.Is(err, errUnsupportedAPI) {
		t.Fatal(err)
	}
	dir := t.TempDir()
	legacyFolder := filepath.Join(dir, "example.old"+compat.LegacyBundleExtension)
	if err := os.Mkdir(legacyFolder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyFolder, "Info.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(dir, InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if len(m.Plugins()) != 0 {
		t.Fatal("Unsupported legacy bundle was discovered")
	}

	catalog := filepath.Join(dir, "locales")
	if err := os.Mkdir(catalog, 0700); err != nil {
		t.Fatal(err)
	}
	for tag, data := range map[string]string{
		"en":      `{"title":"Hello","fallback":"From English"}`,
		"zh-Hans": `{"title":"你好"}`,
	} {
		if err := os.WriteFile(filepath.Join(catalog, tag+".json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	localizer := bundleLocalizer(I18n{DefaultLocale: "en"}, dir)
	if got := localizer.Text("zh-Hans-CN", "$t:title"); got != "你好" {
		t.Fatal(got)
	}
	if got := localizer.Text("zh-Hans", "$t:fallback"); got != "From English" {
		t.Fatal(got)
	}
	i, err := NewInstance(InstanceOptions{Root: dir, Manifest: Manifest{BeePlayerAPIVersion: 2}})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	if got, err := i.Eval(`typeof globalThis["` + compat.LegacyNamespace + `"] === "undefined" && typeof beeplayer.i18n.getLocale() === "string" && beeplayer.i18n.t("fallback")==="From English"`); err != nil || got != true {
		t.Fatal(got, err)
	}
}
