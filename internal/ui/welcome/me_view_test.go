package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestMeUnifiedRecentsCardComponentParityAcrossAllThreeTabs(t *testing.T) {
	const tol float32 = 1.0
	wantContentX := SidebarRailWidth + studio.ContentPadX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	var playedFiles []string
	var revealed []string

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayFiles:  func(ps []string) { playedFiles = append(playedFiles, ps...) },
			RevealFile: func(p string) { revealed = append(revealed, p) },
		},
	})

	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// 1. Navigate to Me -> Recents tab (default) and capture Recents 16:9 card metrics.
	if err := tt.Click("Me"); err != nil {
		t.Fatalf("click Me in sidebar rail: %v", err)
	}
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavMe {
		t.Fatalf("selectedNav = %q, want %q", got, NavMe)
	}
	recThumb := findUnclipped(t, tt, "Recent Thumb LocalClip.mp4")
	assertDIPNear(t, "recents.thumb.X", recThumb.X, wantContentX, tol)
	assertDIPNear(t, "recents.thumb.Aspect16x9", recThumb.W/recThumb.H, 16.0/9.0, 0.05)

	// 2. Switch to Favorites tab: must match exact Recents 16:9 card dimensions & X rail.
	if err := tt.Click("Favorites"); err != nil {
		t.Fatalf("click Me Favorites tab: %v", err)
	}
	tt.Frame()
	favThumb := findUnclipped(t, tt, "Favorite Thumb Severance")
	assertDIPNear(t, "favorites.thumb.X", favThumb.X, wantContentX, tol)
	assertDIPNear(t, "favorites.thumb.W == recents.thumb.W", favThumb.W, recThumb.W, tol)
	assertDIPNear(t, "favorites.thumb.H == recents.thumb.H", favThumb.H, recThumb.H, tol)

	// Clicking a Favorite card opens Detail View (not direct player playback).
	if err := tt.Click("Severance"); err != nil {
		t.Fatalf("click favorite Severance card: %v", err)
	}
	tt.Frame()
	if got := w.detailID.Peek(); got != "s-severance" {
		t.Fatalf("detailID after clicking Favorite card = %q, want s-severance", got)
	}
	w.PopDetail()
	tt.Frame()

	// 3. Switch to Downloads tab: Active, Completed, and Failed cards all share exact Recents 16:9 geometry.
	if err := tt.Click("Downloads"); err != nil {
		t.Fatalf("click Me Downloads tab: %v", err)
	}
	tt.Frame()
	activeThumb := findUnclipped(t, tt, "Download Thumb Dune: Part Two")
	completedThumb := findUnclipped(t, tt, "Download Thumb Severance S01E01")
	failedThumb := findUnclipped(t, tt, "Download Thumb Broken Stream")

	for _, tc := range []struct {
		name string
		rect ui.Rect
	}{
		{"active", activeThumb},
		{"completed", completedThumb},
		{"failed", failedThumb},
	} {
		assertDIPNear(t, tc.name+".thumb.X", tc.rect.X, wantContentX, tol)
		assertDIPNear(t, tc.name+".thumb.W == recents.thumb.W", tc.rect.W, recThumb.W, tol)
		assertDIPNear(t, tc.name+".thumb.H == recents.thumb.H", tc.rect.H, recThumb.H, tol)
	}

	// Retry failed download resumes it; reveal completed download calls RevealFile; play plays LocalPath.
	if err := tt.Click("Retry Broken Stream"); err != nil {
		t.Fatalf("click Retry Broken Stream: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Reveal Severance S01E01"); err != nil {
		t.Fatalf("click Reveal Severance S01E01: %v", err)
	}
	if len(revealed) != 1 || revealed[0] != "/Users/demo/Downloads/Severance.S01E01.mkv" {
		t.Fatalf("revealed = %v, want Severance local path", revealed)
	}
	if err := tt.Click("Play Severance S01E01"); err != nil {
		t.Fatalf("click Play Severance S01E01: %v", err)
	}
	if len(playedFiles) != 1 || playedFiles[0] != "/Users/demo/Downloads/Severance.S01E01.mkv" {
		t.Fatalf("playedFiles = %v, want Severance local path", playedFiles)
	}

	// Verify Chinese locale shows 我的 / 最近播放 / 收藏 / 离线缓存 cleanly.
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale(i18n.LangChineseSimplified)
	tt.Frame()
	for _, want := range []string{"最近播放", "收藏", "离线缓存"} {
		if !tt.HasText(want) {
			t.Errorf("zh-Hans Me page missing tab %q, texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("我的"); !ok {
		t.Error("zh-Hans sidebar missing 我的 rail item")
	}

	assertReactiveClean(t, tt)
}

func TestMeNativeIOSTabAndBigScreenCycle(t *testing.T) {
	resetBigScreenPlatform(t)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	// 1. iOS native tab 3 mounts Me cleanly with zero Go rail/bottom nav chrome.
	wIOS := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	wIOS.goos = "ios"
	wIOS.SelectNav(NavMe)
	wIOS.nativeActiveTab.Set(nativeTabMe)

	ttIOS := ui.NewTester(wIOS.viewForNativeTab(nativeTabMe, NavMe), 402, 874)
	t.Cleanup(ttIOS.Close)
	ttIOS.SetInsets(59, 0, 83, 0)
	ttIOS.Frame()
	ttIOS.Frame()

	if _, hasRail := ttIOS.Find("Welcome Sidebar Rail"); hasRail {
		t.Fatal("did not expect Go sidebar rail in native iOS Me tab")
	}
	if _, hasBottom := ttIOS.Find("Welcome Bottom Nav"); hasBottom {
		t.Fatal("did not expect Go bottom nav in native iOS Me tab")
	}
	if _, ok := ttIOS.Find("Welcome Me View"); !ok {
		t.Fatal("expected Welcome Me View inside native iOS Me tab")
	}
	if err := ttIOS.Click("Favorites"); err != nil {
		t.Fatalf("click Favorites in native iOS Me tab: %v", err)
	}
	ttIOS.Frame()
	if _, ok := ttIOS.Find("Me Favorites Grid"); !ok {
		t.Fatal("expected Me Favorites Grid in native iOS Me tab")
	}
	assertReactiveClean(t, ttIOS)

	// 2. Big Screen gamepad tab cycling includes NavMe between NavSources and NavSettings.
	platform.SetBigScreenMode(true)
	wTV := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	ttTV := ui.NewTester(wTV.View(), 1280, 720)
	t.Cleanup(ttTV.Close)
	ttTV.Frame()

	wTV.SelectNav(NavSources)
	ttTV.Frame()
	if err := ttTV.Focus("Sources"); err != nil || wTV.tvRail.Peek() != NavSources {
		t.Fatalf("expected Sources in the sidebar before cycling destinations, got %q on %q", wTV.tvRail.Peek(), wTV.CurrentNav())
	}
	if !wTV.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionNextTab, Pressed: true, Device: gamepad.DeviceXbox}) {
		t.Fatal("expected ActionNextTab from Sources to be handled")
	}
	ttTV.Frame()
	ttTV.Advance(50 * time.Millisecond)
	if got := wTV.CurrentNav(); got != NavMe {
		t.Fatalf("CurrentNav after NextTab from Sources = %q, want %q", got, NavMe)
	}
	assertReactiveClean(t, ttTV)
}
