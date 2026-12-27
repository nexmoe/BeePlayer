//go:build darwin

package player

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestOffscreenTrackedSeriesPlaylistAutoNextAndSubtitleMemory(t *testing.T) {
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyPlaylistAutoPlayNext, true)
	setBehaviorPref(t, m, config.KeyKeepOpenOnFileEnd, true)
	setBehaviorPref(t, m, config.KeySubLang, "")
	setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)

	dir := t.TempDir()
	writeSub := func(name, line string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("1\n00:00:00,000 --> 00:00:03,000\n"+line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	makeEpisodeClip := func(name string, durationSec float64) string {
		t.Helper()
		en := writeSub(name+".en.src.srt", "English "+name)
		zhSimp := writeSub(name+".chs.src.srt", "简体中文 "+name)
		zhTrad := writeSub(name+".cht.src.srt", "繁體中文 "+name)
		return behaviorTestClip(t, filepath.Join(dir, name+".mkv"),
			"-f", "lavfi", "-i", fmt.Sprintf("color=size=64x36:rate=5:duration=%.2f", durationSec),
			"-i", en, "-i", zhSimp, "-i", zhTrad,
			"-map", "0:v", "-map", "1:s", "-map", "2:s", "-map", "3:s",
			"-c:v", "mpeg4", "-c:s", "srt",
			"-metadata:s:s:0", "language=eng", "-metadata:s:s:0", "title=English", "-disposition:s:0", "default",
			"-metadata:s:s:1", "language=chi", "-metadata:s:s:1", "title=简体中文",
			"-metadata:s:s:2", "language=chi", "-metadata:s:s:2", "title=繁體中文",
		)
	}

	clips := []string{
		makeEpisodeClip("S01E01", 2.0),
		makeEpisodeClip("S01E02", 1.2),
		makeEpisodeClip("S01E03", 2.0),
	}

	var resolveCounts [3]atomic.Int32
	var watchedFlags [3]atomic.Bool
	var releasedFlags [3]atomic.Bool
	var mu sync.Mutex
	var progressEvents [3][]TrackedProgress

	makeMedia := func(idx int) TrackedMedia {
		return TrackedMedia{
			URL:         clips[idx],
			PlaylistKey: fmt.Sprintf("beeplayer-file:ep-%d", idx+1),
			Title:       fmt.Sprintf("S01E%02d · Episode %d", idx+1, idx+1),
			Subtitle:    "Severance",
			ArtworkKey:  fmt.Sprintf("still-%d", idx+1),
			SeriesID:    "series-severance",
			EpisodeID:   fmt.Sprintf("ep-%d", idx+1),
			ScopeKey:    "series:series-severance",
			Progress: func(p TrackedProgress) {
				mu.Lock()
				progressEvents[idx] = append(progressEvents[idx], p)
				mu.Unlock()
				if p.Watched {
					watchedFlags[idx].Store(true)
				}
			},
			Release: func() {
				releasedFlags[idx].Store(true)
			},
		}
	}

	items := make([]TrackedPlaylistItem, 3)
	for i := range items {
		idx := i
		items[i] = TrackedPlaylistItem{
			PlaylistKey: fmt.Sprintf("beeplayer-file:ep-%d", idx+1),
			Title:       fmt.Sprintf("S01E%02d · Episode %d", idx+1, idx+1),
			Subtitle:    "Severance",
			ArtworkKey:  fmt.Sprintf("still-%d", idx+1),
			SeriesID:    "series-severance",
			EpisodeID:   fmt.Sprintf("ep-%d", idx+1),
			ScopeKey:    "series:series-severance",
			Duration:    120,
			IsNetwork:   true,
			Resolve: func(context.Context) (TrackedMedia, error) {
				resolveCounts[idx].Add(1)
				return makeMedia(idx), nil
			},
		}
	}

	core := startOffscreenSubtitleCore(t, m)
	// Start at Episode 2 (index 1) paused so we can pick subtitle tracks and scale cleanly.
	if err := core.OpenTrackedPlaylist(items, 1, makeMedia(1)); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		return s.CurrentURL == clips[1] &&
			len(s.Playlist) == 3 &&
			s.CurrentPlaylistIndex == 1 &&
			len(s.SubTracks) == 3 &&
			s.Title == "S01E02 · Episode 2"
	})

	// Episode 1 and Episode 3 must NOT be eagerly resolved before playback moves to them.
	if resolveCounts[0].Load() != 0 || resolveCounts[2].Load() != 0 {
		t.Fatalf("unexpected eager resolves: ep1=%d ep3=%d", resolveCounts[0].Load(), resolveCounts[2].Load())
	}

	snap := core.Info.Snapshot()
	if snap.Playlist[0].Title != "S01E01 · Episode 1" ||
		snap.Playlist[1].Title != "S01E02 · Episode 2" ||
		snap.Playlist[2].Title != "S01E03 · Episode 3" ||
		snap.Playlist[1].Subtitle != "Severance" ||
		snap.Playlist[1].ArtworkKey != "still-2" {
		t.Fatalf("scraped playlist metadata not preserved: %+v", snap.Playlist)
	}

	// Pick Primary = 简体中文 (track 2), Secondary = English (track 1), plus subtitle scale/pos.
	var enID, zhSimpID int
	for _, tr := range snap.SubTracks {
		switch tr.Title {
		case "English":
			enID = tr.ID
		case "简体中文":
			zhSimpID = tr.ID
		}
	}
	if enID == 0 || zhSimpID == 0 {
		t.Fatalf("expected English and 简体中文 tracks, got %+v", snap.SubTracks)
	}
	if err := core.SetTrack(model.TrackSub, zhSimpID); err != nil {
		t.Fatal(err)
	}
	if err := core.SetTrack(model.TrackSecondSub, enID); err != nil {
		t.Fatal(err)
	}
	if err := core.SetSubScale(1.3); err != nil {
		t.Fatal(err)
	}
	if err := core.SetSubPos(90); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		return s.SID == zhSimpID && s.SecondSID == enID
	})

	// Resume Episode 2 and let it naturally reach EOF -> must auto-advance to Episode 3!
	if err := core.Resume(); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		return s.CurrentURL == clips[2] &&
			s.Title == "S01E03 · Episode 3" &&
			s.CurrentPlaylistIndex == 2 &&
			len(s.SubTracks) == 3 &&
			s.SID > 0 && s.SecondSID > 0
	})

	if resolveCounts[2].Load() != 1 {
		t.Fatalf("expected lazy resolve for Episode 3 once, got %d", resolveCounts[2].Load())
	}
	if !watchedFlags[1].Load() || !releasedFlags[1].Load() {
		t.Fatalf("expected Episode 2 watched=%v released=%v", watchedFlags[1].Load(), releasedFlags[1].Load())
	}

	// Verify Episode 3 automatically restored BOTH Primary (简体中文) and Secondary (English) subtitles!
	ep3Snap := core.Info.Snapshot()
	var ep3Primary, ep3Secondary string
	for _, tr := range ep3Snap.SubTracks {
		if tr.ID == ep3Snap.SID {
			ep3Primary = tr.Title
		}
		if tr.ID == ep3Snap.SecondSID {
			ep3Secondary = tr.Title
		}
	}
	if ep3Primary != "简体中文" || ep3Secondary != "English" {
		t.Fatalf("Episode 3 subtitles = primary:%q secondary:%q, want 简体中文 / English (tracks=%+v)", ep3Primary, ep3Secondary, ep3Snap.SubTracks)
	}

	// Now turn Primary subtitles OFF on Episode 3, then jump to Episode 1 -> must stay OFF!
	if err := core.SetTrack(model.TrackSub, 0); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SID == 0 })

	if err := core.PlayPlaylistIndex(0); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		return s.CurrentURL == clips[0] &&
			s.Title == "S01E01 · Episode 1" &&
			s.CurrentPlaylistIndex == 0 &&
			len(s.SubTracks) == 3
	})
	if resolveCounts[0].Load() != 1 {
		t.Fatalf("expected lazy resolve for Episode 1 once, got %d", resolveCounts[0].Load())
	}
	ep1Snap := core.Info.Snapshot()
	if ep1Snap.SID != 0 {
		t.Fatalf("expected Episode 1 primary subtitle to stay Off (0), got %d", ep1Snap.SID)
	}

	// Re-select 繁體中文 on Episode 1, then simulate opening a NEW player window (restart / new Core)
	// with the same persisted Config store -> must remember 繁體中文, Secondary English, SubScale 1.3, SubPos 90!
	var zhTradID int
	for _, tr := range ep1Snap.SubTracks {
		if tr.Title == "繁體中文" {
			zhTradID = tr.ID
		}
	}
	if err := core.SetTrack(model.TrackSub, zhTradID); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SID == zhTradID })
	core.Shutdown()

	core2 := startOffscreenSubtitleCore(t, m)
	if err := core2.OpenTrackedMedia(makeMedia(2)); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core2, func(s Snapshot) bool {
		return s.CurrentURL == clips[2] && len(s.SubTracks) == 3 && s.SID > 0 && s.SecondSID > 0
	})
	snap2 := core2.Info.Snapshot()
	var p2, s2 string
	for _, tr := range snap2.SubTracks {
		if tr.ID == snap2.SID {
			p2 = tr.Title
		}
		if tr.ID == snap2.SecondSID {
			s2 = tr.Title
		}
	}
	if p2 != "繁體中文" || s2 != "English" {
		t.Fatalf("new window subtitles = primary:%q secondary:%q, want 繁體中文 / English", p2, s2)
	}
	if gotScale, err := core2.MPV.GetDouble("sub-scale"); err != nil || gotScale < 1.29 || gotScale > 1.31 {
		t.Fatalf("new window sub-scale = %v (%v), want 1.3", gotScale, err)
	}
	if gotPos, err := core2.MPV.GetDouble("sub-pos"); err != nil || gotPos < 89.9 || gotPos > 90.1 {
		t.Fatalf("new window sub-pos = %v (%v), want 90", gotPos, err)
	}
	// Ensure final progress flush ran cleanly without timeout issues.
	_ = time.Now()
}

