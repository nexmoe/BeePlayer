// Surface: Home Agent contextual greeting bubble, Liquid Glass launcher, and Big Screen TV rail & modal UX.
package welcome

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestHomeAgentContextualGreeting(t *testing.T) {
	t.Run("greeting bubble adapts to time of day and active page context", func(t *testing.T) {
		resetBigScreenPlatform(t)
		w := newAgentBrowser(t)
		t.Cleanup(w.Close)
		w.homeAgent.now = func() time.Time {
			return time.Date(2026, 12, 30, 20, 30, 0, 0, time.Local)
		}

		tt := ui.NewTester(w.View(), 1280, 800)
		t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
		tt.SetLocale("en")
		tt.Advance(time.Second)

		// Home evening greeting and icon are merged inside one unified Liquid Glass capsule.
		capsule, hasCapsule := tt.Find("Home Agent Launcher")
		greeting, ok := tt.Find("Agent Greeting")
		btn, hasBtn := tt.Find("AI Assistant")
		if !hasCapsule || !ok || !hasBtn || greeting.X < btn.X || greeting.X+greeting.W > capsule.X+capsule.W+1 || capsule.H != homeAgentButtonSize {
			t.Fatalf("expected unified greeting capsule: capsule=%+v btn=%+v greeting=%+v", capsule, btn, greeting)
		}
		if !tt.HasText("Good evening") {
			t.Fatalf("expected evening greeting on Home, texts=%v", tt.Texts())
		}

		// Library Movies context.
		w.SelectNav(NavMovies)
		tt.Advance(time.Second)
		if !tt.HasText("Help pick a movie?") {
			t.Fatalf("expected movie library greeting, texts=%v", tt.Texts())
		}

		// Library search query context.
		w.searchQuery.Set("Severance")
		tt.Advance(time.Second)
		if !tt.HasText(`Narrow down "Severance"?`) {
			t.Fatalf("expected search-aware greeting, texts=%v", tt.Texts())
		}
		w.searchQuery.Set("")

		// Media detail context includes the open title.
		w.OpenDetail("s-severance")
		tt.Advance(time.Second)
		if !tt.HasText("Chat about Severance?") {
			t.Fatalf("expected detail-aware greeting, texts=%v", tt.Texts())
		}

		// Clicking the capsule opens chat with contextual empty greeting and starter chips.
		if err := tt.Click("AI Assistant"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Starter Prompts"); !ok || !tt.HasText("Spoiler-free overview") {
			t.Fatalf("expected detail starter prompts in empty chat, texts=%v", tt.Texts())
		}

		// Closing chat returns the contextual greeting capsule without unexpectedly collapsing it.
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Greeting"); !ok {
			t.Fatal("greeting capsule should stay visible after closing the assistant")
		}
		if capAfter, ok := tt.Find("Home Agent Launcher"); !ok || capAfter.W <= homeAgentButtonSize+1 {
			t.Fatalf("expected expanded greeting capsule after closing assistant, got %+v", capAfter)
		}
	})

	t.Run("user can explicitly dismiss the greeting and compact mobile collapses it", func(t *testing.T) {
		resetBigScreenPlatform(t)
		w := newAgentBrowser(t)
		t.Cleanup(w.Close)
		w.homeAgent.now = func() time.Time {
			return time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local)
		}

		tt := ui.NewTester(w.View(), 1280, 800)
		t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
		tt.SetLocale("en")
		tt.Advance(time.Second)

		if !tt.HasText("Good morning") {
			t.Fatalf("expected morning greeting, texts=%v", tt.Texts())
		}
		if err := tt.Click("Dismiss greeting"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Greeting"); ok {
			t.Fatal("greeting text did not collapse")
		}
		if collapsed, ok := tt.Find("Home Agent Launcher"); !ok || collapsed.W > homeAgentButtonSize+1 {
			t.Fatalf("expected 44x44 collapsed capsule after dismiss, got %+v", collapsed)
		}
		// Moving away and hovering back onto the collapsed circle expands the greeting capsule again.
		tt.MoveTo(ui.Point{X: 40, Y: 40})
		tt.Advance(200 * time.Millisecond)
		btn, ok := tt.Find("AI Assistant")
		if !ok {
			t.Fatal("missing floating button")
		}
		tt.MoveTo(btn.Center())
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Greeting"); !ok {
			t.Fatal("hovering the floating button did not expand the greeting capsule")
		}
		tt.MoveTo(ui.Point{X: 40, Y: 40})
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Greeting"); ok {
			t.Fatal("moving pointer away did not collapse hover-expanded greeting capsule")
		}

		// Compact mobile layout keeps the bottom right clean as a compact 44x44 circle.
		w2 := newAgentBrowser(t)
		t.Cleanup(w2.Close)
		ttMobile := ui.NewTester(w2.View(), 390, 844)
		t.Cleanup(func() { ttMobile.SetLocale(""); ttMobile.Close() })
		ttMobile.SetLocale("en")
		ttMobile.Advance(time.Second)
		if _, ok := ttMobile.Find("AI Assistant"); !ok {
			t.Fatal("missing floating button on mobile")
		}
		if _, ok := ttMobile.Find("Agent Greeting"); ok {
			t.Fatal("greeting text should not expand on compact mobile layout")
		}
	})

	t.Run("greetings adapt to Sources, Me, Settings, and source browser", func(t *testing.T) {
		resetBigScreenPlatform(t)
		w := newAgentBrowser(t)
		t.Cleanup(w.Close)

		tt := ui.NewTester(w.View(), 1280, 800)
		t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
		tt.SetLocale("en")
		tt.Advance(time.Second)

		w.SelectNav(NavSources)
		tt.Advance(time.Second)
		if got := w.homeAgentGreeting().Bubble; !strings.Contains(got, "sources") {
			t.Fatalf("expected sources greeting, got %q", got)
		}

		w.OpenSource("src-r2")
		tt.Advance(time.Second)
		if got := w.homeAgentGreeting().Bubble; !strings.Contains(got, "Cloudflare R2") {
			t.Fatalf("expected source browser greeting with source name, got %q", got)
		}

		w.SelectNav(NavFavorites)
		tt.Advance(time.Second)
		if got := w.homeAgentGreeting().Bubble; !strings.Contains(got, "favorites") {
			t.Fatalf("expected favorites greeting, got %q", got)
		}

		w.OpenSettings("")
		tt.Advance(time.Second)
		if got := w.homeAgentGreeting().Bubble; !strings.Contains(got, "setting") {
			t.Fatalf("expected settings greeting, got %q", got)
		}
	})
}

