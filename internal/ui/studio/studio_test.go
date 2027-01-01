package studio

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func assertNear(t *testing.T, name string, got, want, tol float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(tol) {
		t.Errorf("%s = %.2f DIP, want %.2f DIP (±%.2f)", name, got, want, tol)
	}
}

func TestStudioTokensAndConstants(t *testing.T) {
	if SidebarWidth != 236 {
		t.Errorf("SidebarWidth = %v, want 236", SidebarWidth)
	}
	if SidebarTopGap != 20 {
		t.Errorf("SidebarTopGap = %v, want 20", SidebarTopGap)
	}
	if SidebarInnerPadX != 10 {
		t.Errorf("SidebarInnerPadX = %v, want 10", SidebarInnerPadX)
	}
	if SidebarIconBoxSize != 20 {
		t.Errorf("SidebarIconBoxSize = %v, want 20", SidebarIconBoxSize)
	}
	if SidebarIconGap != 10 {
		t.Errorf("SidebarIconGap = %v, want 10", SidebarIconGap)
	}
	if DefaultControlsLeft != 20 {
		t.Errorf("DefaultControlsLeft = %v, want 20", DefaultControlsLeft)
	}
	if ContentPadX != 28 || CardBorderWidth != 1 || CardPadX != 16 || CardInnerRailX != 17 {
		t.Errorf("content/card constants mismatch: padX=%v border=%v cardPad=%v innerRail=%v",
			ContentPadX, CardBorderWidth, CardPadX, CardInnerRailX)
	}

	if got := SidebarOuterPadLeft(ui.TitleBar{ControlsLeft: 22}); got != 22 {
		t.Errorf("SidebarOuterPadLeft(22) = %v, want 22", got)
	}
	if got := SidebarOuterPadLeft(ui.TitleBar{ControlsLeft: 0}); got != DefaultControlsLeft {
		t.Errorf("SidebarOuterPadLeft(0) = %v, want %v", got, DefaultControlsLeft)
	}

	if NavTransition.Animation.Duration != 150*time.Millisecond || !NavTransition.Animation.Oklab {
		t.Errorf("NavTransition = %+v, want 150ms Oklab", NavTransition)
	}
	if RowTransition.Animation.Duration != 120*time.Millisecond || !RowTransition.Animation.Oklab {
		t.Errorf("RowTransition = %+v, want 120ms Oklab", RowTransition)
	}

	if ResolveDark(config.ThemeLight, true) {
		t.Error("ThemeLight should resolve to light even when OS is dark")
	}
	if !ResolveDark(config.ThemeDark, false) {
		t.Error("ThemeDark should resolve to dark even when OS is light")
	}
	if ResolveDark(config.ThemeSystem, false) || !ResolveDark(config.ThemeSystem, true) {
		t.Error("ThemeSystem should mirror OS dark mode")
	}
	if ResolveColors(config.ThemeLight, true).Dark {
		t.Error("ResolveColors(Light) returned dark palette")
	}
	if !ResolveColors(config.ThemeDark, false).Dark {
		t.Error("ResolveColors(Dark) returned light palette")
	}
	if ResolveTheme(config.ThemeLight, true) != LightUITheme {
		t.Error("ResolveTheme(Light) did not return LightUITheme")
	}
	if ResolveTheme(config.ThemeDark, false) != DarkUITheme {
		t.Error("ResolveTheme(Dark) did not return DarkUITheme")
	}
}

