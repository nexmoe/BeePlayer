// Package mobilebridge connects BeePlayer to its MyGo mobile plugin. Calls
// that return errors should run off the UI loop. Desktop callers can test
// errors.Is(err, errors.ErrUnsupported) without starting a MyGo application.
package mobilebridge

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

const pluginID = "beeplayer"

var plugin = mygo.Native(pluginID)

func Available() bool { return mobile && mygo.App.IsReady() && plugin.Available() }

func call(ctx context.Context, method string, args, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !Available() {
		return errors.ErrUnsupported
	}
	err := plugin.Call(ctx, method, args, out)
	var native *mygo.NativeError
	if errors.As(err, &native) {
		switch native.Code {
		case "Unsupported", "NoPlugin", "NoMethod":
			return errors.Join(errors.ErrUnsupported, err)
		case "Cancelled":
			return context.Canceled
		case "NotFound":
			return errors.Join(fs.ErrNotExist, err)
		case "Permission":
			return errors.Join(fs.ErrPermission, err)
		}
	}
	return err
}

func query[T any](ctx context.Context, method string, args any) (T, error) {
	var value T
	err := call(ctx, method, args, &value)
	return value, err
}

// AudioEvent.Pause requests a pause on focus loss, interruption or unplug.
// MayResume is advisory. The player owns the user's actual play/pause intent.
type AudioEvent struct {
	Reason    string `json:"reason"`
	Pause     bool   `json:"pause"`
	MayResume bool   `json:"mayResume"`
}