func TestBigScreenAgentRailAndModalFocus(t *testing.T) {
	t.Run("TV user reaches AI Assistant from the sidebar rail, navigates the modal, and restores focus on Back", func(t *testing.T) {
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w := newAgentBrowser(t)
		t.Cleanup(w.Close)

		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
		tt.SetLocale("en")
		w.SetInputDevice(gamepad.DeviceXbox)
		tt.Advance(time.Second)

		// Floating bottom-right launcher is absent in Big Screen mode so it never collides with Input Glyph Legend Bar.
		if _, ok := tt.Find("Home Agent Launcher"); ok {
			t.Fatal("floating bottom-right agent launcher should not render in Big Screen mode")
		}
		if _, ok := tt.Find("Input Glyph Legend Bar"); !ok {
			t.Fatal("missing TV input glyph legend bar")
		}
		if _, ok := tt.Find("Sidebar Icon agent"); !ok {
			t.Fatal("missing AI Assistant icon in TV sidebar rail")
		}

		// Enter the sidebar rail with Back and navigate Down to AI Assistant.
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceXbox}) {
			t.Fatal("Back did not focus sidebar rail")
		}
		tt.Advance(time.Second)
		if _, ok := tt.Find("TV Navigation agent"); !ok {
			t.Fatal("expanded TV sidebar drawer missing AI Assistant label")
		}

		reached := false
		for range 8 {
			if w.tvRail.Peek() == "agent" {
				reached = true
				break
			}
			w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionDown, Pressed: true, Device: gamepad.DeviceXbox})
			tt.Advance(200 * time.Millisecond)
		}
		if !reached {
			t.Fatalf("could not navigate TV focus to agent rail item; focused=%q", w.tvRail.Peek())
		}

		// Pressing Right on the rail item returns to page content without opening the assistant.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionRight, Pressed: true, Device: gamepad.DeviceXbox})
		tt.Advance(300 * time.Millisecond)
		if w.homeAgentOpen() {
			t.Fatal("pressing Right on agent rail item should return to content, not open modal")
		}

		// Return to rail -> focus agent -> Confirm opens the centered TV Agent modal.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceXbox})
		tt.Advance(200 * time.Millisecond)
		for range 8 {
			if w.tvRail.Peek() == "agent" {
				break
			}
			w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionDown, Pressed: true, Device: gamepad.DeviceXbox})
			tt.Advance(150 * time.Millisecond)
		}
		if w.tvRail.Peek() != "agent" {
			t.Fatalf("expected focus on agent rail item, got %q", w.tvRail.Peek())
		}
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true, Device: gamepad.DeviceXbox})
		tt.Advance(time.Second)

		if !w.homeAgentOpen() {
			t.Fatal("Confirm on TV sidebar AI Assistant did not open the modal")
		}
		if _, ok := tt.Find("Input Glyph Legend Bar"); ok {
			t.Fatal("browsing legend bar should hide while TV Agent modal is open")
		}
		if _, ok := tt.Find("Agent TV Prompt Bar"); !ok {
			t.Fatal("missing TV prompt bar inside Agent modal")
		}
		if _, ok := tt.Find("Agent Starter Prompts"); !ok {
			t.Fatal("missing starter prompts inside TV Agent modal")
		}
		if cur := w.tvFocused(agentModalScope); !cur.Valid() {
			t.Fatal("expected initial TV focus inside Agent modal")
		}

		// Navigating Down moves focus cleanly inside the modal (e.g. toward composer) without leaving modal scope.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionDown, Pressed: true, Device: gamepad.DeviceXbox})
		tt.Advance(300 * time.Millisecond)
		if cur := w.tvFocused(agentModalScope); !cur.Valid() || cur.scope != agentModalScope {
			t.Fatalf("focus escaped agent modal on D-pad Down: %+v", cur)
		}

		// Pressing Back dismisses the TV Agent modal and restores focus cleanly to the AI Assistant rail item.
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceXbox}) {
			t.Fatal("Back did not dismiss TV Agent modal")
		}
		tt.Advance(time.Second)
		if w.homeAgentOpen() {
			t.Fatal("TV Agent modal remained open after Back")
		}
		if w.tvRail.Peek() != "agent" {
			t.Fatalf("expected TV focus restored to agent rail item, got %q", w.tvRail.Peek())
		}
		assertReactiveClean(t, tt)
	})
}

