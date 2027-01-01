package i18n

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Unmarshalling straight into a map silently replaces repeated translations.
func catalogObject(data []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, fmt.Errorf("invalid UTF-8 JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if token, _ := d.Token(); token != json.Delim('{') {
		return nil, fmt.Errorf("expected a JSON object")
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		name, _ := d.Token()
		key := name.(string)
		if strings.TrimSpace(key) != key || key == "" {
			return nil, fmt.Errorf("invalid key %q", key)
		}
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, err
		}
		out[key] = raw
	}
	return out, nil
}

func TestDuplicateTranslations(t *testing.T) {
	t.Run("user cannot accidentally overwrite a translation", func(t *testing.T) {
		// Given a valid catalog and invalid edits, including an escaped duplicate.
		inputs := []string{`{"a":"one","b":"two"}`, `{"a":"one","\u0061":"two"}`, `{" ":"x"}`, `[]`, `{}{}`}
		// When each edit is checked.
		for i, in := range inputs {
			_, err := catalogObject([]byte(in))
			// Then only the unique names are accepted.
			if (err == nil) != (i == 0) {
				t.Errorf("%s: %v", in, err)
			}
		}
	})
}

func readCatalogFile(t *testing.T, dir fs.FS, path string) []byte {
	t.Helper()
	data, err := fs.ReadFile(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func pluginMessages(t *testing.T, dir fs.FS, path string) map[string]string {
	t.Helper()
	raw, err := catalogObject(readCatalogFile(t, dir, path))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string]string{}
	for k, v := range raw {
		var text string
		if err := json.Unmarshal(v, &text); err != nil || strings.TrimSpace(text) == "" {
			t.Errorf("%s: %q must be a nonempty string", path, k)
		}
		out[k] = text
	}
	return out
}

func TestBundledPluginLocales(t *testing.T) {
	base := filepath.Join("..", "sourceplugin")
	// Some bundles ship from source, some as external archives, and some as both.
	names := map[string]bool{}
	bundles, err := os.ReadDir(filepath.Join(base, "bundles"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bundle := range bundles {
		if bundle.IsDir() {
			names[bundle.Name()] = true
		}
	}
	store, err := os.ReadDir(filepath.Join(base, "store"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range store {
		if name, ok := strings.CutSuffix(file.Name(), ".beeplugin"); ok {
			if _, found := names[name]; !found {
				names[name] = false
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		t.Run("user sees translated labels in "+name, func(t *testing.T) {
			// Given an embedded source tree or an installed plugin archive.
			var source fs.FS
			if names[name] {
				source = os.DirFS(filepath.Join(base, "bundles", name))
			}
			archive, err := zip.OpenReader(filepath.Join(base, "store", name+".beeplugin"))
			if err != nil && (source == nil || !os.IsNotExist(err)) {
				t.Fatal(err)
			}
			if archive != nil {
				defer archive.Close()
				if source == nil {
					source = archive
				}
			}
			// When the host resolves manifest labels and JavaScript messages.
			checkPluginMessages(t, source)
			// Then the shipped copy also contains the current translations.
			if archive != nil && names[name] {
				manifest := func(f fs.FS) any {
					var m any
					if err := json.Unmarshal(readCatalogFile(t, f, "Info.json"), &m); err != nil {
						t.Fatal(err)
					}
					return m
				}
				if !reflect.DeepEqual(manifest(source), manifest(archive)) {
					t.Error("repack plugin: stale Info.json")
				}
				for _, tag := range SupportedLanguages {
					path := pluginLocalePath(source, tag)
					if !maps.Equal(pluginMessages(t, source, path), pluginMessages(t, archive, path)) {
						t.Errorf("repack plugin: stale %s", path)
					}
				}
			}
		})
	}
}

func pluginLocalePath(source fs.FS, tag string) string {
	path := "locales/" + tag + ".json"
	if _, err := fs.Stat(source, path); os.IsNotExist(err) && tag == LangChineseSimplified {
		return "locales/zh.json"
	}
	return path
}

var manifestKey = regexp.MustCompile(`"\$t:([^"]*)"`)
var scriptKey = regexp.MustCompile(`\bi18n\.t\(\s*["']([^"']*)["']\s*[,)]`)

func checkPluginMessages(t *testing.T, source fs.FS) {
	t.Helper()
	manifest := readCatalogFile(t, source, "Info.json")
	var info struct {
		Description string
		I18n        struct{ Dir, DefaultLocale string }
	}
	if err := json.Unmarshal(manifest, &info); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.Description, "$t:") {
		t.Errorf("Info.json: localize the plugin description with $t:key")
	}
	if info.I18n.Dir != "locales" || info.I18n.DefaultLocale != "en" {
		t.Fatal("expected locales/ and en as the default locale")
	}
	en := pluginMessages(t, source, "locales/en.json")
	check := func(file string, data []byte, pattern *regexp.Regexp) {
		for _, match := range pattern.FindAllSubmatch(data, -1) {
			if _, ok := en[string(match[1])]; !ok {
				t.Errorf("%s: missing key %q", file, match[1])
			}
		}
	}
	check("Info.json", manifest, manifestKey)
	err := fs.WalkDir(source, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".js") && !strings.HasPrefix(path, "tests/") {
			check(path, readCatalogFile(t, source, path), scriptKey)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range SupportedLanguages {
		if tag == LangEnglish {
			continue
		}
		path := pluginLocalePath(source, tag)
		got := pluginMessages(t, source, path)
		for k := range en {
			if _, ok := got[k]; !ok {
				t.Errorf("%s missing %q", path, k)
			}
		}
		for k := range got {
			if _, ok := en[k]; !ok {
				t.Errorf("%s unexpected %q", path, k)
			}
		}
	}
}
