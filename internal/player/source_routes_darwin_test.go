//go:build darwin

package player

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestManualSourceSwitch(t *testing.T) {
	var urls []string
	for _, color := range []string{"blue", "red"} {
		urls = append(urls, behaviorTestClip(t, filepath.Join(t.TempDir(), color+".mkv"),
			"-f", "lavfi", "-i", "color=c="+color+":size=64x36:rate=10:duration=60", "-c:v", "mpeg4"))
	}
	for _, playlist := range []bool{false, true} {
		name := "single file"
		if playlist {
			name = "episode in playlist"
		}
		t.Run(name, func(t *testing.T) {
			m := behaviorTestManager(t)
			setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
			setBehaviorPref(t, m, config.KeyAutoFailover, false)
			setBehaviorPref(t, m, config.KeyResumeLastPosition, false)
			setBehaviorPref(t, m, config.KeyPauseWhenOpen, false)
			core := m.NewPlayerCoreWithOptions(map[string]string{
				"config": "no", "vo": "null", "ao": "null", "force-window": "no",
			})

			choices := []SourceChoice{{"a", "First"}, {"b", "Second"}, {"bad", "Unavailable"}, {"slow", "Slow"}}
			var commits atomic.Int32
			entered, closed := make(chan struct{}), make(chan struct{})
			var resolve func(context.Context, string) (TrackedMedia, error)
			resolve = func(ctx context.Context, id string) (TrackedMedia, error) {
				switch id {
				case "bad":
					return TrackedMedia{}, errors.New("private upstream error")
				case "slow":
					close(entered)
					<-ctx.Done()
					return TrackedMedia{URL: urls[1], Release: func() { close(closed) }}, nil
				}
				index := 0
				if id == "b" {
					index = 1
				}
				plan := NewSourceRoutes(SourceStatus{Label: choices[index].Label}, nil).
					WithChoices(choices, id, resolve).OnSelected(func() { commits.Add(1) })
				return TrackedMedia{URL: urls[index], Title: "Episode 48", Routes: plan}, nil
			}
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			first, err := resolve(t.Context(), "")
			check(err)
			first.Resume = 17
			if playlist {
				items := []TrackedPlaylistItem{
					{PlaylistKey: "beeplayer-file:ep47", Title: "Episode 47"},
					{PlaylistKey: "beeplayer-file:ep48", Title: "Episode 48", Resolve: func(ctx context.Context) (TrackedMedia, error) { return resolve(ctx, "") }},
					{PlaylistKey: "beeplayer-file:ep49", Title: "Episode 49", Resolve: func(ctx context.Context) (TrackedMedia, error) { return TrackedMedia{URL: urls[0]}, nil }},
				}
				check(core.OpenTrackedPlaylist(items, 1, first))
			} else {
				check(core.OpenTrackedMedia(first))
			}
			waitBehavior(t, core, func(s Snapshot) bool { return s.State == model.StatePlaying && s.Position >= 16.9 && !s.Seeking })
			check(core.Pause())
			waitBehavior(t, core, func(s Snapshot) bool { return s.State == model.StatePaused && !s.Seeking })
			before := core.Info.Snapshot()
			list, sel, active, busy := core.PlaybackSources()
			if !slices.Equal(list, choices) || sel != "" || active != "First" || busy || commits.Load() != 0 {
				t.Fatalf("initial routes: %v %q %q busy=%v", list, sel, active, busy)
			}
			list[0].ID = "unknown"
			if err := core.SwitchPlaybackSource("unknown"); err == nil {
				t.Fatal("accepted a stale option")
			}
			check(core.SwitchPlaybackSource("bad"))
			waitBehavior(t, core, func(s Snapshot) bool {
				_, _, _, switching := core.PlaybackSources()
				return !switching && s.SourceRevision > before.SourceRevision && s.LastOSD.Text == i18n.T("sidebar.sourceSwitchFailed")
			})
			if s := core.Info.Snapshot(); s.PlaybackGeneration != before.PlaybackGeneration || s.CurrentURL != before.CurrentURL || s.State != model.StatePaused {
				t.Fatal("failed resolution interrupted playback")
			}

			check(core.SwitchPlaybackSource("b"))
			waitBehavior(t, core, func(s Snapshot) bool {
				return s.State == model.StatePaused && s.CurrentURL == urls[1] && math.Abs(s.Position-before.Position) < .5 && !s.Seeking
			})
			after := core.Info.Snapshot()
			_, sel, active, busy = core.PlaybackSources()
			if sel != "b" || active != "Second" || busy || commits.Load() != 1 || len(before.Playlist) != len(after.Playlist) || after.CurrentPlaylistIndex != before.CurrentPlaylistIndex {
				t.Fatalf("switched: %q %q busy=%v commits=%d before=%d/%d after=%d/%d", sel, active, busy, commits.Load(), before.CurrentPlaylistIndex, len(before.Playlist), after.CurrentPlaylistIndex, len(after.Playlist))
			}
			if playlist {
				for i, item := range before.Playlist {
					if after.Playlist[i].Filename != item.Filename {
						t.Fatal("changed episode order")
					}
				}
			}

			// Returning to automatic mode should preserve playing even if
			// normal opens have since been configured to start paused.
			setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
			check(core.Resume())
			waitBehavior(t, core, func(s Snapshot) bool { return s.State == model.StatePlaying && s.Position > after.Position+.2 })
			check(core.SwitchPlaybackSource(""))
			waitBehavior(t, core, func(s Snapshot) bool {
				return s.State == model.StatePlaying && s.CurrentURL == urls[0] && s.Position > after.Position && !s.Seeking
			})
			_, sel, active, busy = core.PlaybackSources()
			if sel != "" || active != "First" || busy || commits.Load() != 2 {
				t.Fatal("did not return to automatic selection")
			}

			check(core.SwitchPlaybackSource("slow"))
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("route resolver did not start")
			}
			if _, _, _, busy = core.PlaybackSources(); !busy {
				t.Fatal("switching was not observable")
			}
			if err := core.SwitchPlaybackSource("b"); err == nil {
				t.Fatal("overlapping route changes")
			}
			if playlist {
				check(core.PlaylistNext())
				waitBehavior(t, core, func(s Snapshot) bool { return s.State == model.StatePaused && s.CurrentPlaylistIndex == 2 })
			} else {
				check(core.Stop())
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("stale resolution was not cancelled and released")
			}
			if core.Info.Snapshot().CurrentURL == urls[1] || commits.Load() != 2 {
				t.Fatal("stale route replaced the current episode")
			}
		})
	}
}

