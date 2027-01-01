package platform

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

type PIPStatus uint8

const (
	PIPNotInPIP PIPStatus = iota
	PIPInPIP
	PIPIntermediate
)

func (s PIPStatus) String() string {
	switch s {
	case PIPNotInPIP:
		return "notInPIP"
	case PIPInPIP:
		return "inPIP"
	case PIPIntermediate:
		return "intermediate"
	default:
		return "unknown"
	}
}

type PIPMainWindowBehavior uint8

const (
	PIPKeepMainWindow PIPMainWindowBehavior = iota
	PIPHideMainWindow
	PIPMinimizeMainWindow
)

var ErrPIPNotReady = errors.New("MyGo must be running before opening PiP")

type PIPOptions struct {
	MainWindow         *mygo.Window
	MainWindowBehavior PIPMainWindowBehavior
	// Window supplies shared playback content, title and initial size.
	Window mygo.WindowOptions
	// HUD optionally renders the built-in Apple macOS icon-only hover HUD when
	// Window.Content is nil. Unset callbacks default to controller actions.
	HUD               *PIPHUDProps
	Aspect            float64
	Margin            int
	PauseOnEnter      bool
	PauseOnMinimize   bool
	PauseOnClose      bool
	DisableAnimations bool
	SetPaused         func(bool)
	// OnStatus is called on the MyGo thread and may query the controller.
	OnStatus func(PIPStatus)
}

// PIPController owns the floating window. Snap may be called when the player
// releases the window after a drag. SetPaused routes PiP controls to the same
// playback session used by the main window.
type PIPController interface {
	Enter() error
	Exit()
	Status() PIPStatus
	Window() *mygo.Window
	SetPaused(bool)
	Snap()
	Resize(width, height int)
	SetAspect(float64)
}

type pipController struct {
	options    PIPOptions
	positioner *WindowPositioner
	layoutArea mygo.Rectangle // Optional region to use instead of the display's work area.
	status     atomic.Uint32
	window     atomic.Pointer[mygo.Window]
	// Window geometry and pending snap are owned by the MyGo thread.
	mainWindowChange PIPMainWindowBehavior
	mainFrame        mygo.Rectangle
	snapTimer        *time.Timer
	applyingBounds   bool
	settledBounds    mygo.Rectangle
}

func NewPIPController(options PIPOptions) PIPController {
	if !positive(options.Aspect) {
		options.Aspect = 16.0 / 9
	}
	if options.Margin <= 0 {
		options.Margin = 12
	}
	return &pipController{options: options, positioner: NewWindowPositioner()}
}

func (p *pipController) Status() PIPStatus    { return PIPStatus(p.status.Load()) }
func (p *pipController) Window() *mygo.Window { return p.window.Load() }

func (p *pipController) transition(status PIPStatus) {
	p.status.Store(uint32(status))
	if p.options.OnStatus != nil {
		p.options.OnStatus(status)
	}
}

