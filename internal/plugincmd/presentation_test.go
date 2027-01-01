package plugincmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginReleasePresentation(t *testing.T) {
	const info = `{"name":"Gallery","identifier":"org.example.gallery","author":{"name":"A"},"entry":"src/index.js","version":"1.0.0","beeplayerApiVersion":2,"description":"A short overview","changelog":"Adds filters","screenshots":["preview.png"]}`
	t.Run("user publishes a self-contained release preview from a plugin archive", func(t *testing.T) {
		// Given a plugin containing a wide screenshot.
		d := t.TempDir()
		command(t, d, 0, "new", "demo")
		write(t, filepath.Join(d, "demo/Info.json"), info)
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2000, 1000))); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(d, "demo/preview.png"), b.String())
		// When the user builds the package and exports the release metadata.
		command(t, d, 0, "pack", "demo", "-o", "demo.beeplugin")
		raw := command(t, d, 0, "release-info", "demo.beeplugin", "--url=https://example.org/demo.beeplugin", "--json")
		// Then the catalog contains notes and a bounded image with the original aspect ratio, while the manifest still references the package path.
		var row struct {
			Description, Notes string
			Screenshots        []string
			Manifest           struct{ Screenshots []string }
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if row.Description != "A short overview" || row.Notes != "Adds filters" || len(row.Screenshots) != 1 || len(row.Manifest.Screenshots) != 1 || row.Manifest.Screenshots[0] != "preview.png" {
			t.Fatal("release preview metadata missing")
		}
		mime, data, ok := strings.Cut(row.Screenshots[0], ",")
		cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
		if !ok || !strings.HasPrefix(mime, "data:image/") || err != nil || cfg.Width > 1280 || cfg.Width != 2*cfg.Height {
			t.Fatal(mime, cfg, err)
		}
	})
	t.Run("user gets a diagnostic for a broken screenshot before publishing", func(t *testing.T) {
		// Given a plugin referencing a corrupt file.
		d := t.TempDir()
		command(t, d, 0, "new", "demo")
		write(t, filepath.Join(d, "demo/Info.json"), info)
		write(t, filepath.Join(d, "demo/preview.png"), "not an image")
		// When the author checks the package.
		raw := command(t, d, 2, "check", "demo", "--json")
		// Then the diagnostic identifies the asset to fix.
		if !strings.Contains(string(raw), "preview.png") {
			t.Fatal(string(raw))
		}
	})
}
