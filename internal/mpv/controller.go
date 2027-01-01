package mpv

import (
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// EventType is the event identifier defined by libmpv.
type EventType int32

const (
	EventShutdown         EventType = 1
	EventLogMessage       EventType = 2
	EventGetPropertyReply EventType = 3
	EventSetPropertyReply EventType = 4
	EventCommandReply     EventType = 5
	EventStartFile        EventType = 6
	EventEndFile          EventType = 7
	EventFileLoaded       EventType = 8
	EventClientMessage    EventType = 16
	EventSeek             EventType = 20
	EventPlaybackRestart  EventType = 21
	EventPropertyChange   EventType = 22
	EventHook             EventType = 25
)

type Event struct {
	Type                         EventType
	Error                        int32
	ReplyUserdata                uint64
	Name                         string
	Value                        any
	Reason                       int32
	PlaylistEntryID              int64
	LogPrefix, LogLevel, LogText string
	Args                         []string
	HookID                       uint64
}

// Backend permits replacing libmpv at the process boundary in headless clients.
type Backend interface {
	Start() error
	Get(string, Format) (any, error)
	Set(string, Format, any) error
	Observe(uint64, string, Format) error
	Unobserve(uint64) error
	Command([]string, uint64, bool) error
	CommandString(string) error
	Poll(time.Duration) (Event, error)
	Wake()
	AddHook(uint64, string, int) error
	ContinueHook(uint64) error
	Close()
}

// PreInitBackend is an optional capability for backends that accept options
// before Start. Existing backends need not implement it.
type PreInitBackend interface{ SetPreInitOptions(map[string]string) error }

type queuedEvent struct {
	cb    func(Event)
	event Event
}

type hook struct {
	owner    string
	callback func(func())
}
type Controller struct {
	mu              sync.RWMutex
	backend         Backend
	started, closed bool
	quitting        bool
	done            chan struct{}
	shutdownDone    chan struct{}
	cleanups        map[uint64]func()
	eventCallback   atomic.Pointer[func(Event)]
	hooks           map[uint64]hook
	nextID          atomic.Uint64
	videoTrack      atomic.Int64
	dispatchMu      sync.Mutex
	dispatchCond    *sync.Cond
	dispatchQueue   []queuedEvent
	dispatchStopped bool
}

// SetPreInitOptions configures options which libmpv must receive before initialization.
// It must be called before Start; existing non-native backends remain compatible.
func (c *Controller) SetPreInitOptions(options map[string]string) error {
	return c.SetPreInitOptionsWithOptional(options, nil)
}

// SetPreInitOptionsWithOptional allows BeePlayer defaults to name build-dependent
// options. The native backend skips missing optional options. Explicit options
// take precedence and all other errors still fail startup.
func (c *Controller) SetPreInitOptionsWithOptional(options, optional map[string]string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.started {
		return errors.New("mpv controller already started or closed")
	}
	if len(options) == 0 && len(optional) == 0 {
		return nil
	}
	b, ok := c.backend.(PreInitBackend)
	if !ok {
		return errors.New("mpv backend does not support initialization options")
	}
	merged := make(map[string]string, len(options)+len(optional))
	maps.Copy(merged, optional)
	maps.Copy(merged, options)
	if native, ok := b.(*nativeBackend); ok {
		native.optional = maps.Clone(optional)
		for name := range options {
			delete(native.optional, name)
		}
	}
	return b.SetPreInitOptions(merged)
}

func NewController(b Backend) *Controller {
	return &Controller{backend: b, hooks: map[uint64]hook{}, cleanups: map[uint64]func(){}, shutdownDone: make(chan struct{})}
}
func NewNativeController(l *Library) *Controller { return NewController(&nativeBackend{lib: l}) }

// NewLazyNativeController loads libmpv on the first Start call.
func NewLazyNativeController(load func() (*Library, error)) *Controller {
	return NewController(&nativeBackend{load: load})
}

func (c *Controller) SetEventCallback(f func(Event)) {
	if f == nil {
		c.eventCallback.Store(nil)
		return
	}
	c.eventCallback.Store(&f)
}
func (c *Controller) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("mpv controller closed")
	}
	if c.started {
		return nil
	}
	if c.backend == nil {
		return errors.New("nil mpv backend")
	}
	if e := c.backend.Start(); e != nil {
		return e
	}
	c.started = true
	c.dispatchCond = sync.NewCond(&c.dispatchMu)
	go c.dispatchEvents()
	c.done = make(chan struct{})
	go c.loop(c.done)
	return nil
}
func (c *Controller) loop(done chan struct{}) {
	defer close(done)
	defer func() { c.dispatchMu.Lock(); c.dispatchStopped = true; c.dispatchCond.Signal(); c.dispatchMu.Unlock() }()
	pollTimeout := 100 * time.Millisecond
	if _, native := c.backend.(*nativeBackend); native {
		// Shutdown wakes libmpv immediately via mpv_wakeup, so avoid waking 10x/sec when idle.
		pollTimeout = 2 * time.Second
	}
	for {
		e, err := c.backend.Poll(pollTimeout)
		if err != nil {
			return
		}
		if e.Type == 0 {
			c.mu.RLock()
			closed := c.closed
			c.mu.RUnlock()
			if closed {
				return
			}
			continue
		}
		if e.Type == EventPropertyChange && e.Name == "vid" {
			id, _ := e.Value.(int64)
			c.videoTrack.Store(id)
		}
		if e.Type == EventHook {
			c.mu.RLock()
			h, hasHook := c.hooks[e.ReplyUserdata]
			c.mu.RUnlock()
			id := e.HookID
			var once sync.Once
			next := func() {
				once.Do(func() {
					c.mu.RLock()
					defer c.mu.RUnlock()
					if !c.closed {
						_ = c.backend.ContinueHook(id)
					}
				})
			}
			if hasHook && h.callback != nil {
				go h.callback(next)
			} else {
				next()
			}
		}
		if cbPtr := c.eventCallback.Load(); cbPtr != nil {
			c.enqueueEvent(*cbPtr, e)
		}
		if e.Type == EventShutdown {
			return
		}
	}
}

