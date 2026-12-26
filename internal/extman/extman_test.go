package extman

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func bundle(t *testing.T, name, data string, mode fs.FileMode) []byte {
	t.Helper()
	var bytes bytes.Buffer
	z := zip.NewWriter(&bytes)
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetMode(mode)
	f, err := z.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(f, data); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.Bytes()
}

func bundleDescriptor(data []byte, version string) Descriptor {
	return Descriptor{ID: YTDLP, Version: version, ABI: 1, Platform: "any", Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), MinApp: "0.2.0"}
}

func TestCatalogSelectionAndEmbeddedFallback(t *testing.T) {
	input := bundle(t, "yt-dlp", "package bytes", 0700)
	any := bundleDescriptor(input, "v1.2.0")
	native := any
	native.Platform = "darwin-arm64"
	newABI := native
	newABI.Version, newABI.ABI = "2.2.0", 2
	newApp := native
	newApp.Version, newApp.MinApp = "3.1.0", "0.3.0"
	beta := native
	beta.Version = "1.2.0-beta.2"
	wire := Catalog{[]Descriptor{newABI, newApp, beta, any, native}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(wire) }))
	defer server.Close()
	c, err := FetchCatalog(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := c.Select(YTDLP, "darwin-arm64", "0.2.0", 1)
	if err != nil || d.Platform != "darwin-arm64" || d.Version != "v1.2.0" {
		t.Fatalf("selection %+v %v", d, err)
	}
	d, err = c.Select(YTDLP, "windows-amd64", "0.2.0", 1)
	if err != nil || d.Platform != "any" {
		t.Fatalf("fallback platform %+v %v", d, err)
	}
	if _, err = c.Select(YTDLP, "darwin-arm64", "0.1.0", 1); !errors.Is(err, ErrNoCompatibleRelease) {
		t.Fatal(err)
	}
	d, err = c.Select(YTDLP, "darwin-arm64", "0.2.0", 2)
	if err != nil || d.Version != "2.2.0" {
		t.Fatalf("different ABI selection %+v %v", d, err)
	}
	server.Close()
	c, err = FetchCatalog(t.Context(), server.URL, nil)
	if err == nil || len(c.Extensions) != 2 {
		t.Fatalf("offline catalog %v %v", c, err)
	}
	for i, id := range []string{YTDLP, HDRScopes} {
		if c.Extensions[i].ID != id {
			t.Fatalf("missing embedded descriptor %s", id)
		}
	}
}

