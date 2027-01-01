package vfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func stabilityPayload(n int) []byte {
	data := make([]byte, n)
	rand.New(rand.NewSource(541)).Read(data)
	return data
}

func TestStabilityRemoteRetries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		drops    int
		mutation string
	}{
		{"one disconnect", 1, ""}, {"two disconnects", 2, ""}, {"ETag replacement", 1, "etag"}, {"size change", 1, "size"}, {"retry exhaustion", 3, ""},
	} {
		t.Run("user streams through "+tc.name, func(t *testing.T) {
			// Given a real WebDAV adapter and an origin that cuts its response
			// before the advertised Content-Length, at a different byte each time.
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			data := stabilityPayload(65537)
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "PROPFIND" {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				size := len(data)
				tag := "\"original\""
				if attempts.Load() > 0 {
					switch tc.mutation {
					case "etag":
						tag = "\"replacement\""
					case "size":
						size++
					}
				}
				w.Header().Set("ETag", tag)
				if r.Method == "HEAD" {
					w.Header().Set("Content-Length", strconv.Itoa(size))
					return
				}
				n := int(attempts.Add(1))
				var start, end int
				if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || start < 0 || start > end || end >= len(data) || r.Header.Get("If-Match") != "\"original\"" {
					t.Errorf("unexpected conditional range: %v", r.Header)
					http.Error(w, "invalid range", 416)
					return
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
				w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
				w.WriteHeader(http.StatusPartialContent)
				if n <= tc.drops {
					end = min(end, start+128*n)
				}
				_, _ = w.Write(data[start : end+1])
			}))
			defer server.Close()
			remote, err := NewWebDAV(WebDAVConfig{ID: "flaky", URL: server.URL, Client: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			defer remote.Close()
			entry, err := remote.Stat(ctx, "clip.ts")
			if err != nil {
				t.Fatal(err)
			}
			// When the player reads a block through its normal cache and retry path.
			source := &blockSource{ctx: ctx, provider: remote, path: "clip.ts", entry: entry, token: "session", blockSize: blockSize(remote.Kind()), cache: newBlockCache(2 << 20)}
			reader := blockReader{wait: ctx, source: source}
			got := make([]byte, len(data))
			n, err := reader.ReadAt(got, 0)
			// Then only a complete revision may be returned or cached.
			if tc.mutation != "" || tc.drops == 3 {
				if err == nil || n != 0 || ctx.Err() != nil || !bytes.Equal(got, make([]byte, len(got))) {
					t.Fatalf("partial block escaped: n=%d err=%v context=%v", n, err, ctx.Err())
				}
				if tc.mutation != "" && (!strings.Contains(err.Error(), "changed") || attempts.Load() != 1) {
					t.Errorf("failed to stop on replacement: %v, reads=%d", err, attempts.Load())
				}
				if tc.drops == 3 && (attempts.Load() != 3 || !errors.Is(err, io.ErrUnexpectedEOF)) {
					t.Errorf("unexpected retry limit: %v, reads=%d", err, attempts.Load())
				}
				source.cache.mu.Lock()
				defer source.cache.mu.Unlock()
				if source.cache.used != 0 || len(source.cache.blocks) != 0 {
					t.Error("failed block cached")
				}
				return
			}
			if err != nil || n != len(data) || !bytes.Equal(data, got) || int(attempts.Load()) != tc.drops+1 {
				t.Fatalf("reassembled bytes=%d attempts=%d err=%v", n, attempts.Load(), err)
			}
		})
	}
}

func stabilityGateway(t *testing.T) (*Gateway, *Local, []byte, *http.Client) {
	t.Helper()
	data := stabilityPayload(2*int(blockSize(SourceLocal)) + 137)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "clip.ts"), data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := NewLocal("qa", root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	g, err := NewGateway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 20 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	return g, p, data, client
}