type KeyEvent struct {
	Code       int    `json:"code"`
	Name       string `json:"name"`
	Down       bool   `json:"down"`
	Repeat     int    `json:"repeat"`
	DeviceID   int    `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	VendorID   int    `json:"vendorId"`
	Native     bool   `json:"native"`
	LongPress  bool   `json:"longPress"`
	TimeMS     int64  `json:"timeMs"`
}

func listen[T any](name string, fn func(T)) func() {
	if !mobile || fn == nil {
		return func() {}
	}
	return plugin.On(name, func(data []byte) {
		var event T
		if json.Unmarshal(data, &event) == nil {
			fn(event)
		}
	})
}

func OnAudio(fn func(AudioEvent)) func() { return listen("audio", fn) }
func OnKey(fn func(KeyEvent)) func()     { return listen("key", fn) }

// RequestAudioFocus activates the movie playback session on iOS.
func RequestAudioFocus(ctx context.Context) error   { return call(ctx, "requestAudioFocus", nil, nil) }
func AbandonAudioFocus(ctx context.Context) error   { return call(ctx, "abandonAudioFocus", nil, nil) }
func IsAndroidTV(ctx context.Context) (bool, error) { return query[bool](ctx, "isAndroidTV", nil) }
func DeviceName(ctx context.Context) (string, error) {
	return query[string](ctx, "deviceName", nil)
}

// Sync keys use JSON's base64 representation of []byte on the native bridge.
func SyncKeyGet(ctx context.Context, account string) ([]byte, error) {
	return query[[]byte](ctx, "syncKeyGet", map[string]string{"account": account})
}

func SyncKeySet(ctx context.Context, account string, value []byte) error {
	if len(value) != 32 {
		return syncv2.ErrInvalidKey
	}
	return call(ctx, "syncKeySet", map[string]any{"account": account, "value": value}, nil)
}

func SyncKeyDelete(ctx context.Context, account string) error {
	return call(ctx, "syncKeyDelete", map[string]string{"account": account}, nil)
}

// HardwareDecoders returns mpv codec names reported by hardware MediaCodecs.
func HardwareDecoders(ctx context.Context) ([]string, error) {
	return query[[]string](ctx, "hardwareDecoders", nil)
}

// AudioSPDIF returns the audio-spdif codec names advertised by HDMI outputs.
func AudioSPDIF(ctx context.Context) ([]string, error) {
	return query[[]string](ctx, "audioSPDIF", nil)
}

func Brightness(ctx context.Context) (float64, error) { return query[float64](ctx, "brightness", nil) }
func Volume(ctx context.Context) (float64, error)     { return query[float64](ctx, "volume", nil) }

func setLevel(ctx context.Context, method string, value float64) error {
	if math.IsNaN(value) || value < 0 || value > 1 {
		return fs.ErrInvalid
	}
	return call(ctx, method, map[string]float64{"value": value}, nil)
}

func SetBrightness(ctx context.Context, value float64) error {
	return setLevel(ctx, "setBrightness", value)
}

func SetVolume(ctx context.Context, value float64) error { return setLevel(ctx, "setVolume", value) }

// TabBarGeometry describes the visible dock in the selected tab's viewport.
type TabBarGeometry struct {
	X, Y, Width, Height           float32
	ViewportWidth, ViewportHeight float32
}

func ReadTabBarGeometry(ctx context.Context) (TabBarGeometry, error) {
	return query[TabBarGeometry](ctx, "tabBarGeometry", nil)
}

// SetTabBarTitles updates iOS UITabBarItem titles directly on the active
// UITabBarController without setting WindowController.title or barAtRoot
// (preventing UIKit from showing a root large-title UINavigationBar).
func SetTabBarTitles(ctx context.Context, titles []string) error {
	if len(titles) == 0 {
		return nil
	}
	return call(ctx, "setTabBarTitles", map[string]any{"titles": titles}, nil)
}

// SetTabBarHidden hides or restores the iOS UITabBarController tab bar
// (bottom bar, iPad floating bar, or iPhone Duo vertical bar) so the in-tab
// fullscreen player can cover the entire screen without pushing a separate
// UIKit UINavigationController screen.
func SetTabBarHidden(ctx context.Context, hidden bool) error {
	return call(ctx, "setTabBarHidden", map[string]bool{"hidden": hidden}, nil)
}

// SetNativePlayerChrome hides the UIKit navigation bar and disables interactive
// pop gestures (including iOS 26 interactiveContentPopGestureRecognizer) while
// the fullscreen native player is pushed onto a UINavigationController stack.
func SetNativePlayerChrome(ctx context.Context, active bool) error {
	return call(ctx, "setNativePlayerChrome", map[string]bool{"active": active}, nil)
}

func EnterPiP(ctx context.Context, width, height int) error {
	if width <= 0 || height <= 0 {
		return fs.ErrInvalid
	}
	return call(ctx, "enterPiP", map[string]int{"width": width, "height": height}, nil)
}

// SetFrameRate requests fixed-source playback on the active Android surface.
// Zero clears a previous preference.
func SetFrameRate(ctx context.Context, fps float64) error {
	if fps < 0 || math.IsNaN(fps) || fps > math.MaxFloat32 {
		return fs.ErrInvalid
	}
	return call(ctx, "setFrameRate", map[string]float64{"fps": fps}, nil)
}

// PickDirectory returns a persistable Android tree URI or a base64 iOS
// security-scoped bookmark. Store it verbatim, never as a filesystem path.
func PickDirectory(ctx context.Context) (string, error) {
	return query[string](ctx, "pickDirectory", nil)
}

type BookmarkAccess struct {
	Path     string `json:"path"`
	Bookmark string `json:"bookmark"` // refreshed if the original was stale
	Token    string `json:"token"`
}

// StartAccessing resolves a bookmark and acquires one independent lease.
// Finish the native call even on cancellation so its lease cannot be lost.
func StartAccessing(ctx context.Context, bookmark string) (BookmarkAccess, error) {
	if err := ctx.Err(); err != nil {
		return BookmarkAccess{}, err
	}
	access, err := query[BookmarkAccess](context.WithoutCancel(ctx), "startAccessing", map[string]string{"bookmark": bookmark})
	if err == nil && ctx.Err() != nil {
		return BookmarkAccess{}, errors.Join(ctx.Err(), access.Close())
	}
	return access, err
}

func (a BookmarkAccess) Close() error {
	return call(context.Background(), "stopAccessing", map[string]string{"token": a.Token}, nil)
}

type Document struct {
	Name       string `json:"name"`
	IsDir      bool   `json:"isDir"`
	Size       int64  `json:"size"`
	ModifiedMS int64  `json:"modifiedMs"`
}

func documentArgs(tree, path string) map[string]string {
	return map[string]string{"tree": tree, "path": path}
}

func ListDocuments(ctx context.Context, tree, path string) ([]Document, error) {
	return query[[]Document](ctx, "listDocuments", documentArgs(tree, path))
}

func StatDocument(ctx context.Context, tree, path string) (Document, error) {
	return query[Document](ctx, "statDocument", documentArgs(tree, path))
}

// OpenDocument takes ownership of the detached ParcelFileDescriptor. Never
// abandon an in-flight reply, even if the reader has already cancelled.
func OpenDocument(ctx context.Context, tree, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd, err := query[*int](context.WithoutCancel(ctx), "openDocument", documentArgs(tree, path))
	if err != nil {
		return nil, err
	}
	if fd == nil || *fd < 0 {
		return nil, fs.ErrInvalid
	}
	file := os.NewFile(uintptr(*fd), path)
	if err := ctx.Err(); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// SurfaceEvent is synchronous. Handle is borrowed until SurfaceDestroyed,
// and is a CAMetalLayer* or a JNI global reference to android.view.Surface.
// The callback must not make MyGo calls (the native UI thread is waiting).
type SurfaceEvent struct {
	Kind          SurfaceKind
	Handle        uintptr
	Width, Height int
}

type SurfaceKind int

// Values are shared with MetalVideoView.swift and MPVSurfaceView.kt.
const (
	registerView SurfaceKind = iota
	SurfaceCreated
	SurfaceChanged
	SurfaceDestroyed
	WillResignActive
	DidEnterBackground
	WillEnterForeground
	DidBecomeActive
	OSDCreated
	OSDChanged
	OSDDestroyed
)

var nextToken atomic.Int64
var views sync.Map // token -> *VideoView, registered before the native factory runs

type VideoView struct {
	view      *mygo.PluginView
	token     int64
	handle    atomic.Uintptr
	embedded  atomic.Bool
	onSurface func(SurfaceEvent)

	mu     sync.Mutex
	closed bool
	last   chan struct{}
}

func dispatch(token int64, e SurfaceEvent) {
	if value, ok := views.Load(token); ok {
		v := value.(*VideoView)
		if e.Kind == registerView {
			v.handle.Store(e.Handle)
		} else {
			v.onSurface(e)
		}
	}
}

func NewVideoView(window *mygo.Window, hdr bool, onSurface func(SurfaceEvent)) (*VideoView, error) {
	if !Available() {
		return nil, errors.ErrUnsupported
	}
	if window == nil || window.IsDestroyed() || onSurface == nil {
		return nil, fs.ErrInvalid
	}
	v := &VideoView{token: nextToken.Add(1), onSurface: onSurface}
	views.Store(v.token, v)
	view, err := mygo.NewPluginView(window, pluginID, map[string]any{"token": v.token, "hdr": hdr})
	if err != nil {
		views.Delete(v.token)
		return nil, err
	}
	v.view = view
	return v, nil
}

// PluginView is for direct placement with ui.WebView. VideoView owns its
// lifetime. Use one placement mechanism per view.
func (v *VideoView) PluginView() *mygo.PluginView {
	v.embedded.Store(true)
	return v.view
}

// NativeView is the platform view for ui.NativeView, distinct from both
// PluginView.ID and mpv's wid. Layout handles manually punched holes.
func (v *VideoView) NativeView() uintptr {
	v.embedded.Store(true)
	return v.handle.Load()
}

// As in MyGo's videoplayer, serialize calls off the UI loop, including the
// final dispose. A resize queued before Close cannot access a released view.
func (v *VideoView) enqueue(method string, args map[string]any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	v.closed = method == "dispose"
	if v.closed {
		views.Delete(v.token)
		v.handle.Store(0)
	}
	before, done := v.last, make(chan struct{})
	v.last = done
	go func() {
		defer close(done)
		if before != nil {
			<-before
		}
		if method == "layout" && v.embedded.Load() {
			return
		}
		args["id"] = v.view.ID
		_ = call(context.Background(), method, args, nil)
		if method == "dispose" {
			v.view.Destroy()
		}
	}()
}

func (v *VideoView) Layout(x, y, width, height float64) {
	v.enqueue("layout", map[string]any{"x": x, "y": y, "width": width, "height": height})
}

func (v *VideoView) SetHDR(enabled bool) {
	v.enqueue("setHDR", map[string]any{"enabled": enabled})
}

// SetVideoPlane requests Android's second surface asynchronously, without
// waiting on the holder thread while a synchronous JNI event is pending.
// A zero size removes that surface and returns the video to full viewport.
func (v *VideoView) SetVideoPlane(w, h int) {
	v.enqueue("setVideoPlane", map[string]any{"width": w, "height": h})
}

// Close after detaching mpv from the borrowed surface.
func (v *VideoView) Close() { v.enqueue("dispose", map[string]any{}) }

type lanWakeupBridge struct {
	mu        sync.Mutex
	invoke    func(context.Context, string, any, any) error
	subscribe func(string, func(struct{})) func()
	off       func()
}

var _ syncv2.LANWakeupBackend = (*lanWakeupBridge)(nil)

func newLANWakeupBridge(invoke func(context.Context, string, any, any) error) *lanWakeupBridge {
	return &lanWakeupBridge{invoke: invoke, subscribe: listen[struct{}]}
}

// The engine serializes discovery with pushes and shutdown. A suspended
// native host must not leave either waiting indefinitely for a reply.
func (b *lanWakeupBridge) request(method string, args any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return b.invoke(ctx, method, args, nil)
}

func (b *lanWakeupBridge) Start(vaultTag, senderTag string, onNudge func()) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopLocked()
	if vaultTag == "" || senderTag == "" || onNudge == nil {
		return syncv2.ErrInvalidRecord
	}
	// MyGo may have copied the listener just before unsubscribe.
	var stopped atomic.Bool
	off := b.subscribe("lan_wakeup", func(struct{}) {
		if !stopped.Load() {
			onNudge()
		}
	})
	b.off = func() { stopped.Store(true); off() }
	args := map[string]string{"vaultTag": vaultTag, "senderTag": senderTag}
	if err := b.request("lanWakeupStart", args); err != nil {
		b.off()
		b.off = nil
		if errors.Is(err, context.DeadlineExceeded) {
			// Start may already be queued on the host.
			_ = b.request("lanWakeupStop", nil)
		}
		return err
	}
	return nil
}

func (b *lanWakeupBridge) Nudge() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.off == nil {
		return nil
	}
	return b.request("lanWakeupNudge", nil)
}

func (b *lanWakeupBridge) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopLocked()
}

func (b *lanWakeupBridge) stopLocked() {
	if b.off != nil {
		b.off()
		b.off = nil
		_ = b.request("lanWakeupStop", nil)
	}
}

// Keep the JSON adapter platform-independent so the native contract can be
// exercised in a headless test. encoding/json encodes byte slices as base64.
type cloudKitBridge struct {
	invoke func(context.Context, string, any, any) error
}

var _ syncv2.CloudKitBackend = cloudKitBridge{}

type cloudKitRecord struct {
	Type  string `json:"recordType"`
	Name  string `json:"recordName"`
	Data  []byte `json:"dataB64"`
	Asset []byte `json:"assetB64,omitempty"`
}

func (r cloudKitRecord) record() syncv2.CKRecord {
	return syncv2.CKRecord{RecordName: r.Name, RecordType: r.Type, Data: r.Data, Asset: r.Asset}
}

func (b cloudKitBridge) request(ctx context.Context, method string, args, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := b.invoke(ctx, method, args, out)
	var e *mygo.NativeError
	if errors.As(err, &e) {
		switch e.Code {
		case "CKNotFound":
			return syncv2.ErrRecordNotFound
		case "CKConflict":
			return syncv2.ErrRecordConflict
		case "CKExpired":
			return syncv2.ErrTokenExpired
		case "CKInvalid":
			return syncv2.ErrInvalidRecord
		case "CKUnavailable":
			return errors.Join(syncv2.ErrICloudUnavailable, err)
		}
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return errors.Join(syncv2.ErrICloudUnavailable, err)
	}
	return err
}

func (b cloudKitBridge) Available(ctx context.Context) error {
	return b.request(ctx, "ckAvailable", nil, nil)
}

func (b cloudKitBridge) FetchRecord(ctx context.Context, name string) (syncv2.CKRecord, error) {
	var r cloudKitRecord
	err := b.request(ctx, "ckFetchRecord", map[string]string{"recordName": name}, &r)
	return r.record(), err
}

func (b cloudKitBridge) ListRecords(ctx context.Context, kinds ...string) ([]syncv2.CKRecord, error) {
	var rows []cloudKitRecord
	if err := b.request(ctx, "ckListRecords", map[string][]string{"recordTypes": kinds}, &rows); err != nil {
		return nil, err
	}
	records := make([]syncv2.CKRecord, 0, len(rows))
	for _, r := range rows {
		records = append(records, r.record())
	}
	return records, nil
}

func (b cloudKitBridge) SaveRecord(ctx context.Context, r syncv2.CKRecord) error {
	return b.request(ctx, "ckSaveRecord", cloudKitRecord{r.RecordType, r.RecordName, r.Data, r.Asset}, nil)
}

func (b cloudKitBridge) DeleteRecord(ctx context.Context, name string) error {
	return b.request(ctx, "ckDeleteRecord", map[string]string{"recordName": name}, nil)
}

func (b cloudKitBridge) FetchChanges(ctx context.Context, token string, limit int) (syncv2.CKChanges, error) {
	var page struct {
		Records []cloudKitRecord
		Token   string
		More    bool
	}
	if err := b.request(ctx, "ckFetchChanges", map[string]any{"token": token, "limit": limit}, &page); err != nil {
		return syncv2.CKChanges{}, err
	}
	out := syncv2.CKChanges{Token: page.Token, More: page.More}
	for _, r := range page.Records {
		out.Records = append(out.Records, r.record())
	}
	return out, nil
}

func (b cloudKitBridge) Subscribe(ctx context.Context, fn func()) (func(), error) {
	if fn == nil {
		return nil, syncv2.ErrInvalidRecord
	}
	off := listen("cloudkit_change", func(_ struct{}) { fn() })
	if err := b.request(ctx, "ckSubscribe", nil, nil); err != nil {
		off()
		return nil, err
	}
	off = sync.OnceFunc(off)
	stop := context.AfterFunc(ctx, off)
	return func() { stop(); off() }, nil
}

func (b cloudKitBridge) ResetZone(ctx context.Context) error {
	return b.request(ctx, "ckResetZone", nil, nil)
}
