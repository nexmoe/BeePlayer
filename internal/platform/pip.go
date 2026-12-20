package platform

import (
	"errors"
	"math"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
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
	Window            mygo.WindowOptions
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