func (c *Controller) enqueueEvent(cb func(Event), e Event) {
	c.dispatchMu.Lock()
	c.dispatchQueue = append(c.dispatchQueue, queuedEvent{cb, e})
	if len(c.dispatchQueue) == 1 {
		c.dispatchCond.Signal()
	}
	c.dispatchMu.Unlock()
}

// dispatchEvents preserves event order without blocking libmpv's event reader.
func (c *Controller) dispatchEvents() {
	var batch []queuedEvent
	for {
		c.dispatchMu.Lock()
		for len(c.dispatchQueue) == 0 && !c.dispatchStopped {
			c.dispatchCond.Wait()
		}
		if len(c.dispatchQueue) == 0 && c.dispatchStopped {
			c.dispatchMu.Unlock()
			return
		}
		batch, c.dispatchQueue = c.dispatchQueue, batch[:0]
		c.dispatchMu.Unlock()
		for i := range batch {
			v := batch[i]
			batch[i] = queuedEvent{} // Release payloads even if a later callback blocks.
			v.cb(v.event)
		}
		// Avoid holding an exceptional backlog for the rest of playback.
		if cap(batch) > 4096 {
			batch = nil
		}
	}
}
func (c *Controller) active() error {
	if !c.started || c.closed || c.quitting {
		return errors.New("mpv controller is not running")
	}
	return nil
}
func (c *Controller) Quit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.quitting {
		return nil
	}
	if err := c.active(); err != nil {
		return err
	}
	if err := c.backend.Unobserve(0); err != nil {
		return err
	}
	c.quitting = true
	if err := c.backend.Command([]string{"quit"}, 0, false); err != nil {
		c.quitting = false
		return err
	}
	return nil
}
func (c *Controller) Shutdown() {
	c.mu.Lock()
	if c.closed {
		done := c.shutdownDone
		c.mu.Unlock()
		<-done
		return
	}
	c.closed = true
	started, done := c.started, c.done
	if started {
		if !c.quitting {
			_ = c.backend.Unobserve(0)
		}
		c.backend.Wake()
	}
	cleanups := c.cleanups
	c.cleanups = nil
	c.mu.Unlock()
	if done != nil {
		<-done
	}
	for _, cleanup := range cleanups {
		cleanup()
	}
	if started {
		c.backend.Close()
	}
	close(c.shutdownDone)
}
func (c *Controller) get(name string, f Format) (any, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return nil, e
	}
	return c.backend.Get(name, f)
}
func (c *Controller) set(name string, f Format, v any) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	return c.backend.Set(name, f, v)
}
func (c *Controller) GetFlag(n string) (bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return false, e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.getFlag(n)
	}
	v, e := c.backend.Get(n, FormatFlag)
	if e != nil {
		return false, e
	}
	x, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("invalid flag %T", v)
	}
	return x, nil
}
func (c *Controller) SetFlag(n string, v bool) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.setFlag(n, v)
	}
	return c.backend.Set(n, FormatFlag, v)
}
func (c *Controller) GetInt(n string) (int64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return 0, e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.getInt(n)
	}
	v, e := c.backend.Get(n, FormatInt64)
	if e != nil {
		return 0, e
	}
	x, ok := v.(int64)
	if !ok {
		return 0, fmt.Errorf("invalid integer %T", v)
	}
	return x, nil
}
func (c *Controller) SetInt(n string, v int64) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.setInt(n, v)
	}
	return c.backend.Set(n, FormatInt64, v)
}
func (c *Controller) GetDouble(n string) (float64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return 0, e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.getDouble(n)
	}
	v, e := c.backend.Get(n, FormatDouble)
	if e != nil {
		return 0, e
	}
	x, ok := v.(float64)
	if !ok {
		return 0, fmt.Errorf("invalid double %T", v)
	}
	return x, nil
}
func (c *Controller) SetDouble(n string, v float64) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.setDouble(n, v)
	}
	return c.backend.Set(n, FormatDouble, v)
}
func (c *Controller) GetString(n string) (string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return "", e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.getString(n)
	}
	v, e := c.backend.Get(n, FormatString)
	if e != nil {
		return "", e
	}
	x, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("invalid string %T", v)
	}
	return x, nil
}
func (c *Controller) SetString(n, v string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	if nb, ok := c.backend.(*nativeBackend); ok {
		return nb.setString(n, v)
	}
	return c.backend.Set(n, FormatString, v)
}
func (c *Controller) GetNode(n string) (any, error)                { return c.get(n, FormatNode) }
func (c *Controller) SetNode(n string, v any) error                { return c.set(n, FormatNode, v) }
func (c *Controller) Command(args ...string) error                 { return c.command(0, false, args) }
func (c *Controller) CommandAsync(id uint64, args ...string) error { return c.command(id, true, args) }
func (c *Controller) command(id uint64, async bool, args []string) error {
	if len(args) == 0 {
		return errors.New("empty command")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	return c.backend.Command(args, id, async)
}
func (c *Controller) CommandString(s string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	return c.backend.CommandString(s)
}
func (c *Controller) AddHook(ownerID, name string, priority int, cb func(func())) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active() != nil || cb == nil {
		return 0
	}
	id := c.nextID.Add(1)
	if e := c.backend.AddHook(id, name, priority); e != nil {
		return 0
	}
	c.hooks[id] = hook{ownerID, cb}
	return id
}
func (c *Controller) RemoveHooks(ownerID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, h := range c.hooks {
		if h.owner == ownerID {
			delete(c.hooks, id)
		}
	}
}

