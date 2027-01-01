//go:build darwin

package player

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestOpenTrackedPlaylistLargeStartIndexOpensRequestedEpisode(t *testing.T) {
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyPlaylistAutoPlayNext, true)
	setBehaviorPref(t, m, config.KeyKeepOpenOnFileEnd, true)
	setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)

	dir := t.TempDir()
	targetClip := behaviorTestClip(t, filepath.Join(dir, "target.mkv"),
		"-f", "lavfi", "-i", "color=c=blue:size=64x36:rate=5:duration=2",
		"-c:v", "mpeg4",
	)
	wrongClip := behaviorTestClip(t, filepath.Join(dir, "wrong.mkv"),
		"-f", "lavfi", "-i", "color=c=red:size=64x36:rate=5:duration=2",
		"-c:v", "mpeg4",
	)

	const (
		totalEpisodes = 1285
		startIndex    = 1242 // Episode 1243 (1-based)
	)

	var wrongResolved atomic.Int32
	var lastWrongIndex atomic.Int32
	lastWrongIndex.Store(-1)

	makeMedia := func(idx int, clip string) TrackedMedia {
		return TrackedMedia{
			URL:         clip,
			PlaylistKey: fmt.Sprintf("beeplayer-file:ep-%d", idx+1),
			Title:       fmt.Sprintf("S01E%02d · 第%d集", idx+1, idx+1),
			Subtitle:    "名侦探柯南（中配）",
			SeriesID:    "series-conan",
			EpisodeID:   fmt.Sprintf("ep-%d", idx+1),
			ScopeKey:    "series:series-conan",
		}
	}

	items := make([]TrackedPlaylistItem, totalEpisodes)
	for i := range items {
		idx := i
		items[i] = TrackedPlaylistItem{
			PlaylistKey: fmt.Sprintf("beeplayer-file:ep-%d", idx+1),
			Title:       fmt.Sprintf("S01E%02d · 第%d集", idx+1, idx+1),
			Subtitle:    "名侦探柯南（中配）",
			SeriesID:    "series-conan",
			EpisodeID:   fmt.Sprintf("ep-%d", idx+1),
			ScopeKey:    "series:series-conan",
			Duration:    1500,
			IsNetwork:   true,
			Resolve: func(context.Context) (TrackedMedia, error) {
				if idx != startIndex {
					wrongResolved.Add(1)
					lastWrongIndex.Store(int32(idx))
					return makeMedia(idx, wrongClip), nil
				}
				return makeMedia(idx, targetClip), nil
			},
		}
	}

	core := startOffscreenSubtitleCore(t, m)
	// Repeat a few times if needed, though a single 1285-episode open typically races immediately.
	for attempt := 0; attempt < 3; attempt++ {
		wrongResolved.Store(0)
		lastWrongIndex.Store(-1)

		if err := core.OpenTrackedPlaylist(items, startIndex, makeMedia(startIndex, targetClip)); err != nil {
			t.Fatalf("attempt %d: OpenTrackedPlaylist: %v", attempt, err)
		}

		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			s := core.Info.Snapshot()
			if (s.State == model.StatePlaying || s.State == model.StatePaused) && len(s.Playlist) == totalEpisodes {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}

		s := core.Info.Snapshot()
		if got := wrongResolved.Load(); got != 0 {
			t.Fatalf("attempt %d: resolved wrong episode %d times (last index=%d / ep %d); snapshot CurrentURL=%q Title=%q CurrentPlaylistIndex=%d PlaylistLen=%d",
				attempt, got, lastWrongIndex.Load(), lastWrongIndex.Load()+1, s.CurrentURL, s.Title, s.CurrentPlaylistIndex, len(s.Playlist))
		}
		if s.CurrentURL != targetClip {
			t.Fatalf("attempt %d: CurrentURL=%q, want %q (Title=%q CurrentPlaylistIndex=%d)",
				attempt, s.CurrentURL, targetClip, s.Title, s.CurrentPlaylistIndex)
		}
		wantTitle := fmt.Sprintf("S01E%02d · 第%d集", startIndex+1, startIndex+1)
		if s.Title != wantTitle {
			t.Fatalf("attempt %d: Title=%q, want %q", attempt, s.Title, wantTitle)
		}
		if s.CurrentPlaylistIndex != startIndex {
			t.Fatalf("attempt %d: CurrentPlaylistIndex=%d, want %d", attempt, s.CurrentPlaylistIndex, startIndex)
		}
	}
}
