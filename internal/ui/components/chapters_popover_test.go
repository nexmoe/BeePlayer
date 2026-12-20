package components

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestChaptersPopoverRenderActiveClickEmptyClampAndZeroRemakes(t *testing.T) {
	type playbackState struct {
		Pos      float64
		CurIdx   int
		Chapters []model.Chapter
	}

	chapters := []model.Chapter{
		{Index: 0, Title: "Opening Titles", Time: 0},
		{Index: 1, Title: "The Encounter", Time: 90},
		{Index: 2, Title: "", Time: 300}, // falls back to "Chapter 3"
	}

	snap := ui.NewSignalFunc(playbackState{
		Pos:      12.0,
		CurIdx:   0,
		Chapters: chapters,
	}, nil)
	open := ui.NewSignal(true)
	maxW := ui.NewSignal(float32(300))

	var selected []int
	hovered := false

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Start), s.Justify(s.End), s.Padding(16)).Children(func() {
			anchor := ui.ButtonBase().Label("Chapter Trigger").OnClick(func() {
				open.Set(!open.Peek())
			})
			anchor.Children(func() { ui.Text("Opening Titles") })

			ui.PopoverBase(anchor, open, func(panel ui.Element) {
				ChaptersPopoverContent(panel, ChaptersPopoverProps{
					Chapters:            func() []model.Chapter { return snap.Get().Chapters },
					CurrentChapterIndex: func() int { return snap.Get().CurIdx },
					Position:            func() float64 { return snap.Get().Pos },
					UseLiquidGlass:      func() bool { return true },
					MaxWidth:            maxW.Get,
					OnHover:             func(in bool) { hovered = in },
					OnSelectChapter: func(idx int) {
						selected = append(selected, idx)
						st := snap.Peek()
						st.CurIdx = idx
						for _, ch := range st.Chapters {
							if ch.Index == idx {
								st.Pos = ch.Time
								break
							}
						}
						snap.Set(st)
					},
				})
			}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 10, EdgeMargin: 8})
		})
	}, 420, 420)
	t.Cleanup(tt.Close)

	// Entrance animation settles cleanly with zero idle ticks.
	tt.Advance(400 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animations after ChaptersPopover entrance settled")
	}

	// Verify header, tabular count readout, titles (including fallback), and formatted timestamps.
	for _, want := range []string{
		"Chapters", "1 / 3",
		"Opening Titles", "00:00",
		"The Encounter", "01:30",
		"Chapter 3", "05:00",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected ChaptersPopover text %q, got %v", want, tt.Texts())
		}
	}

	// Verify active chapter renders Kubai Brand Blue (#5393FF) accent pixels.
	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil rendered frame")
	}
	bluePixels := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.B > 180 && c.G > 100 && c.R < 110 {
				bluePixels++
			}
		}
	}
	if bluePixels == 0 {
		t.Fatal("expected Kubai Brand Blue (#5393FF) active highlight pixels in ChaptersPopover")
	}

	// CRITICAL ZERO-FLICKER CHECK:
	// Hover "The Encounter", fire 5 consecutive live 10Hz Position ticks while hovering,
	// press down, fire 5 more consecutive live Position ticks (including crossing a chapter boundary!),
	// then release -> ZERO structural remakes and uninterrupted click delivery!
	rowRect, ok := tt.Find("The Encounter")
	if !ok {
		t.Fatal("chapter row 'The Encounter' not found")
	}
	rowPt := ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y + rowRect.H/2}
	tt.MoveTo(rowPt)
	tt.Frame()
	if !hovered {
		t.Fatal("expected OnHover(true) when hovering inside ChaptersPopover")
	}

	remakeMark := len(tt.Remakes())
	for i := 1; i <= 5; i++ {
		st := snap.Peek()
		st.Pos = 12.0 + float64(i)*0.1
		snap.Set(st)
		tt.Frame()
	}
	tt.Press(rowPt, 0)
	for i := 6; i <= 10; i++ {
		st := snap.Peek()
		// Cross into chapter 1 on tick 8 to ensure active-chapter switch also causes 0 remakes.
		if i >= 8 {
			st.Pos = 90.0 + float64(i-8)*0.1
			st.CurIdx = 1
		} else {
			st.Pos = 12.0 + float64(i)*0.1
		}
		snap.Set(st)
		tt.Frame()
	}
	tt.Release(rowPt)
	tt.Frame()

	for _, r := range tt.Remakes()[remakeMark:] {
		if r.Remade() {
			t.Fatalf("chapter rows remade during 10Hz playback Position ticks / click: %s made %d nodes (%s)", r.At, r.Made, r.Cause)
		}
	}
	if len(selected) != 1 || selected[0] != 1 {
		t.Fatalf("expected click on 'The Encounter' to fire OnSelectChapter(1), got %v", selected)
	}
	if !tt.HasText("2 / 3") {
		t.Fatalf("expected header count readout updated to '2 / 3', texts=%v", tt.Texts())
	}

	// Click fallback-named chapter 3 -> OnSelectChapter(2) and count updates to 3 / 3.
	if err := tt.Click("Chapter 3"); err != nil {
		t.Fatalf("click Chapter 3: %v", err)
	}
	if len(selected) != 2 || selected[1] != 2 || !tt.HasText("3 / 3") {
		t.Fatalf("after clicking Chapter 3: selected=%v texts=%v", selected, tt.Texts())
	}

	// Narrow stage clamping: clamp width via MaxWidth = stageW - 16.
	const narrowStageW = float32(260)
	maxW.Set(narrowStageW - 16)
	tt.Resize(narrowStageW, 420)
	tt.Frame()
	popRect, okPop := tt.Find("Chapters Popover")
	if !okPop {
		t.Fatal("Chapters Popover not found on narrow stage")
	}
	if popRect.W > narrowStageW-15.5 || popRect.X < -0.5 || popRect.X+popRect.W > narrowStageW+0.5 {
		t.Fatalf("expected Chapters Popover clamped to <= %.0f inside [0, %.0f], got %+v", narrowStageW-16, narrowStageW, popRect)
	}

	// Empty state renders cleanly when media has no chapters.
	st := snap.Peek()
	st.Chapters = nil
	st.CurIdx = -1
	snap.Set(st)
	tt.Frame()
	if !tt.HasText("No chapters available") {
		t.Fatalf("expected empty state text 'No chapters available', got %v", tt.Texts())
	}
	if tt.HasText("3 / 3") {
		t.Fatalf("expected count pill hidden in empty state, got %v", tt.Texts())
	}

	tt.Advance(400 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animations after settling")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestPopoverUnifiedTextRailAlignment(t *testing.T) {
	// firstGlyphXAfterIconSlot measures the actual painted left edge of the row's label
	// strictly to the right of the 16x16 leading icon slot (rowLeft + padX + iconSlot + 2).
	firstGlyphXAfterIconSlot := func(t *testing.T, tt *ui.Tester, rowLabel string, rowLeft float32, y0, y1 int) int {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("%s: expected non-nil rendered image", rowLabel)
		}
		b := img.Bounds()
		startX := max(b.Min.X, int(math.Ceil(float64(rowLeft+quickSettingsRowPadX+quickSettingsIconSlot+2))))
		endX := min(b.Max.X, startX+40)
		// Sample background reference right inside the gap between icon slot and label.
		bg := img.RGBAAt(startX, (y0+y1)/2)
		for x := startX; x < endX; x++ {
			for y := max(b.Min.Y, y0); y < min(b.Max.Y, y1); y++ {
				px := img.RGBAAt(x, y)
				dr := int(px.R) - int(bg.R)
				dg := int(px.G) - int(bg.G)
				db := int(px.B) - int(bg.B)
				if dr > 28 || dg > 28 || db > 28 {
					return x
				}
			}
		}
		t.Fatalf("%s: no rendered label glyph pixels found in x=[%d,%d) y=[%d,%d)", rowLabel, startX, endX, y0, y1)
		return -1
	}

	assertPaintedRail := func(t *testing.T, tt *ui.Tester, scope string, headerTextLabel string, rowLabels []string) {
		t.Helper()
		// 1. Exact layout rect of the header ui.Text element (not shadowed by a same-named button).
		headerRect, ok := tt.Find(headerTextLabel)
		if !ok {
			t.Fatalf("%s: header text %q not found", scope, headerTextLabel)
		}
		firstRowRect, ok := tt.Find(rowLabels[0])
		if !ok {
			t.Fatalf("%s: row %q not found", scope, rowLabels[0])
		}
		wantTextX := firstRowRect.X + quickSettingsRowPadX + quickSettingsIconSlot + quickSettingsRowGap
		if math.Abs(float64(headerRect.X-wantTextX)) > 0.5 {
			t.Fatalf("%s: header text %q leftX=%.2f, want exact rail %.2f (delta=%.2fpx > 0.5px)",
				scope, headerTextLabel, headerRect.X, wantTextX, math.Abs(float64(headerRect.X-wantTextX)))
		}

		// 2. Painted first-glyph X of header AND every row starts on the same unified text rail.
		headerGlyphX := firstGlyphXAfterIconSlot(t, tt, headerTextLabel, firstRowRect.X, int(headerRect.Y), int(headerRect.Y+headerRect.H))
		for _, lbl := range rowLabels {
			r, ok := tt.Find(lbl)
			if !ok {
				t.Fatalf("%s: row %q not found", scope, lbl)
			}
			glyphX := firstGlyphXAfterIconSlot(t, tt, lbl, r.X, int(r.Y), int(r.Y+r.H))
			// Allow <= 1px for natural font sidebearing differences between glyphs (e.g. 'P' vs 'O' vs 'L').
			if math.Abs(float64(glyphX-headerGlyphX)) > 1.5 {
				t.Fatalf("%s: painted label rail misaligned: %q glyphX=%d vs header %q glyphX=%d (delta=%dpx)",
					scope, lbl, glyphX, headerTextLabel, headerGlyphX, glyphX-headerGlyphX)
			}
		}
	}

	// 1. QuickSettingsPopover: Primary Subtitle submenu, Audio Track submenu, and Root rows
	// all share the exact same icon slot (16px) + padding (10px) + gap (9px) text rail.
	page := ui.NewSignal(QuickSettingsPagePrimarySub)
	ttQS := ui.NewTester(func() {
		panel := ui.Column()
		QuickSettingsPopoverContent(panel, QuickSettingsPopoverProps{
			Page:           page,
			UseLiquidGlass: func() bool { return true },
			AudioSummary:   func() string { return "English" },
			SubTracks: func() []model.Track {
				return []model.Track{{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en"}}
			},
			AudioTracks: func() []model.Track {
				return []model.Track{{ID: 1, Type: model.TrackAudio, Title: "Stereo", Lang: "en"}}
			},
			SID:                 func() int { return 1 },
			SubVisible:          func() bool { return true },
			ActiveAudioID:       func() int { return 1 },
			OnSelectPrimarySub:  func(int) {},
			OnSelectAudio:       func(int) {},
			OnLoadExternalSub:   func() {},
			OnSearchOnlineSub:   func() {},
			OnLoadExternalAudio: func() {},
		})
	}, 360, 460)
	t.Cleanup(ttQS.Close)
	ttQS.Advance(300 * time.Millisecond)

	assertPaintedRail(t, ttQS, "QuickSettings Primary Subtitle submenu",
		"Primary Subtitle",
		[]string{"Off", "English", "Load External Subtitle…", "Search Online Subtitles…"},
	)

	page.Set(QuickSettingsPageAudio)
	ttQS.Advance(300 * time.Millisecond)
	assertPaintedRail(t, ttQS, "QuickSettings Audio Track submenu",
		"Audio Track",
		[]string{"Off", "Stereo", "Load External Audio…"},
	)

	page.Set(QuickSettingsPageRoot)
	ttQS.Advance(300 * time.Millisecond)
	rootLabels := []string{
		"Primary Subtitle",
		"Secondary Subtitle",
		"Video Settings",
		"Audio Track",
		"Loop File",
		"Hardware Decoding",
		"Preferences…",
	}
	r0, ok0 := ttQS.Find(rootLabels[0])
	if !ok0 {
		t.Fatalf("root row %q not found", rootLabels[0])
	}
	baseRootGlyphX := firstGlyphXAfterIconSlot(t, ttQS, rootLabels[0], r0.X, int(r0.Y), int(r0.Y+r0.H))
	for _, lbl := range rootLabels[1:] {
		r, ok := ttQS.Find(lbl)
		if !ok {
			t.Fatalf("root row %q not found", lbl)
		}
		gx := firstGlyphXAfterIconSlot(t, ttQS, lbl, r.X, int(r.Y), int(r.Y+r.H))
		if math.Abs(float64(gx-baseRootGlyphX)) > 1.5 {
			t.Fatalf("QuickSettings Root rail misaligned: %q glyphX=%d vs %q glyphX=%d", lbl, gx, rootLabels[0], baseRootGlyphX)
		}
	}

	// 2. ChaptersPopover: header "Chapters" and every chapter row title share the exact same left text rail.
	ttCh := ui.NewTester(func() {
		panel := ui.Column()
		ChaptersPopoverContent(panel, ChaptersPopoverProps{
			Chapters: func() []model.Chapter {
				return []model.Chapter{
					{Index: 0, Title: "Prologue", Time: 0},
					{Index: 1, Title: "Main Story", Time: 120},
				}
			},
			Position:       func() float64 { return 10 },
			UseLiquidGlass: func() bool { return true },
		})
	}, 360, 460)
	t.Cleanup(ttCh.Close)
	ttCh.Advance(300 * time.Millisecond)

	assertPaintedRail(t, ttCh, "ChaptersPopover header & rows",
		"Chapters",
		[]string{"Prologue", "Main Story"},
	)

	if u := ttQS.Untracked(); len(u) > 0 {
		t.Errorf("QuickSettings untracked reads: %v", u)
	}
	if ow := ttQS.OwnedWrites(); len(ow) > 0 {
		t.Errorf("QuickSettings owned writes: %v", ow)
	}
	if u := ttCh.Untracked(); len(u) > 0 {
		t.Errorf("ChaptersPopover untracked reads: %v", u)
	}
	if ow := ttCh.OwnedWrites(); len(ow) > 0 {
		t.Errorf("ChaptersPopover owned writes: %v", ow)
	}
}