var observedProperties = map[string]Format{
	"track-list": FormatNone, "vf": FormatNone, "af": FormatNone, "audio-device-list": FormatNone,
	"vid": FormatInt64, "aid": FormatInt64, "sid": FormatInt64, "secondary-sid": FormatInt64, "pause": FormatFlag, "loop-playlist": FormatString, "loop-file": FormatString, "chapter": FormatInt64, "deinterlace": FormatFlag, "hwdec": FormatString, "video-rotate": FormatInt64, "mute": FormatFlag, "volume": FormatDouble, "audio-delay": FormatDouble, "speed": FormatDouble, "secondary-sub-delay": FormatDouble, "secondary-sub-pos": FormatDouble, "secondary-sub-scale": FormatDouble, "secondary-sub-visibility": FormatFlag, "sub-delay": FormatDouble, "sub-pos": FormatDouble, "sub-scale": FormatDouble, "sub-visibility": FormatFlag, "contrast": FormatInt64, "brightness": FormatInt64, "gamma": FormatInt64, "hue": FormatInt64, "saturation": FormatInt64, "fullscreen": FormatFlag, "ontop": FormatFlag, "window-scale": FormatDouble, "media-title": FormatString, "video-params/rotate": FormatInt64, "video-params/primaries": FormatString, "video-params/gamma": FormatString, "idle-active": FormatFlag, "current-ao": FormatString,
	"seeking": FormatFlag, "eof-reached": FormatFlag, "time-pos": FormatDouble, "duration": FormatDouble, "playlist": FormatNone, "chapter-list": FormatNone, "video-params": FormatNode, "video-out-params": FormatNode, "video-crop": FormatString,
}

