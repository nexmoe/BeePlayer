package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/profile"
)

const (
	KeyDefaultOpenFolder         Key = "defaultOpenFolder"
	KeyTempStorageFolder         Key = "tempStorageFolder"
	KeyPlaylistFolder            Key = "playlistFolder"
	KeySubStorageFolder          Key = "subStorageFolder"
	KeyScreenshotSaveToMediaDir  Key = "screenshotSaveToMediaDir"
	KeyRecordVideoFolder         Key = "recordVideoFolder"
	KeyRecordVideoSaveToMediaDir Key = "recordVideoSaveToMediaDir"
	KeyRecordAudioFolder         Key = "recordAudioFolder"
	KeyRecordAudioSaveToMediaDir Key = "recordAudioSaveToMediaDir"
	KeyRecordStreamFolder        Key = "recordStreamFolder"
	KeyRecordLiveFolder          Key = "recordLiveFolder"
)

// StorageFolderKind identifies a directory preference independently of its saved key.
type StorageFolderKind string

const (
	StorageDefaultOpen  StorageFolderKind = "defaultOpen"
	StorageTemp         StorageFolderKind = "temp"
	StoragePlaylists    StorageFolderKind = "playlists"
	StorageSubtitles    StorageFolderKind = "subtitles"
	StorageScreenshots  StorageFolderKind = "screenshots"
	StorageRecordVideo  StorageFolderKind = "recordVideo"
	StorageRecordAudio  StorageFolderKind = "recordAudio"
	StorageRecordStream StorageFolderKind = "recordStream"
	StorageRecordLive   StorageFolderKind = "recordLive"
)

type storagePreference struct {
	folder, alongsideMedia Key
}

var storagePreferences = map[StorageFolderKind]storagePreference{
	StorageDefaultOpen:  {folder: KeyDefaultOpenFolder},
	StorageTemp:         {folder: KeyTempStorageFolder},
	StoragePlaylists:    {folder: KeyPlaylistFolder},
	StorageSubtitles:    {folder: KeySubStorageFolder},
	StorageScreenshots:  {KeyScreenshotFolder, KeyScreenshotSaveToMediaDir},
	StorageRecordVideo:  {KeyRecordVideoFolder, KeyRecordVideoSaveToMediaDir},
	StorageRecordAudio:  {KeyRecordAudioFolder, KeyRecordAudioSaveToMediaDir},
	StorageRecordStream: {folder: KeyRecordStreamFolder},
	StorageRecordLive:   {folder: KeyRecordLiveFolder},
}

func init() {
	for _, pref := range storagePreferences {
		if pref.folder != KeyScreenshotFolder {
			preferenceDefaults[pref.folder] = json.RawMessage(`""`)
		}
		if pref.alongsideMedia != "" {
			preferenceDefaults[pref.alongsideMedia] = json.RawMessage("false")
		}
	}
}

