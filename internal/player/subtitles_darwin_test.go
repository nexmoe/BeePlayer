//go:build darwin

package player

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"golang.org/x/text/encoding/unicode"
)

func TestOffscreenSubtitleFileMatchingAndSelection(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		name := "external only"
		if embedded {
			name = "embedded and external"
		}
		t.Run(name, func(t *testing.T) {
			m := behaviorTestManager(t)
			dir := t.TempDir()
			clip := filepath.Join(dir, "Film.mkv")
			writeSub := func(path, line string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("1\n00:00:00,000 --> 00:00:03,000\n"+line+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			writeSub(filepath.Join(dir, "Film.ai-en.srt"), "English")
			chinesePath := filepath.Join(dir, "Film.ai-zh.srt")
			chinese, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String("1\n00:00:00,000 --> 00:00:03,000\n中文字幕\n")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(chinesePath, []byte(chinese), 0600); err != nil {
				t.Fatal(err)
			}
			setBehaviorPref(t, m, config.KeyTempStorageFolder, t.TempDir())
			args := []string{"-f", "lavfi", "-i", "color=size=64x36:rate=5:duration=5"}
			if embedded {
				source := filepath.Join(t.TempDir(), "embedded.srt")
				writeSub(source, "内嵌字幕")
				args = append(args, "-i", source, "-c:s", "srt", "-metadata:s:s:0", "language=zho", "-disposition:s:0", "default")
			}
			behaviorTestClip(t, clip, append(args, "-c:v", "mpeg4")...)
			setBehaviorPref(t, m, config.KeySubLang, "")
			setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, false)
			core := startOffscreenSubtitleCore(t, m)
			openOffscreenSubtitleFile(t, core, clip)
			wantTracks := 2
			if embedded {
				wantTracks++
			}
			waitBehavior(t, core, func(s Snapshot) bool { return len(s.SubTracks) >= wantTracks && s.SID > 0 })

			// A repeat scan must recognize the already loaded files.
			core.workers.mu.Lock()
			ticket, ctx := core.workers.generation, core.workers.ctx
			core.workers.mu.Unlock()
			core.autoLoadFilesInFolder(ctx, ticket, clip)
			node, err := core.MPV.GetNode("track-list")
			if err != nil {
				t.Fatal(err)
			}
			tracks, err := mpv.DecodeTracks(node)
			if err != nil {
				t.Fatal(err)
			}
			var nativeSubtitles int
			for _, track := range tracks {
				if track.Type == model.TrackSub {
					nativeSubtitles++
				}
			}
			snap := core.Info.Snapshot()
			if len(snap.SubTracks) != wantTracks || nativeSubtitles != wantTracks {
				t.Fatalf("snapshot subtitle tracks = %+v, native count = %d, want %d", snap.SubTracks, nativeSubtitles, wantTracks)
			}
			var en, zh, internal int
			for _, track := range snap.SubTracks {
				switch {
				case !track.External:
					internal = track.ID
				case track.Lang == "en" && track.Title == "ai-en.srt":
					en = track.ID
				case track.Lang == "zh" && track.Title == "ai-zh.srt":
					zh = track.ID
				default:
					t.Fatalf("unexpected subtitle metadata: %+v", track)
				}
			}
			wantSID := en
			if embedded {
				wantSID = internal
			}
			if en == 0 || zh == 0 || wantSID == 0 || snap.SID != wantSID {
				t.Fatalf("initial sid=%d, want %d, tracks=%+v", snap.SID, wantSID, snap.SubTracks)
			}
			step := func(kind model.TrackType, id, sid, secondSID int) {
				t.Helper()
				if err := core.SetTrack(kind, id); err != nil {
					t.Fatal(err)
				}
				waitBehavior(t, core, func(s Snapshot) bool { return s.SID == sid && s.SecondSID == secondSID })
			}
			step(model.TrackSub, en, en, 0)
			step(model.TrackSecondSub, zh, en, zh)
			step(model.TrackSecondSub, en, 0, en)
			step(model.TrackSub, en, en, 0)
			step(model.TrackSecondSub, zh, en, zh)
			step(model.TrackSub, 0, 0, zh)
			step(model.TrackSecondSub, 0, 0, 0)
			step(model.TrackSecondSub, en, 0, en)
			step(model.TrackSub, zh, zh, en)

			next := filepath.Join(dir, "Next.mkv")
			behaviorTestClip(t, next, "-f", "lavfi", "-i", "color=size=64x36:rate=5:duration=5", "-c:v", "mpeg4")
			openOffscreenSubtitleFile(t, core, next)
			snap = core.Info.Snapshot()
			if snap.SID != 0 || snap.SecondSID != 0 || len(snap.SubTracks) != 0 || len(snap.SecondSubTracks) != 0 {
				t.Fatalf("subtitle selection carried to next file: sid=%d secondary-sid=%d tracks=%+v", snap.SID, snap.SecondSID, snap.SubTracks)
			}
		})
	}
}