func (c *Controller) ObserveProperties() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return e
	}
	for n, f := range observedProperties {
		if e := c.backend.Observe(0, n, f); e != nil {
			return fmt.Errorf("observe %s: %w", n, e)
		}
	}
	return nil
}
func (c *Controller) LoadFile(path string) error { return c.Command("loadfile", path, "replace") }
func (c *Controller) LoadList(path string) error { return c.Command("loadlist", path, "replace") }
func (c *Controller) Seek(seconds float64) error {
	return c.Command("seek", strconv.FormatFloat(seconds, 'f', -1, 64), "relative")
}
func (c *Controller) SeekAbsolute(seconds float64) error {
	return c.Command("seek", strconv.FormatFloat(seconds, 'f', -1, 64), "absolute")
}
func (c *Controller) FrameStep() error         { return c.Command("frame-step") }
func (c *Controller) FrameBackStep() error     { return c.Command("frame-back-step") }
func (c *Controller) Screenshot() error        { return c.Command("screenshot") }
func (c *Controller) SubAdd(path string) error { return c.Command("sub-add", path) }
func (c *Controller) SubAddWithFlags(path, flags, title, lang string) error {
	args := []string{"sub-add", path, flags, title, lang}
	for len(args) > 2 && args[len(args)-1] == "" {
		args = args[:len(args)-1]
	}
	return c.Command(args...)
}
func (c *Controller) SubRemove(id int64) error {
	return c.Command("sub-remove", strconv.FormatInt(id, 10))
}
func (c *Controller) AudioAdd(path string) error { return c.Command("audio-add", path) }
func (c *Controller) PlaylistNext() error        { return c.Command("playlist-next") }
func (c *Controller) PlaylistPrev() error        { return c.Command("playlist-prev") }
func (c *Controller) PlaylistMove(from, to int) error {
	return c.Command("playlist-move", strconv.Itoa(from), strconv.Itoa(to))
}
func (c *Controller) PlaylistRemove(index int) error {
	return c.Command("playlist-remove", strconv.Itoa(index))
}
func (c *Controller) PlaylistClear() error          { return c.Command("playlist-clear") }
func (c *Controller) SetVideoFilter(s string) error { return c.SetString("vf", s) }
func (c *Controller) SetAudioFilter(s string) error { return c.SetString("af", s) }
func (c *Controller) WriteWatchLaterConfig() error  { return c.Command("write-watch-later-config") }

// NativeHandle supplies the libmpv handle to the render package. The caller must
// free its render context before calling Shutdown.
func (c *Controller) NativeHandle() (*Library, uintptr, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e := c.active(); e != nil {
		return nil, 0, e
	}
	b, ok := c.backend.(*nativeBackend)
	if !ok {
		return nil, 0, errors.New("backend has no native handle")
	}
	return b.lib, b.handle, nil
}

// AttachNative creates a native dependent while the handle is protected from
// shutdown, and registers cleanup before the handle can be destroyed.
func (c *Controller) AttachNative(create func(*Library, uintptr) error, cleanup func()) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.active(); err != nil {
		return nil, err
	}
	b, ok := c.backend.(*nativeBackend)
	if !ok {
		return nil, errors.New("backend has no native handle")
	}
	if err := create(b.lib, b.handle); err != nil {
		return nil, err
	}
	id := c.nextID.Add(1)
	c.cleanups[id] = cleanup
	return func() { c.mu.Lock(); delete(c.cleanups, id); c.mu.Unlock() }, nil
}

type nativeBackend struct {
	lib      *Library
	load     func() (*Library, error)
	handle   uintptr
	options  map[string]string
	optional map[string]string
}

func (b *nativeBackend) SetPreInitOptions(options map[string]string) error {
	b.options = options
	return nil
}

