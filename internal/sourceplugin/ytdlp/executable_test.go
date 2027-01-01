package ytdlp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestResolverExecutable(t *testing.T) {
	t.Run("user downloads and verifies the resolver and can select another executable", func(t *testing.T) {
		// Given a downloadable executable and an empty app data directory.
		binary := []byte("#!/bin/sh\nprintf '2026.12.12\\n'\n")
		if runtime.GOOS == "windows" {
			dir := t.TempDir()
			source, executable := filepath.Join(dir, "main.go"), filepath.Join(dir, "yt-dlp.exe")
			if err := os.WriteFile(source, []byte("package main; import \"fmt\"; func main(){fmt.Println(\"2026.12.12\")}"), 0600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command("go", "build", "-o", executable, source).CombinedOutput(); err != nil {
				t.Fatalf("build test executable: %v: %s", err, output)
			}
			var err error
			binary, err = os.ReadFile(executable)
			if err != nil {
				t.Fatal(err)
			}
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/partial" {
				w.Header().Set("Content-Length", strconv.Itoa(len(binary)+100))
			}
			_, _ = io.Copy(w, bytes.NewReader(binary))
		}))
		defer server.Close()
		t.Setenv("PATH", t.TempDir())
		m := Manager{DataDir: t.TempDir(), DownloadURL: server.URL, DownloadSHA256: fmt.Sprintf("%x", sha256.Sum256(binary)), Client: server.Client()}
		if status := m.Status(); status.Installed {
			t.Fatalf("unexpected install: %+v", status)
		}
		// When the user requests installation.
		var received int64
		path, err := m.DownloadLatest(context.Background(), "", func(done, total int64) { received = done })
		// Then the installed path resolves, user paths take precedence and the plugin can take over.
		if err != nil || path == "" || received != int64(len(binary)) {
			t.Fatalf("install: %s, %v, %d bytes", path, err, received)
		}
		if status := m.Status(); !status.Installed || status.Path != path {
			t.Fatalf("status = %+v", status)
		}
		if runtime.GOOS != "windows" && m.Status().Version != "2026.12.12" {
			t.Fatal("version was not read from the installed executable")
		}
		m.DownloadURL = server.URL + "/partial"
		if _, err := m.DownloadLatest(context.Background(), "", nil); err == nil {
			t.Fatal("incomplete download replaced binary")
		}
		m.DownloadURL = server.URL
		m.DownloadSHA256 = strings.Repeat("0", 64)
		if _, err := m.DownloadLatest(context.Background(), "", nil); err == nil || !strings.Contains(err.Error(), "SHA-256") {
			t.Fatalf("checksum mismatch: %v", err)
		}
		if kept, err := os.ReadFile(path); err != nil || !bytes.Equal(kept, binary) {
			t.Fatalf("previous install: %v", err)
		}
		customDir, systemDir := t.TempDir(), t.TempDir()
		custom := filepath.Join(customDir, ytdlpName(runtime.GOOS))
		system := filepath.Join(systemDir, ytdlpName(runtime.GOOS))
		for _, destination := range []string{custom, system} {
			if err := os.WriteFile(destination, binary, 0755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", systemDir)
		if got := m.Resolve(); got != path {
			t.Fatalf("managed install lost to PATH: %q", got)
		}
		m.SearchPath = customDir
		if status := m.Status(); status.Path != custom {
			t.Fatalf("%s: search path did not win: %+v", runtime.GOOS, status)
		}
		m.SearchPath = ""
		m.DataDir = t.TempDir()
		if got := m.Resolve(); got != system {
			t.Fatalf("PATH resolution = %q", got)
		}
		m.ManagedByPlugin = true
		if status := m.Status(); !status.ManagedByPlugin {
			t.Fatalf("plugin status = %+v", status)
		}
		if _, err := m.DownloadLatest(context.Background(), "", nil); !errors.Is(err, ErrYTDLPManagedByPlugin) {
			t.Fatalf("plugin-managed install: %v", err)
		}
	})
}