func TestHomeAgentCapsuleMorphSpring(t *testing.T) {
	t.Run("window morphs out of the bottom-right capsule with a non-linear Apple spring and settles crisply", func(t *testing.T) {
		resetBigScreenPlatform(t)
		w := newAgentBrowser(t)
		t.Cleanup(w.Close)

		tt := ui.NewTester(w.View(), 1280, 800)
		t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
		tt.SetLocale("en")
		tt.Advance(time.Second)

		capsule, ok := tt.Find("Home Agent Launcher")
		if !ok {
			t.Fatal("missing floating capsule")
		}
		if err := tt.Click("AI Assistant"); err != nil {
			t.Fatal(err)
		}

		// Mid-spring (60ms): dialog is already mounted and morphing from the capsule.
		tt.Advance(60 * time.Millisecond)
		mid, ok := tt.AccessNamed("AI Assistant")
		if !ok || mid.Role != ui.RoleDialog {
			t.Fatalf("missing assistant dialog during morph: %+v", mid)
		}
		if mid.Bounds.H <= capsule.H || mid.Bounds.H >= 520 {
			t.Fatalf("expected mid-spring height between capsule (%.1f) and target (520), got %+v", capsule.H, mid.Bounds)
		}

		// Settled (700ms total): lands crisply at exact target frame without lingering drift.
		tt.Advance(640 * time.Millisecond)
		settled, ok := tt.AccessNamed("AI Assistant")
		if !ok || settled.Role != ui.RoleDialog {
			t.Fatalf("missing settled assistant dialog: %+v", settled)
		}
		if settled.Bounds.W != 400 || settled.Bounds.H != 520 {
			t.Fatalf("expected exact settled size 400x520 after spring settle, got %+v", settled.Bounds)
		}
		if err := tt.Click("Start a new chat"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(60 * time.Millisecond)
		if current, ok := tt.AccessNamed("AI Assistant"); !ok || current.Bounds != settled.Bounds || w.homeAgent.floating.IsMorphing() {
			t.Fatalf("starting a chat should keep the open window settled: before=%+v after=%+v", settled.Bounds, current.Bounds)
		}
		assertReactiveClean(t, tt)
	})

	t.Run("GPU-cached morph stays free of per-frame relayout/shaping on open, close, maximize, and mid-close reopen", func(t *testing.T) {
		resetBigScreenPlatform(t)
		w := newAgentBrowser(t)
		t.Cleanup(w.Close)

		tt := ui.NewTester(w.View(), 1280, 800)
		t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
		tt.SetScale(2)
		tt.SetLocale("en")
		tt.Advance(time.Second)

		if err := tt.Click("AI Assistant"); err != nil {
			t.Fatal(err)
		}
		// Let the first mount/layout frame settle into the cached morph layer.
		tt.Advance(16 * time.Millisecond)
		if !w.homeAgent.floating.IsMorphing() {
			t.Fatal("expected morphActive=true during capsule-to-bubble spring")
		}

		// Subsequent mid-morph frames must not re-measure or re-shape text.
		before := tt.Stats()
		tt.Advance(120 * time.Millisecond)
		after := tt.Stats()
		if shaped := after.Shaped - before.Shaped; shaped > 0 {
			t.Fatalf("expected 0 text shaping during mid-morph frames, got %d", shaped)
		}
		if measured := after.Measured - before.Measured; measured > 0 {
			t.Fatalf("expected 0 text/layout re-measurements during mid-morph frames, got %d", measured)
		}

		// Finish open morph.
		tt.Advance(500 * time.Millisecond)
		if w.homeAgent.floating.IsMorphing() {
			t.Fatal("expected morphActive=false once open spring settles")
		}

		// Maximize triggers a smooth morph and settles taller.
		w.homeAgent.floating.Expanded.Set(true)
		tt.Frame()
		if !w.homeAgent.floating.IsMorphing() {
			t.Fatal("expected morphActive=true during maximize morph")
		}
		tt.Advance(600 * time.Millisecond)
		if w.homeAgent.floating.IsMorphing() {
			t.Fatal("expected morphActive=false once maximize spring settles")
		}
		expandedDlg, ok := tt.AccessNamed("AI Assistant")
		if !ok || expandedDlg.Bounds.H <= 520 {
			t.Fatalf("expected expanded dialog taller than 520, got %+v", expandedDlg)
		}

		// Escape collapses maximize; second Escape begins close morph back to capsule.
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(600 * time.Millisecond)
		tt.KeyPress(0, ui.KeyEscape)
		if !w.homeAgent.floating.IsClosing() || !w.homeAgent.floating.IsMorphing() {
			t.Fatalf("expected close morph active after Escape, closing=%v morphActive=%v",
				w.homeAgent.floating.IsClosing(), w.homeAgent.floating.IsMorphing())
		}

		// Mid-close morph frames stay completely free of text shaping / measurement.
		tt.Advance(16 * time.Millisecond)
		cBefore := tt.Stats()
		tt.Advance(100 * time.Millisecond)
		cAfter := tt.Stats()
		if shaped := cAfter.Shaped - cBefore.Shaped; shaped > 0 {
			t.Fatalf("expected 0 text shaping during close morph frames, got %d", shaped)
		}

		// Interrupting close mid-flight smoothly reverses back to open without jumping.
		w.openHomeAgent()
		tt.Frame()
		if w.homeAgent.floating.IsClosing() || !w.homeAgent.open.Peek() || !w.homeAgent.floating.IsMorphing() {
			t.Fatalf("expected interrupted close to resume opening morph cleanly: open=%v closing=%v morphActive=%v",
				w.homeAgent.open.Peek(), w.homeAgent.floating.IsClosing(), w.homeAgent.floating.IsMorphing())
		}
		tt.Advance(600 * time.Millisecond)
		if w.homeAgent.floating.IsMorphing() {
			t.Fatal("expected reopened spring to settle cleanly")
		}

		// Final close settles and restores the floating launcher capsule.
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(600 * time.Millisecond)
		if w.homeAgent.floating.IsClosing() || w.homeAgent.floating.IsMorphing() {
			t.Fatalf("expected close morph to settle cleanly: closing=%v morphActive=%v",
				w.homeAgent.floating.IsClosing(), w.homeAgent.floating.IsMorphing())
		}
		if _, ok := tt.Find("Home Agent Launcher"); !ok {
			t.Fatal("expected Home Agent Launcher to reappear after close morph settles")
		}
		assertReactiveClean(t, tt)
	})
}

func TestHomeAgentNativeTabLauncher(t *testing.T) {
	resetBigScreenPlatform(t)
	w := newAgentBrowser(t)
	t.Cleanup(w.Close)
	w.goos = "ios"
	w.homeAgent.now = func() time.Time { return time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local) }
	pending := 0
	w.deps.AgentApprovals = &AgentApprovals{Pending: func() int { return pending }}
	tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 402, 874)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale("en")
	checkLauncher := func(x, y float32, side ui.Side, greetingVisible bool) ui.Rect {
		t.Helper()
		tt.Advance(time.Second)
		got, ok := tt.Find("Home Agent Launcher")
		if !ok || got.Y != y || got.H != 44 {
			t.Fatalf("launcher = %+v, want Y=%g and height 44", got, y)
		}
		if (side == ui.SideLeft && got.X != x) || (side == ui.SideRight && got.X+got.W != x+44) {
			t.Fatalf("launcher = %+v, want dock-side anchor at X=%g", got, x)
		}
		icon, ok := tt.Find("Agent Launcher Icon")
		if !ok {
			t.Fatal("missing launcher icon")
		}
		assertDIPNear(t, "launcher icon center", icon.Center().X, x+22, 1)
		greeting, ok := tt.Find("Agent Greeting")
		if ok != greetingVisible || (!greetingVisible && got.W != 44) {
			t.Fatalf("launcher = %+v, greeting visible = %t, want greeting visible = %t", got, ok, greetingVisible)
		}
		if greetingVisible && ((side == ui.SideLeft && greeting.X < icon.X+icon.W) || (side == ui.SideRight && greeting.X+greeting.W > icon.X)) {
			t.Fatalf("greeting %+v should extend into content from icon %+v", greeting, icon)
		}
		return got
	}
	checkWindow := func(launcher ui.Rect, side ui.Side, bottom float32) {
		t.Helper()
		if err := tt.Click("AI Assistant"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		frame, ok := tt.Find("AI Assistant")
		if !ok || frame.Y+frame.H != bottom ||
			(side == ui.SideLeft && frame.X != launcher.X) ||
			(side == ui.SideRight && frame.X+frame.W != launcher.X+launcher.W) {
			t.Fatalf("window %+v should keep the dock-side edge of launcher %+v and bottom %g", frame, launcher, bottom)
		}
		if err := tt.Click("Close"); err != nil {
			t.Fatal(err)
		}
		if got := w.homeAgent.floating.MorphOrigin(); got != launcher {
			t.Fatalf("close animation targets %+v, want the launcher at %+v", got, launcher)
		}
		tt.Advance(time.Second)
	}

	tt.SetInsets(59, 0, 83, 0)
	checkLauncher(342, 739, ui.SideRight, true)
	w.nativeTabs.tabBarGeometry.Set(mobilebridge.TabBarGeometry{
		X: 21, Y: 791, Width: 360, Height: 62, ViewportWidth: 402, ViewportHeight: 874,
	})
	checkLauncher(337, 739, ui.SideRight, true)
	if !tt.HasText("Good morning") {
		t.Fatal("expected the time-based greeting on the phone")
	}
	tt.Resize(270, 874)
	if narrow := checkLauncher(210, 739, ui.SideRight, true); narrow.X < 16 {
		t.Fatalf("greeting capsule extends past the content margin: %+v", narrow)
	}
	tt.Resize(402, 874)
	tt.SetInsets(59, 0, 300, 0)
	if _, ok := tt.Find("Home Agent Launcher"); ok {
		t.Fatal("the keyboard should hide the floating launcher")
	}
	tt.SetInsets(59, 0, 83, 0)
	checkWindow(checkLauncher(337, 739, ui.SideRight, true), ui.SideRight, 783)

	tt.Resize(669, 951)
	w.nativeTabs.tabBarGeometry.Set(mobilebridge.TabBarGeometry{
		X: 96, Y: 868, Width: 410, Height: 62, ViewportWidth: 669, ViewportHeight: 951,
	})
	checkWindow(checkLauncher(609, 886, ui.SideRight, true), ui.SideRight, 860)

	tt.Resize(951, 669)
	tt.SetInsets(12, 88, 21, 0)
	tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	checkLauncher(803, 596, ui.SideRight, true)
	w.nativeTabs.tabBarGeometry.Set(mobilebridge.TabBarGeometry{
		X: 875, Y: 380, Width: 48, Height: 265, ViewportWidth: 951, ViewportHeight: 669,
	})
	checkWindow(checkLauncher(815, 601, ui.SideRight, true), ui.SideRight, 645)
	tt.SetInsets(12, 0, 21, 88)
	tt.SetReserved(ui.Reserved{VerticalBar: ui.SideLeft})
	w.nativeTabs.tabBarGeometry.Set(mobilebridge.TabBarGeometry{
		X: 28, Y: 380, Width: 48, Height: 265, ViewportWidth: 951, ViewportHeight: 669,
	})
	checkWindow(checkLauncher(92, 601, ui.SideLeft, true), ui.SideLeft, 645)
	checkLauncher(92, 601, ui.SideLeft, true)

	if err := tt.Click("Dismiss greeting"); err != nil {
		t.Fatal(err)
	}
	checkLauncher(92, 601, ui.SideLeft, false)

	pending = 2
	w.deps.AgentApprovals.Refresh()
	checkLauncher(92, 601, ui.SideLeft, false)
	if _, ok := tt.Find("Agent Approval Badge"); !ok {
		t.Fatal("expected a compact approval badge on the launcher")
	}
	assertReactiveClean(t, tt)
}

