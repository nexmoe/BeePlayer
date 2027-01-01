package player

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Give the scanner a selected elementary stream and the same local path as mpv.
func selectSingleHEVC(c *Core, path string) {
	t := demuxVideo{videoIdentity: videoIdentity{id: 1, codec: "hevc"}}
	c.Info.Update(func(s *Snapshot) {
		s.CurrentURL, s.playingPath = path, path
		o := videoObservation{generation: s.PlaybackGeneration, revision: s.VideoSignal.Revision, vid: 1, current: t, tracks: []demuxVideo{t}}
		o.apply(s)
	})
}

func TestDoviWorkerPublishesOnlyCurrentLocalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "video.hevc")
	rpu := []byte{0, 0, 1, 0x7c, 1, 0x19, 0x08, 0, 0, 0x40, 0xe2, 0xdb, 0x04}
	if err := os.WriteFile(path, rpu, 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewCore(1, CoreDeps{})
	selectSingleHEVC(c, path)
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

// A user chose the SDR angle of a film with a separate Dolby Vision angle.
func TestDoviScanRejectsUnselectedAngle(t *testing.T) {
	// Given the first angle has a DV configuration and the second is SDR.
	path := filepath.Join(t.TempDir(), "angles.mp4")
	box := make([]byte, 32)
	copy(box, []byte{0, 0, 0, 32, 'd', 'v', 'v', 'C', 1, 0, 16, 53, 16})
	if err := os.WriteFile(path, box, 0600); err != nil {
		t.Fatal(err)
	}
	c := NewCore(1, CoreDeps{})
	c.Info.Update(func(s *Snapshot) { s.CurrentURL, s.playingPath = path, path })
	c.propertyChanged("track-list", []any{
		map[string]any{"id": int64(1), "type": "video", "codec": "hevc", "dolby-vision-profile": int64(8)},
		map[string]any{"id": int64(2), "type": "video", "codec": "hevc", "selected": true},
	})
	c.propertyChanged("vid", int64(2))
	c.propertyChanged("video-params", map[string]any{"gamma": "bt.1886"})
	// When the unscoped file scan finishes after the angle selection,
	c.scanDovi(t.Context(), 0, path)
	// Then the viewer should still see SDR.
	if s := c.Info.Snapshot(); s.DoviProfile != 0 || s.VideoHDR || s.HDRFormat != "" {
		t.Fatalf("VID %d inherited another track's %q profile %d", s.VID, s.HDRFormat, s.DoviProfile)
	}
}