func TestOffscreenSubtitleVisibilityAndWatchLater(t *testing.T) {
	m := behaviorTestManager(t)
	dir := t.TempDir()
	makeClip := func(name string) string {
		t.Helper()
		return behaviorTestClip(t, filepath.Join(dir, name+".mkv"), "-f", "lavfi", "-i", "color=size=64x36:rate=5:duration=5", "-c:v", "mpeg4", "-g", "1")
	}
	first, second := makeClip("First"), makeClip("Second")
	subPath := filepath.Join(dir, "First.en.srt")
	if err := os.WriteFile(subPath, []byte("1\n00:00:00,000 --> 00:00:04,000\nEnglish\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.Deps.WatchLaterDir = filepath.Join(dir, "watch_later")
	if err := os.Mkdir(m.Deps.WatchLaterDir, 0700); err != nil {
		t.Fatal(err)
	}
	resume := filepath.Join(m.Deps.WatchLaterDir, InspectorWatchLaterHash(first, false))
	if err := os.WriteFile(resume, []byte("start=2\nsub-visibility=no\nsecondary-sub-visibility=no\n"), 0600); err != nil {
		t.Fatal(err)
	}
	setBehaviorPref(t, m, config.KeyResumeLastPosition, true)
	setBehaviorPref(t, m, config.KeySubVisible, true)
	setBehaviorPref(t, m, config.KeySecondSubVisible, true)
	core := startOffscreenSubtitleCore(t, m)
	openOffscreenSubtitleFile(t, core, first)
	waitBehavior(t, core, func(s Snapshot) bool { return s.Position >= 1.9 && s.Position <= 2.1 && s.SID > 0 })
	snap := core.Info.Snapshot()
	if !snap.SubVisible || !snap.SecondSubVisible {
		t.Fatalf("legacy resume file hid subtitles: primary=%v secondary=%v", snap.SubVisible, snap.SecondSubVisible)
	}

	hidePrimary := func() {
		t.Helper()
		if err := core.SetSubVisible(false); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, core, func(s Snapshot) bool { return !s.SubVisible })
	}
	hidePrimary()
	if err := core.SetTrack(model.TrackSub, snap.SID); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SubVisible && s.SID == snap.SID })

	setBehaviorPref(t, m, config.KeySecondSubVisible, false)
	waitBehavior(t, core, func(s Snapshot) bool { return !s.SecondSubVisible })
	if err := core.SetTrack(model.TrackSecondSub, snap.SID); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SecondSubVisible && s.SecondSID == snap.SID && s.SID == 0 })
	setBehaviorPref(t, m, config.KeySecondSubVisible, true)

	hidePrimary()
	if err := core.SetSecondSubVisible(false); err != nil {
		t.Fatal(err)
	}
	if err := core.MPV.WriteWatchLaterConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(resume)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sub-visibility=") {
		t.Fatalf("resume includes subtitle visibility: %s", data)
	}
	openOffscreenSubtitleFile(t, core, second)
	if s := core.Info.Snapshot(); !s.SubVisible || !s.SecondSubVisible {
		t.Fatalf("visibility after file switch: primary=%v secondary=%v", s.SubVisible, s.SecondSubVisible)
	}

	hidePrimary()
	if err := core.LoadExternalSubtitle(subPath); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, core, func(s Snapshot) bool { return s.SubVisible && s.SID > 0 && len(s.SubTracks) == 1 })
}

func startOffscreenSubtitleCore(t *testing.T, m *Manager) *Core {
	t.Helper()
	core := m.NewPlayerCoreWithOptions(map[string]string{
		"config": "no", "vo": "null", "ao": "null", "force-window": "no", "pause": "yes",
	})
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	return core
}

func openOffscreenSubtitleFile(t *testing.T, core *Core, path string) {
	t.Helper()
	generation := core.Info.Snapshot().PlaybackGeneration
	expectNextOpenPause(t, core, path, true)
	waitBehavior(t, core, func(s Snapshot) bool { return s.PlaybackGeneration > generation && s.CurrentURL == path })
}
