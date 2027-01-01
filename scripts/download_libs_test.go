package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Surface: download_libs CLI, MSYS2 repository and cached Windows playback files.
func TestWindowsMediaDownload(t *testing.T) {
	t.Run("user downloads both DLL names and can detect an incomplete Windows media cache", func(t *testing.T) {
		// Given an MSYS2 package where libmpv indirectly imports zlib1.dll.
		// Replace one import slot in Go's PE fixture without changing its size.
		pe, err := os.ReadFile(filepath.Join(runtime.GOROOT(), "src/debug/pe/testdata/gcc-amd64-mingw-exec"))
		if err != nil {
			t.Fatal(err)
		}
		files := []msysEntry{
			{name: "clang64/bin/libmpv-2.dll", data: bytes.ReplaceAll(pe, []byte("msvcrt.dll"), []byte("LIBPNG.dll"))},
			{name: "clang64/bin/libpng.dll", data: bytes.ReplaceAll(pe, []byte("msvcrt.dll"), []byte("zlib1.dll\x00"))},
			{name: "clang64/bin/libz-1.dll", data: pe},
			{name: "clang64/bin/zlib1.dll", link: "clang64/bin/libz-1.dll"},
		}
		for _, name := range []string{"avcodec", "avdevice", "avfilter", "avformat", "avutil", "swscale", "swresample", "libass", "libplacebo"} {
			files = append(files, msysEntry{name: "clang64/bin/" + name + "-1.dll", data: pe})
		}
		repo := t.TempDir()
		pkg := writeMSYSArchive(t, filepath.Join(repo, "mpv.pkg.tar.zst"), files...)
		desc := fmt.Sprintf("%%NAME%%\nmingw-w64-clang-x86_64-mpv\n\n%%FILENAME%%\nmpv.pkg.tar.zst\n\n%%SHA256SUM%%\n%x\n", sha256.Sum256(pkg))
		writeMSYSArchive(t, filepath.Join(repo, "clang64.db"), msysEntry{name: "mpv/desc", data: []byte(desc)})
		server := httptest.NewServer(http.StripPrefix("/clang64/", http.FileServer(http.Dir(repo))))
		defer server.Close()
		out := t.TempDir()
		download := func() ([]byte, error) {
			return exec.CommandContext(t.Context(), "go", "run", "download_libs.go",
				"--os=windows", "--arch=amd64", "--out="+out, "--msys2-mirror="+server.URL).CombinedOutput()
		}

		// When the user downloads the bundle, both names must be usable.
		if log, err := download(); err != nil {
			t.Fatalf("download failed: %v\n%s", err, log)
		}
		for _, name := range []string{"libz-1.dll", "zlib1.dll"} {
			if got, err := os.ReadFile(filepath.Join(out, "windows-amd64", name)); err != nil || !bytes.Equal(got, pe) {
				t.Fatalf("%s did not contain the packaged library: %v", name, err)
			}
		}

		// Then a later run must reject a cache missing the indirect import.
		if err := os.Remove(filepath.Join(out, "windows-amd64", "zlib1.dll")); err != nil {
			t.Fatal(err)
		}
		if log, err := download(); err == nil || !strings.Contains(string(log), "libpng.dll requires missing zlib1.dll") {
			t.Fatalf("missing playback dependency went undiagnosed: %v\n%s", err, log)
		}
	})
}

type msysEntry struct {
	name, link string
	data       []byte
}

func writeMSYSArchive(t *testing.T, filename string, entries ...msysEntry) []byte {
	t.Helper()
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("MSYS2 downloads require zstd")
	}
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Size: int64(len(e.data)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h.Typeflag, h.Linkname = tar.TypeLink, e.link
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "zstd", "-q", "-c")
	cmd.Stdin = &buf
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, data, 0644); err != nil {
		t.Fatal(err)
	}
	return data
}
