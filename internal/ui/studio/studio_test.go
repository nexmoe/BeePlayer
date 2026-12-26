package studio

import (
	"math"
	"strings"
	"testing"
	"time"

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
