package mainwin

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

func TestChaptersPopoverInteractionMutualExclusionAndDelegation(t *testing.T) {
	mw, core, cfg, ctrl := newRealSidebarTestMainWindow(t)
	_ = cfg.Set(config.KeyControlBarAutoHideTimeout, 0.35)

	var setChapters []int64
	backend := &stubSpeedMPVBackend{
		closed: make(chan struct{}),
		onSet: func(prop string, val any) {
			if prop == "chapter" {
				if v, ok := val.(int64); ok {
					setChapters = append(setChapters, v)
				}
			}
		},
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core.MPV = mpvCtrl

	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.Position = 15
		snap.Duration = 600
		snap.Speed = 1.0
		snap.Chapters = []model.Chapter{
			{Index: 0, Title: "Prologue", Time: 0},
			{Index: 1, Title: "Chapter One", Time: 120},
			{Index: 2, Title: "Finale", Time: 480},
		}
		snap.CurrentChapterIndex = 0
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Clicking Current Chapter opens Chapters Popover (NOT right sidebar).
	if err := tt.Click("Current Chapter"); err != nil {
		t.Fatalf("click Current Chapter: %v", err)
	}
	if !mw.chaptersPopoverOpen.Peek() {
		t.Fatal("expected Chapters Popover to open on clicking Current Chapter")
	}
	if ctrl.IsAnyShowing() || ctrl.IsShowing(appuib.SidebarChapters) {
		t.Fatal("expected right sidebar to stay closed when opening Chapters Popover")
	}
	for _, want := range []string{"Chapters", "1 / 3", "Prologue", "Chapter One", "Finale", "02:00", "08:00"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected Chapters Popover text %q, texts=%v", want, tt.Texts())
		}
	}

	// 2. Keeps OSC visible while open (pauses auto-hide).
	tt.MoveTo(ui.Point{X: 480, Y: 180})
	tt.Advance(600 * time.Millisecond)
	if !mw.shouldShowFadeableControls() || !mw.controlsVisible.Peek() {
		t.Fatal("expected bottom Cinema OSC to stay visible while Chapters Popover is open")
	}

	// 3. Clicking a chapter jumps via core.PlayChapter and closes the popover cleanly.
	if err := tt.Click("Chapter One"); err != nil {
		t.Fatalf("click Chapter One: %v", err)
	}
	if len(setChapters) != 1 || setChapters[0] != 1 {
		t.Fatalf("expected PlayChapter(1) -> mpv chapter=1, got %v", setChapters)
	}
	if mw.chaptersPopoverOpen.Peek() {
		t.Fatal("expected Chapters Popover to close cleanly after selecting a chapter")
	}

	// 4. Mutual exclusion with Speed, Quick Settings, and Volume popovers.
	if err := tt.Click("Playback Speed"); err != nil {
		t.Fatalf("click Playback Speed: %v", err)
	}
	if !mw.speedPopoverOpen.Peek() {
		t.Fatal("expected Speed popover open")
	}
	if err := tt.Click("Current Chapter"); err != nil {
		t.Fatalf("click Current Chapter with Speed open: %v", err)
	}
	if !mw.chaptersPopoverOpen.Peek() || mw.speedPopoverOpen.Peek() || mw.settingsPopoverOpen.Peek() || mw.volumePopoverOpen.Peek() {
		t.Fatalf("expected only Chapters popover open: chap=%v speed=%v settings=%v vol=%v",
			mw.chaptersPopoverOpen.Peek(), mw.speedPopoverOpen.Peek(), mw.settingsPopoverOpen.Peek(), mw.volumePopoverOpen.Peek())
	}

	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("click Quick Settings with Chapters open: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.chaptersPopoverOpen.Peek() {
		t.Fatalf("expected Quick Settings open and Chapters closed: settings=%v chap=%v",
			mw.settingsPopoverOpen.Peek(), mw.chaptersPopoverOpen.Peek())
	}

	// Reopen Chapters, verify hovering speaker does NOT hijack into Volume popover while Chapters is open.
	if err := tt.Click("Current Chapter"); err != nil {
		t.Fatalf("reopen Chapters: %v", err)
	}
	if !mw.chaptersPopoverOpen.Peek() || mw.settingsPopoverOpen.Peek() {
		t.Fatalf("expected Chapters open and Quick Settings closed: chap=%v settings=%v",
			mw.chaptersPopoverOpen.Peek(), mw.settingsPopoverOpen.Peek())
	}
	muteBox, okM := tt.Find("Toggle Mute")
	if !okM {
		t.Fatal("Toggle Mute not found")
	}
	tt.MoveTo(ui.Point{X: muteBox.X + muteBox.W/2, Y: muteBox.Y + muteBox.H/2})
	tt.Frame()
	if !mw.chaptersPopoverOpen.Peek() || mw.volumePopoverOpen.Peek() {
		t.Fatalf("expected Chapters popover to remain exclusive on mute hover: chap=%v vol=%v",
			mw.chaptersPopoverOpen.Peek(), mw.volumePopoverOpen.Peek())
	}

	// Opening Volume via setExclusivePopover closes Chapters cleanly.
	mw.setExclusivePopover(mw.volumePopoverOpen, true)
	tt.Frame()
	if !mw.volumePopoverOpen.Peek() || mw.chaptersPopoverOpen.Peek() {
		t.Fatalf("expected Volume open and Chapters closed: vol=%v chap=%v",
			mw.volumePopoverOpen.Peek(), mw.chaptersPopoverOpen.Peek())
	}
	mw.setExclusivePopover(mw.chaptersPopoverOpen, true)
	tt.Frame()
	if !mw.chaptersPopoverOpen.Peek() || mw.volumePopoverOpen.Peek() {
		t.Fatalf("expected Chapters open and Volume closed: chap=%v vol=%v",
			mw.chaptersPopoverOpen.Peek(), mw.volumePopoverOpen.Peek())
	}

	// 5. Esc closes Chapters Popover without exiting fullscreen.
	mw.SetFullScreen(true)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if mw.chaptersPopoverOpen.Peek() {
		t.Fatal("expected Esc to close Chapters Popover")
	}
	if !mw.isFullScreenSig.Peek() {
		t.Fatal("expected Esc closing Chapters Popover NOT to exit fullscreen")
	}
	mw.SetFullScreen(false)
	tt.Frame()

	// 6. Legacy shortcuts ("chapter-panel" & "chapters-panel") and sidebar delegation toggle Chapters Popover.
	if !core.HandleBindingCommand("chapter-panel") || !mw.chaptersPopoverOpen.Peek() || ctrl.IsAnyShowing() {
		t.Fatalf("expected chapter-panel to open Chapters Popover without sidebar: pop=%v sb=%v",
			mw.chaptersPopoverOpen.Peek(), ctrl.IsAnyShowing())
	}
	if !core.HandleBindingCommand("chapter-panel") || mw.chaptersPopoverOpen.Peek() {
		t.Fatal("expected second chapter-panel to close Chapters Popover")
	}
	if !core.HandleBindingCommand("chapters-panel") || !mw.chaptersPopoverOpen.Peek() {
		t.Fatal("expected chapters-panel command to open Chapters Popover")
	}
	ctrl.Toggle(appuib.SidebarChapters)
	tt.Frame()
	if mw.chaptersPopoverOpen.Peek() || ctrl.IsAnyShowing() {
		t.Fatalf("expected sidebar.Toggle(SidebarChapters) to delegate and close popover: pop=%v sb=%v",
			mw.chaptersPopoverOpen.Peek(), ctrl.IsAnyShowing())
	}
	ctrl.Show(appuib.SidebarChapters)
	tt.Frame()
	if !mw.chaptersPopoverOpen.Peek() || ctrl.IsAnyShowing() {
		t.Fatalf("expected sidebar.Show(SidebarChapters) to delegate and open popover: pop=%v sb=%v",
			mw.chaptersPopoverOpen.Peek(), ctrl.IsAnyShowing())
	}

	// 7. Narrow stage (< 440px) + no-chapters empty state: shortcut opens clamped Chapters Popover cleanly.
	mw.chaptersPopoverOpen.Set(false)
	core.Info.Update(func(snap *player.Snapshot) {
		snap.Chapters = nil
		snap.CurrentChapterIndex = -1
	})
	tt.Resize(300, 540)
	tt.Frame()
	tt.Frame()

	if !core.HandleBindingCommand("chapter-panel") {
		t.Fatal("expected chapter-panel handled on narrow stage")
	}
	tt.Frame()
	popBox, okPop := tt.Find("Chapters Popover")
	if !okPop {
		t.Fatal("expected Chapters Popover anchored cleanly on narrow stage via shortcut")
	}
	if popBox.X < -0.5 || popBox.X+popBox.W > 300.5 || popBox.W > 300-15.5 {
		t.Fatalf("expected Chapters Popover clamped inside 300px stage, got %+v", popBox)
	}
	if !tt.HasText("No chapters available") {
		t.Fatalf("expected empty state 'No chapters available', texts=%v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestAudioTrackSubmenuAndSidebarAudioDelegation(t *testing.T) {
	mw, core, _, ctrl := newRealSidebarTestMainWindow(t)

	var aidValues []string
	backend := &stubSpeedMPVBackend{
		closed: make(chan struct{}),
		onSet: func(prop string, val any) {
			if prop == "aid" {
				if v, ok := val.(string); ok {
					aidValues = append(aidValues, v)
				}
			}
		},
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core.MPV = mpvCtrl

	loadExternalAudCalled := false
	mw.actions.LoadExternalAudDialog = func(*player.Core) { loadExternalAudCalled = true }

	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.AudioTracks = []model.Track{
			{ID: 1, Type: model.TrackAudio, Title: "English 5.1", Lang: "en"},
			{ID: 2, Type: model.TrackAudio, Title: "Japanese Stereo", Lang: "ja"},
		}
		snap.AID = 1
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Clicking Audio Track inside Quick Settings Popover drills into QuickSettingsPageAudio.
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("click Quick Settings: %v", err)
	}
	if err := tt.Click("Audio Track"); err != nil {
		t.Fatalf("click Audio Track: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPageAudio {
		t.Fatalf("expected QuickSettingsPageAudio active, open=%v page=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek())
	}
	if ctrl.IsAnyShowing() {
		t.Fatal("expected right sidebar to stay closed when opening Audio Track submenu")
	}
	for _, want := range []string{"Audio Track", "Off", "English 5.1", "Japanese Stereo", "Load External Audio…"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected Audio Track submenu text %q, texts=%v", want, tt.Texts())
		}
	}

	// 2. Selecting Japanese Stereo sets aid="2"; selecting Off sets aid="no".
	if err := tt.Click("Japanese Stereo"); err != nil {
		t.Fatalf("click Japanese Stereo: %v", err)
	}
	if err := tt.Click("Off"); err != nil {
		t.Fatalf("click Off audio track: %v", err)
	}
	if len(aidValues) != 2 || aidValues[0] != "2" || aidValues[1] != "no" {
		t.Fatalf("expected mpv aid writes [2 no], got %v", aidValues)
	}

	// 3. Load External Audio fires dialog callback and closes popover.
	if err := tt.Click("Load External Audio…"); err != nil {
		t.Fatalf("click Load External Audio: %v", err)
	}
	if !loadExternalAudCalled || mw.settingsPopoverOpen.Peek() {
		t.Fatalf("expected LoadExternalAudDialog called and popover closed: called=%v open=%v",
			loadExternalAudCalled, mw.settingsPopoverOpen.Peek())
	}

	// 4. audio-panel command opens directly on QuickSettingsPageAudio and toggles closed.
	if !core.HandleBindingCommand("audio-panel") {
		t.Fatal("expected audio-panel command handled")
	}
	tt.Frame()
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPageAudio || ctrl.IsAnyShowing() {
		t.Fatalf("expected audio-panel to open QuickSettingsPageAudio without sidebar: open=%v page=%v sb=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek(), ctrl.IsAnyShowing())
	}
	if !core.HandleBindingCommand("audio-panel") {
		t.Fatal("expected second audio-panel command handled")
	}
	tt.Frame()
	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected second audio-panel to close popover")
	}

	// 5. Legacy sidebar.Show/Toggle(SidebarAudio) delegates cleanly to QuickSettingsPageAudio.
	ctrl.Show(appuib.SidebarAudio)
	tt.Frame()
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPageAudio || ctrl.IsAnyShowing() {
		t.Fatalf("expected sidebar.Show(SidebarAudio) to open QuickSettingsPageAudio without sidebar: open=%v page=%v sb=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek(), ctrl.IsAnyShowing())
	}
	ctrl.Toggle(appuib.SidebarAudio)
	tt.Frame()
	if mw.settingsPopoverOpen.Peek() || ctrl.IsAnyShowing() {
		t.Fatalf("expected sidebar.Toggle(SidebarAudio) to close popover without sidebar: open=%v sb=%v",
			mw.settingsPopoverOpen.Peek(), ctrl.IsAnyShowing())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTitlebarPinAndMenuButtonsCinemaWhiteInLightMode(t *testing.T) {
	mw, _, cfg, _ := newRealSidebarTestMainWindow(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
	_ = cfg.Set(config.KeyAlwaysShowOnTopIcon, true)
	mw.themePrefSig.Set(config.ThemeLight)
	mw.systemDarkSig.Set(false)
	mw.alwaysShowPinSig.Set(true)
	mw.goos = "darwin"

	menuClicked := false
	mw.actions.ShowAppContextMenu = func(*mygo.Window) { menuClicked = true }

	tt := ui.NewTesterWith(mw.View, 800, 450, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78})
	tt.Advance(300 * time.Millisecond)

	countPixels := func(r ui.Rect, match func(r, g, b uint8) bool) int {
		img := tt.Image()
		if img == nil {
			t.Fatal("expected non-nil rendered image")
		}
		b := img.Bounds()
		x0 := max(b.Min.X, int(r.X))
		y0 := max(b.Min.Y, int(r.Y))
		x1 := min(b.Max.X, int(r.X+r.W))
		y1 := min(b.Max.Y, int(r.Y+r.H))
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if match(px.R, px.G, px.B) {
					n++
				}
			}
		}
		return n
	}

	// 1. Unpinned Float on Top in Light Mode renders crisp bright cinema white (NEVER black).
	pinRect, okPin := tt.Find("Float on Top")
	if !okPin {
		t.Fatal("expected Float on Top button mounted")
	}
	whiteUnpinned := countPixels(pinRect, func(r, g, b uint8) bool {
		return r > 180 && g > 180 && b > 180
	})
	if whiteUnpinned == 0 {
		t.Fatalf("expected bright white pin icon pixels in Light Mode when unpinned, got 0 (rect=%+v)", pinRect)
	}

	// 2. Clicking Float on Top toggles isOnTopSig and keeps monochrome cinema white (no blue active tint).
	if err := tt.Click("Float on Top"); err != nil {
		t.Fatalf("click Float on Top to pin: %v", err)
	}
	if !mw.isOnTopSig.Peek() {
		t.Fatal("expected isOnTopSig true after clicking Float on Top")
	}
	// Move pointer away so hover state doesn't interfere with resting active check, and let transitions settle.
	tt.MoveTo(ui.Point{X: 400, Y: 225})
	tt.Advance(300 * time.Millisecond)

	whitePinned := countPixels(pinRect, func(r, g, b uint8) bool {
		return r > 180 && g > 180 && b > 180
	})
	if whitePinned == 0 {
		t.Fatalf("expected bright monochrome white pin icon pixels when pinned, got 0 (rect=%+v)", pinRect)
	}
	bluePinned := countPixels(pinRect, func(r, g, b uint8) bool {
		return b > 160 && g > 80 && r < 110
	})
	if bluePinned > 0 {
		t.Fatalf("did not expect blue active pixels on pinned titlebar button, got %d (rect=%+v)", bluePinned, pinRect)
	}

	// 3. Clicking Float on Top again unpins cleanly.
	if err := tt.Click("Float on Top"); err != nil {
		t.Fatalf("click Float on Top to unpin: %v", err)
	}
	if mw.isOnTopSig.Peek() {
		t.Fatal("expected isOnTopSig false after second click on Float on Top")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}

	// 4. Windows/Linux App Menu button in Light Mode also renders crisp bright white (NEVER black) and fires action.
	mwLinux, _, cfgLinux, _ := newRealSidebarTestMainWindow(t)
	_ = cfgLinux.Set(config.KeyThemeMaterial, config.ThemeLight)
	mwLinux.themePrefSig.Set(config.ThemeLight)
	mwLinux.systemDarkSig.Set(false)
	mwLinux.goos = "linux"
	mwLinux.actions.ShowAppContextMenu = func(*mygo.Window) { menuClicked = true }

	ttLinux := ui.NewTesterWith(mwLinux.View, 800, 450, ui.TesterOptions{Dark: false})
	t.Cleanup(ttLinux.Close)
	ttLinux.SetTitleBar(ui.TitleBar{Height: 36, Left: 0, Right: 120})
	ttLinux.Advance(300 * time.Millisecond)

	menuRect, okMenu := ttLinux.Find("App Menu")
	if !okMenu {
		t.Fatal("expected App Menu button on linux")
	}
	imgLinux := ttLinux.Image()
	if imgLinux == nil {
		t.Fatal("expected non-nil rendered image on linux")
	}
	b := imgLinux.Bounds()
	whiteMenu := 0
	for y := max(b.Min.Y, int(menuRect.Y)); y < min(b.Max.Y, int(menuRect.Y+menuRect.H)); y++ {
		for x := max(b.Min.X, int(menuRect.X)); x < min(b.Max.X, int(menuRect.X+menuRect.W)); x++ {
			px := imgLinux.RGBAAt(x, y)
			if px.R > 180 && px.G > 180 && px.B > 180 {
				whiteMenu++
			}
		}
	}
	if whiteMenu == 0 {
		t.Fatalf("expected bright white App Menu icon pixels in Light Mode, got 0 (rect=%+v)", menuRect)
	}
	if err := ttLinux.Click("App Menu"); err != nil {
		t.Fatalf("click App Menu: %v", err)
	}
	if !menuClicked {
		t.Fatal("expected ShowAppContextMenu fired on App Menu click")
	}

	if u := ttLinux.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads (linux): %v", u)
	}
	if ow := ttLinux.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes (linux): %v", ow)
	}
}