func (p *pipController) Enter() error {
	if !mygo.App.IsReady() {
		return ErrPIPNotReady
	}
	var err error
	mygo.RunOnMain(func() {
		if p.Status() != PIPNotInPIP {
			return
		}
		p.transition(PIPIntermediate)
		options := p.options.Window
		main := p.options.MainWindow
		display := mygo.Screen.PrimaryDisplay()
		if main != nil && !main.IsDestroyed() {
			display = mygo.Screen.DisplayMatching(main.Bounds())
		}
		area := p.workArea(display)
		options.Hidden, options.Frameless, options.AlwaysOnTop = true, true, true
		options.CornerRadius = 14
		options.Parent, options.Modal, options.Panel = nil, false, false
		options.FullScreen, options.Maximized = false, false
		options.DisableFullScreen, options.DisableMaximize = true, true
		options.DisableResize = false
		options.StateKey = ""
		if p.positioner.Wayland {
			// MyGo can use Wayland layer shell for this combination. When the
			// compositor lacks layer shell it opens an ordinary floating window.
			options.SkipTaskbar = true
		}
		options.Position = nil
		options.X, options.Y = 0, 0
		if options.Width <= 0 && options.Height <= 0 {
			options.Width = 320
		}
		options.Width, options.Height = ResizePIP(options.Width, options.Height, p.options.Aspect, area)
		if !p.positioner.Wayland && usable(area) {
			// Start at the bottom-right corner. Drag release can snap to any corner.
			r := SnapPIP(mygo.Rectangle{
				X: area.X + area.Width - options.Width, Y: area.Y + area.Height - options.Height,
				Width: options.Width, Height: options.Height,
			}, area, p.options.Margin)
			options.Position = &mygo.Point{X: r.X, Y: r.Y}
		}
		if options.Content == nil && p.options.HUD != nil {
			hud := *p.options.HUD
			if hud.OnReturn == nil {
				hud.OnReturn = p.Exit
			}
			if hud.OnClose == nil {
				hud.OnClose = p.Exit
			}
			if hud.OnTogglePlay == nil && hud.Paused != nil && p.options.SetPaused != nil {
				pausedFn := hud.Paused
				hud.OnTogglePlay = func() { p.SetPaused(!pausedFn()) }
			}
			if !hud.DisableAnimations && p.options.DisableAnimations {
				hud.DisableAnimations = true
			}
			options.Content = ui.View(func() { RenderPIPHUD(hud) })
		}
		w := mygo.NewWindow(options)
		if w.IsDestroyed() {
			err = ErrPIPNotReady
			p.transition(PIPNotInPIP)
			return
		}
		p.window.Store(w)
		w.OnClosed(p.closed)
		w.OnMinimize(func() {
			if p.Status() == PIPInPIP && p.options.PauseOnMinimize {
				p.SetPaused(true)
			}
		})
		w.SetAspectRatio(p.options.Aspect)
		if main != nil && !main.IsDestroyed() && main.IsVisible() && !main.IsMinimized() && !main.IsFullScreen() {
			p.mainFrame = main.Bounds()
			p.mainWindowChange = p.options.MainWindowBehavior
			switch p.mainWindowChange {
			case PIPHideMainWindow:
				main.Hide()
			case PIPMinimizeMainWindow:
				main.Minimize()
			}
		}
		w.ShowInactive()
		p.settledBounds = w.Bounds()
		if nativePIPAutoSnap {
			w.OnMove(p.queueSnap)
			w.OnResize(p.queueSnap)
		}
		if p.options.PauseOnEnter {
			p.SetPaused(true)
		}
		p.transition(PIPInPIP)
	})
	return err
}

func (p *pipController) Exit() {
	if p.Window() == nil {
		return
	}
	mygo.RunOnMain(func() {
		if w := p.Window(); w != nil && p.Status() == PIPInPIP {
			p.transition(PIPIntermediate)
			w.Destroy()
		}
	})
}

func (p *pipController) closed() {
	if p.Status() == PIPInPIP {
		p.transition(PIPIntermediate)
	}
	p.window.Store(nil)
	p.stopSnap()
	main := p.options.MainWindow
	if main != nil && !main.IsDestroyed() && p.mainWindowChange != PIPKeepMainWindow {
		if main.Bounds() != p.mainFrame {
			p.positioner.ApplyBounds(main, p.mainFrame)
		}
		if p.mainWindowChange == PIPMinimizeMainWindow {
			main.Restore()
		}
		main.Show()
	}
	p.mainWindowChange = PIPKeepMainWindow
	p.mainFrame = mygo.Rectangle{}
	if p.options.PauseOnClose {
		p.SetPaused(true)
	}
	p.transition(PIPNotInPIP)
}

func (p *pipController) SetPaused(paused bool) {
	if p.options.SetPaused != nil && mygo.App.IsReady() {
		mygo.RunOnMain(func() { p.options.SetPaused(paused) })
	}
}

func (p *pipController) stopSnap() {
	if p.snapTimer != nil {
		p.snapTimer.Stop()
		p.snapTimer = nil
	}
}

func (p *pipController) queueSnap() {
	w := p.Window()
	if w == nil || p.Status() != PIPInPIP || p.applyingBounds || w.Bounds() == p.settledBounds {
		return
	}
	p.stopSnap()
	var timer *time.Timer
	timer = time.AfterFunc(90*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if p.Window() != w || p.snapTimer != timer {
				return
			}
			p.snapTimer = nil
			if pipMouseDown() {
				p.queueSnap()
				return
			}
			p.snap()
		})
	})
	p.snapTimer = timer
}

func (p *pipController) Snap() {
	if p.Window() != nil {
		mygo.RunOnMain(p.snap)
	}
}

func (p *pipController) snap() {
	p.stopSnap()
	if w := p.Window(); w != nil && !w.IsMinimized() && !p.positioner.Wayland {
		r := w.Bounds()
		area := p.workArea(mygo.Screen.DisplayMatching(r))
		p.applyBounds(w, SnapPIP(r, area, p.options.Margin))
	}
}

func (p *pipController) Resize(width, height int) {
	if p.Window() != nil {
		mygo.RunOnMain(func() { p.resize(width, height) })
	}
}

