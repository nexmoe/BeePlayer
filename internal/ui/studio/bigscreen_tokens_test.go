package studio

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestBigScreenLayoutTokensLegibilityAndInvariants(t *testing.T) {
	desktop := ResolveLayoutTokens(false, 1280)
	if desktop.BigScreen {
		t.Fatal("expected DesktopLayoutTokens BigScreen=false")
	}
	if desktop.Space.PagePadX != ContentPadX {
		t.Fatalf("desktop PagePadX = %v, want %v", desktop.Space.PagePadX, ContentPadX)
	}
	if desktop.Rail.Width != 80 || desktop.Rail.Radius != 9999 {
		t.Fatalf("desktop Rail = %+v, want Width=80 Radius=9999", desktop.Rail)
	}

	for _, vw := range []float32{0, 1280, 1440, 1920, 2560} {
		tk := ResolveLayoutTokens(true, vw)
		if !tk.BigScreen {
			t.Fatalf("vw=%v: expected BigScreen=true", vw)
		}

		// 10-foot typography floors (zero readable text below 14pt).
		if tk.Type.Badge < 14 {
			t.Errorf("vw=%v: Type.Badge = %v, want >= 14pt", vw, tk.Type.Badge)
		}
		if tk.Type.Meta < 16 {
			t.Errorf("vw=%v: Type.Meta = %v, want >= 16pt", vw, tk.Type.Meta)
		}
		if tk.Type.Body < 18 {
			t.Errorf("vw=%v: Type.Body = %v, want >= 18pt", vw, tk.Type.Body)
		}
		if tk.Type.Control < 18 {
			t.Errorf("vw=%v: Type.Control = %v, want >= 18pt", vw, tk.Type.Control)
		}
		if tk.Type.CardTitle < 20 {
			t.Errorf("vw=%v: Type.CardTitle = %v, want >= 20pt", vw, tk.Type.CardTitle)
		}
		if tk.Type.SectionTitle < 26 {
			t.Errorf("vw=%v: Type.SectionTitle = %v, want >= 26pt", vw, tk.Type.SectionTitle)
		}
		if tk.Type.PageTitle < 34 {
			t.Errorf("vw=%v: Type.PageTitle = %v, want >= 34pt", vw, tk.Type.PageTitle)
		}
		if tk.Type.DisplayHero < 54 {
			t.Errorf("vw=%v: Type.DisplayHero = %v, want >= 54pt", vw, tk.Type.DisplayHero)
		}

		// Single horizontal alignment axis & non-colliding shelf bleeds.
		if tk.Space.PagePadX != 48 {
			t.Errorf("vw=%v: Space.PagePadX = %v, want 48", vw, tk.Space.PagePadX)
		}
		if tk.Space.ShelfBleedBottom >= tk.Space.SectionGap {
			t.Errorf("vw=%v: ShelfBleedBottom (%v) must be strictly < SectionGap (%v)", vw, tk.Space.ShelfBleedBottom, tk.Space.SectionGap)
		}

		// Fixed rail width, full-pill 9999 radius, & generous 10-foot tiles.
		if tk.Rail.Width <= tk.Rail.TileSize || tk.Rail.TileSize < 62 || tk.Rail.IconSize < 28 || tk.Rail.IconSize >= tk.Rail.TileSize || tk.Rail.Radius != 9999 {
			t.Errorf("vw=%v: unexpected rail tokens %+v", vw, tk.Rail)
		}

		// 10-foot card proportions & non-clipping spotlight strip.
		if tk.Card.PosterWidth < 212 || tk.Card.PosterWidth > 248 {
			t.Errorf("vw=%v: Card.PosterWidth = %v, want [212..248]", vw, tk.Card.PosterWidth)
		}
		if tk.Card.VideoWidth < 340 {
			t.Errorf("vw=%v: Card.VideoWidth = %v, want >= 340", vw, tk.Card.VideoWidth)
		}
		if tk.Card.SpotlightStripH < tk.Card.SpotlightH+30 {
			t.Errorf("vw=%v: SpotlightStripH (%v) must be >= SpotlightH + 30 (%v)", vw, tk.Card.SpotlightStripH, tk.Card.SpotlightH+30)
		}
		if tk.Card.SpotlightH != tk.Card.PosterWidth*1.5 {
			t.Errorf("vw=%v: SpotlightH (%v) must match 2:3 poster cover height (%v)", vw, tk.Card.SpotlightH, tk.Card.PosterWidth*1.5)
		}
		if tk.Card.SpotlightInactiveW != tk.Card.PosterWidth {
			t.Errorf("vw=%v: SpotlightInactiveW (%v) must match PosterWidth (%v)", vw, tk.Card.SpotlightInactiveW, tk.Card.PosterWidth)
		}
		if tk.Card.HeroEditorialMinH < 210 {
			t.Errorf("vw=%v: HeroEditorialMinH = %v, want >= 210", vw, tk.Card.HeroEditorialMinH)
		}

		// Ensure lifted artwork fits inside the shelf bleed.
		if tk.Focus.RingWidth < 2 || tk.Focus.LiftY >= 0 || tk.Card.SpotlightH*(BigScreenFocusScale-1)/2-tk.Focus.LiftY > tk.Space.ShelfBleedTop {
			t.Errorf("vw=%v: invisible or clipped focus treatment %+v", vw, tk.Focus)
		}
		if tk.OSC.PlayBtnSize <= tk.OSC.BtnSize || tk.OSC.BtnSize < 48 || tk.OSC.TimeFontSize < 20 || tk.OSC.ChapterFontSize < 18 {
			t.Errorf("vw=%v: undersized playback controls %+v", vw, tk.OSC)
		}
		if tk.OSC.ScrubberIdleH != 6 || tk.OSC.ScrubberFocusH != 11 || tk.OSC.PadX != 48 || tk.OSC.PadBottom != 34 {
			t.Errorf("vw=%v: unexpected OSC scrubber/pad tokens %+v", vw, tk.OSC)
		}
		if tk.Settings.SidebarWidth < 300 || tk.Settings.SectionFontSize < 24 || tk.Settings.TitleFontSize < 20 || tk.Settings.DescFontSize < 16 || tk.Settings.RowMinHeight < 64 || tk.Settings.PadX != 48 {
			t.Errorf("vw=%v: unexpected Settings tokens %+v", vw, tk.Settings)
		}
		if tk.GlyphPill.Height < tk.GlyphPill.KeySize+16 || tk.GlyphPill.KeySize < 28 || tk.GlyphPill.KeyFontSize < 14 || tk.GlyphPill.LabelFontSize < 15 {
			t.Errorf("vw=%v: unexpected GlyphPill tokens %+v", vw, tk.GlyphPill)
		}
	}

	// Verify smooth scaling with viewport width.
	p1280 := BigScreenLayoutTokens(1280).Card.PosterWidth
	p1440 := BigScreenLayoutTokens(1440).Card.PosterWidth
	p1920 := BigScreenLayoutTokens(1920).Card.PosterWidth
	if !(p1280 <= p1440 && p1440 <= p1920) {
		t.Errorf("expected monotonic PosterWidth scaling: 1280=%v, 1440=%v, 1920=%v", p1280, p1440, p1920)
	}
	if def := BigScreenLayoutTokens(0).Card.PosterWidth; def != p1440 {
		t.Errorf("default viewport poster width = %v, want same as TV baseline (%v)", def, p1440)
	}
}

