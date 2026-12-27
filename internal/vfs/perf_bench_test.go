package vfs

import (
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func benchmarkMedia(b *testing.B) (*Local, Entry) {
	b.Helper()
	dir := b.TempDir()
	const name = "video.mp4"
	if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 8<<20), 0600); err != nil {
		b.Fatal(err)
	}
	p, err := NewLocal("video", dir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { p.Close() })
	e, err := p.Stat(b.Context(), name)
	if err != nil {
		b.Fatal(err)
	}
	return p, e
}

func benchmarkBlockRead(b *testing.B, random bool) {
	p, e := benchmarkMedia(b)
	s := &blockSource{ctx: b.Context(), token: "bench", provider: p, entry: e, path: e.Path, blockSize: blockSize(p.Kind()), cache: newBlockCache(defaultCacheBytes)}
	reader := blockReader{wait: b.Context(), source: s}
	// Warm the cache to isolate the cost of range reads from disk latency.
	buf := make([]byte, 32<<10)
	for offset := int64(0); offset < e.Size; offset += s.blockSize {
		if _, err := reader.ReadAt(buf, offset); err != nil {
			b.Fatal(err)
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	offset := int64(0)
	b.ReportAllocs()
	b.SetBytes(int64(len(buf)))
	for b.Loop() {
		if random {
			offset = rng.Int64N(e.Size - int64(len(buf)) + 1)
		}
		if _, err := reader.ReadAt(buf, offset); err != nil {
			b.Fatal(err)
		}
		offset = (offset + int64(len(buf))) % e.Size
	}
}

func BenchmarkBlockCacheSequentialRead(b *testing.B) { benchmarkBlockRead(b, false) }
func BenchmarkBlockCacheRandomSeek(b *testing.B)     { benchmarkBlockRead(b, true) }

func BenchmarkGatewayServeRange(b *testing.B) {
	p, e := benchmarkMedia(b)
	g, err := NewGateway()
	if err != nil {
		b.Fatal(err)
	}
	defer g.Close()
	s, err := g.Open(b.Context(), p, e.Path)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	r := httptest.NewRequest(http.MethodGet, s.URL, nil)
	r.Header.Set("Range", "bytes=1234-66769")
	w := httptest.NewRecorder()
	w.Body = nil // Discard response bytes without timing an extra copy into a buffer.
	g.ServeHTTP(w, r)
	if w.Code != http.StatusPartialContent || w.Header().Get("Content-Length") != "65536" {
		b.Fatal(w.Code, w.Header())
	}
	b.ReportAllocs()
	for b.Loop() {
		rec := &httptest.ResponseRecorder{HeaderMap: make(http.Header)}
		g.ServeHTTP(rec, r)
		if rec.Code != http.StatusPartialContent {
			b.Fatal(rec.Code)
		}
	}
}