func (p *pipController) SetAspect(aspect float64) {
	if !positive(aspect) || p.Window() == nil {
		return
	}
	mygo.RunOnMain(func() {
		if w := p.Window(); w != nil && p.options.Aspect != aspect {
			p.options.Aspect = aspect
			w.SetAspectRatio(aspect)
			p.resize(w.Bounds().Width, 0)
		}
	})
}

func (p *pipController) resize(width, height int) {
	if w := p.Window(); w != nil {
		p.stopSnap()
		r := w.Bounds()
		area := p.workArea(mygo.Screen.DisplayMatching(r))
		docked := r == SnapPIP(r, area, p.options.Margin)
		newW, newH := ResizePIP(width, height, p.options.Aspect, area)
		// Keep the preview center in the same quadrant as it grows or shrinks.
		r.X += (r.Width - newW) / 2
		r.Y += (r.Height - newH) / 2
		r.Width, r.Height = newW, newH
		if docked && !p.positioner.Wayland {
			r = SnapPIP(r, area, p.options.Margin)
		}
		p.applyBounds(w, clampBounds(r, area))
	}
}

func (p *pipController) workArea(display mygo.Display) mygo.Rectangle {
	if usable(p.layoutArea) {
		return p.layoutArea
	}
	return workArea(display)
}

func (p *pipController) applyBounds(w *mygo.Window, bounds mygo.Rectangle) {
	p.applyingBounds = true
	defer func() { p.applyingBounds = false }()
	if w.Bounds() != bounds {
		if p.options.DisableAnimations || p.positioner.Wayland || !animatePIPBounds(w, bounds) {
			p.positioner.ApplyBounds(w, bounds)
		}
	}
	p.settledBounds = w.Bounds()
}

// ResizePIP fits an aspect-preserving preview inside the requested size and
// work area. Either requested dimension may be zero to derive it from the other.
func ResizePIP(width, height int, aspect float64, area mygo.Rectangle) (int, int) {
	if !positive(aspect) {
		aspect = 16.0 / 9
	}
	w, h := float64(width), float64(height)
	switch {
	case width <= 0 && height <= 0:
		w, h = 320, 320/aspect
	case width <= 0:
		w = h * aspect
	case height <= 0:
		h = w / aspect
	default:
		w = min(w, h*aspect)
		h = w / aspect
	}
	if !usable(area) {
		return max(1, int(math.Round(w))), max(1, int(math.Round(h)))
	}
	return fitSize(w, h, area)
}

// SnapPIP places the center of the preview in the same quadrant of the work
// area, aligned to the two nearest edges.
func SnapPIP(bounds, area mygo.Rectangle, margin int) mygo.Rectangle {
	if !usable(area) {
		return bounds
	}
	r := clampBounds(bounds, area)
	insetX := min(max(0, margin), (area.Width-r.Width)/2)
	insetY := min(max(0, margin), (area.Height-r.Height)/2)
	r.X = area.X + insetX
	r.Y = area.Y + insetY
	if bounds.X+bounds.Width/2 >= area.X+area.Width/2 {
		r.X = area.X + area.Width - r.Width - insetX
	}
	if bounds.Y+bounds.Height/2 >= area.Y+area.Height/2 {
		r.Y = area.Y + area.Height - r.Height - insetY
	}
	return r
}

// PIPHUDProps configures the cinema hover HUD rendered over a Picture-in-Picture
// window, sharing BeePlayer's main playback window visual language.
type PIPHUDProps struct {
	// Video optionally renders the shared playback surface behind the HUD.
	Video *ui.VideoPlayer
	// Content optionally renders custom content behind the hover HUD.
	Content func()
	// Title and AudioOnly optionally render a top-bar title (when wide enough)
	// and a centered title fallback for audio-only media when no video track is active.
	Title     func() string
	AudioOnly func() bool

	// Paused reports whether playback is currently paused.
	Paused func() bool
	// Muted optionally reports whether audio is muted. When both Muted and
	// OnToggleMute are non-nil, the bottom cinema bar includes a Mute toggle.
	Muted func() bool
	// Volume optionally reports playback volume in [0, 100+] so the speaker icon
	// reflects muted / low / high tiers like the main window's bottom OSC.
	Volume func() float64
	// Progress optionally reports normalized playback progress in [0, 1] for the
	// bottom cinema seek bar. If omitted, Position and Duration are used when available.
	Progress func() float64
	// Position and Duration optionally report playback timestamps in seconds for
	// the compact monospace cinema time readout (M:SS / M:SS).
	Position func() float64
	Duration func() float64
	// StreamStatus replaces the seek bar and timestamps when nonempty.
	StreamStatus func() string

	// OnTogglePlay toggles play/pause (bottom Play/Pause button and Space key).
	OnTogglePlay func()
	// OnReturn exits PiP back to the main window (top-right button, double-click, Esc).
	OnReturn func()
	// OnClose closes Picture-in-Picture (top-left button). Defaults to OnReturn.
	OnClose func()
	// OnToggleMute optionally toggles audio mute.
	OnToggleMute func()
	// OnSeek optionally seeks to a normalized progress ratio in [0, 1] when the
	// user clicks or drags the bottom cinema seek bar.
	OnSeek func(ratio float64)

	// DisableAnimations jumps opacity/slide transitions immediately.
	DisableAnimations bool
	// WakeDuration controls how long keyboard/touch wake keeps the HUD visible
	// (defaults to 1800ms).
	WakeDuration time.Duration
	// OnHUDState is an optional hook notified when HUD visibility changes.
	OnHUDState func(visible bool)
}