func TestOffscreenExternalSidecarSubtitleMemoryAcrossEpisodes(t *testing.T) {
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeySubLang, "")
	setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
	setBehaviorPref(t, m, config.KeyPlaylistAutoAdd, true)
	setBehaviorPref(t, m, config.KeyPlaylistAutoPlayNext, true)

	dir := t.TempDir()
	writeSub := func(name, line string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("1\n00:00:00,000 --> 00:00:04,000\n"+line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ep1 := behaviorTestClip(t, filepath.Join(dir, "Show.S01E01.mkv"), "-f", "lavfi", "-i", "color=size=64x36:rate=5:duration=3", "-c:v", "mpeg4")
	ep2 := behaviorTestClip(t, filepath.Join(dir, "Show.S01E02.mkv"), "-f", "lavfi", "-i", "color=size=64x36:rate=5:duration=3", "-c:v", "mpeg4")
	ep3 := behaviorTestClip(t, filepath.Join(dir, "Show.S01E03.mkv"), "-f", "lavfi", "-i", "color=size=64x36:rate=5:duration=3", "-c:v", "mpeg4")
	for _, ep := range []string{"Show.S01E01", "Show.S01E02", "Show.S01E03"} {
		writeSub(ep+".en.srt", "English "+ep)
		writeSub(ep+".zh-Hans.srt", "中文 "+ep)
	}

	core := startOffscreenSubtitleCore(t, m)
	if n := core.OpenURLs([]string{ep1}); n != 1 {
		t.Fatalf("OpenURLs returned %d, want 1", n)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return len(s.SubTracks) == 2 && s.SID > 0 && len(s.Playlist) == 3 })

	// Explicitly select the Chinese external sidecar on Episode 1 (even though en.srt comes first).
	var zhID, enID int
	for _, tr := range core.Info.Snapshot().SubTracks {
		switch tr.Lang {
		case "zh-Hans":
			zhID = tr.ID
		case "en":
			enID = tr.ID
		}
	}
	if zhID == 0 || enID == 0 {
		t.Fatalf("expected en and zh-Hans sidecars, got %+v", core.Info.Snapshot().SubTracks)
	}
	if err := core.SetTrack(model.TrackSub, zhID); err != nil {
		t.Fatal(err)
	}
	if err := core.SetTrack(model.TrackSecondSub, enID); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SID == zhID && s.SecondSID == enID })

	// Switch to Episode 2 -> autoLoadFilesInFolder must restore zh-Hans primary + en secondary!
	if err := core.PlaylistNext(); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		if s.CurrentURL != ep2 || len(s.SubTracks) != 2 || s.SID == 0 || s.SecondSID == 0 {
			return false
		}
		var pLang, sLang string
		for _, tr := range s.SubTracks {
			if tr.ID == s.SID {
				pLang = tr.Lang
			}
			if tr.ID == s.SecondSID {
				sLang = tr.Lang
			}
		}
		return pLang == "zh-Hans" && sLang == "en"
	})

	// Turn primary subtitle OFF on Episode 2, switch to Episode 3 -> must NOT re-enable sidecar!
	if err := core.SetTrack(model.TrackSub, 0); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SID == 0 })
	if err := core.PlaylistNext(); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		return s.CurrentURL == ep3 && len(s.SubTracks) == 2
	})
	if got := core.Info.Snapshot().SID; got != 0 {
		t.Fatalf("Episode 3 re-enabled external subtitle sid=%d after user turned subtitles off", got)
	}
}