func TestSuppressFocusRingTheme(t *testing.T) {
	if got := SuppressFocusRingTheme(LightUITheme, false); got != LightUITheme {
		t.Fatal("desktop mode must return original LightUITheme unchanged")
	}
	if got := SuppressFocusRingTheme(DarkUITheme, false); got != DarkUITheme {
		t.Fatal("desktop mode must return original DarkUITheme unchanged")
	}

	lightOrigFocus := LightUITheme.Focus
	lightBS := SuppressFocusRingTheme(LightUITheme, true)
	if lightBS == LightUITheme {
		t.Fatal("big screen mode must clone theme before clearing Focus")
	}
	if lightBS.Focus != s.Transparent {
		t.Fatalf("big screen LightUITheme.Focus = %+v, want s.Transparent", lightBS.Focus)
	}
	if LightUITheme.Focus != lightOrigFocus {
		t.Fatal("SuppressFocusRingTheme mutated original LightUITheme")
	}

	darkOrigFocus := DarkUITheme.Focus
	darkBS := SuppressFocusRingTheme(DarkUITheme, true)
	if darkBS == DarkUITheme {
		t.Fatal("big screen mode must clone theme before clearing Focus")
	}
	if darkBS.Focus != s.Transparent {
		t.Fatalf("big screen DarkUITheme.Focus = %+v, want s.Transparent", darkBS.Focus)
	}
	if DarkUITheme.Focus != darkOrigFocus {
		t.Fatal("SuppressFocusRingTheme mutated original DarkUITheme")
	}
}