// DefaultStorageFolder returns the platform default without creating the directory.
func DefaultStorageFolder(kind StorageFolderKind) string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		base := ""
		if runtime.GOOS == "ios" && home != "" {
			base = filepath.Join(home, "Documents")
		} else if root, err := os.UserConfigDir(); err == nil && root != "" {
			base = filepath.Join(root, "BeePlayer")
		} else if home != "" {
			base = filepath.Join(home, "BeePlayer")
		} else {
			base = filepath.Join(os.TempDir(), "BeePlayer")
		}
		switch kind {
		case StorageDefaultOpen:
			return base
		case StoragePlaylists:
			return filepath.Join(base, "Playlists")
		case StorageTemp, StorageSubtitles:
			root, err := os.UserCacheDir()
			if err != nil || root == "" {
				root = os.TempDir()
			}
			return filepath.Join(root, "BeePlayer", string(kind))
		case StorageScreenshots:
			return filepath.Join(base, "Screenshots")
		case StorageRecordVideo:
			return filepath.Join(base, "Recordings")
		case StorageRecordAudio:
			return filepath.Join(base, "AudioRecordings")
		case StorageRecordStream:
			return filepath.Join(base, "Streams")
		case StorageRecordLive:
			return filepath.Join(base, "Live")
		default:
			return ""
		}
	}
	videoDir := "Videos"
	if runtime.GOOS == "darwin" {
		videoDir = "Movies"
	}
	switch kind {
	case StorageDefaultOpen:
		if home != "" {
			movies := filepath.Join(home, videoDir)
			if info, err := os.Stat(movies); err == nil && info.IsDir() {
				return movies
			}
			return filepath.Clean(home)
		}
		return ""
	case StoragePlaylists:
		root, err := os.UserConfigDir()
		if err != nil {
			root = home
		}
		if root == "" {
			root = os.TempDir()
		}
		return filepath.Join(root, profile.DesktopName(), "playlists")
	case StorageTemp, StorageSubtitles:
		root, err := os.UserCacheDir()
		if err != nil {
			root = os.TempDir()
		}
		return filepath.Join(root, profile.DesktopName(), string(kind))
	}
	if home == "" {
		home = os.TempDir()
	}
	switch kind {
	case StorageScreenshots:
		var dir string
		_ = json.Unmarshal(preferenceDefaults[KeyScreenshotFolder], &dir)
		return expandStorageHome(dir, home)
	case StorageRecordVideo:
		return filepath.Join(home, videoDir, "BeePlayer", "Recordings")
	case StorageRecordAudio:
		return filepath.Join(home, "Music", "BeePlayer", "Recordings")
	case StorageRecordStream:
		return filepath.Join(home, videoDir, "BeePlayer", "Streams")
	case StorageRecordLive:
		return filepath.Join(home, videoDir, "BeePlayer", "Live")
	default:
		return ""
	}
}

// ConfiguredStorageFolder returns the selected directory or the platform default.
func ConfiguredStorageFolder(cfg *Store, kind StorageFolderKind) string {
	if pref, ok := storagePreferences[kind]; ok && cfg != nil {
		if dir := strings.TrimSpace(cfg.String(pref.folder)); dir != "" {
			if (runtime.GOOS == "ios" || runtime.GOOS == "android") && kind == StorageScreenshots && dir == "~/Pictures/Screenshots" {
				return DefaultStorageFolder(kind)
			}
			home, _ := os.UserHomeDir()
			if dir = expandStorageHome(dir, home); dir != "" {
				return dir
			}
		}
	}
	return DefaultStorageFolder(kind)
}

func expandStorageHome(path, home string) string {
	if tail, ok := strings.CutPrefix(path, "~"); ok {
		if tail == "" || os.IsPathSeparator(tail[0]) {
			if home == "" {
				return ""
			}
			return filepath.Join(home, tail)
		}
	}
	return filepath.Clean(path)
}

// ResolveCaptureFolder prefers the current media's directory when enabled and writable.
func ResolveCaptureFolder(cfg *Store, kind StorageFolderKind, currentMediaPath string) string {
	if pref := storagePreferences[kind]; cfg != nil && pref.alongsideMedia != "" && cfg.Bool(pref.alongsideMedia) {
		path := captureMediaPath(currentMediaPath)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			dir := filepath.Dir(path)
			if isDirWritable(dir) {
				return dir
			}
		}
	}
	return ConfiguredStorageFolder(cfg, kind)
}

func captureMediaPath(path string) string {
	if filepath.IsAbs(path) || filepath.VolumeName(path) != "" || !strings.Contains(path, ":") {
		return path
	}
	u, err := url.Parse(path)
	if err != nil {
		return ""
	}
	if u.Scheme == "" {
		return path
	}
	if !strings.EqualFold(u.Scheme, "file") || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
		return ""
	}
	path = u.Path
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func isDirWritable(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0222 == 0 {
		return false
	}
	probe, err := os.CreateTemp(dir, ".beeplayer-write-*")
	if err != nil {
		return false
	}
	closeErr := probe.Close()
	removeErr := os.Remove(probe.Name())
	return closeErr == nil && removeErr == nil
}

// ResetStorageFolder clears only the folder override for kind.
func ResetStorageFolder(cfg *Store, kind StorageFolderKind) error {
	pref, ok := storagePreferences[kind]
	if !ok || cfg == nil {
		return errors.New("cannot reset an unknown storage folder or a missing preference store")
	}
	return cfg.Set(pref.folder, nil)
}