func TestStudioShellPrimitivesAlignment(t *testing.T) {
	const tol float32 = 0.5
	query := ui.NewSignal("")
	active := ui.NewSignal("home")
	colors := func() Colors { return LightColors }

	view := func() {
		c := ui.Current()
		tb := c.TitleBar()
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
		).Children(func() {
			SidebarContainer(tb, colors, SidebarOptions{
				ScrollLabel: "Studio Nav",
				Search: func() {
					SidebarSearchField(query, colors, SearchFieldOptions{
						Label:       "Studio Search",
						Placeholder: "Search",
						IconLabel:   "Studio Search Icon",
						ClearLabel:  "Clear",
					})
				},
			}, func() {
				SidebarGroupHeader("Library", true, colors, nil)
				SidebarNavRow(NavRowOptions{
					ID:       "home",
					Label:    "Home",
					Title:    "Home",
					Selected: func() bool { return active.Get() == "home" },
					OnClick:  func() { active.Set("home") },
					RenderIcon: func(hovered func() bool) ui.Element {
						return LayeredIconView(kubai.AppWindow(), AccentBlue, SidebarIconBoxSize, hovered)
					},
				}, colors)
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				HeaderBar(tb, colors, HeaderBarOptions{
					Label:      "Studio Header",
					TitleLabel: "Studio Page Title",
					Title:      func() string { return "Home" },
				})
				ui.Box().Style(s.Width(s.Fill), s.Padding(6, ContentPadX)).Children(func() {
					StudioCard("Studio Sample Card", colors, s.Padding(16), func() {
						ui.Text("Hello Studio")
					})
				})
			})
		})
	}

	tt := ui.NewTester(view, 900, 620)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 22})
	tt.Frame()

	searchRect, ok := tt.Find("Studio Search")
	if !ok {
		t.Fatal("Studio Search not found")
	}
	assertNear(t, "search.Left", searchRect.X, 22, tol)
	assertNear(t, "search.Top", searchRect.Y, 30+SidebarTopGap, tol)
	assertNear(t, "search.Right", searchRect.X+searchRect.W, SidebarWidth-1-22, tol)

	iconRect, ok := tt.Find("Studio Search Icon")
	if !ok {
		t.Fatal("Studio Search Icon not found")
	}
	assertNear(t, "searchIcon.Left", iconRect.X, 22+SidebarInnerPadX, tol)
	assertNear(t, "searchIcon.Width", iconRect.W, SidebarIconBoxSize, tol)

	pillInfo, ok := tt.AccessByRole(ui.RoleButton, "Home")
	if !ok {
		t.Fatal("Home nav button not found")
	}
	assertNear(t, "navPill.Left", pillInfo.UnclippedBounds.X, searchRect.X, tol)
	assertNear(t, "navPill.Right", pillInfo.UnclippedBounds.X+pillInfo.UnclippedBounds.W, searchRect.X+searchRect.W, tol)

	navIcon, ok := tt.Find("Sidebar Icon home")
	if !ok {
		t.Fatal("Sidebar Icon home not found")
	}
	assertNear(t, "navIcon.Left", navIcon.X, iconRect.X, tol)

	navLabel, ok := tt.Find("Sidebar Label home")
	if !ok {
		t.Fatal("Sidebar Label home not found")
	}
	assertNear(t, "navLabel.Left", navLabel.X, 22+SidebarInnerPadX+SidebarIconBoxSize+SidebarIconGap, tol)

	titleRect, ok := tt.Find("Studio Page Title")
	if !ok {
		t.Fatal("Studio Page Title not found")
	}
	assertNear(t, "pageTitle.Left", titleRect.X, SidebarWidth+ContentPadX+CardInnerRailX, tol)

	cardRect, ok := tt.Find("Studio Sample Card")
	if !ok {
		t.Fatal("Studio Sample Card not found")
	}
	assertNear(t, "card.Left", cardRect.X, SidebarWidth+ContentPadX, tol)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects: %s", strings.Join(se, "\n"))
	}
}

func TestHeaderBarFlushLeftOption(t *testing.T) {
	const tol float32 = 0.5
	colors := func() Colors { return LightColors }

	view := func() {
		c := ui.Current()
		tb := c.TitleBar()
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
		).Children(func() {
			SidebarContainer(tb, colors, SidebarOptions{ScrollLabel: "Flush Nav"}, func() {})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				HeaderBar(tb, colors, HeaderBarOptions{
					Label:      "Flush Header",
					TitleLabel: "Flush Page Title",
					Title:      func() string { return "Home" },
					FlushLeft:  true,
				})
			})
		})
	}

	tt := ui.NewTester(view, 900, 620)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	titleRect, ok := tt.Find("Flush Page Title")
	if !ok {
		t.Fatal("Flush Page Title not found")
	}
	assertNear(t, "flushTitle.Left", titleRect.X, SidebarWidth+ContentPadX, tol)
}

