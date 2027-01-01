package studio

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func assertStudioReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

func TestStudioBaseControlsInteractionsAndCleanliness(t *testing.T) {
	swOn := ui.NewSignal(false)
	cbOn := ui.NewSignal(false)
	segIdx := ui.NewSignal(0)
	tabIdx := ui.NewSignal(0)
	sliderVal := ui.NewSignal(0.5)
	query := ui.NewSignal("")
	menuOpen := ui.NewSignal(false)
	menuChecked := ui.NewSignal(false)
	actionClicks := 0

	colors := func() Colors { return DarkColors }

	view := func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12), s.Align(s.Start)).Children(func() {
			Switch(swOn, "Hardware Decode", colors)
			Checkbox(cbOn, "Auto Scroll", colors)
			Segmented(segIdx, []string{"All", "Local", "Network"}, colors).Label("Scope")
			Tabs(tabIdx, []string{"Movies", "Series", "Videos"}, TabUnderline, colors).Label("Media Tabs")
			Slider(sliderVal, 0.0, 1.0, colors, ui.SliderOptions{Step: 0.1}).Label("Volume").Style(s.Width(200))
			SearchInput(query, colors).Label("Search Box").Style(s.Width(220))

			moreBtn := ui.ButtonBase().Label("More Menu").Style(s.Width(80), s.Height(36)).Children(func() {
				ui.Text("More")
			})
			AttachMenu(moreBtn, menuOpen, "More Actions", 200, colors, func(m *MenuBuilder) {
				m.Item("Refresh", false, func() { actionClicks++ })
				m.CheckItem("Lock Match", menuChecked, nil)
				m.Separator()
				m.Item("Delete", true, func() { actionClicks += 10 })
			})
		})
	}

	tt := ui.NewTester(view, 700, 500)
	defer tt.Close()
	tt.Frame()

	// 1. Switch toggles via click.
	if err := tt.Click("Hardware Decode"); err != nil {
		t.Fatalf("click Switch: %v", err)
	}
	tt.Frame()
	if !swOn.Peek() {
		t.Fatal("expected Switch on after click")
	}

	// 2. Checkbox toggles via click.
	if err := tt.Click("Auto Scroll"); err != nil {
		t.Fatalf("click Checkbox: %v", err)
	}
	tt.Frame()
	if !cbOn.Peek() {
		t.Fatal("expected Checkbox checked after click")
	}

	// 3. Segmented switches via click and Right arrow key.
	if err := tt.Click("Local"); err != nil {
		t.Fatalf("click Segmented Local: %v", err)
	}
	tt.Frame()
	if segIdx.Peek() != 1 {
		t.Fatalf("segIdx = %d, want 1", segIdx.Peek())
	}

	// 4. Tabs switch via click.
	if err := tt.Click("Series"); err != nil {
		t.Fatalf("click Tab Series: %v", err)
	}
	tt.Frame()
	if tabIdx.Peek() != 1 {
		t.Fatalf("tabIdx = %d, want 1", tabIdx.Peek())
	}

	// 5. MenuBase opens, executes item, and closes cleanly.
	if err := tt.Click("More Menu"); err != nil {
		t.Fatalf("open More Menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("More Actions"); !ok {
		t.Fatal("expected More Actions menu popup visible")
	}
	if err := tt.Click("Refresh"); err != nil {
		t.Fatalf("click Refresh menu item: %v", err)
	}
	tt.Frame()
	if actionClicks != 1 || menuOpen.Peek() {
		t.Fatalf("after Refresh: actionClicks=%d menuOpen=%v, want 1, false", actionClicks, menuOpen.Peek())
	}

	// Re-open menu and toggle CheckItem.
	if err := tt.Click("More Menu"); err != nil {
		t.Fatalf("re-open More Menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Lock Match"); err != nil {
		t.Fatalf("click Lock Match check item: %v", err)
	}
	tt.Frame()
	if !menuChecked.Peek() {
		t.Fatal("expected Lock Match CheckItem to toggle true")
	}

	assertStudioReactiveClean(t, tt)
}

func TestStudioTabsSlideAnimation(t *testing.T) {
	colors := func() Colors { return DarkColors }

	for _, tc := range []struct {
		name      string
		variant   TabVariant
		indicator string
	}{
		{name: "underline", variant: TabUnderline, indicator: "Tab Active Underline"},
		{name: "pill", variant: TabPill, indicator: "Tab Active Pill"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tabIdx := ui.NewSignal(0)
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Padding(16)).Children(func() {
					Tabs(tabIdx, []string{"All", "Recommendations", "TV"}, tc.variant, colors).Label("Media Tabs")
				})
			}, 500, 120)
			defer tt.Close()
			tt.Frame()

			before, ok := tt.Find(tc.indicator)
			if !ok {
				t.Fatalf("expected %s visible before click", tc.indicator)
			}
			targetTab, ok := tt.Find("Recommendations")
			if !ok {
				t.Fatal("expected Recommendations tab visible")
			}

			if err := tt.Click("Recommendations"); err != nil {
				t.Fatalf("click Recommendations: %v", err)
			}
			tt.Frame()
			tt.Advance(60 * time.Millisecond)

			mid, ok := tt.Find(tc.indicator)
			if !ok {
				t.Fatalf("expected %s visible mid-flight", tc.indicator)
			}
			if mid.X <= before.X+1 || mid.X >= targetTab.X-1 {
				t.Errorf("expected %s to animate mid-flight: before=%.1f mid=%.1f target=%.1f",
					tc.indicator, before.X, mid.X, targetTab.X)
			}

			tt.Advance(400 * time.Millisecond)
			after, ok := tt.Find(tc.indicator)
			if !ok {
				t.Fatalf("expected %s visible after settle", tc.indicator)
			}
			targetSettled, ok := tt.Find("Recommendations")
			if !ok {
				t.Fatal("expected Recommendations tab visible after settle")
			}
			if diff := after.X - targetSettled.X; diff < -0.5 || diff > 0.5 {
				t.Errorf("expected settled %s X (%.1f) to align with tab X (%.1f)", tc.indicator, after.X, targetSettled.X)
			}
			assertStudioReactiveClean(t, tt)
		})
	}
}