const (
	pipHUDCornerRadius    float32 = 12
	pipHUDTopHeight       float32 = 40
	pipHUDTopButtonSize   float32 = 28
	pipHUDTopIconSize     float32 = 15
	pipHUDBottomBtnSize   float32 = 28
	pipHUDBottomIconSize  float32 = 16
	pipHUDTopHiddenY      float32 = -4
	pipHUDBottomHiddenY   float32 = 6
	pipHUDSeekHitHeight   float32 = 14
	pipHUDSeekTrackH      float32 = 3.5
	pipHUDSeekTrackHoverH float32 = 5.0
	pipHUDSeekKnobSize    float32 = 10.0
	pipHUDSeekKnobHover   float32 = 12.0
	pipHUDTitleMinWidth   float32 = 260
	pipHUDTimeMinWidth    float32 = 250
	pipHUDTotalMinWidth   float32 = 320
	pipHUDLineStrokeWidth         = 1.85
	pipHUDWakeDuration            = 1800 * time.Millisecond
)

var (
	pipHUDShowOpacityAnim = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
	pipHUDHideOpacityAnim = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseIn, NonMotion: true}
	pipHUDShowSlideAnim   = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}
	pipHUDHideSlideAnim   = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseIn}

	pipHUDButtonTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}

	// Matches mainwin/titlebar.go cinemaTitlebarButton.
	pipHUDTopBtnStyle = s.Of(
		s.Width(pipHUDTopButtonSize),
		s.Height(pipHUDTopButtonSize),
		s.Radius(7),
		s.HitSlop(4),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Transparent),
		s.TextColor(s.RGBA(255, 255, 255, 0.88)),
		s.Cursor(s.CursorPointer),
		s.Hover(
			s.Background(s.RGBA(255, 255, 255, 0.14)),
			s.TextColor(s.RGB(255, 255, 255)),
		),
		s.Pressed(
			s.Scale(0.94),
		),
		ui.Animate(pipHUDButtonTransition),
	)

	// Matches mainwin/osc.go cinemaIconButton.
	pipHUDBottomBtnStyle = s.Of(
		s.Width(pipHUDBottomBtnSize),
		s.Height(pipHUDBottomBtnSize),
		s.Radius(pipHUDBottomBtnSize/2),
		s.HitSlop(3),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Transparent),
		s.TextColor(s.RGBA(255, 255, 255, 0.94)),
		s.Cursor(s.CursorPointer),
		s.Hover(
			s.Scale(1.07),
			s.Background(s.RGBA(255, 255, 255, 0.11)),
			s.TextColor(s.RGB(255, 255, 255)),
		),
		s.Pressed(
			s.Scale(0.92),
			s.Background(s.RGBA(255, 255, 255, 0.18)),
		),
		ui.Animate(pipHUDButtonTransition),
	)

	// Matches theme.Dark.ScrimTop in mainwin/titlebar.go.
	pipHUDTopScrimStyle = s.Of(
		s.Position(s.Absolute),
		s.Top(0),
		s.Left(0),
		s.Right(0),
		s.Height(pipHUDTopHeight+12),
		ui.GradientFill(ui.LinearGradient{
			From:  s.RGBA(0, 0, 0, 0.55),
			To:    s.Transparent,
			Angle: 180,
		}),
	)

	// Matches cinemaScrimGradient in mainwin/osc.go.
	pipHUDBottomScrimGradient = ui.LinearGradient{
		Angle: 0,
		Stops: []ui.GradientStop{
			{Color: s.RGBA(0, 0, 0, 0.72), At: 0},
			{Color: s.RGBA(0, 0, 0, 0.36), At: 0.55},
			{Color: s.Transparent, At: 1},
		},
	}

	pipIconMu    sync.RWMutex
	pipIconCache = map[string]*ui.SVG{}
	pipIconCtors = map[string]func() *line.Icon{
		"close":      line.X,
		"return":     line.PictureInPicture,
		"play":       line.Play,
		"pause":      line.Pause,
		"volume":     line.Volume2,
		"volume-low": line.Volume1,
		"mute":       line.VolumeX,
	}
)