func TestBrandWordmarkAndSidebarHeader(t *testing.T) {
	const tol float32 = 0.5
	lightBmp := BrandWordmarkBitmap(false)
	darkBmp := BrandWordmarkBitmap(true)
	if lightBmp == nil {
		t.Fatal("light BrandWordmarkBitmap returned nil")
	}
	if lw, lh := lightBmp.Size(); lw == 0 || lh == 0 {
		t.Fatalf("light BrandWordmarkBitmap size = %dx%d, want non-zero", lw, lh)
	}
	if darkBmp == nil {
		t.Fatal("dark BrandWordmarkBitmap returned nil")
	}
	if dw, dh := darkBmp.Size(); dw == 0 || dh == 0 {
		t.Fatalf("dark BrandWordmarkBitmap size = %dx%d, want non-zero", dw, dh)
	}
	if lightBmp == darkBmp {
		t.Fatal("expected distinct bitmaps for light and dark wordmarks")
	}

	isDark := ui.NewSignal(false)
	colors := func() Colors {
		if isDark.Get() {
			return DarkColors
		}
		return LightColors
	}
	query := ui.NewSignal("")

	view := func() {
		c := ui.Current()
		tb := c.TitleBar()
		ui.Themed(LightUITheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
		).Children(func() {
			SidebarContainer(tb, colors, SidebarOptions{
				ScrollLabel: "Brand Nav",
				Header: func() {
					ui.Row().DragWindow().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
						BrandWordmark(colors, 24)
					})
				},
				Search: func() {
					SidebarSearchField(query, colors, SearchFieldOptions{
						Label:       "Brand Search",
						Placeholder: "Search",
					})
				},
			}, func() {})
		})
	}

	tt := ui.NewTester(view, 900, 620)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 22})
	tt.Frame()

	logoRect, ok := tt.Find("BeePlayer Brand Logo")
	if !ok {
		t.Fatal("BeePlayer Brand Logo not found")
	}
	searchRect, ok := tt.Find("Brand Search")
	if !ok {
		t.Fatal("Brand Search not found")
	}
	assertNear(t, "logo.Left", logoRect.X, 22, tol)
	assertNear(t, "logo.Left == search.Left", logoRect.X, searchRect.X, tol)
	assertNear(t, "logo.Top", logoRect.Y, 30+SidebarTopGap, tol)
	assertNear(t, "logo.Height", logoRect.H, 24, tol)
	assertNear(t, "logo->search gap", searchRect.Y-(logoRect.Y+logoRect.H), 18, tol)

	isDark.Set(true)
	tt.Frame()
	if _, ok := tt.Find("BeePlayer Brand Logo"); !ok {
		t.Fatal("BeePlayer Brand Logo missing after switching to dark theme")
	}

	appBmp := BrandAppIconBitmap()
	if appBmp == nil {
		t.Fatal("BrandAppIconBitmap returned nil")
	}
	if aw, ah := appBmp.Size(); aw == 0 || ah == 0 {
		t.Fatalf("BrandAppIconBitmap size = %dx%d, want non-zero", aw, ah)
	}
	appTester := ui.NewTester(func() {
		ui.Themed(DarkUITheme).Style(s.Width(80), s.Height(80), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			BrandAppIcon(40)
		})
	}, 80, 80)
	t.Cleanup(appTester.Close)
	appTester.Frame()
	appLogo, ok := appTester.Find("BeePlayer Brand Logo")
	if !ok {
		t.Fatal("BrandAppIcon BeePlayer Brand Logo not found")
	}
	assertNear(t, "appLogo.W", appLogo.W, 40, tol)
	assertNear(t, "appLogo.H", appLogo.H, 40, tol)

	lightLettering := BrandLetteringBitmap(false)
	darkLettering := BrandLetteringBitmap(true)
	if lightLettering == nil || darkLettering == nil {
		t.Fatal("BrandLetteringBitmap returned nil")
	}
	if lw, lh := lightLettering.Size(); lw == 0 || lh == 0 {
		t.Fatalf("light BrandLetteringBitmap size = %dx%d, want non-zero", lw, lh)
	}
	if dw, dh := darkLettering.Size(); dw == 0 || dh == 0 {
		t.Fatalf("dark BrandLetteringBitmap size = %dx%d, want non-zero", dw, dh)
	}
	if lightLettering == darkLettering {
		t.Fatal("expected distinct bitmaps for light and dark lettering")
	}

	letterTester := ui.NewTester(func() {
		ui.Themed(LightUITheme).Style(s.Width(200), s.Height(40), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
			BrandLettering(colors, 24)
		})
	}, 200, 40)
	t.Cleanup(letterTester.Close)
	isDark.Set(false)
	letterTester.Frame()
	letterRect, ok := letterTester.Find("BeePlayer Brand Lettering")
	if !ok {
		t.Fatal("BrandLettering BeePlayer Brand Lettering not found")
	}
	assertNear(t, "lettering.H", letterRect.H, 24, tol)
	assertNear(t, "lettering.W", letterRect.W, 24*brandLetteringAspect, tol)
	isDark.Set(true)
	letterTester.Frame()
	if _, ok := letterTester.Find("BeePlayer Brand Lettering"); !ok {
		t.Fatal("BeePlayer Brand Lettering missing after switching to dark theme")
	}
}