func TestHomeAgentMaximizedResizePersists(t *testing.T) {
	resetBigScreenPlatform(t)
	path := filepath.Join(t.TempDir(), "preferences.json")
	cfg, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyAgentWindowSize, ui.Size{Width: 410, Height: 470}); err != nil {
		t.Fatal(err)
	}

	mount := func() (*ui.Tester, func()) {
		t.Helper()
		w := newAgentBrowser(t)
		store, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		w.deps.Config = store
		tt := ui.NewTester(w.View(), 1280, 800)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.SetLocale("en")
		tt.Advance(time.Second)
		return tt, func() {
			tt.SetLocale("")
			tt.Close()
			w.Close()
		}
	}
	click := func(tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	frame := func(tt *ui.Tester) ui.Rect {
		t.Helper()
		dialog, ok := tt.AccessNamed("AI Assistant")
		if !ok || dialog.Role != ui.RoleDialog {
			t.Fatalf("missing assistant dialog: %+v", dialog)
		}
		return dialog.Bounds
	}

	var maximizedHeight float32
	func() {
		tt, closeWindow := mount()
		defer closeWindow()
		click(tt, "AI Assistant")
		if r := frame(tt); r.W != 410 || r.H != 470 {
			t.Fatalf("expected the saved normal size, got %+v", r)
		}
		click(tt, "Maximize")
		maximized := frame(tt)
		maximizedHeight = maximized.H
		if maximized.W != 410 || maximizedHeight <= 470 {
			t.Fatalf("expected the same width and full height, got %+v", maximized)
		}
		rightInset := 1280 - maximized.X - maximized.W
		if maximized.Y != rightInset || 800-maximized.Y-maximized.H != rightInset {
			t.Fatalf("expected top and bottom margins to match the right margin (%g), got %+v", rightInset, maximized)
		}

		left := ui.Point{X: maximized.X + 2, Y: maximized.Y + maximized.H/2}
		tt.Drag(left, ui.Point{X: left.X - 100, Y: left.Y + 30})
		wider := frame(tt)
		if wider.W != 510 || wider.H != maximizedHeight || wider.Y != maximized.Y || wider.X != maximized.X-100 {
			t.Fatalf("left-edge drag should widen the maximized dialog, got %+v", wider)
		}
		right := ui.Point{X: wider.X + wider.W - 2, Y: left.Y}
		tt.Drag(right, ui.Point{X: right.X - 30, Y: right.Y})
		if r := frame(tt); r.W != 480 || r.H != maximizedHeight || r.X != wider.X {
			t.Fatalf("right-edge drag should narrow the maximized dialog, got %+v", r)
		}

		click(tt, "Close")
		click(tt, "AI Assistant")
		if r := frame(tt); r.W != 480 || r.H != maximizedHeight {
			t.Fatalf("expected the dialog to reopen maximized at the resized width, got %+v", r)
		}
		assertReactiveClean(t, tt)
	}()

	tt, closeWindow := mount()
	defer closeWindow()
	click(tt, "AI Assistant")
	if r := frame(tt); r.W != 480 || r.H != maximizedHeight {
		t.Fatalf("expected the saved maximized geometry, got %+v", r)
	}
	click(tt, "Restore")
	if r := frame(tt); r.W != 480 || r.H != 470 {
		t.Fatalf("restoring should recover the normal height at the new width, got %+v", r)
	}
	store, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.Bool(config.KeyAgentWindowExpanded) {
		t.Fatal("restored state was not saved")
	}
	assertReactiveClean(t, tt)
}