func pipIcon(name string) *ui.SVG {
	pipIconMu.RLock()
	if svg, ok := pipIconCache[name]; ok {
		pipIconMu.RUnlock()
		return svg
	}
	pipIconMu.RUnlock()

	ctor, ok := pipIconCtors[name]
	if !ok {
		ctor = line.Play
	}
	parsed := ctor().SVG(line.Options{
		Variant:     line.Outline,
		StrokeWidth: pipHUDLineStrokeWidth,
	}, false)

	pipIconMu.Lock()
	pipIconCache[name] = parsed
	pipIconMu.Unlock()
	return parsed
}

func formatPIPClock(sec float64, includeHours bool) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	total := int64(math.Floor(sec))
	h := total / 3600
	m := (total % 3600) / 60
	sSec := total % 60
	if includeHours || h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sSec)
	}
	return fmt.Sprintf("%d:%02d", m, sSec)
}

func clampPIPRatio(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// RenderPIPHUD renders a dark-cinema hover HUD over the floating Picture-in-Picture
// playback surface that matches BeePlayer's main playback window UI:
//   - At rest (not hovered/woken/scrubbing), the HUD stays 100% transparent and
//     non-interactive so video plays unobstructed edge-to-edge with zero idle ticks.
//   - On hover, a floating dark top bar (Close left, optional title, Return to Window
//     right) and a bottom cinema control bar (interactive seek slider + Play/Pause,
//     Mute/Volume, and compact monospace time readout) fade and slide in smoothly.
func RenderPIPHUD(props PIPHUDProps) {
	isPaused := props.Paused
	if isPaused == nil {
		isPaused = func() bool { return false }
	}
	onTogglePlay := func() {
		if props.OnTogglePlay != nil {
			props.OnTogglePlay()
		}
	}
	onReturn := func() {
		if props.OnReturn != nil {
			props.OnReturn()
		}
	}
	onClose := func() {
		if props.OnClose != nil {
			props.OnClose()
			return
		}
		if props.OnReturn != nil {
			props.OnReturn()
		}
	}

	ctx := ui.Current()
	winSize := ctx.Size()

	hovered := ui.NewSignal(false)
	woken := ui.NewSignal(false)
	scrubbing := ui.NewSignal(false)
	scrubRatio := ui.NewSignal(0.0)
	sliderHovered := ui.NewSignal(false)

	hudVisible := ui.NewMemo(func() bool {
		return hovered.Get() || woken.Get() || scrubbing.Get()
	})

	wakeDuration := props.WakeDuration
	if wakeDuration <= 0 {
		wakeDuration = pipHUDWakeDuration
	}
	var cancelWake func()
	clearWake := func() {
		if cancelWake != nil {
			cancelWake()
			cancelWake = nil
		}
	}
	ui.OnCleanup(clearWake)
	wakeHUD := func() {
		woken.Set(true)
		clearWake()
		cancelWake = ctx.After(wakeDuration, func() {
			cancelWake = nil
			woken.Set(false)
		})
	}

	hudOpacity := ui.NewAnimated(0, pipHUDShowOpacityAnim)
	topSlideY := ui.NewAnimated(pipHUDTopHiddenY, pipHUDShowSlideAnim)
	bottomSlideY := ui.NewAnimated(pipHUDBottomHiddenY, pipHUDShowSlideAnim)

	first := true
	ui.Effect(func() {
		show := hudVisible.Get()
		if props.OnHUDState != nil {
			props.OnHUDState(show)
		}
		if first || props.DisableAnimations {
			first = false
			if show {
				hudOpacity.Jump(1)
				topSlideY.Jump(0)
				bottomSlideY.Jump(0)
			} else {
				hudOpacity.Jump(0)
				topSlideY.Jump(pipHUDTopHiddenY)
				bottomSlideY.Jump(pipHUDBottomHiddenY)
			}
			return
		}
		if show {
			hudOpacity.Animate(1, pipHUDShowOpacityAnim)
			topSlideY.Animate(0, pipHUDShowSlideAnim)
			bottomSlideY.Animate(0, pipHUDShowSlideAnim)
		} else {
			hudOpacity.Animate(0, pipHUDHideOpacityAnim)
			topSlideY.Animate(pipHUDTopHiddenY, pipHUDHideSlideAnim)
			bottomSlideY.Animate(pipHUDBottomHiddenY, pipHUDHideSlideAnim)
		}
	})

	ui.Shortcut(0, ui.KeySpace, func() {
		onTogglePlay()
		wakeHUD()
	})
	ui.Shortcut(0, ui.KeyEscape, onReturn)

	onRootHover := func(in bool) {
		hovered.Set(in)
		if !in {
			clearWake()
			woken.Set(false)
		}
	}

	hudHidden := func() bool { return !hudVisible.Get() }

	hasSeekBar := props.Progress != nil || (props.Position != nil && props.Duration != nil)
	streamStatus := ui.NewMemo(func() string {
		if props.StreamStatus != nil {
			return props.StreamStatus()
		}
		return ""
	})
	currentProgress := func() float64 {
		if scrubbing.Get() {
			return clampPIPRatio(scrubRatio.Get())
		}
		if props.Progress != nil {
			return clampPIPRatio(props.Progress())
		}
		if props.Position != nil && props.Duration != nil {
			dur := props.Duration()
			if dur > 0 {
				return clampPIPRatio(props.Position() / dur)
			}
		}
		return 0
	}

	padX := func() float32 {
		if winSize.Get().Width > 0 && winSize.Get().Width < pipHUDTitleMinWidth {
			return 8
		}
		return 10
	}

	ui.Box().
		Label(i18n.T("settings.ui.sec.pip")).
		DragWindow().
		OnWindowDoubleClick(onReturn).
		OnHover(onRootHover).
		OnTouch(func(t ui.Touch) {
			if t.Phase == ui.TouchBegan {
				wakeHUD()
			}
		}).
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.RGB(0, 0, 0)),
		).
		Children(func() {
			if props.Video != nil {
				ui.Video(props.Video).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
			}
			if props.Content != nil {
				props.Content()
			}
			if props.AudioOnly != nil && props.Title != nil {
				ui.Show(props.AudioOnly, func() {
					ui.Row().
						IgnoreInput(true).
						Style(
							s.Position(s.Absolute),
							s.Top(0), s.Bottom(0), s.Left(16), s.Right(16),
							s.Align(s.Center), s.Justify(s.Center),
						).
						Children(func() {
							ui.Text(props.Title).Style(
								s.TextColor(s.RGB(255, 255, 255)),
								s.FontSize(13),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
							)
						})
				})
			}

			// Hover-only cinema HUD overlay matching BeePlayer's main playback window.
			ui.Box().
				Label(i18n.T("pip.controls")).
				PassThrough(true).
				IgnoreInput(hudHidden).
				AccessHidden(hudHidden).
				Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					ui.LiveOpacity(hudOpacity),
				).
				Children(func() {
					// Top floating header bar: dark cinema scrim + Close (left), subtle Title, Return (right).
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(0), s.Left(0), s.Right(0),
							ui.LivePose(ui.AnimatedPose{Y: topSlideY}),
						).
						Children(func() {
							ui.Box().
								IgnoreInput(true).
								Style(pipHUDTopScrimStyle)

							ui.Row().
								PassThrough(true).
								Style(s.Dynamic(func() s.Attr {
									px := padX()
									return s.Of(
										s.Width(s.Fill),
										s.Height(pipHUDTopHeight),
										s.Padding(6, px, 6, px),
										s.Align(s.Center),
										s.Gap(6),
									)
								})).
								Children(func() {
									// Top-Left: Close PiP button (flat cinema titlebar button style).
									ui.ButtonBase().
										Label(i18n.T("pip.close")).
										Tooltip(i18n.T("pip.close")).
										OnClick(onClose).
										Style(pipHUDTopBtnStyle).
										Children(func() {
											ui.Icon(pipIcon("close")).Style(
												s.Width(pipHUDTopIconSize),
												s.Height(pipHUDTopIconSize),
												s.NoShrink(true),
											)
										})

									// Middle: pass-through left-aligned title when width allows (never blocks dragging).
									ui.Row().
										PassThrough(true).
										Style(
											s.Grow(1),
											s.Basis(0),
											s.Shrink(1),
											s.MinWidth(0),
											s.Height(s.Fill),
											s.Align(s.Center),
											s.Justify(s.Start),
											s.Overflow(s.Clip),
										).
										Children(func() {
											if props.Title != nil {
												ui.Show(func() bool {
													if winSize.Get().Width > 0 && winSize.Get().Width < pipHUDTitleMinWidth {
														return false
													}
													if props.AudioOnly != nil && props.AudioOnly() {
														return false
													}
													return props.Title() != ""
												}, func() {
													ui.Text(props.Title).
														Style(
															s.Shrink(1),
															s.MinWidth(0),
															s.FontSize(12),
															s.FontWeight(s.Medium),
															s.TextColor(s.RGBA(255, 255, 255, 0.90)),
															s.SingleLine(true),
														)
												})
											}
										})

									// Top-Right: Return to Main Window button (matches main window top-right PiP toggle).
									ui.ButtonBase().
										Label(i18n.T("pip.returnToWindow")).
										Tooltip(i18n.T("pip.returnToWindow")).
										OnClick(onReturn).
										Style(pipHUDTopBtnStyle).
										Children(func() {
											ui.Icon(pipIcon("return")).Style(
												s.Width(pipHUDTopIconSize),
												s.Height(pipHUDTopIconSize),
												s.NoShrink(true),
											)
										})
								})
						})

					// Bottom cinema control bar matching mainwin/osc.go:
					// dark vignette scrim + full-width seek slider + Play/Pause, Mute/Volume & compact time.
					ui.Column().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0), s.Right(0), s.Bottom(0),
							s.Width(s.Fill),
							s.Justify(s.End),
							ui.GradientFill(pipHUDBottomScrimGradient),
							ui.LivePose(ui.AnimatedPose{Y: bottomSlideY}),
						).
						Style(s.Dynamic(func() s.Attr {
							px := padX()
							return s.Of(
								s.Padding(20, px, 8, px),
								s.Gap(3),
							)
						})).
						Children(func() {
							ui.Show(func() bool { return hasSeekBar && streamStatus.Get() == "" }, func() {
								seekEl := ui.Box().
									Label(i18n.T("pip.controls")+" Timeline").
									Style(
										s.Width(s.Fill),
										s.Height(pipHUDSeekHitHeight),
										s.Cursor(s.CursorPointer),
									).
									OnHover(func(in bool) {
										sliderHovered.Set(in)
									})

								if props.OnSeek != nil {
									onSeek := props.OnSeek
									var seekWidth float32
									seekEl.OnPointer(func(ev ui.PointerEvent) {
										w := seekWidth
										if w <= 0 {
											w = winSize.Peek().Width - 2*ui.Untrack(padX)
										}
										ratioForX := func(x float32) float64 {
											if w <= 0 {
												return 0
											}
											return clampPIPRatio(float64(x) / float64(w))
										}
										switch ev.Kind {
										case ui.PointerPress:
											if ev.Button != 0 {
												return
											}
											r := ratioForX(ev.X)
											scrubbing.Set(true)
											scrubRatio.Set(r)
											onSeek(r)
										case ui.PointerMove:
											if !scrubbing.Peek() || ev.Button != 0 {
												return
											}
											r := ratioForX(ev.X)
											scrubRatio.Set(r)
											onSeek(r)
										case ui.PointerRelease, ui.PointerCancel:
											if !scrubbing.Peek() {
												return
											}
											if ev.Kind == ui.PointerRelease && ev.Button != 0 {
												return
											}
											scrubbing.Set(false)
										}
									})
									seekEl.Draw(func(p *ui.Painter, r ui.Rect) {
										seekWidth = r.W
										paintPIPCinemaSlider(p, r, currentProgress(), sliderHovered.Get() || scrubbing.Get(), true)
									})
								} else {
									seekEl.IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
										paintPIPCinemaSlider(p, r, currentProgress(), false, false)
									})
								}
							})

							// Row 2: Play/Pause -> Mute/Volume -> compact time readout.
							ui.Row().
								PassThrough(true).
								Style(
									s.Width(s.Fill),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(4),
								).
								Children(func() {
									ui.ButtonBase().
										Label(func() string {
											if isPaused() {
												return i18n.T("common.play")
											}
											return i18n.T("common.pause")
										}).
										Tooltip(func() string {
											if isPaused() {
												return i18n.T("common.play")
											}
											return i18n.T("common.pause")
										}).
										OnClick(onTogglePlay).
										Style(pipHUDBottomBtnStyle).
										Children(func() {
											ui.Icon(func() *ui.SVG {
												if isPaused() {
													return pipIcon("play")
												}
												return pipIcon("pause")
											}).Style(
												s.Width(pipHUDBottomIconSize),
												s.Height(pipHUDBottomIconSize),
												s.NoShrink(true),
												s.Dynamic(func() s.Attr {
													if isPaused() {
														return s.X(1)
													}
													return s.X(0)
												}),
											)
										})

									if props.OnToggleMute != nil && props.Muted != nil {
										isMuted := props.Muted
										ui.ButtonBase().
											Label(func() string {
												if isMuted() {
													return i18n.T("osc.unmute")
												}
												return i18n.T("mini.mute")
											}).
											Tooltip(func() string {
												if isMuted() {
													return i18n.T("osc.unmute")
												}
												return i18n.T("mini.mute")
											}).
											OnClick(props.OnToggleMute).
											Style(pipHUDBottomBtnStyle).
											Children(func() {
												ui.Icon(func() *ui.SVG {
													if isMuted() {
														return pipIcon("mute")
													}
													if props.Volume != nil {
														vol := props.Volume()
														if vol <= 0 {
															return pipIcon("mute")
														}
														if vol < 50 {
															return pipIcon("volume-low")
														}
													}
													return pipIcon("volume")
												}).Style(
													s.Width(pipHUDBottomIconSize),
													s.Height(pipHUDBottomIconSize),
													s.NoShrink(true),
												)
											})
									}

									ui.Show(func() bool { return streamStatus.Get() != "" }, func() {
										ui.Text(streamStatus.Get).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.RGBA(255, 255, 255, 0.94)))
									})
									if props.Position != nil && props.Duration != nil {
										posFn := props.Position
										durFn := props.Duration
										ui.Show(func() bool {
											w := winSize.Get().Width
											return streamStatus.Get() == "" && (w == 0 || w >= pipHUDTimeMinWidth)
										}, func() {
											ui.Row().
												PassThrough(true).
												Style(
													s.NoShrink(true),
													s.Padding(0, 4),
													s.Align(s.Center),
													s.Gap(0),
												).
												Children(func() {
													ui.Text(func() string {
														dur := durFn()
														pos := posFn()
														if scrubbing.Get() && dur > 0 {
															pos = clampPIPRatio(scrubRatio.Get()) * dur
														}
														includeHours := dur >= 3600
														return formatPIPClock(pos, includeHours)
													}).Style(
														s.Font("monospace"),
														s.FontSize(11.5),
														s.FontFeatures("tnum"),
														s.TextColor(s.RGBA(255, 255, 255, 0.94)),
														s.NoWrap(true),
													)

													ui.Show(func() bool {
														w := winSize.Get().Width
														return (w == 0 || w >= pipHUDTotalMinWidth) && durFn() > 0
													}, func() {
														ui.Text(" / ").Style(
															s.Font("monospace"),
															s.FontSize(11.5),
															s.TextColor(s.RGBA(255, 255, 255, 0.48)),
															s.NoWrap(true),
														)
														ui.Text(func() string {
															dur := durFn()
															return formatPIPClock(dur, dur >= 3600)
														}).Style(
															s.Font("monospace"),
															s.FontSize(11.5),
															s.FontFeatures("tnum"),
															s.TextColor(s.RGBA(255, 255, 255, 0.62)),
															s.NoWrap(true),
														)
													})
												})
										})
									}
								})
						})
				})

			// Whisper-subtle 1px inner glass frame border for crisp definition on dark & light desktops.
			ui.Box().
				IgnoreInput(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Left(0),
					s.Radius(pipHUDCornerRadius),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(255, 255, 255, 0.11)),
				)
		})
}

