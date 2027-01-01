//go:build ignore

// Run with go test scripts/build_macos_app.go scripts/build_macos_app_test.go
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sqlite"
)

func TestPackagedSQLite(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires a macOS app bundle")
	}
	if os.Getenv("BEEPLAYER_TEST_PACKAGED_SQLITE") == "1" {
		if !mygo.App.IsPackaged() {
			t.Fatal("test is not running as a packaged app")
		}
		db, err := sqlite.Open(t.Context(), ":memory:", sqlite.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Execute(t.Context(), "CREATE VIRTUAL TABLE search USING fts5(title)"); err != nil {
			t.Fatal(err)
		}
		return
	}

	t.Chdir("..")
	contents := filepath.Join(t.TempDir(), "BeePlayer.app", "Contents")
	bin := filepath.Join(contents, "MacOS")
	frameworks := filepath.Join(contents, "Frameworks")
	for _, dir := range []string{bin, frameworks} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	var plist bytes.Buffer
	if err := infoPlist.Execute(&plist, plistData{Identifier: bundleID, Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), plist.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	testBinary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(bin, "BeePlayer")
	if err := os.WriteFile(app, testBinary, 0755); err != nil {
		t.Fatal(err)
	}
	if err := stageSQLiteCore(frameworks, runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BEEPLAYER_TEST_PACKAGED_SQLITE", "1")
	t.Setenv("MYGO_NATIVE_SQLITECORE", "")
	if output, err := exec.Command(app, "-test.run=^TestPackagedSQLite$").CombinedOutput(); err != nil {
		t.Fatalf("packaged SQLite probe: %v\n%s", err, output)
	}
}

func TestAppBonjour(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS plutil")
	}
	var plist bytes.Buffer
	if err := infoPlist.Execute(&plist, plistData{Identifier: "io.beeplayer.test"}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("plutil", "-convert", "json", "-o", "-", "-")
	cmd.Stdin = &plist
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("read Info.plist: %v\n%s", err, output)
	}
	var info struct {
		NSBonjourServices              []string
		NSLocalNetworkUsageDescription string
	}
	if err := json.Unmarshal(output, &info); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(info.NSBonjourServices, "_beeplayer-sync._udp") || info.NSLocalNetworkUsageDescription == "" {
		t.Fatalf("missing Bonjour metadata: %+v", info)
	}
}

func TestAppURLSchemes(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS plutil")
	}
	var plist bytes.Buffer
	if err := infoPlist.Execute(&plist, plistData{Identifier: "io.beeplayer.test"}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("plutil", "-extract", "CFBundleURLTypes", "json", "-o", "-", "-")
	cmd.Stdin = &plist
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("read Info.plist URL types: %v\n%s", err, output)
	}
	var types []struct {
		Schemes []string `json:"CFBundleURLSchemes"`
	}
	if err := json.Unmarshal(output, &types); err != nil {
		t.Fatal(err)
	}
	var schemes []string
	for _, kind := range types {
		schemes = append(schemes, kind.Schemes...)
	}
	if !slices.Equal(schemes, []string{"beeplayer"}) {
		t.Fatalf("Info.plist URL schemes = %v, want [beeplayer]", schemes)
	}
}

func TestAppIcon(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS icon tools")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		missingDoc bool
		noActool   bool
	}{
		{name: "catalog"},
		{name: "missing document", missingDoc: true},
		{name: "missing actool", noActool: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			resources := t.TempDir()
			t.Chdir(root)
			if tc.missingDoc {
				t.Chdir(work)
				if err := os.Symlink(filepath.Join(root, "internal"), "internal"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.noActool {
				if err := os.WriteFile(filepath.Join(work, "xcrun"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", work+":"+os.Getenv("PATH"))
			} else if !tc.missingDoc && exec.Command("xcrun", "--find", "actool").Run() != nil {
				t.Skip("requires Xcode with actool")
			}

			hasCatalog, err := makeIcon(work, resources)
			if err != nil {
				t.Fatal(err)
			}
			wantCatalog := !tc.missingDoc && !tc.noActool
			if hasCatalog != wantCatalog {
				t.Fatalf("hasCatalog = %v, want %v", hasCatalog, wantCatalog)
			}
			icns, err := os.ReadFile(filepath.Join(resources, "AppIcon.icns"))
			if err != nil || !bytes.HasPrefix(icns, []byte("icns")) {
				t.Fatalf("invalid AppIcon.icns (read error: %v)", err)
			}
			car, err := os.Stat(filepath.Join(resources, "Assets.car"))
			if wantCatalog && (err != nil || car.Size() == 0) {
				t.Fatalf("missing or empty Assets.car: %v", err)
			}
			if !wantCatalog && !os.IsNotExist(err) {
				t.Fatalf("unexpected Assets.car: %v, %v", car, err)
			}
			var plist bytes.Buffer
			if err := infoPlist.Execute(&plist, plistData{HasCatalog: hasCatalog}); err != nil {
				t.Fatal(err)
			}
			if bytes.Count(plist.Bytes(), []byte("<key>CFBundleIconFile</key><string>AppIcon</string>")) != 1 {
				t.Error("expected CFBundleIconFile = AppIcon")
			}
			if wantCatalog {
				if bytes.Count(plist.Bytes(), []byte("<key>CFBundleIconName</key><string>AppIcon</string>")) != 1 {
					t.Error("expected CFBundleIconName = AppIcon")
				}
			} else if bytes.Contains(plist.Bytes(), []byte("CFBundleIconName")) {
				t.Error("unexpected CFBundleIconName without a catalog")
			}
		})
	}
}

func TestNotices(t *testing.T) {
	t.Run("user can recover the full FFmpeg build log from a packaged app", func(t *testing.T) {
		// Given a media build with the original uncompressed audit log.
		media, resources := t.TempDir(), t.TempDir()
		t.Chdir("..")
		log := filepath.Join("MediaNotices", "ffmpeg", "config.log")
		source := filepath.Join(media, log)
		if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
			t.Fatal(err)
		}
		body := bytes.Repeat([]byte("ffmpeg configure --disable-gpl\n"), 1000)
		if err := os.WriteFile(source, body, 0644); err != nil {
			t.Fatal(err)
		}
		// When packaging the original and then the already compressed notices.
		if err := copyNotices(resources, media); err != nil {
			t.Fatal(err)
		}
		second := t.TempDir()
		if err := copyNotices(second, resources); err != nil {
			t.Fatal(err)
		}
		// Then both apps contain one lossless compressed log and the source is unchanged.
		for _, dir := range []string{resources, second} {
			dst := filepath.Join(dir, log)
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal("uncompressed copy retained", err)
			}
			data, err := os.ReadFile(dst + ".gz")
			if err != nil {
				t.Fatal(err)
			}
			z, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(z)
			if err != nil || z.Close() != nil || !bytes.Equal(body, got) {
				t.Fatalf("invalid packaged audit log: %v", err)
			}
		}
		if got, err := os.ReadFile(source); err != nil || !bytes.Equal(body, got) {
			t.Fatalf("source log changed: %v", err)
		}
	})
}