func TestApplySmartRecommendation(t *testing.T) {
	// A slow origin is the only one ready at startup. Full measurements
	// arrive during playback, without the user opening a menu.
	dir := t.TempDir()
	clip := func(name string) string {
		return behaviorTestClip(t, filepath.Join(dir, name+".mkv"), "-f", "lavfi", "-i", "color=c="+name+":size=64x36:rate=10:duration=60", "-c:v", "mpeg4")
	}
	first, second := clip("blue"), clip("red")
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
	setBehaviorPref(t, m, config.KeyPauseWhenOpen, false)
	core := m.NewPlayerCoreWithOptions(map[string]string{"config": "no", "vo": "null", "ao": "null", "force-window": "no"})
	options := []SourceChoice{{"one", "First"}, {"two", "Second"}}
	ready := make(chan struct{}, 1)
	var resolve func(context.Context, string) (TrackedMedia, error)
	media := func(path, label string) TrackedMedia {
		plan := NewSourceRoutes(SourceStatus{Label: label}, nil).WithChoices(options, "", resolve)
		plan.WithProbe(func(ctx context.Context, report SourceReport, pick func(string, string)) {
			pick("two", "Second")
			select {
			case ready <- struct{}{}:
			default:
			}
		})
		return TrackedMedia{URL: path, Routes: plan, Resume: 17}
	}
	resolve = func(_ context.Context, id string) (TrackedMedia, error) {
		if id != "" {
			return TrackedMedia{}, errors.New("unexpected manual pin")
		}
		return media(second, "Second"), nil
	}
	if err := core.OpenTrackedMedia(media(first, "First")); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.State == model.StatePlaying && s.Position >= 16.9 && !s.Seeking })
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("player did not start comparison")
	}
	if err := core.Pause(); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.State == model.StatePaused && !s.Seeking })
	// A slow resume can leave mpv waiting on the seek target indefinitely.
	core.Info.Update(func(s *Snapshot) { s.Seeking = true })
	before := core.Info.Snapshot()
	if core.SwitchRecommendedSource(before.SourceRevision+1, options[1]) == nil || core.SwitchRecommendedSource(before.SourceRevision, options[0]) == nil {
		t.Fatal("stale recommendation accepted")
	}
	if err := core.SwitchRecommendedSource(before.SourceRevision, options[1]); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool {
		return s.CurrentURL == second && s.State == model.StatePaused && !s.Seeking && math.Abs(s.Position-before.Position) < .5
	})
	if _, pinned, active, busy := core.PlaybackSources(); pinned != "" || active != "Second" || busy {
		t.Fatal("smart selection lost")
	}
}