func (b *nativeBackend) err(rc int32) error {
	if rc >= 0 {
		return nil
	}
	return fmt.Errorf("libmpv: %s (%d)", readCString(b.lib.ErrorString(rc)), rc)
}
func (b *nativeBackend) Start() error {
	const optionNotFound = -5 // MPV_ERROR_OPTION_NOT_FOUND
	if b.lib == nil && b.load != nil {
		lib, err := b.load()
		if err != nil {
			return err
		}
		b.lib = lib
	}
	if b.lib == nil {
		return errors.New("nil library")
	}
	h := b.lib.Create()
	if h == 0 {
		return errors.New("mpv_create failed")
	}
	b.handle = h
	defaults := map[string]string{
		"vo": "libmpv", "hwdec": "auto", "gpu-hwdec-interop": "auto",
		"keep-open": "yes", "idle": "yes", "vd-lavc-threads": "0",
	}
	for _, name := range slices.Sorted(maps.Keys(defaults)) {
		if e := b.err(b.lib.SetOptionString(h, name, defaults[name])); e != nil {
			b.lib.TerminateDestroy(h)
			b.handle = 0
			return e
		}
	}
	if e := b.err(b.lib.SetOptionString(h, "pause", "yes")); e != nil {
		b.lib.TerminateDestroy(h)
		b.handle = 0
		return e
	}
	for _, name := range slices.Sorted(maps.Keys(b.options)) {
		rc := b.lib.SetOptionString(h, name, b.options[name])
		if _, optional := b.optional[name]; optional && rc == optionNotFound {
			continue
		}
		if e := b.err(rc); e != nil {
			b.lib.TerminateDestroy(h)
			b.handle = 0
			return fmt.Errorf("mpv option %s: %w", name, e)
		}
	}
	if e := b.err(b.lib.Initialize(h)); e != nil {
		b.lib.TerminateDestroy(h)
		b.handle = 0
		return e
	}
	_ = b.lib.RequestLogMessages(h, "warn")
	return nil
}
func (b *nativeBackend) callGetProp(name string, f Format, out unsafe.Pointer) int32 {
	if b.lib.getPropFn == 0 {
		return b.lib.GetProperty(b.handle, name, f, out)
	}
	var stack [128]byte
	var buf []byte
	if len(name)+1 <= len(stack) {
		buf = stack[:len(name)+1]
	} else {
		buf = make([]byte, len(name)+1)
	}
	copy(buf, name)
	buf[len(name)] = 0
	rc, _, _ := purego.SyscallN(b.lib.getPropFn, b.handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(f), uintptr(out))
	runtime.KeepAlive(buf)
	return int32(rc)
}

func (b *nativeBackend) callSetProp(name string, f Format, in unsafe.Pointer) int32 {
	if b.lib.setPropFn == 0 {
		return b.lib.SetProperty(b.handle, name, f, in)
	}
	var stack [128]byte
	var buf []byte
	if len(name)+1 <= len(stack) {
		buf = stack[:len(name)+1]
	} else {
		buf = make([]byte, len(name)+1)
	}
	copy(buf, name)
	buf[len(name)] = 0
	rc, _, _ := purego.SyscallN(b.lib.setPropFn, b.handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(f), uintptr(in))
	runtime.KeepAlive(buf)
	return int32(rc)
}

func (b *nativeBackend) callFree(p uintptr) {
	if b.lib.freeFn != 0 {
		purego.SyscallN(b.lib.freeFn, p)
		return
	}
	b.lib.Free(p)
}

func (b *nativeBackend) callFreeNode(n *Node) {
	if b.lib.freeNodeFn != 0 {
		purego.SyscallN(b.lib.freeNodeFn, uintptr(unsafe.Pointer(n)))
		runtime.KeepAlive(n)
		return
	}
	b.lib.FreeNodeContents(n)
}

func (b *nativeBackend) getFlag(name string) (bool, error) {
	var v int32
	e := b.err(b.callGetProp(name, FormatFlag, unsafe.Pointer(&v)))
	return v != 0, e
}

func (b *nativeBackend) getInt(name string) (int64, error) {
	var v int64
	e := b.err(b.callGetProp(name, FormatInt64, unsafe.Pointer(&v)))
	return v, e
}