func TestBrandLetteringWithShadow(t *testing.T) {
	const tol float32 = 0.5
	shadowBmp := BrandLetteringShadowBitmap()
	if shadowBmp == nil {
		t.Fatal("BrandLetteringShadowBitmap returned nil")
	}
	sw, sh := shadowBmp.Size()
	wantW := brandLetteringMaskW + 2*brandLetteringShadowPad
	wantH := brandLetteringMaskH + 2*brandLetteringShadowPad
	if sw != wantW || sh != wantH {
		t.Fatalf("BrandLetteringShadowBitmap size = %dx%d, want %dx%d", sw, sh, wantW, wantH)
	}

	isDark := ui.NewSignal(true)
	showShadow := ui.NewSignal(false)
	colors := func() Colors {
		if isDark.Get() {
			return DarkColors
		}
		return LightColors
	}

	tt := ui.NewTester(func() {
		ui.Themed(DarkUITheme).Style(s.Width(200), s.Height(48), s.Background(s.Hex("#FFFFFF")), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			BrandLetteringWithShadow(colors, 24, showShadow.Get)
		})
	}, 200, 48)
	t.Cleanup(tt.Close)

	tt.Frame()
	rectOff, ok := tt.Find("BeePlayer Brand Lettering")
	if !ok {
		t.Fatal("BeePlayer Brand Lettering not found with shadow disabled")
	}
	assertNear(t, "lettering.H", rectOff.H, 24, tol)
	assertNear(t, "lettering.W", rectOff.W, 24*brandLetteringAspect, tol)
	noShadowPix := append([]byte(nil), tt.Image().Pix...)

	showShadow.Set(true)
	tt.Frame()
	rectOn, ok := tt.Find("BeePlayer Brand Lettering")
	if !ok {
		t.Fatal("BeePlayer Brand Lettering not found with shadow enabled")
	}
	assertNear(t, "lettering.shadow.H", rectOn.H, 24, tol)
	assertNear(t, "lettering.shadow.W", rectOn.W, 24*brandLetteringAspect, tol)
	if bytes.Equal(noShadowPix, tt.Image().Pix) {
		t.Fatal("expected shadow pixels around BrandLettering when shadow is enabled in dark mode")
	}

	// Verify light mode toggle renders cleanly and toggling shadow off restores baseline pixels.
	isDark.Set(false)
	tt.Frame()
	isDark.Set(true)
	showShadow.Set(false)
	tt.Frame()
	if !bytes.Equal(noShadowPix, tt.Image().Pix) {
		t.Fatal("expected pixels to match baseline after disabling shadow")
	}
}

