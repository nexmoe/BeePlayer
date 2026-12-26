package player

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDoviWorkerPublishesOnlyCurrentLocalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "video.hevc")
	rpu := []byte{0, 0, 1, 0x7c, 1, 0x19, 0x08, 0, 0, 0x40, 0xe2, 0xdb, 0x04}
	if err := os.WriteFile(path, rpu, 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewCore(1, CoreDeps{})
	c.workers.generation = 2
	c.scanDovi(context.Background(), 1, path)
	if got := c.Info.Snapshot(); got.DoviProfile != 0 {
		t.Fatalf("stale result: %+v", got)
	}
	c.scanDovi(context.Background(), 2, "https://example.invalid/video")
	if got := c.Info.Snapshot(); got.DoviProfile != 0 {
		t.Fatalf("remote result: %+v", got)
	}
	c.scanDovi(context.Background(), 2, path)
	got := c.Info.Snapshot()
	if got.DoviProfile != 5 || got.HDRFormat != "Dolby Vision" || !got.VideoHDR {
		t.Fatalf("current result: %+v", got)
	}
}