func (b *nativeBackend) getDouble(name string) (float64, error) {
	var v float64
	e := b.err(b.callGetProp(name, FormatDouble, unsafe.Pointer(&v)))
	return v, e
}

func (b *nativeBackend) getString(name string) (string, error) {
	var p *byte
	e := b.err(b.callGetProp(name, FormatString, unsafe.Pointer(&p)))
	if e != nil {
		return "", e
	}
	s := readCString(p)
	b.callFree(uintptr(unsafe.Pointer(p)))
	return s, nil
}

func (b *nativeBackend) setFlag(name string, v bool) error {
	var i int32
	if v {
		i = 1
	}
	return b.err(b.callSetProp(name, FormatFlag, unsafe.Pointer(&i)))
}

func (b *nativeBackend) setInt(name string, v int64) error {
	return b.err(b.callSetProp(name, FormatInt64, unsafe.Pointer(&v)))
}

func (b *nativeBackend) setDouble(name string, v float64) error {
	return b.err(b.callSetProp(name, FormatDouble, unsafe.Pointer(&v)))
}

func (b *nativeBackend) setString(name, v string) error {
	if b.lib.setPropStrFn == 0 {
		return b.err(b.lib.SetPropertyString(b.handle, name, v))
	}
	var stack [256]byte
	need := len(name) + 1 + len(v) + 1
	var buf []byte
	if need <= len(stack) {
		buf = stack[:need]
	} else {
		buf = make([]byte, need)
	}
	copy(buf, name)
	buf[len(name)] = 0
	valOff := len(name) + 1
	copy(buf[valOff:], v)
	buf[need-1] = 0
	rc, _, _ := purego.SyscallN(b.lib.setPropStrFn, b.handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&buf[valOff])))
	runtime.KeepAlive(buf)
	return b.err(int32(rc))
}

func (b *nativeBackend) Get(name string, f Format) (any, error) {
	switch f {
	case FormatFlag:
		return b.getFlag(name)
	case FormatInt64:
		return b.getInt(name)
	case FormatDouble:
		return b.getDouble(name)
	case FormatString:
		return b.getString(name)
	case FormatNode:
		var n Node
		if e := b.err(b.callGetProp(name, f, unsafe.Pointer(&n))); e != nil {
			return nil, e
		}
		defer b.callFreeNode(&n)
		return DecodeNode(n)
	}
	return nil, errors.New("unsupported property format")
}
func (b *nativeBackend) Set(name string, f Format, v any) error {
	switch f {
	case FormatFlag:
		x, ok := v.(bool)
		if !ok {
			return errors.New("expected bool")
		}
		return b.setFlag(name, x)
	case FormatInt64:
		x, ok := v.(int64)
		if !ok {
			return errors.New("expected int64")
		}
		return b.setInt(name, x)
	case FormatDouble:
		x, ok := v.(float64)
		if !ok {
			return errors.New("expected float64")
		}
		return b.setDouble(name, x)
	case FormatString:
		x, ok := v.(string)
		if !ok {
			return errors.New("expected string")
		}
		return b.setString(name, x)
	case FormatNode:
		n, e := EncodeNode(v)
		if e != nil {
			return e
		}
		rc := b.callSetProp(name, f, unsafe.Pointer(&n.Node))
		runtime.KeepAlive(n)
		return b.err(rc)
	}
	return errors.New("unsupported property format")
}
func (b *nativeBackend) Observe(id uint64, n string, f Format) error {
	return b.err(b.lib.ObserveProperty(b.handle, id, n, f))
}
func (b *nativeBackend) Unobserve(id uint64) error {
	return b.err(b.lib.UnobserveProperty(b.handle, id))
}
func (b *nativeBackend) Command(args []string, id uint64, async bool) error {
	total := len(args)
	for _, a := range args {
		if strings.IndexByte(a, 0) >= 0 {
			return errors.New("mpv strings cannot contain NUL")
		}
		total += len(a)
	}
	var stackPtrs [8]*byte
	var ptrs []*byte
	if len(args)+1 <= len(stackPtrs) {
		ptrs = stackPtrs[:len(args)+1]
	} else {
		ptrs = make([]*byte, len(args)+1)
	}
	var stackBuf [256]byte
	var buf []byte
	if total <= len(stackBuf) {
		buf = stackBuf[:0]
	} else {
		buf = make([]byte, 0, total)
	}
	for i, a := range args {
		off := len(buf)
		buf = append(buf, a...)
		buf = append(buf, 0)
		ptrs[i] = &buf[off]
	}
	ptrs[len(args)] = nil
	var rc int32
	if async {
		if b.lib.cmdAsyncFn != 0 {
			r, _, _ := purego.SyscallN(b.lib.cmdAsyncFn, b.handle, uintptr(id), uintptr(unsafe.Pointer(&ptrs[0])))
			rc = int32(r)
		} else {
			rc = b.lib.CommandAsync(b.handle, id, uintptr(unsafe.Pointer(&ptrs[0])))
		}
	} else {
		if b.lib.cmdFn != 0 {
			r, _, _ := purego.SyscallN(b.lib.cmdFn, b.handle, uintptr(unsafe.Pointer(&ptrs[0])))
			rc = int32(r)
		} else {
			rc = b.lib.Command(b.handle, uintptr(unsafe.Pointer(&ptrs[0])))
		}
	}
	runtime.KeepAlive(buf)
	runtime.KeepAlive(ptrs)
	return b.err(rc)
}
func (b *nativeBackend) CommandString(s string) error { return b.err(b.lib.CommandString(b.handle, s)) }
func (b *nativeBackend) Wake() {
	if b.lib.wakeupFn != 0 {
		purego.SyscallN(b.lib.wakeupFn, b.handle)
		return
	}
	b.lib.Wakeup(b.handle)
}
func (b *nativeBackend) AddHook(id uint64, name string, p int) error {
	return b.err(b.lib.HookAdd(b.handle, id, name, int32(p)))
}
func (b *nativeBackend) ContinueHook(id uint64) error { return b.err(b.lib.HookContinue(b.handle, id)) }
func (b *nativeBackend) Close()                       { b.lib.TerminateDestroy(b.handle); b.handle = 0 }