func TestHomeAgentHistoryResponsive(t *testing.T) {
	resetBigScreenPlatform(t)
	w := newAgentBrowser(t)
	t.Cleanup(w.Close)
	svc, err := w.deps.EnsureAgent()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 14 {
		if _, err := svc.Store.CreateFreeChat(t.Context(), "beeplayer:home", fmt.Sprintf("Weekend plans %d", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(w.View(), 1280, 850)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale("en")
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	click("AI Assistant")
	checkHistory := func() ui.Rect {
		t.Helper()
		panel, hasPanel := tt.Find("AI Assistant")
		history, hasHistory := tt.Find("Agent Chat History")
		left := history.X - panel.X
		right := panel.X + panel.W - history.X - history.W
		if !hasPanel || !hasHistory || left < 12 || right < 12 {
			t.Fatalf("history should stay inside the assistant with margins on both sides: panel=%+v history=%+v", panel, history)
		}
		return history
	}
	click("History")
	initial := checkHistory()
	tt.KeyPress(0, ui.KeyEscape)
	tt.Advance(time.Second)
	panel, ok := tt.Find("AI Assistant")
	if !ok {
		t.Fatal("missing assistant dialog")
	}
	if initial.W >= panel.W-60 {
		t.Fatalf("short titles should leave room beside the popover: panel=%+v history=%+v", panel, initial)
	}
	edge := ui.Point{X: panel.X + 2, Y: panel.Center().Y}
	tt.Drag(edge, ui.Point{X: edge.X - 180, Y: edge.Y})
	tt.Advance(time.Second)
	click("History")
	if resized := checkHistory(); resized.W != initial.W {
		t.Fatalf("short titles should use the same width after widening the assistant: before=%+v after=%+v", initial, resized)
	}

	tt.KeyPress(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if _, err := svc.Store.CreateFreeChat(t.Context(), "beeplayer:home", "Recommendations for a weekend marathon of suspenseful science fiction films with unconventional endings"); err != nil {
		t.Fatal(err)
	}
	click("History")
	wide := checkHistory()
	if wide.W <= initial.W {
		t.Fatalf("history should use more room for a long title: before=%+v after=%+v", initial, wide)
	}
	if wide.H < 400 {
		t.Fatalf("history was too short for a long conversation list: %+v", wide)
	}

	tt.Resize(360, 450)
	tt.Advance(time.Second)
	narrow := checkHistory()
	if narrow.W >= wide.W || narrow.Y < 0 || narrow.Y+narrow.H > 450 || narrow.H >= wide.H {
		t.Fatalf("history did not fit the compact viewport: %+v", narrow)
	}
	entry := "Open history Weekend plans 14"
	if btn, ok := tt.Find(entry); !ok || btn.X+btn.W > narrow.X+narrow.W-8 {
		t.Fatalf("history entry does not fit in the compact history: %+v", btn)
	}
	if err := tt.RightClick(entry); err != nil {
		t.Fatal(err)
	}
	if tt.SystemMenu() == nil {
		t.Fatal("the compact history did not open the system menu")
	}
	tt.CloseMenu()
	assertReactiveClean(t, tt)
}
