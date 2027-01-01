package sidebar

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func assertSidebarRectInBounds(t *testing.T, tag, label string, r ui.Rect, vpW, vpH float32) {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%s: %q has degenerate rect %+v", tag, label, r)
	}
	if r.X < -0.5 || r.X+r.W > vpW+0.5 {
		t.Fatalf("%s: %q overflows horizontal viewport [0, %.0f]: rect=%+v", tag, label, vpW, r)
	}
	if vpH > 0 && (r.Y < -0.5 || r.Y+r.H > vpH+0.5) {
		t.Fatalf("%s: %q overflows vertical viewport [0, %.0f]: rect=%+v", tag, label, vpH, r)
	}
}

func TestSidebarResponsiveOverlayWidthClampingAndTabs(t *testing.T) {
	cases := []struct {
		name           string
		w, h           float32
		wantOverlay    bool
		wantSurfaceW   float32
		wantCloseInBar bool
	}{
		{"min_320", 320, 568, true, 320, true},
		{"phone_360", 360, 640, true, 360, true},
		{"phone_390", 390, 844, true, 390, true},
		{"desktop_1080", 1080, 680, false, SidebarMinWidth, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := openTestConfig(t)
			_ = cfg.Set(config.KeyDisableAnimations, true)

			core := newTestCore()
			core.Info.Update(func(sn *player.Snapshot) {
				sn.CurrentURL = "/movies/ep01.mkv"
				sn.Duration = 1440
				sn.Position = 120
				sn.SubTracks = []model.Track{
					{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "srt", Selected: true},
					{ID: 2, Type: model.TrackSub, Title: "Chinese Simplified", Lang: "zh", Codec: "srt"},
				}
				sn.SID = 1
				sn.Playlist = []model.PlaylistItem{
					{Filename: "/movies/ep01.mkv", Title: "Episode 1 — A Long Episode Title That Should Truncate Cleanly", IsCurrent: true, IsPlaying: true, Duration: 1440, Progress: 300},
					{Filename: "/movies/ep02.mkv", Title: "Episode 2 — Follow Up Chapter", Duration: 1500},
				}
			})

			ctrl := New(core, cfg, nil, beeui.AppActions{
				OpenFileDialog:     func(bool) {},
				OpenURLWindow:      func(bool) {},
				SavePlaylistDialog: func(*player.Core) {},
				OpenSettingsWindow: func(string) {},
			})
			t.Cleanup(ctrl.Close)

			// Pre-seed transcript cache so transcript toolbar, search, and cue rows render synchronously.
			primaryTrack, _ := resolvePrimarySubtitleTrack(core.Info.Snapshot())
			ctrl.transcriptLoader.mu.Lock()
			ctrl.transcriptLoader.cache[transcriptCacheKey{
				mediaURL:         core.Info.Snapshot().CurrentURL,
				trackID:          primaryTrack.ID,
				external:         primaryTrack.External,
				externalFilename: primaryTrack.ExternalFilename,
				codec:            primaryTrack.Codec,
				codepage:         ctrl.defaultSubtitleCodepage(),
			}] = transcriptCacheEntry{
				cues: []subtitle.Cue{
					{ID: "c1", StartMs: 1000, EndMs: 4000, Speaker: "Narrator", Text: "Welcome to BeePlayer responsive transcript testing on narrow phone screens."},
					{ID: "c2", StartMs: 5000, EndMs: 9000, Text: "Every row wraps cleanly inside the clamped sidebar viewport without overflow."},
				},
			}
			ctrl.transcriptLoader.mu.Unlock()

			// Configure lazy Agent provider (does not invoke network or spawn CLIs).
			ctrl.SetAgentProvider(func() (*agent.Service, error) {
				return nil, nil
			})

			tt := ui.NewTester(func() {
				ui.Box().Style(s.Position(s.Relative), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
						if !tc.wantOverlay {
							ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
						}
						ctrl.RenderTrailing()
					})
				})
			}, tc.w, tc.h)
			t.Cleanup(tt.Close)

			// 1. Open Playlist tab and verify surface width, tab bar, rows, and footer stay within bounds.
			ctrl.Show(beeui.SidebarPlaylist)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)

			surf, okSurf := tt.Find("Trailing Sidebar Surface")
			if !okSurf {
				t.Fatalf("%s: Trailing Sidebar Surface not found", tc.name)
			}
			assertSidebarRectInBounds(t, tc.name, "Trailing Sidebar Surface", surf, tc.w, tc.h)
			if math.Abs(float64(surf.W-tc.wantSurfaceW)) > 1.0 {
				t.Fatalf("%s: sidebar width = %.1f, want %.1f", tc.name, surf.W, tc.wantSurfaceW)
			}

			tabBar, okTab := tt.Find("Sidebar Tab Bar")
			if !okTab {
				t.Fatalf("%s: Sidebar Tab Bar not found", tc.name)
			}
			assertSidebarRectInBounds(t, tc.name, "Sidebar Tab Bar", tabBar, tc.w, tc.h)

			closeRect, hasClose := tt.Find("Close Sidebar")
			if hasClose != tc.wantCloseInBar {
				t.Fatalf("%s: Close Sidebar present=%v, want %v", tc.name, hasClose, tc.wantCloseInBar)
			}
			if hasClose {
				assertSidebarRectInBounds(t, tc.name, "Close Sidebar", closeRect, tc.w, tc.h)
			}

			for _, label := range []string{"Filter Playlist", "Add File", "Add URL", "Save Playlist", "Clear Playlist"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("%s: playlist control %q not found", tc.name, label)
				}
				assertSidebarRectInBounds(t, tc.name, label, r, tc.w, tc.h)
			}

			// 2. Switch to Transcript tab and verify toolbar, search input, bilingual menu, and cues fit cleanly.
			ctrl.Show(beeui.SidebarTranscript)
			tt.Frame()
			toolbarRect, okTB := tt.Find("Transcript Toolbar")
			if !okTB {
				t.Fatalf("%s: Transcript Toolbar not found", tc.name)
			}
			assertSidebarRectInBounds(t, tc.name, "Transcript Toolbar", toolbarRect, tc.w, tc.h)

			searchRect, okSearch := tt.Find("Search Transcript")
			if !okSearch {
				t.Fatalf("%s: Search Transcript not found", tc.name)
			}
			assertSidebarRectInBounds(t, tc.name, "Search Transcript", searchRect, tc.w, tc.h)
			if searchRect.W < 80 {
				t.Fatalf("%s: transcript search input crushed to %.1fpx", tc.name, searchRect.W)
			}
			transcriptTab, ok := tt.Find("Transcript")
			if !ok || math.Abs(float64(transcriptTab.X+sidebarTabItemPadX-searchRect.X)) > 0.5 {
				t.Fatalf("%s: Transcript tab label and search field have different left edges: tab=%+v search=%+v", tc.name, transcriptTab, searchRect)
			}
			assertTimestampAlignment := func() {
				t.Helper()
				stamp, ok := tt.Find(subtitle.FormatTranscriptClock(5000))
				if !ok || math.Abs(float64(stamp.X-searchRect.X)) > 0.5 {
					t.Fatalf("%s: transcript timestamp and search field have different left edges: stamp=%+v search=%+v", tc.name, stamp, searchRect)
				}
			}
			assertTimestampAlignment()
			core.Info.Update(func(sn *player.Snapshot) { sn.Position = 6 })
			tt.Advance(250 * time.Millisecond)
			assertTimestampAlignment()
			for _, label := range []string{"Bilingual Subtitles", "Secondary Subtitle", "Translate"} {
				control, ok := tt.Find(label)
				if !ok || math.Abs(float64(control.Y-searchRect.Y)) > 0.5 || math.Abs(float64(control.H-searchRect.H)) > 0.5 {
					t.Fatalf("%s: %q does not align with the search field: control=%+v search=%+v", tc.name, label, control, searchRect)
				}
				assertSidebarRectInBounds(t, tc.name, label, control, tc.w, tc.h)
			}

			// Open secondary subtitle popover and confirm it stays within viewport bounds.
			if err := tt.Click("Secondary Subtitle"); err != nil {
				t.Fatalf("%s: click Secondary Subtitle: %v", tc.name, err)
			}
			tt.Frame()
			if secItem, ok := tt.Find("Chinese Simplified"); ok {
				assertSidebarRectInBounds(t, tc.name, "Secondary subtitle option", secItem, tc.w, tc.h)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()

			// 3. Switch to Agent Overview tab and verify composer capsule + controls stay within bounds.
			ctrl.OpenAgentOverview()
			tt.Frame()
			composerRect, okComp := tt.Find("Agent Composer Capsule")
			if !okComp {
				t.Fatalf("%s: Agent Composer Capsule not found", tc.name)
			}
			assertSidebarRectInBounds(t, tc.name, "Agent Composer Capsule", composerRect, tc.w, tc.h)

			modelBtn, okModel := tt.Find("Agent Model Selector")
			if !okModel {
				t.Fatalf("%s: Agent Model Selector not found", tc.name)
			}
			assertSidebarRectInBounds(t, tc.name, "Agent Model Selector", modelBtn, tc.w, tc.h)

			if err := tt.Click("Agent Model Selector"); err != nil {
				t.Fatalf("%s: click Agent Model Selector: %v", tc.name, err)
			}
			tt.Frame()
			if popRect, ok := tt.Find("Agent Model Select Popover"); ok {
				assertSidebarRectInBounds(t, tc.name, "Agent Model Select Popover", popRect, tc.w, tc.h)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()

			// 4. Switch to Plugins empty state -> renders cleanly without panics or overflow.
			ctrl.Show(beeui.SidebarPlugins)
			tt.Frame()
			if emptyRect, ok := tt.Find("Plugins Empty State"); ok {
				assertSidebarRectInBounds(t, tc.name, "Plugins Empty State", emptyRect, tc.w, tc.h)
			}

			// 5. On narrow overlay widths, Close Sidebar button dismisses cleanly.
			if tc.wantCloseInBar {
				if err := tt.Click("Close Sidebar"); err != nil {
					t.Fatalf("%s: click Close Sidebar: %v", tc.name, err)
				}
				tt.Frame()
				if ctrl.IsAnyShowing() {
					t.Fatalf("%s: expected sidebar closed after clicking Close Sidebar", tc.name)
				}
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("%s: untracked reads: %v", tc.name, u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("%s: owned writes: %v", tc.name, ow)
			}
		})
	}
}