type eventProperty struct {
	Name   *byte
	Format Format
	_      uint32
	Data   unsafe.Pointer
}
type eventLog struct {
	Prefix, Level, Text *byte
	Numeric             int32
}
type eventEnd struct {
	Reason, Error int32
	EntryID       int64
}
type eventMessage struct {
	Count int32
	_     uint32
	Args  **byte
}
type eventHook struct {
	Name *byte
	ID   uint64
}

func (b *nativeBackend) Poll(d time.Duration) (Event, error) {
	raw := b.lib.WaitEvent(b.handle, d.Seconds())
	if raw == nil {
		return Event{}, errors.New("mpv_wait_event returned nil")
	}
	e := Event{Type: EventType(raw.ID), Error: raw.Error, ReplyUserdata: raw.ReplyUserdata}
	if raw.Data == nil {
		return e, nil
	}
	p := raw.Data
	switch e.Type {
	case EventPropertyChange:
		v := (*eventProperty)(p)
		e.Name = readCString(v.Name)
		if v.Data != nil {
			switch v.Format {
			case FormatFlag:
				e.Value = *(*int32)(v.Data) != 0
			case FormatInt64:
				e.Value = *(*int64)(v.Data)
			case FormatDouble:
				e.Value = *(*float64)(v.Data)
			case FormatString:
				e.Value = readCString(*(**byte)(v.Data))
			case FormatNode:
				var err error
				e.Value, err = DecodeNode(*(*Node)(v.Data))
				if err != nil {
					return Event{}, err
				}
			}
		}
	case EventLogMessage:
		v := (*eventLog)(p)
		e.LogPrefix = readCString(v.Prefix)
		e.LogLevel = readCString(v.Level)
		e.LogText = readCString(v.Text)
	case EventStartFile:
		e.PlaylistEntryID = *(*int64)(p)
	case EventEndFile:
		v := (*eventEnd)(p)
		e.Reason = v.Reason
		e.Error = v.Error
		e.PlaylistEntryID = v.EntryID
	case EventClientMessage:
		v := (*eventMessage)(p)
		if v.Count > 0 && v.Count < 1<<20 && v.Args != nil {
			for _, s := range unsafe.Slice(v.Args, int(v.Count)) {
				e.Args = append(e.Args, readCString(s))
			}
		}
	case EventHook:
		v := (*eventHook)(p)
		e.Name = readCString(v.Name)
		e.HookID = v.ID
	}
	return e, nil
}