func paintPIPCinemaSlider(p *ui.Painter, r ui.Rect, ratio float64, active, interactive bool) {
	ratio = clampPIPRatio(ratio)
	trackH := pipHUDSeekTrackH
	knobD := pipHUDSeekKnobSize
	if active {
		trackH = pipHUDSeekTrackHoverH
		knobD = pipHUDSeekKnobHover
	}
	cy := r.Y + r.H/2
	trackRect := ui.Rect{X: r.X, Y: cy - trackH/2, W: r.W, H: trackH}
	rad := trackH / 2
	p.Fill(trackRect, s.RGBA(255, 255, 255, 0.24), rad)
	fillW := r.W * float32(ratio)
	if fillW > 0 {
		p.Fill(ui.Rect{X: r.X, Y: trackRect.Y, W: fillW, H: trackH}, s.RGBA(255, 255, 255, 0.94), rad)
	}
	if interactive {
		kx := r.X + fillW - knobD/2
		if kx < r.X {
			kx = r.X
		}
		if kx+knobD > r.X+r.W {
			kx = r.X + r.W - knobD
		}
		knobRect := ui.Rect{X: kx, Y: cy - knobD/2, W: knobD, H: knobD}
		p.Fill(ui.Rect{X: knobRect.X, Y: knobRect.Y + 1, W: knobRect.W, H: knobRect.H}, s.RGBA(0, 0, 0, 0.28), knobD/2)
		p.Fill(knobRect, s.RGB(255, 255, 255), knobD/2)
	}
}
