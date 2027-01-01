package library

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Surface: HTTP artwork, disk quota and offline restart.
func TestArtworkOfflineCards(t *testing.T) {
	t.Run("user keeps two small portraits offline when there is space for both", func(t *testing.T) {
		// Given two different portraits that already fit a card without resizing.
		root := t.TempDir()
		files := map[string][]byte{}
		var size int64
		for i, name := range []string{"lead.png", "guest.png"} {
			img := image.NewRGBA(image.Rect(0, 0, 64, 96))
			img.SetRGBA(10, 10, color.RGBA{R: byte(i * 100), A: 255})
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, name), b.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			files[name] = b.Bytes()
			size += int64(b.Len())
		}
		server := httptest.NewServer(http.FileServer(http.Dir(root)))
		defer server.Close()
		opts := ArtworkOptions{Directory: t.TempDir(), QuotaBytes: size, Client: server.Client()}
		cache, err := OpenArtworkCache(opts)
		if err != nil {
			t.Fatal(err)
		}
		for name := range files {
			if _, err := cache.Get(t.Context(), server.URL+"/"+name, ArtworkCard); err != nil {
				t.Fatal(err)
			}
		}
		// When the server goes offline and the user restarts the application.
		server.Close()
		reopened, err := OpenArtworkCache(opts)
		if err != nil {
			t.Fatal(err)
		}
		// Then the cache can display both portraits without exceeding its disk budget.
		for name, want := range files {
			got, ok := reopened.Cached(server.URL+"/"+name, ArtworkCard)
			if !ok || !bytes.Equal(got, want) {
				t.Errorf("lost saved portrait %s", name)
			}
		}
		if used, err := reopened.SizeBytes(); err != nil || used > size {
			t.Fatalf("disk usage %d, budget %d, err %v", used, size, err)
		}
	})
}
