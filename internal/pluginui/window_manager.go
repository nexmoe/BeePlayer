package pluginui

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// WindowStyle specifies the visual presentation & chrome of a custom plugin window.
type WindowStyle string

const (
	WindowStyleNormal    WindowStyle = "normal"
	WindowStyleUtility   WindowStyle = "utility"
	WindowStyleHUD       WindowStyle = "hud"
	WindowStyleFrameless WindowStyle = "frameless"
	WindowStyleModal     WindowStyle = "modal"
	WindowStyleSheet     WindowStyle = "sheet"
)

// WindowContentMode specifies whether a custom window renders Mode A SDUI or Mode B WebView.
type WindowContentMode string

const (
	WindowContentSDUI    WindowContentMode = "sdui"
	WindowContentWebView WindowContentMode = "webview"
)

// WindowBounds captures window geometry in DIPs.
type WindowBounds struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// PluginWindowSpec configures a custom plugin window created through WindowManager.
type PluginWindowSpec struct {
	ID           string            `json:"id,omitempty"`
	PluginID     string            `json:"pluginId"`
	Title        string            `json:"title"`
	Style        WindowStyle       `json:"style,omitempty"`
	ContentMode  WindowContentMode `json:"contentMode,omitempty"`
	SurfaceID    string            `json:"surfaceId,omitempty"`
	Width        int               `json:"width,omitempty"`
	Height       int               `json:"height,omitempty"`
	MinWidth     int               `json:"minWidth,omitempty"`
	MinHeight    int               `json:"minHeight,omitempty"`
	X            int               `json:"x,omitempty"`
	Y            int               `json:"y,omitempty"`
	AlwaysOnTop  bool              `json:"alwaysOnTop,omitempty"`
	Resizable    *bool             `json:"resizable,omitempty"`
	Vibrancy     bool              `json:"vibrancy,omitempty"`
	Transparent  bool              `json:"transparent,omitempty"`
	ParentWindow *mygo.Window      `json:"-"`
	SingletonKey string            `json:"singletonKey,omitempty"`
	StateKey     string            `json:"stateKey,omitempty"`

	// Optional content bindings
	SDUISurface  *SDUISurface        `json:"-"`
	RenderCtx    RenderContext       `json:"-"`
	WebViewHost  *WebViewSurfaceHost `json:"-"`
}

// NativeWindowHandle abstracts a live `*mygo.Window` so WindowManager works seamlessly
// both in production GUI sessions and in headless unit tests.
type NativeWindowHandle interface {
	Focus()
	Show()
	Hide()
	SetTitle(title string)
	SetBounds(b WindowBounds)
	Close()
	IsDestroyed() bool
	Window() *mygo.Window
}

type mygoWindowHandle struct {
	win *mygo.Window
}

func (h *mygoWindowHandle) Focus() {
	if h != nil && h.win != nil && !h.win.IsDestroyed() {
		h.win.Show()
		h.win.Focus()
	}
}

func (h *mygoWindowHandle) Show() {
	if h != nil && h.win != nil && !h.win.IsDestroyed() {
		h.win.Show()
	}
}

func (h *mygoWindowHandle) Hide() {
	if h != nil && h.win != nil && !h.win.IsDestroyed() {
		h.win.Hide()
	}
}

func (h *mygoWindowHandle) SetTitle(title string) {
	if h != nil && h.win != nil && !h.win.IsDestroyed() {
		h.win.SetTitle(title)
	}
}

func (h *mygoWindowHandle) SetBounds(b WindowBounds) {
	if h != nil && h.win != nil && !h.win.IsDestroyed() {
		h.win.SetBounds(mygo.Rectangle{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height})
	}
}

func (h *mygoWindowHandle) Close() {
	if h != nil && h.win != nil && !h.win.IsDestroyed() {
		h.win.Close()
	}
}

func (h *mygoWindowHandle) IsDestroyed() bool {
	return h == nil || h.win == nil || h.win.IsDestroyed()
}

func (h *mygoWindowHandle) Window() *mygo.Window {
	if h == nil {
		return nil
	}
	return h.win
}

// ManagedWindow tracks a live custom plugin window managed by WindowManager.
type ManagedWindow struct {
	Spec       PluginWindowSpec
	Bounds     WindowBounds
	Visible    bool
	Focused    bool
	Closed     bool
	FocusCount int

	handle NativeWindowHandle
}

