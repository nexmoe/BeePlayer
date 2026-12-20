//go:build live

package netutil_test

import (
	"context"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Surface: IINA catalog and plugin installation over the machine's active network.
func TestLiveIINA(t *testing.T) {
	var entries []plugin.StoreEntry
	t.Run("user fetches the live IINA catalog", func(t *testing.T) {
		// Given BeePlayer runs on the local machine with its current network settings.
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			ConnectDone: func(network, address string, err error) {
				if err == nil {
					t.Logf("Catalog TCP connection: %s %s", network, address)
				}
			},
		})
		// When the user opens the real IINA store catalog.
		var err error
		entries, err = plugin.FetchStoreCatalog(ctx)
		// Then the network returns community plugins in IINA's catalog format.
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(entries, func(entry plugin.StoreEntry) bool {
			return entry.ID == "dev.faruk.iina-airplay" && entry.URL == "https://github.com/ozykhan/iina-airplay"
		}) {
			t.Fatal("missing AirPlay in the live catalog")
		}
		t.Logf("Fetched %d entries", len(entries))
	})
	t.Run("user installs Online Media from a GitHub repository", func(t *testing.T) {
		// Given an official plugin repository and an empty plugins directory.
		dir := t.TempDir()
		// When the user enters its owner/repo to install it.
		checkLiveInstall(t, dir, "iina/plugin-online-media", "io.iina.ytdl")
		// Then the installed entry and manifest identify Online Media.
	})
	t.Run("user installs Online Subtitles from the Plugin Store", func(t *testing.T) {
		// Given the real store catalog and an empty plugins directory.
		dir := t.TempDir()
		index := slices.IndexFunc(entries, func(entry plugin.StoreEntry) bool { return entry.ID == "io.iina.opensub" })
		if index < 0 {
			t.Fatal("OpenSubtitles is missing from the store")
		}
		// When the user installs the catalog entry.
		checkLiveInstall(t, dir, entries[index].URL, entries[index].ID)
		// Then the installed entry and manifest identify OpenSubtitles.
	})
	t.Run("user installs an IINA source archive from GitHub", func(t *testing.T) {
		// Given the Auto Crop plugin publishes a ready-to-use source tree.
		dir := t.TempDir()
		// When the user installs the default branch archive.
		checkLiveInstall(t, dir, "https://github.com/roody102/iina-auto-crop/archive/HEAD.zip", "pl.roody102.iina.autocrop-ultrawide")
		// Then BeePlayer finds the plugin inside GitHub's outer archive directory.
	})
}

func checkLiveInstall(t *testing.T, dir, input, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaderField: func(key string, values []string) {
			if key == ":authority" || key == "Host" {
				t.Logf("Archive request: %s", values)
			}
		},
	})
	manager, err := plugin.NewManager(dir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	dest, err := (plugin.StoreClient{}).InstallManaged(ctx, input, manager)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, id+".iinaplugin"); dest != want {
		t.Fatalf("installed at %q, want %q", dest, want)
	}
	file, err := os.Open(filepath.Join(dest, "Info.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	manifest, err := plugin.ParseManifest(file)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Identifier != id || manifest.GHRepo == "" {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if info, err := os.Stat(filepath.Join(dest, manifest.Entry)); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("installed entry %q is unavailable: %v", manifest.Entry, err)
	}
	installed := manager.Plugins()
	if len(installed) != 1 || installed[0].Manifest.Identifier != id || installed[0].Enabled {
		t.Fatalf("%s is not listed as an installed, disabled plugin", id)
	}
	t.Logf("Installed %s %s from %s", manifest.Name, manifest.Version, manifest.GHRepo)
}
