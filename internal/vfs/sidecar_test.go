package vfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindSidecarsDownloaderFormatSuffixAndManagedTags(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		"现代视频编码原理 - 影像周刊MediaLab (1920p, BiliBili) via VidBee.f100027.mp4",
		"现代视频编码原理 - 影像周刊MediaLab (1920p, BiliBili) via VidBee.ai-zh.srt",
		"现代视频编码原理 - 影像周刊MediaLab (1920p, BiliBili) via VidBee.f100027.asr-zh.vtt",
		"现代视频编码原理 - 影像周刊MediaLab (1920p, BiliBili) via VidBee.asr.vtt",
		"现代视频编码原理 - 影像周刊MediaLab (1920p, BiliBili) via VidBee.en.forced.vtt",
		"unrelated.zh.srt",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("WEBVTT\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	local, err := NewLocal("vidbee", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()

	sidecars, err := FindSidecars(t.Context(), local, files[0])
	if err != nil {
		t.Fatalf("FindSidecars: %v", err)
	}
	if len(sidecars) != 4 {
		t.Fatalf("got %d sidecars (%+v), want 4", len(sidecars), sidecars)
	}
	byName := make(map[string]Sidecar, len(sidecars))
	for _, sub := range sidecars {
		byName[sub.Entry.Name] = sub
	}
	if got := byName[files[1]]; got.Language != "zh" || got.Forced {
		t.Errorf("ai-zh sidecar = %+v, want lang=zh forced=false", got)
	}
	if got := byName[files[2]]; got.Language != "zh" || got.Forced {
		t.Errorf("asr-zh sidecar = %+v, want lang=zh forced=false", got)
	}
	if got := byName[files[3]]; got.Language != "" || got.Forced {
		t.Errorf("bare asr sidecar = %+v, want lang=\"\" forced=false", got)
	}
	if got := byName[files[4]]; got.Language != "en" || !got.Forced {
		t.Errorf("en.forced sidecar = %+v, want lang=en forced=true", got)
	}
}
