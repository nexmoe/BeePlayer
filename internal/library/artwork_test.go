package library

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type artworkRoundTripFunc func(*http.Request) (*http.Response, error)

func (f artworkRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestArtworkCacheAllowsOnlyTrustedBilibiliRedirects(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: artworkRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(bytes.NewReader(picture.Bytes())), Request: r}
		switch r.URL.Host {
		case "i0.hdslb.com", "i2.hdslb.com":
			if r.Referer() != bilibiliReferer || r.UserAgent() != bilibiliUserAgent {
				t.Errorf("CDN request headers: %v", r.Header)
			}
			if r.URL.Host == "i0.hdslb.com" {
				redirect := "https://i2.hdslb.com/cover.png"
				if r.URL.Path == "/untrusted" {
					redirect = "https://i2.hdslb.com.example.org/cover.png"
				}
				resp.StatusCode = http.StatusFound
				resp.Header.Set("Location", redirect)
				resp.Body = io.NopCloser(strings.NewReader(""))
			}
		case "i.ytimg.com":
			if r.Referer() != "" {
				t.Errorf("unexpected YouTube image referer: %q", r.Referer())
			}
		default:
			t.Errorf("requested an unexpected host: %s", r.URL.Host)
		}
		return resp, nil
	})}
	cache, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), Client: client})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"https://i0.hdslb.com/cover.png", "https://i.ytimg.com/cover.png"} {
		if img, err := cache.Get(t.Context(), ref, ArtworkPreview); err != nil || !bytes.Equal(img, picture.Bytes()) {
			t.Fatalf("could not load %s: %v", ref, err)
		}
	}
	if _, err := cache.Get(t.Context(), "https://i0.hdslb.com/untrusted", ArtworkOriginal); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unexpected cross-domain redirect result: %v", err)
	}
}

func TestArtworkCacheFetchDedupPreviewAndLRU(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 500))
	for x := range 800 {
		for y := range 500 {
			img.SetRGBA(x, y, color.RGBA{R: byte(x * y), G: byte(x + y), B: byte(y), A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	fixture := encoded.Bytes()
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write(fixture)
	}))
	defer upstream.Close()
	sourceRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceRoot, "poster.png"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := vfs.NewLocal("art", sourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	sources := &vfs.Registry{}
	if err := sources.Register(p); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cache, err := OpenArtworkCache(ArtworkOptions{Directory: dir, Sources: sources, QuotaBytes: int64(len(fixture) * 2)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	var workers sync.WaitGroup
	for range 10 {
		workers.Go(func() {
			if data, err := cache.Get(ctx, upstream.URL+"/one", ArtworkOriginal); err != nil || !bytes.Equal(data, fixture) {
				t.Errorf("concurrent fetch got %d bytes, %v", len(data), err)
			}
		})
	}
	workers.Wait()
	if count := requests.Load(); count != 1 {
		t.Fatalf("deduplicated fetch made %d requests", count)
	}
	preview, err := cache.Get(ctx, upstream.URL+"/one", ArtworkPreview)
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(preview))
	if err != nil || config.Width != 480 || config.Height != 300 {
		t.Fatalf("preview dimensions %+v %v", config, err)
	}
	originals, err := os.ReadDir(filepath.Join(dir, string(ArtworkOriginal)))
	if err != nil || len(originals) != 1 {
		t.Fatalf("cached originals %+v %v", originals, err)
	}
	expired := time.Unix(1, 0)
	// Ensure this object is the eviction victim even on coarse filesystems.
	if err := os.Chtimes(filepath.Join(dir, string(ArtworkOriginal), originals[0].Name()), expired, expired); err != nil {
		t.Fatal(err)
	}
	local, err := cache.Get(ctx, artworkReference(p.ID(), "poster.png"), ArtworkOriginal)
	if err != nil || !bytes.Equal(local, fixture) {
		t.Fatalf("VFS artwork bytes %d, %v", len(local), err)
	}
	if _, err := os.Stat(filepath.Join(dir, string(ArtworkOriginal), originals[0].Name())); !os.IsNotExist(err) {
		t.Fatalf("oldest original stayed over quota: %v", err)
	}
	if _, err := cache.Get(ctx, upstream.URL+"/one", ArtworkPreview); err != nil || requests.Load() != 1 {
		t.Fatalf("preview should survive original eviction, requests: %d, %v", requests.Load(), err)
	}
}