func TestExtensionHTTPRangeResumeAndMirrorFallback(t *testing.T) {
	data := bundle(t, "yt-dlp", "first-party binary", 0700)
	cut := len(data) / 2
	var calls atomic.Int32
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Range") != "" {
			t.Errorf("first request had Range %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data[:cut])
	}))
	defer main.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Range"); got != fmt.Sprintf("bytes=%d-", cut) {
			t.Errorf("resume range %q", got)
		}
		http.ServeContent(w, r, "ext.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer mirror.Close()
	opts := Options{Directory: t.TempDir()}
	d := bundleDescriptor(data, "1.0.0")
	d.URL = main.URL
	m, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Install(t.Context(), d, nil); err == nil {
		t.Fatal("truncated download succeeded")
	}
	m, err = NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	d.URL = "http://127.0.0.1:0/unavailable"
	d.Mirrors = []string{mirror.URL}
	var progress []int64
	got, err := m.Install(t.Context(), d, func(done, total int64) {
		if total != int64(len(data)) {
			t.Error(total)
		}
		progress = append(progress, done)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(progress) == 0 || progress[0] != int64(cut) || progress[len(progress)-1] != int64(len(data)) || calls.Load() != 1 {
		t.Fatalf("progress %v, primary calls %d", progress, calls.Load())
	}
	written, err := os.ReadFile(filepath.Join(got.Directory, "yt-dlp"))
	if err != nil || string(written) != "first-party binary" || got.Deferred {
		t.Fatalf("installed %q %+v %v", written, got, err)
	}
}

func TestOfflineImportChecksumExtractionAndPlaybackDeferredReplacement(t *testing.T) {
	ctx := t.Context()
	opts := Options{Directory: t.TempDir()}
	m, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	writeBundle := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	v1 := bundle(t, "bin/yt-dlp", "version one", 0700)
	d1 := bundleDescriptor(v1, "1.0.0")
	p1 := writeBundle("extension.zip", v1)
	installed, err := m.InstallFromFile(ctx, d1, p1)
	if err != nil {
		t.Fatal(err)
	}
	damaged := d1
	damaged.SHA256 = strings.Repeat("0", 64)
	if _, err = m.InstallFromFile(ctx, damaged, p1); !errors.Is(err, ErrChecksum) {
		t.Fatalf("invalid digest: %v", err)
	}
	for _, content := range [][]byte{
		bundle(t, "../escape", "bad", 0700),
		bundle(t, "bin/yt-dlp", "../escape", fs.ModeSymlink|0777),
	} {
		if _, err = m.InstallFromFile(ctx, bundleDescriptor(content, "1.1.0"), writeBundle("invalid.zip", content)); err == nil {
			t.Fatal("unsafe archive installed")
		}
	}
	if err = m.SetPlaybackActive(true); err != nil {
		t.Fatal(err)
	}
	v2 := bundle(t, "bin/yt-dlp", "version two", 0700)
	d2 := bundleDescriptor(v2, "2.0.0")
	next, err := m.InstallFromFile(ctx, d2, writeBundle("upgrade.zip", v2))
	if err != nil || !next.Deferred {
		t.Fatalf("expected deferred replacement: %+v %v", next, err)
	}
	if active, err := m.Installed(YTDLP); err != nil || active.Descriptor.Version != d1.Version {
		t.Fatalf("old version %+v %v", active, err)
	}
	if err = m.SetPlaybackActive(false); err != nil {
		t.Fatal(err)
	}
	if active, err := m.Installed(YTDLP); err != nil || active.Descriptor.Version != d2.Version {
		t.Fatalf("new version %+v %v", active, err)
	}
	old, err := os.ReadFile(filepath.Join(installed.Directory, "bin", "yt-dlp"))
	if err != nil || string(old) != "version one" {
		t.Fatalf("previous process executable %q %v", old, err)
	}
}

func TestExtensionProcessFixture(t *testing.T) {
	if os.Getenv("BEEPLAYER_EXTMAN_TEST_HELPER") != "1" {
		return
	}
	listener, err := net.Listen("tcp4", os.Getenv("BEEPLAYER_LISTEN"))
	if err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})
	_ = http.Serve(listener, handler)
}

func TestProcessRunnerPinsAndReapsProcess(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewProcessRunner(ProcessOptions{
		Executable:     binary,
		Args:           []string{"-test.run=^TestExtensionProcessFixture$"},
		Environment:    []string{"BEEPLAYER_EXTMAN_TEST_HELPER=1"},
		Loopback:       true,
		IdleTimeout:    60 * time.Millisecond,
		StartupTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()

	lease1, err := runner.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if host, _, _ := net.SplitHostPort(lease1.Address); host != "127.0.0.1" {
		t.Fatal(lease1.Address)
	}
	lease2, err := runner.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if lease2.Address != lease1.Address {
		t.Fatalf("expected shared process address, got %q vs %q", lease2.Address, lease1.Address)
	}
	resp, err := http.Get("http://" + lease1.Address + "/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("health response = %q", body)
	}
	lease1.Close()
	select {
	case <-lease1.proc.done:
		t.Fatal("process reaped while second lease was held")
	case <-time.After(100 * time.Millisecond):
	}
	if err = lease2.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lease1.proc.done:
	case <-time.After(3 * time.Second):
		t.Fatal("process did not sleep after idle timeout")
	}
	restarted, err := runner.Acquire(t.Context())
	if err != nil {
		t.Fatalf("on-demand restart failed: %v", err)
	}
	defer restarted.Close()
	resp, err = http.Get("http://" + restarted.Address + "/health")
	if err != nil {
		t.Fatalf("restarted process health check failed: %v", err)
	}
	resp.Body.Close()
}
