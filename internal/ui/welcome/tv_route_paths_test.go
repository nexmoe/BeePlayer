// Surface: MyGo TV navigation from Home with Switch controls and a keyboard.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVRoutePaths(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float32
		controller    bool
	}{
		{"Switch", 1280, 720, true},
		{"720p keyboard", 1280, 720, false},
		{"4K gamepad", 3840, 2160, true},
		{"4K keyboard", 3840, 2160, false},
	} {
		t.Run("user opens sources and settings from Home on "+tc.name, func(t *testing.T) {
			// Given a TV home screen with library cards, network sources and settings.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			w, _, _ := newEmbeddedSettingsFixture(t)
			dirs := w.deps.Sources.(*stubSources).dirs["src-r2"]
			dirs["Cinema"] = append(dirs["Cinema"], BrowserEntry{SourceID: "src-r2", Path: "Cinema/Series", Name: "Series", IsDir: true})
			dirs["Cinema/Series"] = []BrowserEntry{{SourceID: "src-r2", Path: "Cinema/Series/Pilot.mkv", Name: "Pilot.mkv", MediaKind: MediaVideo}}
			tt := ui.NewTester(w.View(), tc.width, tc.height)
			defer tt.Close()
			tt.Advance(time.Second)
			if !tt.Focused("Continue Severance") {
				t.Fatal("Home did not focus the first resume card")
			}
			keys := map[gamepad.Action]ui.Key{
				gamepad.ActionRight: ui.KeyRight, gamepad.ActionLeft: ui.KeyLeft,
				gamepad.ActionDown: ui.KeyDown, gamepad.ActionUp: ui.KeyUp,
				gamepad.ActionConfirm: ui.KeyEnter, gamepad.ActionBack: ui.KeyEscape,
			}
			press := func(a gamepad.Action, want string) {
				t.Helper()
				if tc.controller {
					if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: a, Pressed: true}) {
						t.Fatalf("on %s controller event for %q was not handled", w.CurrentNav(), want)
					}
				} else {
					tt.Key(0, keys[a])
				}
				tt.Advance(time.Second)
				for _, info := range tt.AccessAll() {
					if !info.Focused {
						continue
					}
					if info.Name != want {
						t.Fatalf("on %s expected focus on %q, got %q", w.CurrentNav(), want, info.Name)
					}
					if info.Bounds.W <= 0 || info.Bounds.H <= 0 || info.Bounds.W+0.5 < info.UnclippedBounds.W || info.Bounds.H+0.5 < info.UnclippedBounds.H {
						t.Fatalf("focused %q clipped: %+v, full bounds %+v", want, info.Bounds, info.UnclippedBounds)
					}
					return
				}
				t.Fatalf("on %s lost focus, expected %q", w.CurrentNav(), want)
			}
			// When navigating through the sidebar, source tools and directories.
			press(gamepad.ActionBack, "Home")
			press(gamepad.ActionDown, "Library")
			press(gamepad.ActionDown, "Sources")
			press(gamepad.ActionConfirm, "Cloudflare R2")
			press(gamepad.ActionUp, "Search Sources")
			press(gamepad.ActionRight, "Add Source")
			press(gamepad.ActionLeft, "Search Sources")
			if !tc.controller {
				tt.Type("Cloud")
				press(gamepad.ActionLeft, "Search Sources")
				if w.sourcesSearchQuery.Peek() != "Cloud" {
					t.Fatal("search field did not accept typed text")
				}
				press(gamepad.ActionBack, "Search Sources")
				if w.sourcesSearchQuery.Peek() != "" {
					t.Fatal("Escape should clear the query before leaving the page")
				}
			}
			press(gamepad.ActionDown, "Cloudflare R2")
			press(gamepad.ActionConfirm, "Cinema")
			press(gamepad.ActionDown, "Trailer.mkv")
			press(gamepad.ActionUp, "Cinema")
			press(gamepad.ActionConfirm, "4K HDR")
			press(gamepad.ActionDown, "Series")
			press(gamepad.ActionConfirm, "Pilot.mkv")
			press(gamepad.ActionBack, "Series")
			press(gamepad.ActionUp, "4K HDR")
			press(gamepad.ActionConfirm, "Dune.mkv")
			press(gamepad.ActionBack, "4K HDR")
			press(gamepad.ActionBack, "Cinema")
			press(gamepad.ActionBack, "Cloudflare R2")
			press(gamepad.ActionBack, "Sources")
			// Then the user can change a setting and return through both sidebars.
			press(gamepad.ActionDown, "Me")
			press(gamepad.ActionDown, "Exit Big Screen")
			press(gamepad.ActionDown, "Settings…")
			press(gamepad.ActionConfirm, "General")
			press(gamepad.ActionRight, i18n.T("settings.general.language"))
			press(gamepad.ActionDown, i18n.T("settings.ui.theme"))
			edge := i18n.T("settings.ui.edgeToEdge")
			press(gamepad.ActionDown, edge)
			before := w.deps.Config.Bool(config.KeyEdgeToEdgeVideo)
			press(gamepad.ActionConfirm, edge)
			if w.deps.Config.Bool(config.KeyEdgeToEdgeVideo) == before {
				t.Fatal("confirm did not update edge-to-edge video")
			}
			press(gamepad.ActionBack, "General")
			press(gamepad.ActionBack, "Settings…")
			press(gamepad.ActionBack, "Home")
			press(gamepad.ActionRight, "Continue Severance")
			assertReactiveClean(t, tt)
		})
	}
}

func TestTVRoutePathsSearchModeChange(t *testing.T) {
	t.Run("user switches display modes while searching sources", func(t *testing.T) {
		// Given an active source search in TV mode.
		w, tt := tvTabWindow(t, NavSources)
		focusSearch := func() {
			t.Helper()
			if err := tt.Focus("Search Sources"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
		}
		focusSearch()
		// When returning to desktop, arrow keys stay in the editor.
		platform.SetBigScreenMode(false)
		tt.Advance(time.Second)
		focusSearch()
		tt.Key(0, ui.KeyRight)
		tt.Type("Cloud")
		if !tt.Focused("Search Sources") || w.sourcesSearchQuery.Peek() != "Cloud" {
			t.Fatal("desktop arrow keys left the text input")
		}
		tt.Key(0, ui.KeyEscape)
		if w.sourcesSearchQuery.Peek() != "" || !tt.Focused("Search Sources") {
			t.Fatal("desktop Escape did not clear the search")
		}
		// Then enabling TV input again restores navigation to the source list.
		platform.SetBigScreenMode(true)
		tt.Advance(time.Second)
		focusSearch()
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		if !tt.Focused("Cloudflare R2") {
			t.Fatal("TV Down did not return to the first source after changing modes")
		}
		assertReactiveClean(t, tt)
	})
}
