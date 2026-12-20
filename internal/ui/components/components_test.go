package components

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func TestIconButtonClickActiveAndGlass(t *testing.T) {
	clicked := 0
	active := ui.NewSignal(false)
	useGlass := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(16), s.Gap(8)).Children(func() {
			IconButton(IconButtonOptions{
				Icon:           theme.Icon("play"),
				Label:          "Play Media",
				Tooltip:        "Play",
				ActiveFunc:     active.Get,
				Glass:          true,
				UseLiquidGlass: useGlass.Get,
				OnClick: func() {
					clicked++
					active.Set(!active.Peek())
				},
			})
		})
	}, 240, 120)
	t.Cleanup(tt.Close)

	if err := tt.Click("Play Media"); err != nil {
		t.Fatalf("click Play Media: %v", err)
	}
	if clicked != 1 || !active.Peek() {
		t.Fatalf("expected clicked=1 active=true, got clicked=%d active=%v", clicked, active.Peek())
	}

	// Switch to frosted blur fallback and re-render cleanly.
	useGlass.Set(false)
	tt.Frame()
	if err := tt.Click("Play Media"); err != nil {
		t.Fatalf("second click: %v", err)
	}
	if clicked != 2 || active.Peek() {
		t.Fatalf("expected clicked=2 active=false, got clicked=%d active=%v", clicked, active.Peek())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestPlaySliderMathAndLoopKnobPriority(t *testing.T) {
	// SliderValueAtX <-> SliderXForValue roundtrip
	for _, sec := range []float64{0, 25, 50, 100} {
		x := SliderXForValue(sec, 100, 200)
		got := SliderValueAtX(x, 200, 100)
		if math.Abs(got-sec) > 0.01 {
			t.Errorf("roundtrip sec=%v -> x=%v -> got=%v", sec, x, got)
		}
	}

	// Chapter lookup
	chapters := []model.Chapter{
		{Index: 0, Title: "Intro", Time: 0},
		{Index: 1, Title: "Act I", Time: 30},
		{Index: 2, Title: "Finale", Time: 90},
	}
	if ch, ok := ChapterAtTime(chapters, 45); !ok || ch.Title != "Act I" {
		t.Fatalf("expected Act I at 45s, got %+v ok=%v", ch, ok)
	}
	if ch, ok := ChapterAtTime(chapters, 95); !ok || ch.Title != "Finale" {
		t.Fatalf("expected Finale at 95s, got %+v ok=%v", ch, ok)
	}

	// Overlapping knob priority: Play > LoopB > LoopA (IINA PlaySliderLoopKnob parity)
	xAt50 := SliderXForValue(50, 100, 300)
	if target := HitTestSliderKnob(xAt50, 300, 100, 50, 50, 50, model.LoopBSet); target != SliderDragPlay {
		t.Errorf("expected SliderDragPlay when all 3 overlap, got %v", target)
	}
	if target := HitTestSliderKnob(xAt50, 300, 100, 10, 50, 50, model.LoopBSet); target != SliderDragLoopB {
		t.Errorf("expected SliderDragLoopB over LoopA when overlapping, got %v", target)
	}
	xAt30 := SliderXForValue(30, 100, 300)
	if target := HitTestSliderKnob(xAt30, 300, 100, 80, 30, 60, model.LoopBSet); target != SliderDragLoopA {
		t.Errorf("expected SliderDragLoopA at 30s, got %v", target)
	}
}

func TestPlaySliderInteractionSeekHoverAndLoopDrag(t *testing.T) {
	pos := ui.NewSignal(20.0)
	dur := ui.NewSignal(100.0)
	buf := ui.NewSignal(65.0)
	loopStatus := ui.NewSignal(model.LoopBSet)
	loopA := ui.NewSignal(30.0)
	loopB := ui.NewSignal(75.0)
	exactSeek := ui.NewSignal(true)

	var soughtSec float64
	var soughtExact bool
	var hoverSec float64
	hoverCount := 0
	hoverExited := false
	scrubStarts, scrubEnds := 0, 0
	var movedLoopB float64

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			PlaySlider(PlaySliderProps{
				Position:     pos.Get,
				Duration:     dur.Get,
				Buffered:     buf.Get,
				ShowChapters: func() bool { return true },
				Chapters: func() []model.Chapter {
					return []model.Chapter{
						{Index: 0, Title: "Start", Time: 0},
						{Index: 1, Title: "Middle", Time: 50},
					}
				},
				LoopStatus:    loopStatus.Get,
				ABLoopA:       loopA.Get,
				ABLoopB:       loopB.Get,
				ExactSeek:     exactSeek.Get,
				OnScrubStart:  func() { scrubStarts++ },
				OnScrubEnd:    func() { scrubEnds++ },
				OnSeek:        func(sec float64, exact bool) { soughtSec = sec; soughtExact = exact; pos.Set(sec) },
				OnLoopAChange: func(sec float64) { loopA.Set(sec) },
				OnLoopBChange: func(sec float64) { movedLoopB = sec; loopB.Set(sec) },
				OnHover:       func(sec float64, _ float32) { hoverSec = sec; hoverCount++ },
				OnHoverExit:   func() { hoverExited = true },
			})
		})
	}, 360, 80)
	t.Cleanup(tt.Close)

	box, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("Playback Position slider not found")
	}

	// Hover midpoint -> emits OnHover near 50s
	mid := ui.Point{X: box.X + box.W*0.5, Y: box.Y + box.H/2}
	tt.MoveTo(mid)
	if hoverCount == 0 || math.Abs(hoverSec-50) > 3 {
		t.Fatalf("expected hover near 50s, got count=%d sec=%.2f", hoverCount, hoverSec)
	}

	// Click at 50% -> emits exact seek
	tt.ClickAt(mid)
	if !soughtExact || math.Abs(soughtSec-50) > 3 || scrubStarts != 1 || scrubEnds != 1 {
		t.Fatalf("expected exact seek ~50s (scrubs 1/1), got sec=%.2f exact=%v scrubs=%d/%d", soughtSec, soughtExact, scrubStarts, scrubEnds)
	}

	// Drag Loop B knob from 75% to 85%
	bStart := ui.Point{X: box.X + float32(SliderXForValue(75, 100, float64(box.W))), Y: box.Y + box.H/2}
	bEnd := ui.Point{X: box.X + float32(SliderXForValue(85, 100, float64(box.W))), Y: box.Y + box.H/2}
	tt.Drag(bStart, bEnd)
	if math.Abs(movedLoopB-85) > 3 {
		t.Fatalf("expected Loop B dragged to ~85s, got %.2f", movedLoopB)
	}

	// Move pointer away -> emits OnHoverExit
	tt.MoveTo(ui.Point{X: 1, Y: 79})
	if !hoverExited {
		t.Error("expected OnHoverExit when moving pointer off slider")
	}

	// Verify image paints cleanly without panicking
	if img := tt.Image(); img == nil {
		t.Fatal("expected non-nil rendered frame")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestVolumeControlIconsAndMaxVolume1000(t *testing.T) {
	if got := VolumeIconName(0, false); got != "volume-mute" {
		t.Errorf("vol 0: got %q", got)
	}
	if got := VolumeIconName(80, true); got != "volume-mute" {
		t.Errorf("muted: got %q", got)
	}
	if got := VolumeIconName(30, false); got != "volume-low" {
		t.Errorf("vol 30: got %q", got)
	}
	if got := VolumeIconName(80, false); got != "volume" {
		t.Errorf("vol 80: got %q", got)
	}
	if got := ClampVolume(1200, 1000); got != 1000 {
		t.Errorf("clamp 1200: got %v", got)
	}

	vol := ui.NewSignal(100.0)
	maxVol := ui.NewSignal(500.0)
	muted := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(12)).Children(func() {
			VolumeControl(VolumeControlProps{
				Volume:         vol.Get,
				MaxVolume:      maxVol.Get,
				Muted:          muted.Get,
				OnToggleMute:   func() { muted.Set(!muted.Peek()) },
				OnVolumeChange: func(v float64) { vol.Set(v) },
			})
		})
	}, 220, 80)
	t.Cleanup(tt.Close)

	if err := tt.Click("Toggle Mute"); err != nil {
		t.Fatalf("click mute: %v", err)
	}
	if !muted.Peek() {
		t.Fatal("expected muted=true after toggle")
	}

	// Drag volume slider to right edge -> respects maxVolume=500
	muteBox, ok := tt.Find("Toggle Mute")
	if !ok {
		t.Fatal("Toggle Mute button not found")
	}
	box, ok := tt.Find("Volume")
	if !ok {
		t.Fatal("Volume slider not found")
	}
	// Verify horizontal single-row layout matching IINA OSCView.swift (mute icon left of slider, vertically centered)
	if box.X <= muteBox.X {
		t.Fatalf("expected Volume slider to the right of Toggle Mute button, got mute=%+v slider=%+v", muteBox, box)
	}
	muteCenterY := muteBox.Y + muteBox.H/2
	sliderCenterY := box.Y + box.H/2
	if math.Abs(float64(muteCenterY-sliderCenterY)) > 2.5 {
		t.Fatalf("expected Toggle Mute and Volume slider vertically aligned on one row, got muteY=%.1f sliderY=%.1f", muteCenterY, sliderCenterY)
	}
	tt.ClickAt(ui.Point{X: box.X + box.W - 2, Y: box.Y + box.H/2})
	if vol.Peek() < 400 {
		t.Fatalf("expected volume boosted near 500%%, got %.1f", vol.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestThumbnailPeekClampAndRender(t *testing.T) {
	// Clamping near left, right, center, and narrow containers
	if got := ClampPeekX(10, 140, 800, 10); got != 10 {
		t.Errorf("left clamp: expected 10, got %v", got)
	}
	if got := ClampPeekX(795, 140, 800, 10); got != 650 {
		t.Errorf("right clamp: expected 650, got %v", got)
	}
	if got := ClampPeekX(400, 140, 800, 10); got != 330 {
		t.Errorf("center: expected 330, got %v", got)
	}
	if got := ClampPeekX(50, 200, 180, 10); got != 0 {
		t.Errorf("narrow container clamp: expected 0, got %v", got)
	}

	// Build a decoded 16x9 RGBA thumbnail (warm teal frame)
	rgba := make([]byte, 16*9*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 40, 120, 150, 255
	}
	thumb := &model.Thumbnail{RealTime: 2193, Width: 16, Height: 9, RGBA: rgba}

	showThumb := ui.NewSignal(true)
	state := ui.NewSignalFunc(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      36*60 + 33, // 36:33
		AnchorX:      260,
		AnchorY:      240,
		Thumbnail:    thumb,
		ChapterTitle: "Scaling to thousands of PRs",
	}, nil)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(12, 12, 14))).Children(func() {
			ThumbnailPeekView(ThumbnailPeekProps{
				State:          state.Get,
				ContainerWidth: func() float32 { return 520 },
				ThumbWidth:     func() float32 { return 160 },
				ShowThumbnail:  showThumb.Get,
			})
		})
	}, 520, 280)
	t.Cleanup(tt.Close)

	// Settle entrance animation and verify zero idle ticks
	tt.Advance(400 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after ThumbnailPeek entrance settles")
	}

	// 1. Thumbnail + chapter pill: borderless stack with detached pill directly below thumbnail
	if !tt.HasText("36:33") || !tt.HasText("Scaling to thousands of PRs") {
		t.Fatalf("expected timestamp 36:33 and chapter title, got texts=%v", tt.Texts())
	}
	if tt.HasText("Pull up for precise seeking") {
		t.Fatal("expected mobile-only seeking hint omitted on desktop")
	}
	frameBox, okF := tt.Find("Thumbnail Preview Frame")
	pillBox, okP := tt.Find("Time Preview Pill")
	if !okF || !okP {
		t.Fatalf("missing Thumbnail Preview Frame (%v) or Time Preview Pill (%v)", okF, okP)
	}
	gap := pillBox.Y - (frameBox.Y + frameBox.H)
	if math.Abs(float64(gap-thumbnailPeekStackGap)) > 1.5 {
		t.Fatalf("expected detached pill ~%.1fpx below thumbnail, got gap=%.2f (frame=%+v pill=%+v)",
			thumbnailPeekStackGap, gap, frameBox, pillBox)
	}
	frameCenterX := frameBox.X + frameBox.W/2
	pillCenterX := pillBox.X + pillBox.W/2
	if math.Abs(float64(frameCenterX-pillCenterX)) > 1.5 {
		t.Fatalf("expected pill horizontally centered beneath thumbnail: frameCenter=%.1f pillCenter=%.1f",
			frameCenterX, pillCenterX)
	}
	// Timestamp and chapter title sit on one horizontal row inside the pill
	timeBox, okT := tt.Find("36:33")
	chapBox, okC := tt.Find("Scaling to thousands of PRs")
	if !okT || !okC {
		t.Fatalf("missing timestamp (%v) or chapter (%v) text boxes", okT, okC)
	}
	if chapBox.X <= timeBox.X {
		t.Fatalf("expected chapter title to the right of timestamp on one row: time=%+v chap=%+v", timeBox, chapBox)
	}
	if math.Abs(float64((timeBox.Y+timeBox.H/2)-(chapBox.Y+chapBox.H/2))) > 2.5 {
		t.Fatalf("expected timestamp and chapter vertically aligned on one row: time=%+v chap=%+v", timeBox, chapBox)
	}

	// Verify crisp white border pixels exist around the rendered thumbnail frame
	img := tt.Image()
	if img == nil {
		t.Fatal("expected rendered frame")
	}
	whiteBorderPixels := 0
	topY := int(math.Round(float64(frameBox.Y)))
	for x := int(frameBox.X) + 12; x < int(frameBox.X+frameBox.W)-12; x++ {
		for dy := 0; dy <= 2; dy++ {
			c := img.RGBAAt(x, topY+dy)
			if c.R > 210 && c.G > 210 && c.B > 210 {
				whiteBorderPixels++
				break
			}
		}
	}
	if whiteBorderPixels == 0 {
		t.Fatal("expected crisp white border along thumbnail preview frame")
	}
	chapterPillW := pillBox.W

	// 2. Timestamp-only pill (no chapter title): compact pill centered beneath thumbnail
	state.Set(ThumbnailPeekState{
		Visible:   true,
		TimeSec:   125, // 02:05
		AnchorX:   260,
		AnchorY:   240,
		Thumbnail: thumb,
	})
	tt.Frame()
	if !tt.HasText("02:05") || tt.HasText("Scaling to thousands of PRs") {
		t.Fatalf("expected timestamp-only 02:05, got texts=%v", tt.Texts())
	}
	compactPill, okP := tt.Find("Time Preview Pill")
	frameBox, okF = tt.Find("Thumbnail Preview Frame")
	if !okP || !okF {
		t.Fatalf("missing pill (%v) or frame (%v) in timestamp-only state", okP, okF)
	}
	if compactPill.W >= chapterPillW-20 {
		t.Fatalf("expected timestamp-only pill narrower than chapter pill: compact=%.1f chapter=%.1f",
			compactPill.W, chapterPillW)
	}
	if math.Abs(float64((frameBox.X+frameBox.W/2)-(compactPill.X+compactPill.W/2))) > 1.5 {
		t.Fatalf("expected compact pill centered under thumbnail: frame=%+v pill=%+v", frameBox, compactPill)
	}

	// 3. Decoding placeholder when ShowThumbnail=true and Thumbnail=nil: matte frame + white border + pill
	state.Set(ThumbnailPeekState{
		Visible:      true,
		TimeSec:      3725, // 01:02:05
		AnchorX:      260,
		AnchorY:      240,
		Thumbnail:    nil,
		ChapterTitle: "Act II",
	})
	tt.Frame()
	if _, ok := tt.Find("Thumbnail Placeholder"); !ok {
		t.Fatal("expected Thumbnail Placeholder while thumbnail frame is decoding")
	}
	if !tt.HasText("1:02:05") || !tt.HasText("Act II") {
		t.Fatalf("expected 1:02:05 and Act II during placeholder state, got texts=%v", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks in decoding placeholder state")
	}

	// 4. Thumbnails disabled (ShowThumbnail=false): renders detached TimePreviewView pill only
	showThumb.Set(false)
	tt.Frame()
	if _, ok := tt.Find("Thumbnail Preview Frame"); ok {
		t.Fatal("expected no Thumbnail Preview Frame when ShowThumbnail is false")
	}
	if _, ok := tt.Find("Time Preview Pill"); !ok {
		t.Fatal("expected standalone Time Preview Pill when ShowThumbnail is false")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTimePreviewViewStandalonePill(t *testing.T) {
	sec := ui.NewSignal(95.0)
	chapter := ui.NewSignal("")

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			TimePreviewView(TimePreviewProps{
				TimeSec:      sec.Get,
				ChapterTitle: chapter.Get,
			})
		})
	}, 360, 100)
	t.Cleanup(tt.Close)

	if !tt.HasText("01:35") {
		t.Fatalf("expected 01:35, got texts=%v", tt.Texts())
	}
	pillOnly, ok := tt.Find("Time Preview Pill")
	if !ok {
		t.Fatal("Time Preview Pill not found")
	}

	chapter.Set("Opening Credits")
	tt.Frame()
	if !tt.HasText("01:35") || !tt.HasText("Opening Credits") {
		t.Fatalf("expected 01:35 + Opening Credits, got texts=%v", tt.Texts())
	}
	pillWithChap, _ := tt.Find("Time Preview Pill")
	if pillWithChap.W <= pillOnly.W+20 {
		t.Fatalf("expected chapter pill wider than timestamp-only pill: only=%.1f withChapter=%.1f",
			pillOnly.W, pillWithChap.W)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestOSDViewAndScreenshotReveal(t *testing.T) {
	rgba := make([]byte, 8*4*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 50, 150, 240, 255
	}
	visible := ui.NewSignal(true)
	msg := ui.NewSignalFunc(model.OSDMessage{
		Type:        model.OSDVolume,
		Text:        "75",
		Detail:      "Audio Boost",
		Progress:    0.75,
		HasProgress: true,
	}, nil)
	revealedPath := ""

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			OSDView(OSDProps{
				Message:        msg.Get,
				Visible:        visible.Get,
				Position:       func() OSDPosition { return OSDTopLeft },
				TextSize:       func() float32 { return 18 },
				UseLiquidGlass: func() bool { return true },
				OnRevealFile:   func(p string) { revealedPath = p },
				OnDismiss:      func() { visible.Set(false) },
			})
		})
	}, 520, 360)
	t.Cleanup(tt.Close)

	if !tt.HasText("Volume: 75%") {
		t.Fatalf("expected OSD text Volume: 75%%, got %v", tt.Texts())
	}

	// Switch to Screenshot OSD with thumbnail & click Reveal
	msg.Set(model.OSDMessage{
		Type:           model.OSDScreenshot,
		ScreenshotPath: "/tmp/shot-001.png",
		ScreenshotRGBA: rgba,
		ScreenshotW:    8,
		ScreenshotH:    4,
	})
	tt.Frame()
	if !tt.HasText("shot-001.png") {
		t.Fatalf("expected screenshot filename in OSD, got %v", tt.Texts())
	}
	if err := tt.Click("Reveal in File Manager"); err != nil {
		t.Fatalf("click reveal: %v", err)
	}
	if revealedPath != "/tmp/shot-001.png" || visible.Peek() {
		t.Fatalf("expected revealedPath=/tmp/shot-001.png visible=false, got %q visible=%v", revealedPath, visible.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestBufferIndicatorAndAdditionalInfo(t *testing.T) {
	if got := FormatByteSize(2 * 1024 * 1024); got != "2.0 MB" {
		t.Errorf("FormatByteSize 2MB: got %q", got)
	}

	buffering := ui.NewSignal(true)
	fsInfo := ui.NewSignal(true)

	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BufferIndicatorView(BufferIndicatorProps{
				Visible:        buffering.Get,
				PausedForCache: func() bool { return true },
				IsNetwork:      func() bool { return true },
				CacheUsed:      func() float64 { return 1536 * 1024 },
				CacheDuration:  func() float64 { return 3.2 },
				BufferPercent:  func() int { return 64 },
			})
			AdditionalInfoView(AdditionalInfoProps{
				Visible:   fsInfo.Get,
				Title:     func() string { return "Interstellar.mkv" },
				OnBattery: func() bool { return true },
			})
		})
	}, 640, 360, ui.TesterOptions{
		Dark: true,
		Now:  time.Date(2026, 6, 15, 21, 45, 0, 0, time.UTC),
	})
	t.Cleanup(tt.Close)

	if !tt.HasText("Buffering… 64%") {
		t.Errorf("expected buffering percentage, got %v", tt.Texts())
	}
	if !tt.HasText("1.5 MB (3.2s)") {
		t.Errorf("expected cache detail, got %v", tt.Texts())
	}
	if !tt.HasText("Interstellar.mkv") || !tt.HasText("21:45") || !tt.HasText("Battery") {
		t.Errorf("expected fullscreen info card texts, got %v", tt.Texts())
	}

	// Advance virtual clock to verify spinner animates and clock updates cleanly
	tt.Advance(200 * time.Millisecond)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}
