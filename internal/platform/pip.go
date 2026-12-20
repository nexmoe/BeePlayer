package platform

import (
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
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

// PIPHUDProps configures the Apple macOS native icon-only hover HUD rendered
// over a Picture-in-Picture window.
type PIPHUDProps struct {
	// Video optionally renders the shared playback surface behind the HUD.
	Video *ui.VideoPlayer
	// Content optionally renders custom content behind the hover HUD.
	Content func()
	// Title and AudioOnly optionally render a centered title fallback for
	// audio-only media when no video track is active.
	Title     func() string
	AudioOnly func() bool

	// Paused reports whether playback is currently paused.
	Paused func() bool
	// Muted optionally reports whether audio is muted. When both Muted and
	// OnToggleMute are non-nil, a matching circular mute button is shown beside
	// the top-right Return-to-Window button.
	Muted func() bool

	// OnTogglePlay toggles play/pause (center button and Space key).
	OnTogglePlay func()
	// OnReturn exits PiP back to the main window (top-right button, double-click, Esc).
	OnReturn func()
	// OnClose closes Picture-in-Picture (top-left button). Defaults to OnReturn.
	OnClose func()
	// OnToggleMute optionally toggles audio mute.
	OnToggleMute func()

	// DisableAnimations jumps opacity/scale transitions immediately.
	DisableAnimations bool
	// WakeDuration controls how long keyboard/touch wake keeps the HUD visible
	// (defaults to 1800ms).
	WakeDuration time.Duration
	// OnHUDState is an optional hook notified when HUD visibility changes.
	OnHUDState func(visible bool)
}

const (
	pipHUDInset           float32 = 10
	pipHUDCornerBtnSize   float32 = 28
	pipHUDCornerIconSize  float32 = 14
	pipHUDCenterBtnSize   float32 = 44
	pipHUDCenterIconSize  float32 = 20
	pipHUDTopScrimHeight  float32 = 44
	pipHUDHiddenScale     float32 = 0.95
	pipHUDLineStrokeWidth         = 1.85
	pipHUDWakeDuration            = 1800 * time.Millisecond
)

var (
	pipHUDShowOpacityAnim = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
	pipHUDHideOpacityAnim = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseIn, NonMotion: true}
	pipHUDShowScaleAnim   = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}
	pipHUDHideScaleAnim   = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseIn}

	pipHUDButtonTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}

	pipHUDCornerBtnShadow = s.Shadow(
		s.BoxShadow{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, 0.28)},
	)
	pipHUDCenterBtnShadow = s.Shadow(
		s.BoxShadow{Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, 0.34)},
		s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.22)},
	)

	pipHUDCornerBtnStyle = s.Of(
		s.Width(pipHUDCornerBtnSize),
		s.Height(pipHUDCornerBtnSize),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.RGBA(20, 20, 22, 0.68)),
		s.BorderWidth(1),
		s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
		s.TextColor(s.RGB(255, 255, 255)),
		s.Cursor(s.CursorPointer),
		pipHUDCornerBtnShadow,
		s.Hover(
			s.Background(s.RGBA(38, 38, 42, 0.84)),
			s.Scale(1.06),
		),
		s.Pressed(
			s.Background(s.RGBA(28, 28, 32, 0.90)),
			s.Scale(0.92),
		),
		ui.Animate(pipHUDButtonTransition),
	)

	pipHUDCenterBtnStyle = s.Of(
		s.Width(pipHUDCenterBtnSize),
		s.Height(pipHUDCenterBtnSize),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.RGBA(20, 20, 22, 0.72)),
		s.BorderWidth(1),
		s.BorderColor(s.RGBA(255, 255, 255, 0.18)),
		s.TextColor(s.RGB(255, 255, 255)),
		s.Cursor(s.CursorPointer),
		pipHUDCenterBtnShadow,
		s.Hover(
			s.Background(s.RGBA(38, 38, 42, 0.86)),
			s.Scale(1.07),
		),
		s.Pressed(
			s.Background(s.RGBA(28, 28, 32, 0.92)),
			s.Scale(0.92),
		),
		ui.Animate(pipHUDButtonTransition),
	)

	pipHUDTopScrimStyle = s.Of(
		s.Position(s.Absolute),
		s.Top(0),
		s.Left(0),
		s.Right(0),
		s.Height(pipHUDTopScrimHeight),
		ui.GradientFill(ui.LinearGradient{
			From:  s.RGBA(0, 0, 0, 0.35),
			To:    s.RGBA(0, 0, 0, 0),
			Angle: 180,
		}),
	)

	pipIconMu    sync.RWMutex
	pipIconCache = map[string]*ui.SVG{}
	pipIconCtors = map[string]func() *line.Icon{
		"close":  line.CircleX,
		"return": line.PictureInPicture,
		"play":   line.Play,
		"pause":  line.Pause,
		"volume": line.Volume2,
		"mute":   line.VolumeX,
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

// RenderPIPHUD renders a refined Apple macOS native icon-only hover HUD over
// the floating Picture-in-Picture playback surface.
//
// When not hovered (and not briefly woken by touch or keyboard input), the HUD
// stays completely transparent (opacity 0) and non-interactive so the video
// plays unobstructed edge-to-edge. On hover, circular frosted glass icon
// buttons appear at Top-Left (Close), Top-Right (Return to Window, plus an
// optional Mute toggle), and Dead-Center (Play/Pause) with only a subtle 44px
// top gradient scrim so bottom subtitles remain completely unobstructed.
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

	hovered := ui.NewSignal(false)
	woken := ui.NewSignal(false)
	hudVisible := ui.NewMemo(func() bool {
		return hovered.Get() || woken.Get()
	})

	wakeDuration := props.WakeDuration
	if wakeDuration <= 0 {
		wakeDuration = pipHUDWakeDuration
	}
	ctx := ui.Current()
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
	hudScale := ui.NewAnimated(pipHUDHiddenScale, pipHUDShowScaleAnim)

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
				hudScale.Jump(1)
			} else {
				hudOpacity.Jump(0)
				hudScale.Jump(pipHUDHiddenScale)
			}
			return
		}
		if show {
			hudOpacity.Animate(1, pipHUDShowOpacityAnim)
			hudScale.Animate(1, pipHUDShowScaleAnim)
		} else {
			hudOpacity.Animate(0, pipHUDHideOpacityAnim)
			hudScale.Animate(pipHUDHiddenScale, pipHUDHideScaleAnim)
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

	ui.Box().
		Label("Picture-in-Picture").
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
								s.SingleLine(true),
							)
						})
				})
			}

			// Hover-only Apple macOS HUD overlay: 100% invisible and non-interactive at rest.
			ui.Box().
				Label("PiP Controls").
				PassThrough(true).
				IgnoreInput(hudHidden).
				AccessHidden(hudHidden).
				Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					ui.LiveOpacity(hudOpacity),
				).
				Children(func() {
					// Subtle top gradient scrim only (44px tall) so top buttons stay crisp
					// over bright video frames while bottom subtitles stay completely clear.
					ui.Box().
						IgnoreInput(true).
						Style(pipHUDTopScrimStyle)

					// Dead Center: Circular frosted Play / Pause button.
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
							s.Align(s.Center),
							s.Justify(s.Center),
							ui.LivePose(ui.AnimatedPose{Scale: hudScale}),
						).
						Children(func() {
							ui.ButtonBase().
								Label(func() string {
									if isPaused() {
										return "Play"
									}
									return "Pause"
								}).
								Tooltip(func() string {
									if isPaused() {
										return "Play"
									}
									return "Pause"
								}).
								OnClick(onTogglePlay).
								Style(pipHUDCenterBtnStyle).
								Children(func() {
									ui.Icon(func() *ui.SVG {
										if isPaused() {
											return pipIcon("play")
										}
										return pipIcon("pause")
									}).Style(
										s.Width(pipHUDCenterIconSize),
										s.Height(pipHUDCenterIconSize),
									)
								})
						})

					// Top-Left: Circular frosted Close (✕) button.
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(pipHUDInset),
							s.Left(pipHUDInset),
							ui.LivePose(ui.AnimatedPose{Scale: hudScale}),
						).
						Children(func() {
							ui.ButtonBase().
								Label("Close Picture-in-Picture").
								Tooltip("Close Picture-in-Picture").
								OnClick(onClose).
								Style(pipHUDCornerBtnStyle).
								Children(func() {
									ui.Icon(pipIcon("close")).Style(
										s.Width(pipHUDCornerIconSize),
										s.Height(pipHUDCornerIconSize),
									)
								})
						})

					// Top-Right: Optional Mute toggle + Return-to-Window circular button.
					ui.Row().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(pipHUDInset),
							s.Right(pipHUDInset),
							s.Gap(6),
							s.Align(s.Center),
							ui.LivePose(ui.AnimatedPose{Scale: hudScale}),
						).
						Children(func() {
							if props.OnToggleMute != nil && props.Muted != nil {
								isMuted := props.Muted
								ui.ButtonBase().
									Label(func() string {
										if isMuted() {
											return "Unmute"
										}
										return "Mute"
									}).
									Tooltip(func() string {
										if isMuted() {
											return "Unmute"
										}
										return "Mute"
									}).
									OnClick(props.OnToggleMute).
									Style(pipHUDCornerBtnStyle).
									Children(func() {
										ui.Icon(func() *ui.SVG {
											if isMuted() {
												return pipIcon("mute")
											}
											return pipIcon("volume")
										}).Style(
											s.Width(pipHUDCornerIconSize),
											s.Height(pipHUDCornerIconSize),
										)
									})
							}

							ui.ButtonBase().
								Label("Return to Window").
								Tooltip("Return to Window").
								OnClick(onReturn).
								Style(pipHUDCornerBtnStyle).
								Children(func() {
									ui.Icon(pipIcon("return")).Style(
										s.Width(pipHUDCornerIconSize),
										s.Height(pipHUDCornerIconSize),
									)
								})
						})
				})
		})
}
