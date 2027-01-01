package plugin

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginIconComesFromItsPackage(t *testing.T) {
	const id = "org.example.arbitrary-icon"
	pluginsDir := t.TempDir()
	root := installV2(t, pluginsDir, id, `,"icon":"assets/logo.png"`, "// no-op")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 24, 16))); err != nil {
		t.Fatal(err)
	}
	assets := filepath.Join(root, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "logo.png"), encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	checkIcon := func(art image.Image) {
		t.Helper()
		if art == nil || art.Bounds().Dx() != 24 || art.Bounds().Dy() != 16 {
			t.Fatalf("did not use the plugin's icon: %v", art)
		}
	}

	manager := testManager(t, pluginsDir, InstanceOptions{})
	checkIcon(manager.Plugin(id).IconImage())

	bundles := t.TempDir()
	entry := StoreEntry{ID: id, Bundle: "fixture.beeplugin"}
	if err := PackPlugin(root, filepath.Join(bundles, entry.Bundle)); err != nil {
		t.Fatal(err)
	}
	client := StoreClient{BundledEntries: []StoreEntry{entry}, BundledPackages: os.DirFS(bundles)}
	checkIcon(client.StoreCatalog()[0].IconImage())
	entry.IconData = "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
	checkIcon(entry.IconImage())
	if entry := (StoreEntry{IconData: "https://example.com/icon.png"}); entry.IconImage() != nil {
		t.Fatal("an external icon URL was accepted instead of catalog artwork")
	}

	outside := filepath.Join(bundles, "outside.png")
	if err := os.WriteFile(outside, encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside.png")); err == nil {
		if folderPluginIcon(root, "outside.png")() != nil {
			t.Fatal("read a logo outside the plugin root")
		}
	}
	invalid := `{"beeplayerApiVersion":2,"identifier":"org.example.unsafe","name":"Bad","version":"1.0.0","author":{"name":"A"},"entry":"main.js","icon":"../outside.png"}`
	if _, err := ParseManifest(strings.NewReader(invalid)); err == nil {
		t.Fatal("accepted a logo path outside the plugin")
	}
}