func TestStabilityGatewayRanges(t *testing.T) {
	// Given an ephemeral gateway and a known local object spanning three blocks.
	g, p, data, client := stabilityGateway(t)
	s, err := g.Open(t.Context(), p, "clip.ts")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	live, err := g.register(p, "clip.ts", Entry{Name: "live.ts", Size: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	n := len(data)
	type request struct {
		name, method, url, host, spec string
		status                        int
		want                          []byte
		contentRange                  string
	}
	partial := func(name string, from, to int) request {
		return request{name, "GET", s.URL, "", fmt.Sprintf("bytes=%d-%d", from, to), 206, data[from : to+1], fmt.Sprintf("bytes %d-%d/%d", from, to, n)}
	}
	suffix := partial("open ended", n-1234, n-1)
	suffix.spec = fmt.Sprintf("bytes=%d-", n-1234)
	wrong := strings.Repeat("X", 22)
	if s.token == wrong {
		wrong = strings.Repeat("Y", 22)
	}
	check := func(t *testing.T, tc request) {
		t.Helper()
		// When an HTTP client requests a range, probes length or supplies a bad route.
		req, err := http.NewRequestWithContext(t.Context(), tc.method, tc.url, nil)
		if err != nil {
			t.Error(err)
			return
		}
		if tc.host != "" {
			req.Host = tc.host
		}
		if tc.spec != "" {
			req.Header.Set("Range", tc.spec)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		// Then status, body and range headers agree exactly.
		if err != nil || resp.StatusCode != tc.status || resp.Header.Get("Content-Range") != tc.contentRange || tc.status < 400 && !bytes.Equal(tc.want, body) {
			t.Errorf("%s: status=%d range=%q length=%d want=%d err=%v", tc.name, resp.StatusCode, resp.Header.Get("Content-Range"), len(body), len(tc.want), err)
		}
		if tc.method == "HEAD" && (resp.ContentLength != int64(n) || resp.Header.Get("Accept-Ranges") != "bytes") {
			t.Errorf("HEAD headers %v", resp.Header)
		}
		if tc.status == 206 && resp.ContentLength != int64(len(tc.want)) {
			t.Errorf("range Content-Length %d", resp.ContentLength)
		}
	}
	for _, tc := range []request{
		partial("first byte", 0, 0), partial("last byte", n-1, n-1), suffix,
		{"outside file", "GET", s.URL, "", "bytes=99999999-", 416, nil, fmt.Sprintf("bytes */%d", n)},
		{"probe", "HEAD", s.URL, "", "", 200, nil, ""},
		{"foreign host", "GET", s.URL, "attacker.invalid", "", 404, nil, ""},
		{"traversal", "GET", s.URL + "/%2e%2e/clip.ts", "", "", 404, nil, ""},
		{"unknown token", "GET", strings.Replace(s.URL, s.token, wrong, 1), "", "", 404, nil, ""},
		{"live", "GET", live.URL, "", "", 200, data, ""},
		{"live from start", "GET", live.URL, "", "bytes=0-", 200, data, ""},
		{"live seek", "GET", live.URL, "", "bytes=2-", 416, nil, ""},
	} {
		t.Run("user requests "+tc.name, func(t *testing.T) { check(t, tc) })
	}
	t.Run("user streams overlapping ranges from several clients", func(t *testing.T) {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range 24 {
			wg.Go(func() { <-start; from := i * 10031; check(t, partial(fmt.Sprint(i), from, from+270000)) })
		}
		close(start)
		wg.Wait()
	})
	t.Run("user retries a revoked URL", func(t *testing.T) {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		check(t, request{"closed", "GET", s.URL, "", "", 404, nil, ""})
	})
}

// Delay only the second block. Real HTTP clients can read the first block
// before cancellation while the outstanding provider call owns a session lease.
type stabilityPausedSource struct {
	*Local
	waiting, stopped chan struct{}
}

func (p *stabilityPausedSource) OpenRange(ctx context.Context, path string, offset, length int64) (ReadSeekCloser, int64, error) {
	if offset == blockSize(p.Kind()) {
		close(p.waiting)
		<-ctx.Done()
		close(p.stopped)
		return nil, 0, ctx.Err()
	}
	return p.Local.OpenRange(ctx, path, offset, length)
}

func TestStabilityCancelClients(t *testing.T) {
	t.Run("user closes a stream while 50 clients are reading", func(t *testing.T) {
		// Given clients sharing a good first block and a stalled second block.
		baseline := runtime.NumGoroutine()
		g, p, data, client := stabilityGateway(t)
		paused := &stabilityPausedSource{p, make(chan struct{}), make(chan struct{})}
		s, err := g.Open(t.Context(), paused, "clip.ts")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		deadline, stop := context.WithTimeout(t.Context(), 15*time.Second)
		defer stop()
		ctx, cancel := context.WithCancel(deadline)
		defer cancel()
		const clients = 50
		var requests sync.WaitGroup
		started, done := make(chan error, clients), make(chan error, clients)
		for range clients {
			requests.Go(func() {
				req, err := http.NewRequestWithContext(ctx, "GET", s.URL, nil)
				if err != nil {
					started <- err
					return
				}
				resp, err := client.Do(req)
				if err != nil {
					started <- err
					return
				}
				defer resp.Body.Close()
				prefix := make([]byte, 1024)
				if _, err := io.ReadFull(resp.Body, prefix); err != nil || resp.StatusCode != 200 || !bytes.Equal(prefix, data[:len(prefix)]) {
					started <- fmt.Errorf("bad first block: status %d, %v", resp.StatusCode, err)
					return
				}
				started <- nil
				_, err = io.Copy(io.Discard, resp.Body)
				done <- err
			})
		}
		for range clients {
			select {
			case err := <-started:
				if err != nil {
					t.Fatal(err)
				}
			case <-deadline.Done():
				t.Fatal("clients failed to start")
			}
		}
		select {
		case <-paused.waiting:
		case <-deadline.Done():
			t.Fatal("no in-flight load")
		}
		g.cache.mu.Lock()
		used := g.cache.used
		g.cache.mu.Unlock()
		if used == 0 {
			t.Fatal("first block never cached")
		}
		// When every client disconnects and the owner closes the session and gateway.
		cancel()
		for range clients {
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("client cancellation: %v", err)
				}
			case <-deadline.Done():
				t.Fatal("clients stalled")
			}
		}
		requests.Wait()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-paused.stopped:
		case <-deadline.Done():
			t.Fatal("provider retained the session")
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		client.CloseIdleConnections()
		// Then no cached blocks, in-flight work or persistent HTTP workers remain.
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			g.cache.mu.Lock()
			clean := g.cache.used == 0 && g.cache.lru.Len() == 0 && len(g.cache.blocks) == 0 && len(g.cache.streamKeys) == 0 && len(g.cache.loads) == 0 && len(g.cache.prefetch) == 0
			g.cache.mu.Unlock()
			if clean && runtime.NumGoroutine() <= baseline+2 {
				return
			}
			select {
			case <-ticker.C:
			case <-deadline.Done():
				t.Fatalf("cache clean=%v goroutines before=%d after=%d", clean, baseline, runtime.NumGoroutine())
			}
		}
	})
}