func TestWindowsTitleBarInsetsAndShortcuts(t *testing.T) {
	// macOS: preserves baseTop and baseRight unchanged.
	top, right := DesktopHeaderInsets(ui.TitleBar{Height: 52, Left: 78, Right: 0, Bottom: 22}, ContentPadX, ContentPadX)
	assertNear(t, "mac.topPad", top, ContentPadX, 0.01)
	assertNear(t, "mac.rightPad", right, ContentPadX, 0.01)

	// Windows: right-side 138x32 caption buttons clear vertically (32+4=36) and keep rightPad flush.
	top, right = DesktopHeaderInsets(ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 32}, ContentPadX, ContentPadX)
	assertNear(t, "win.topPad", top, 36, 0.01)
	assertNear(t, "win.rightPad", right, ContentPadX, 0.01)

	// Synthetic right-side controls without Bottom fall back to horizontal clearance.
	top, right = DesktopHeaderInsets(ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 0}, ContentPadX, ContentPadX)
	assertNear(t, "winNoBottom.topPad", top, ContentPadX, 0.01)
	assertNear(t, "winNoBottom.rightPad", right, 138+ContentPadX, 0.01)

	// Platform-native shortcut formatting.
	if got := FormatShortcutForOS("darwin", true, false, "K"); got != "⌘K" {
		t.Fatalf("darwin Cmd+K = %q, want ⌘K", got)
	}
	if got := FormatShortcutForOS("windows", true, false, "K"); got != "Ctrl+K" {
		t.Fatalf("windows Cmd+K = %q, want Ctrl+K", got)
	}
	if got := FormatShortcutForOS("darwin", true, true, "O"); got != "⇧⌘O" {
		t.Fatalf("darwin Shift+Cmd+O = %q, want ⇧⌘O", got)
	}
	if got := FormatShortcutForOS("windows", true, true, "O"); got != "Ctrl+Shift+O" {
		t.Fatalf("windows Shift+Cmd+O = %q, want Ctrl+Shift+O", got)
	}
	if got := FormatShortcutForOS("darwin", false, true, "L"); got != "⇧L" {
		t.Fatalf("darwin Shift+L = %q, want ⇧L", got)
	}
	if got := FormatShortcutForOS("windows", false, true, "L"); got != "Shift+L" {
		t.Fatalf("windows Shift+L = %q, want Shift+L", got)
	}

	// Standalone SidebarContainer avoids macOS traffic-light spacer when controls are on the right (Windows).
	query := ui.NewSignal("")
	colors := func() Colors { return DarkColors }
	tt := ui.NewTester(func() {
		tb := ui.Current().TitleBar()
		ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill), s.Direction(s.Horizontal)).Children(func() {
			SidebarContainer(tb, colors, SidebarOptions{
				ScrollLabel: "Win Nav",
				Search: func() {
					SidebarSearchField(query, colors, SearchFieldOptions{Label: "Win Search", Placeholder: "Search"})
				},
			}, func() {})
		})
	}, 900, 620)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 32})
	tt.Frame()

	searchRect, ok := tt.Find("Win Search")
	if !ok {
		t.Fatal("Win Search not found")
	}
	assertNear(t, "win standalone sidebar search.Top", searchRect.Y, DefaultControlsLeft, 0.5)
}

func TestCustomWindowControlsBeforeWindowIsAvailable(t *testing.T) {
	tt := ui.NewTester(func() {
		WindowControls(WindowControlsOptions{
			Window:    func() *mygo.Window { return nil },
			ForceShow: true,
		})
	}, 480, 120)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, label := range []string{"Minimize Window", "Close Window", "Maximize Window"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
	}
	tt.Frame()
	if _, ok := tt.Find("Maximize Window"); !ok {
		t.Fatal("the button switched to Restore even though no window was maximized")
	}
}

