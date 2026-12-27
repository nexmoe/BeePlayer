//go:build ignore

// Run with go test scripts/build_macos_app.go scripts/build_macos_app_test.go
package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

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