// PopoverSpec configures an anchored popover attached to a slot/element anchor.
type PopoverSpec struct {
	ID          string            `json:"id,omitempty"`
	PluginID    string            `json:"pluginId"`
	AnchorID    string            `json:"anchorId"`
	SurfaceID   string            `json:"surfaceId,omitempty"`
	ContentMode WindowContentMode `json:"contentMode,omitempty"`
	Width       int               `json:"width,omitempty"`
	Height      int               `json:"height,omitempty"`
	Placement   string            `json:"placement,omitempty"` // top | bottom | left | right
	SDUISurface *SDUISurface      `json:"-"`
	WebViewHost *WebViewSurfaceHost `json:"-"`
}

// ManagedPopover tracks an open anchored popover owned by a plugin.
type ManagedPopover struct {
	Spec   PopoverSpec
	Open   bool
}

// WindowManager manages custom plugin windows and anchored popovers, enforcing
// singletonKey deduplication and automatic teardown on plugin unload.
type WindowManager struct {
	mu          sync.RWMutex
	windows     map[string]*ManagedWindow
	singletons  map[string]string // pluginID + "::" + singletonKey -> windowID
	popovers    map[string]*ManagedPopover
	factory     func(spec PluginWindowSpec) (NativeWindowHandle, error)
	nextID      atomic.Uint64
	subNext     uint64
	subscribers map[uint64]func()
}

// NewWindowManager creates a WindowManager. If factory is nil, DefaultNativeWindowFactory is used
// when mygo.App.IsReady() is true.
func NewWindowManager(factory func(spec PluginWindowSpec) (NativeWindowHandle, error)) *WindowManager {
	return &WindowManager{
		windows:     make(map[string]*ManagedWindow),
		singletons:  make(map[string]string),
		popovers:    make(map[string]*ManagedPopover),
		factory:     factory,
		subscribers: make(map[uint64]func()),
	}
}

// DefaultNativeWindowFactory constructs a real *mygo.Window configured according to PluginWindowSpec.
func DefaultNativeWindowFactory(spec PluginWindowSpec) (NativeWindowHandle, error) {
	if !mygo.App.IsReady() {
		return nil, nil
	}
	opts := mygo.WindowOptions{
		Title:       spec.Title,
		Width:       spec.Width,
		Height:      spec.Height,
		MinWidth:    spec.MinWidth,
		MinHeight:   spec.MinHeight,
		X:           spec.X,
		Y:           spec.Y,
		AlwaysOnTop: spec.AlwaysOnTop,
		Transparent: spec.Transparent || spec.Vibrancy,
		Parent:      spec.ParentWindow,
		StateKey:    spec.StateKey,
	}
	if spec.Resizable != nil {
		opts.DisableResize = !*spec.Resizable
	}
	switch spec.Style {
	case WindowStyleFrameless:
		opts.Frameless = true
	case WindowStyleUtility, WindowStyleHUD:
		opts.Panel = true
		opts.AlwaysOnTop = true
		if spec.Style == WindowStyleHUD {
			opts.Transparent = true
		}
	case WindowStyleModal, WindowStyleSheet:
		opts.Modal = true
	}

	if spec.ContentMode == WindowContentSDUI && spec.SDUISurface != nil {
		surf := spec.SDUISurface
		rctx := spec.RenderCtx
		opts.Content = ui.View(func() {
			RenderSDUI(surf, rctx)
		})
	} else if spec.WebViewHost != nil {
		opts.Page = mygo.PageOptions{
			Untrusted:     true,
			PreloadScript: spec.WebViewHost.PreloadScript(),
		}
	}

	win := mygo.NewWindow(opts)
	return &mygoWindowHandle{win: win}, nil
}

// Subscribe registers a listener notified on window or popover lifecycle changes.
func (wm *WindowManager) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	wm.mu.Lock()
	wm.subNext++
	id := wm.subNext
	wm.subscribers[id] = fn
	wm.mu.Unlock()
	return func() {
		wm.mu.Lock()
		delete(wm.subscribers, id)
		wm.mu.Unlock()
	}
}

func (wm *WindowManager) notify() {
	wm.mu.RLock()
	fns := make([]func(), 0, len(wm.subscribers))
	for _, fn := range wm.subscribers {
		fns = append(fns, fn)
	}
	wm.mu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}

