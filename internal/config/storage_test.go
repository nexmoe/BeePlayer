package config

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStorageFolderDefaultsAndOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "xdg-cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg-config"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "local"))
	t.Setenv("APPDATA", filepath.Join(home, "roaming"))
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	cfgRoot, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	videoDir := filepath.Join(home, "Videos")
	if runtime.GOOS == "darwin" {
		videoDir = filepath.Join(home, "Movies")
	}
	if got := DefaultStorageFolder(StorageDefaultOpen); got != home {
		t.Fatalf("default open with no video directory = %q, want %q", got, home)
	}
	if err := os.Mkdir(videoDir, 0700); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		kind StorageFolderKind
		key  Key
		want string
		raw  string
	}{
		{StorageDefaultOpen, KeyDefaultOpenFolder, videoDir, ""},
		{StorageTemp, KeyTempStorageFolder, filepath.Join(cache, "BeePlayer", "temp"), ""},
		{StoragePlaylists, KeyPlaylistFolder, filepath.Join(cfgRoot, "BeePlayer", "playlists"), ""},
		{StorageSubtitles, KeySubStorageFolder, filepath.Join(cache, "BeePlayer", "subtitles"), ""},
		{StorageScreenshots, KeyScreenshotFolder, filepath.Join(home, "Pictures", "Screenshots"), "~/Pictures/Screenshots"},
		{StorageRecordVideo, KeyRecordVideoFolder, filepath.Join(videoDir, "BeePlayer", "Recordings"), ""},
		{StorageRecordAudio, KeyRecordAudioFolder, filepath.Join(home, "Music", "BeePlayer", "Recordings"), ""},
		{StorageRecordStream, KeyRecordStreamFolder, filepath.Join(videoDir, "BeePlayer", "Streams"), ""},
		{StorageRecordLive, KeyRecordLiveFolder, filepath.Join(videoDir, "BeePlayer", "Live"), ""},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "preferences.json")
			cfg, err := OpenStore(path)
			if err != nil {
				t.Fatal(err)
			}
			if value := cfg.Get(tc.key); value != tc.raw {
				t.Fatalf("registered value = %#v, want %q", value, tc.raw)
			}
			if got := DefaultStorageFolder(tc.kind); got != tc.want {
				t.Fatalf("default path = %q, want %q", got, tc.want)
			}
			want := filepath.Join(home, "choose", string(tc.kind))
			if err := cfg.Set(tc.key, "  ~/choose/"+string(tc.kind)+"  "); err != nil {
				t.Fatal(err)
			}
			cfg, err = OpenStore(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := ConfiguredStorageFolder(cfg, tc.kind); got != want {
				t.Fatalf("saved override = %q, want %q", got, want)
			}
			if err := ResetStorageFolder(cfg, tc.kind); err != nil {
				t.Fatal(err)
			}
			cfg, err = OpenStore(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := ConfiguredStorageFolder(cfg, tc.kind); got != tc.want || cfg.Get(tc.key) != tc.raw {
				t.Fatalf("reset path = %q with saved value %#v, want %q and %q", got, cfg.Get(tc.key), tc.want, tc.raw)
			}
		})
	}
}

func TestResolveCaptureFolder(t *testing.T) {
	writable := t.TempDir()
	readOnly := t.TempDir()
	for _, dir := range []string{writable, readOnly} {
		if err := os.WriteFile(filepath.Join(dir, "a clip.mp4"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(readOnly, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(readOnly, 0700) })
	}
	local := filepath.Join(writable, "a clip.mp4")
	urlPath := filepath.ToSlash(local)
	if runtime.GOOS == "windows" {
		urlPath = "/" + urlPath
	}
	fileURL := (&url.URL{Scheme: "file", Path: urlPath}).String()
	for _, tc := range []struct {
		kind             StorageFolderKind
		folder, saveNear Key
	}{
		{StorageScreenshots, KeyScreenshotFolder, KeyScreenshotSaveToMediaDir},
		{StorageRecordVideo, KeyRecordVideoFolder, KeyRecordVideoSaveToMediaDir},
		{StorageRecordAudio, KeyRecordAudioFolder, KeyRecordAudioSaveToMediaDir},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			cfg, err := OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			fallback := t.TempDir()
			if err := cfg.Set(tc.folder, fallback); err != nil {
				t.Fatal(err)
			}
			if value := cfg.Get(tc.saveNear); value != false {
				t.Fatalf("alongside preference default = %#v, want false", value)
			}
			if got := ResolveCaptureFolder(cfg, tc.kind, local); got != fallback {
				t.Fatalf("disabled = %q, want %q", got, fallback)
			}
			if err := cfg.Set(tc.saveNear, true); err != nil {
				t.Fatal(err)
			}
			for _, tcPath := range []struct{ path, want string }{
				{local, writable},
				{fileURL, writable},
				{filepath.Join(writable, "missing.mp4"), fallback},
				{writable, fallback},
				{"https://example.org/movie.mp4", fallback},
				{"rtsp://example.org/live", fallback},
				{"file://remote-host/clip.mp4", fallback},
			} {
				if got := ResolveCaptureFolder(cfg, tc.kind, tcPath.path); got != tcPath.want {
					t.Errorf("path %q resolved to %q, want %q", tcPath.path, got, tcPath.want)
				}
			}
			if runtime.GOOS != "windows" {
				if got := ResolveCaptureFolder(cfg, tc.kind, filepath.Join(readOnly, "a clip.mp4")); got != fallback {
					t.Errorf("read-only directory resolved to %q, want %q", got, fallback)
				}
			}
			if err := ResetStorageFolder(cfg, tc.kind); err != nil {
				t.Fatal(err)
			}
			if !cfg.Bool(tc.saveNear) {
				t.Fatal("folder reset changed the save-alongside preference")
			}
		})
	}
}
