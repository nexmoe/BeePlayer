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
	"slices"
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

func TestArtworkPrefersLargeDoubanArtwork(t *testing.T) {
	var thumb, large bytes.Buffer
	for dst, width := range map[*bytes.Buffer]int{&thumb: 100, &large: 600} {
		if err := png.Encode(dst, image.NewRGBA(image.Rect(0, 0, width, width*3/2))); err != nil {
			t.Fatal(err)
		}
	}
	const base = "https://img1.doubanio.com/view/photo/"
	const signed = "https://qnmob3-sign.doubanio.com/view/photo/large/public/p2937214976.jpg?sa_cv=signature&imageView2/0/q/80/w/9999/h/120/format/jpg"
	const upgradedSigned = "https://img9.doubanio.com/view/photo/l/public/p2937214976.jpg"
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkCard} {
		for _, tc := range []struct {
			name, ref, upgraded string
			cachedThumbnail     bool
			notFound            bool
			transportError      bool
		}{
			{name: "small poster already cached", ref: base + "s_ratio_poster/public/p1.jpg", upgraded: base + "l/public/p1.jpg", cachedThumbnail: true},
			{name: "medium poster", ref: base + "m_ratio_poster/public/p2.jpg", upgraded: base + "l/public/p2.jpg"},
			{name: "small still", ref: base + "s/public/p3.jpg", upgraded: base + "l/public/p3.jpg"},
			{name: "medium still", ref: base + "m/public/p4.jpg", upgraded: base + "l/public/p4.jpg"},
			{name: "signed thumbnail", ref: signed, upgraded: upgradedSigned},
			{name: "medium still fallback", ref: base + "m/public/p4.jpg", upgraded: base + "l/public/p4.jpg", notFound: true},
			{name: "signed thumbnail fallback", ref: signed, upgraded: upgradedSigned, transportError: true},
		} {
			t.Run(string(level)+"/"+tc.name, func(t *testing.T) {
				var requests []string
				client := &http.Client{Transport: artworkRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.Referer() != doubanArtworkReferer {
						t.Errorf("missing Douban artwork referer")
					}
					requestURL := r.URL.String()
					requests = append(requests, requestURL)
					data := thumb.Bytes()
					if requestURL == tc.upgraded {
						if tc.notFound {
							return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
						}
						if tc.transportError {
							return nil, errors.New("CDN unavailable")
						}
						data = large.Bytes()
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
				})}
				cache, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), Client: client})
				if err != nil {
					t.Fatal(err)
				}
				var wantRequests []string
				if tc.cachedThumbnail {
					// Preview requests use and cache the thumbnail under its original URL.
					data, err := cache.Get(t.Context(), tc.ref, ArtworkPreview)
					if err != nil || !bytes.Equal(data, thumb.Bytes()) {
						t.Fatalf("unexpected preview: %v", err)
					}
					wantRequests = append(wantRequests, tc.ref)
				}
				wantRequests = append(wantRequests, tc.upgraded)
				want := large.Bytes()
				if tc.notFound || tc.transportError {
					wantRequests = append(wantRequests, tc.ref)
					want = thumb.Bytes()
				}
				if data, err := cache.Get(t.Context(), tc.ref, level); err != nil || !bytes.Equal(data, want) {
					t.Fatalf("unexpected artwork: %v", err)
				}
				if !tc.notFound && !tc.transportError {
					if data, err := cache.Get(t.Context(), tc.ref, level); err != nil || !bytes.Equal(data, want) {
						t.Fatalf("unexpected cached artwork: %v", err)
					}
					if data, err := cache.Get(t.Context(), tc.upgraded, ArtworkOriginal); err != nil || !bytes.Equal(data, want) {
						t.Fatalf("unexpected cached original: %v", err)
					}
				}
				if !slices.Equal(requests, wantRequests) {
					t.Errorf("artwork requests = %q, want %q", requests, wantRequests)
				}
			})
		}
	}
}

func TestDoubanArtworkRetriesForbiddenWithCompatibleUserAgent(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	var agents []string
	client := &http.Client{Transport: artworkRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		agent := r.UserAgent()
		agents = append(agents, agent)
		if r.Referer() != "https://movie.douban.com/" {
			t.Errorf("missing Douban artwork referer")
		}
		switch {
		case r.URL.Host == "img3.doubanio.com" && agent == "":
			return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
		case r.URL.Host == "img9.doubanio.com" && agent != "":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("<html>"))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(picture.Bytes()))}, nil
	})}
	cache, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), Client: client})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"img3.doubanio.com", "img9.doubanio.com"} {
		poster := "https://" + host + "/view/photo/m_ratio_poster/public/p1.jpg"
		if data, err := cache.Get(t.Context(), poster, ArtworkCard); err != nil || !bytes.Equal(data, picture.Bytes()) {
			t.Errorf("failed to load poster from %s: %v", host, err)
		}
	}
	if len(agents) != 3 || agents[0] != "" || !strings.HasPrefix(agents[1], "Mozilla/") || agents[2] != "" {
		t.Errorf("unexpected request User-Agents: %q", agents)
	}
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
	// Fit one original and one preview. Depending on the platform encoder,
	// a JPEG preview can be larger than this highly compressible PNG.
	sample, err := resizeArtworkTo(fixture, 480, 84)
	if err != nil {
		t.Fatal(err)
	}
	quota := int64(len(fixture) + len(sample))
	cache, err := OpenArtworkCache(ArtworkOptions{Directory: dir, Sources: sources, QuotaBytes: quota})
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

func TestArtworkMemoryPressure(t *testing.T) {
	t.Run("user keeps offline cover art after a memory warning", func(t *testing.T) {
		// Given a poster fetched from an HTTP server that subsequently goes offline.
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(picture.Bytes()) }))
		defer server.Close()
		cache, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), Client: server.Client()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = cache.Get(t.Context(), server.URL, ArtworkOriginal); err != nil {
			t.Fatal(err)
		}
		server.Close()
		// When memory is purged, then offline posters are still available from disk.
		cache.ClearMemoryCache()
		if cache.memoryBytes != 0 || len(cache.memByRef) != 0 {
			t.Fatal("retained poster bytes")
		}
		if data, e := cache.Get(t.Context(), server.URL, ArtworkOriginal); e != nil || !bytes.Equal(data, picture.Bytes()) {
			t.Fatalf("offline cover: %v", e)
		}
	})
}