// CreateWindow opens a custom plugin window, or focuses and returns the existing window
// if SingletonKey matches an already open window for the same plugin.
func (wm *WindowManager) CreateWindow(spec PluginWindowSpec) (*ManagedWindow, error) {
	if strings.TrimSpace(spec.PluginID) == "" {
		return nil, fmt.Errorf("pluginId is required to create a window")
	}
	if spec.Style == "" {
		spec.Style = WindowStyleNormal
	}
	switch spec.Style {
	case WindowStyleNormal, WindowStyleUtility, WindowStyleHUD, WindowStyleFrameless, WindowStyleModal, WindowStyleSheet:
	default:
		return nil, fmt.Errorf("unsupported window style %q", spec.Style)
	}
	if spec.ContentMode == "" {
		spec.ContentMode = WindowContentSDUI
	}
	if spec.Width <= 0 {
		spec.Width = 520
	}
	if spec.Height <= 0 {
		spec.Height = 400
	}
	if spec.Title == "" {
		spec.Title = spec.PluginID
	}

	// Enforce SingletonKey deduplication by focusing existing window.
	if spec.SingletonKey != "" {
		sKey := spec.PluginID + "::" + spec.SingletonKey
		wm.mu.Lock()
		if existingID, ok := wm.singletons[sKey]; ok {
			if existing, exists := wm.windows[existingID]; exists && !existing.Closed {
				existing.Focused = true
				existing.Visible = true
				existing.FocusCount++
				h := existing.handle
				wm.mu.Unlock()
				if h != nil {
					h.Focus()
				}
				wm.notify()
				return existing, nil
			}
		}
		wm.mu.Unlock()
	}

	if spec.ID == "" {
		spec.ID = fmt.Sprintf("pwin-%d", wm.nextID.Add(1))
	}

	factory := wm.factory
	if factory == nil {
		factory = DefaultNativeWindowFactory
	}
	handle, err := factory(spec)
	if err != nil {
		return nil, err
	}

	mw := &ManagedWindow{
		Spec: spec,
		Bounds: WindowBounds{
			X:      spec.X,
			Y:      spec.Y,
			Width:  spec.Width,
			Height: spec.Height,
		},
		Visible:    true,
		Focused:    true,
		FocusCount: 1,
		handle:     handle,
	}

	wm.mu.Lock()
	wm.windows[spec.ID] = mw
	if spec.SingletonKey != "" {
		wm.singletons[spec.PluginID+"::"+spec.SingletonKey] = spec.ID
	}
	wm.mu.Unlock()

	if handle != nil {
		handle.Show()
	}
	wm.notify()
	return mw, nil
}

// FocusWindow brings window id to the front.
func (wm *WindowManager) FocusWindow(id string) error {
	wm.mu.Lock()
	mw, ok := wm.windows[id]
	if !ok || mw.Closed {
		wm.mu.Unlock()
		return fmt.Errorf("window %q not found", id)
	}
	for _, other := range wm.windows {
		other.Focused = false
	}
	mw.Focused = true
	mw.Visible = true
	mw.FocusCount++
	h := mw.handle
	wm.mu.Unlock()

	if h != nil {
		h.Focus()
	}
	wm.notify()
	return nil
}

// ResizeWindow updates the width and height of window id, respecting MinWidth/MinHeight.
func (wm *WindowManager) ResizeWindow(id string, w, h int) error {
	wm.mu.Lock()
	mw, ok := wm.windows[id]
	if !ok || mw.Closed {
		wm.mu.Unlock()
		return fmt.Errorf("window %q not found", id)
	}
	if mw.Spec.MinWidth > 0 && w < mw.Spec.MinWidth {
		w = mw.Spec.MinWidth
	}
	if mw.Spec.MinHeight > 0 && h < mw.Spec.MinHeight {
		h = mw.Spec.MinHeight
	}
	if w <= 0 || h <= 0 {
		wm.mu.Unlock()
		return fmt.Errorf("invalid window dimensions %dx%d", w, h)
	}
	mw.Bounds.Width = w
	mw.Bounds.Height = h
	bounds := mw.Bounds
	handle := mw.handle
	wm.mu.Unlock()

	if handle != nil {
		handle.SetBounds(bounds)
	}
	wm.notify()
	return nil
}

// SetWindowBounds moves and resizes window id.
func (wm *WindowManager) SetWindowBounds(id string, bounds WindowBounds) error {
	wm.mu.Lock()
	mw, ok := wm.windows[id]
	if !ok || mw.Closed {
		wm.mu.Unlock()
		return fmt.Errorf("window %q not found", id)
	}
	if mw.Spec.MinWidth > 0 && bounds.Width < mw.Spec.MinWidth {
		bounds.Width = mw.Spec.MinWidth
	}
	if mw.Spec.MinHeight > 0 && bounds.Height < mw.Spec.MinHeight {
		bounds.Height = mw.Spec.MinHeight
	}
	mw.Bounds = bounds
	handle := mw.handle
	wm.mu.Unlock()

	if handle != nil {
		handle.SetBounds(bounds)
	}
	wm.notify()
	return nil
}