func TestCustomWindowControlsBehaviorAndSnapLayout(t *testing.T) {
	if !ShowCustomWindowControls("windows", ui.TitleBar{}) {
		t.Fatal("expected ShowCustomWindowControls(windows, empty) == true")
	}
	if ShowCustomWindowControls("windows", ui.TitleBar{Height: 32, Right: 138, Bottom: 32}) {
		t.Fatal("expected ShowCustomWindowControls == false when native right controls are present")
	}
	if ShowCustomWindowControls("darwin", ui.TitleBar{}) {
		t.Fatal("expected ShowCustomWindowControls(darwin, empty) == false")
	}

	var (
		minCount    int
		maxCount    int
		unmaxCount  int
		closeCount  int
		isMax       bool
		onMaxCB     func()
		onUnmaxCB   func()
		immersiveOn = ui.NewSignal(false)
	)
	actions := WindowControlActions{
		Minimize:    func() { minCount++ },
		Maximize:    func() { maxCount++; isMax = true },
		Unmaximize:  func() { unmaxCount++; isMax = false },
		Close:       func() { closeCount++ },
		IsMaximized: func() bool { return isMax },
		OnMaximize: func(fn func()) func() {
			onMaxCB = fn
			return func() { onMaxCB = nil }
		},
		OnUnmaximize: func(fn func()) func() {
			onUnmaxCB = fn
			return func() { onUnmaxCB = nil }
		},
	}

	tt := ui.NewTester(func() {
		ui.Themed(DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				WindowControls(WindowControlsOptions{
					Actions:     actions,
					Colors:      func() Colors { return DarkColors },
					Immersive:   immersiveOn.Get,
					ShowDivider: true,
					ForceShow:   true,
				})
			})
		})
	}, 480, 120)
	t.Cleanup(tt.Close)
	tt.Frame()

	minRect, okMin := tt.Find("Minimize Window")
	maxRect, okMax := tt.Find("Maximize Window")
	closeRect, okClose := tt.Find("Close Window")
	if !okMin || !okMax || !okClose {
		t.Fatalf("missing custom window buttons: min=%v max=%v close=%v", okMin, okMax, okClose)
	}
	if !(minRect.X < maxRect.X && maxRect.X < closeRect.X) {
		t.Fatalf("expected left-to-right Minimize -> Maximize -> Close order, got min=%+v max=%+v close=%+v", minRect, maxRect, closeRect)
	}

	// Windows 11 Snap Layouts rect must match the Maximize button bounds.
	snapRect := tt.MaximizeButton()
	assertNear(t, "snap.X", snapRect.X, maxRect.X, 0.5)
	assertNear(t, "snap.Y", snapRect.Y, maxRect.Y, 0.5)
	assertNear(t, "snap.W", snapRect.W, maxRect.W, 0.5)
	assertNear(t, "snap.H", snapRect.H, maxRect.H, 0.5)

	if err := tt.Click("Minimize Window"); err != nil {
		t.Fatalf("click Minimize Window: %v", err)
	}
	if minCount != 1 {
		t.Fatalf("minCount = %d, want 1", minCount)
	}

	if err := tt.Click("Maximize Window"); err != nil {
		t.Fatalf("click Maximize Window: %v", err)
	}
	tt.Frame()
	if maxCount != 1 {
		t.Fatalf("maxCount = %d, want 1", maxCount)
	}
	if _, ok := tt.Find("Restore Window"); !ok {
		t.Fatal("expected Maximize Window label to switch to Restore Window after maximizing")
	}

	if err := tt.Click("Restore Window"); err != nil {
		t.Fatalf("click Restore Window: %v", err)
	}
	tt.Frame()
	if unmaxCount != 1 {
		t.Fatalf("unmaxCount = %d, want 1", unmaxCount)
	}
	if _, ok := tt.Find("Maximize Window"); !ok {
		t.Fatal("expected Restore Window label to switch back to Maximize Window after restoring")
	}

	// External OS maximize/unmaximize events update button state cleanly.
	if onMaxCB != nil {
		isMax = true
		onMaxCB()
		tt.Frame()
		if _, ok := tt.Find("Restore Window"); !ok {
			t.Fatal("expected OnMaximize callback to update button to Restore Window")
		}
	}
	if onUnmaxCB != nil {
		isMax = false
		onUnmaxCB()
		tt.Frame()
		if _, ok := tt.Find("Maximize Window"); !ok {
			t.Fatal("expected OnUnmaximize callback to update button to Maximize Window")
		}
	}

	// Immersive frosted capsule treatment renders cleanly without reactivity errors.
	immersiveOn.Set(true)
	tt.Frame()
	if err := tt.Click("Close Window"); err != nil {
		t.Fatalf("click Close Window: %v", err)
	}
	if closeCount != 1 {
		t.Fatalf("closeCount = %d, want 1", closeCount)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %s", strings.Join(ow, "\n"))
	}
}
