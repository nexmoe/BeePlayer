//go:build (darwin && !ios) || (linux && !android)

package ffmpeg

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLibAVDiscovery(t *testing.T) {
	t.Run("user without a CLI gets native fallback unless an executable is explicitly selected", func(t *testing.T) {
		// Given an unavailable tool, when selecting a backend, then a desktop
		// override still takes precedence and an unconfigured tool falls back.
		c := NewController()
		if !c.useLibAV("beeplayer-absent-ffmpeg", "") || c.useLibAV("ffmpeg", "/specified/tool") {
			t.Error("wrong fallback policy")
		}
	})
	t.Run("user gets a clean error when a shared library lacks FFmpeg symbols", func(t *testing.T) {
		// Given a missing file and a real shared library without libav symbols,
		// when loading them, then neither can publish a partial function table.
		if api, err := loadAVSet([]string{filepath.Join(t.TempDir(), "missing")}); api != nil || !errors.Is(err, errLibAVUnavailable) {
			t.Fatalf("missing library: %v", err)
		}
		system := "libc.so.6"
		if runtime.GOOS == "darwin" {
			system = "/usr/lib/libSystem.B.dylib"
		}
		if api, err := loadAVSet([]string{system}); api != nil || err == nil || (!errors.Is(err, errLibAVUnavailable) && !strings.Contains(err.Error(), "avutil_version")) {
			t.Fatalf("missing symbols: %v", err)
		}
	})
}