// CloseWindow closes and removes window id.
func (wm *WindowManager) CloseWindow(id string) error {
	wm.mu.Lock()
	mw, ok := wm.windows[id]
	if !ok {
		wm.mu.Unlock()
		return fmt.Errorf("window %q not found", id)
	}
	delete(wm.windows, id)
	if mw.Spec.SingletonKey != "" {
		sKey := mw.Spec.PluginID + "::" + mw.Spec.SingletonKey
		if wm.singletons[sKey] == id {
			delete(wm.singletons, sKey)
		}
	}
	mw.Closed = true
	mw.Visible = false
	mw.Focused = false
	handle := mw.handle
	mw.handle = nil
	wm.mu.Unlock()

	if handle != nil {
		handle.Close()
	}
	wm.notify()
	return nil
}

// GetWindow returns a managed window by ID.
func (wm *WindowManager) GetWindow(id string) (*ManagedWindow, bool) {
	wm.mu.RLock()
	defer wm.mu.RUnlock()
	mw, ok := wm.windows[id]
	return mw, ok
}

// Windows returns all currently open plugin windows sorted by ID.
func (wm *WindowManager) Windows() []*ManagedWindow {
	wm.mu.RLock()
	out := make([]*ManagedWindow, 0, len(wm.windows))
	for _, mw := range wm.windows {
		out = append(out, mw)
	}
	wm.mu.RUnlock()
	slices.SortFunc(out, func(a, b *ManagedWindow) int {
		return strings.Compare(a.Spec.ID, b.Spec.ID)
	})
	return out
}

// WindowsByPlugin returns all open windows owned by pluginID.
func (wm *WindowManager) WindowsByPlugin(pluginID string) []*ManagedWindow {
	wm.mu.RLock()
	var out []*ManagedWindow
	for _, mw := range wm.windows {
		if mw.Spec.PluginID == pluginID {
			out = append(out, mw)
		}
	}
	wm.mu.RUnlock()
	slices.SortFunc(out, func(a, b *ManagedWindow) int {
		return strings.Compare(a.Spec.ID, b.Spec.ID)
	})
	return out
}

// OpenPopover registers and opens an anchored popover owned by spec.PluginID.
func (wm *WindowManager) OpenPopover(spec PopoverSpec) (*ManagedPopover, error) {
	if strings.TrimSpace(spec.PluginID) == "" || strings.TrimSpace(spec.AnchorID) == "" {
		return nil, fmt.Errorf("popover requires pluginId and anchorId")
	}
	if spec.ID == "" {
		spec.ID = fmt.Sprintf("ppop-%d", wm.nextID.Add(1))
	}
	if spec.Width <= 0 {
		spec.Width = 260
	}
	if spec.Height <= 0 {
		spec.Height = 200
	}
	if spec.Placement == "" {
		spec.Placement = "bottom"
	}
	mp := &ManagedPopover{
		Spec: spec,
		Open: true,
	}
	wm.mu.Lock()
	wm.popovers[spec.ID] = mp
	wm.mu.Unlock()
	wm.notify()
	return mp, nil
}

// ClosePopover closes and removes an anchored popover by ID.
func (wm *WindowManager) ClosePopover(id string) {
	wm.mu.Lock()
	mp, ok := wm.popovers[id]
	if ok {
		mp.Open = false
		delete(wm.popovers, id)
	}
	wm.mu.Unlock()
	if ok {
		wm.notify()
	}
}

// ActivePopovers returns all currently open anchored popovers sorted by ID.
func (wm *WindowManager) ActivePopovers() []*ManagedPopover {
	wm.mu.RLock()
	out := make([]*ManagedPopover, 0, len(wm.popovers))
	for _, mp := range wm.popovers {
		if mp.Open {
			out = append(out, mp)
		}
	}
	wm.mu.RUnlock()
	slices.SortFunc(out, func(a, b *ManagedPopover) int {
		return strings.Compare(a.Spec.ID, b.Spec.ID)
	})
	return out
}

// UnregisterPlugin automatically closes all custom windows and anchored popovers owned by pluginID.
func (wm *WindowManager) UnregisterPlugin(pluginID string) {
	wm.mu.Lock()
	var handles []NativeWindowHandle
	changed := false
	for id, mw := range wm.windows {
		if mw.Spec.PluginID == pluginID {
			delete(wm.windows, id)
			mw.Closed = true
			mw.Visible = false
			mw.Focused = false
			if mw.handle != nil {
				handles = append(handles, mw.handle)
				mw.handle = nil
			}
			changed = true
		}
	}
	for sKey := range wm.singletons {
		if strings.HasPrefix(sKey, pluginID+"::") {
			delete(wm.singletons, sKey)
		}
	}
	for id, mp := range wm.popovers {
		if mp.Spec.PluginID == pluginID {
			mp.Open = false
			delete(wm.popovers, id)
			changed = true
		}
	}
	wm.mu.Unlock()

	for _, h := range handles {
		h.Close()
	}
	if changed {
		wm.notify()
	}
}
