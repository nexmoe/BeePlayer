package vfs

import (
	"bytes"
	"io"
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

func TestSequentialReadAhead(t *testing.T) {
	t.Run("user keeps playing buffered blocks during an outage and seeks to a fresh range", func(t *testing.T) {
		// Given a real seekable source with distinct blocks.
		dir := t.TempDir()
		const name = "stream.mp4"
		const size = 1024
		data := make([]byte, 20*size)
		for i := range data {
			data[i] = byte(i / size)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		p, err := NewLocal("stream", dir)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		entry, err := p.Stat(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		cache := newBlockCache(32 * size)
		s := &blockSource{ctx: t.Context(), token: "video", provider: p, path: name, entry: entry, cache: cache, blockSize: size}
		r := blockReader{wait: t.Context(), source: s}
		// Synchronize with outstanding file reads before disconnecting the disk.
		drain := func() {
			cache.mu.Lock()
			var pending []*blockLoad
			for _, load := range cache.loads {
				pending = append(pending, load)
			}
			cache.mu.Unlock()
			for _, load := range pending {
				<-load.done
			}
		}
		read := func(block int) {
			t.Helper()
			var buf [1]byte
			if _, err := r.ReadAt(buf[:], int64(block*size)); err != nil || int(buf[0]) != block {
				t.Fatalf("block %d: %d err=%v", block, buf[0], err)
			}
			drain()
		}
		// When playback reaches the fourth block, then jumps to block 12.
		for i := 0; i < 4; i++ {
			read(i)
		}
		read(12)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		// Then four sequential blocks and one post-seek block survived, with no extra post-seek reads.
		read(7)
		read(13)
		if _, err := r.ReadAt(make([]byte, 1), 14*size); err == nil {
			t.Fatal("read beyond reset window while offline")
		}
	})
}

func TestGatewayUnknownLength(t *testing.T) {
	t.Run("user streams an unknown length file larger than a copy buffer", func(t *testing.T) {
		// Given media whose provider cannot advertise a length.
		dir := t.TempDir()
		data := bytes.Repeat([]byte("abcdef"), 100000)
		if err := os.WriteFile(filepath.Join(dir, "unknown.mp4"), data, 0600); err != nil {
			t.Fatal(err)
		}
		p, err := NewLocal("file", dir)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		g, err := NewGateway()
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		s, err := g.register(p, "unknown.mp4", Entry{Name: "unknown.mp4", Size: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// When streaming from the start via the loopback URL.
		resp, err := http.Get(s.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, err := io.ReadAll(resp.Body)
		// Then the stream is complete and unchanged.
		if err != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(got, data) {
			t.Fatalf("status=%d bytes=%d err=%v", resp.StatusCode, len(got), err)
		}
	})
}
