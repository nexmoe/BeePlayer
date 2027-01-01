//go:build darwin && !ios

package cast

import (
	"context"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"structs"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

type airPlayRect struct {
	_          structs.HostLayout
	X, Y, W, H float64
}

type airPlayTime struct {
	_     structs.HostLayout
	Value int64
	Scale int32
	Flags uint32
	Epoch int64
}

func (t airPlayTime) seconds() float64 {
	if t.Flags&0x1d != 1 || t.Scale <= 0 || t.Value < 0 {
		return 0
	}
	return float64(t.Value) / float64(t.Scale)
}

var loadAirPlay = sync.OnceValue(func() bool {
	for _, framework := range []string{"AVFoundation", "AVKit"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+framework+".framework/"+framework, purego.RTLD_NOW|purego.RTLD_LOCAL); err != nil {
			return false
		}
	}
	return objc.GetClass("AVRoutePickerView") != 0 && objc.GetClass("AVPlayer") != 0
})

func SystemAirPlayAvailable() bool { return loadAirPlay() }

// AppKit and AVPlayer ownership stay on the main thread. The system controls
// discovery, authentication and transport for the user-selected route.
type systemAirPlay struct {
	player, picker, delegate objc.ID
	connected                bool
	initial                  Status
	pickerDeadline           time.Time
	pickerFailed             bool
}

func newSystemAirPlay() Renderer        { return &systemAirPlay{} }
func (*systemAirPlay) Name() string     { return "AirPlay 2" }
func (*systemAirPlay) Addr() netip.Addr { return netip.Addr{} }

func airPlayClass(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func airPlayString(value string) objc.ID {
	return airPlayClass("NSString").Send(objc.RegisterName("stringWithUTF8String:"), value)
}

func (a *systemAirPlay) Load(ctx context.Context, m Media) error {
	file, remote, err := mediaLocation(m.URL)
	if err != nil {
		return err
	}
	if remote == nil {
		if !filepath.IsAbs(file) || strings.HasPrefix(file, "//") || mediaType(file) == "" {
			return fs.ErrInvalid
		}
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			return fs.ErrInvalid
		}
	}
	err = errAirPlayPlayback
	mygo.RunOnMain(func() {
		if ctx.Err() != nil {
			return
		}
		var url objc.ID
		if remote != nil {
			url = airPlayClass("NSURL").Send(objc.RegisterName("URLWithString:"), airPlayString(remote.String()))
		} else {
			url = airPlayClass("NSURL").Send(objc.RegisterName("fileURLWithPath:"), airPlayString(file))
		}
		if url == 0 {
			return
		}
		a.player = airPlayClass("AVPlayer").Send(objc.RegisterName("alloc")).Send(objc.RegisterName("initWithURL:"), url)
		if a.player == 0 {
			return
		}
		a.player.Send(objc.RegisterName("setAllowsExternalPlayback:"), true)
		a.initial = Status{State: "connecting", Position: m.Position, Duration: m.Duration}
		if !a.attachPicker(m.AirPlayAnchor) {
			a.close()
			return
		}
		// Start silent playback so AVPlayer can open the external route while
		// BeePlayer keeps playing locally during device selection and pairing.
		a.player.Send(objc.RegisterName("setMuted:"), true)
		a.seek(m.Position)
		a.player.Send(objc.RegisterName("play"))
		// Present outside the session's synchronous native setup call.
		mygo.App.WhenReady(func() {
			if a.picker != 0 && !objc.Send[bool](a.picker, objc.RegisterName("accessibilityPerformPress")) {
				a.pickerFailed = true
			}
		})
		err = nil
	})
	return err
}

// AppKit calls these delegate methods on the main thread.
var airPlayPickers = make(map[objc.ID]*systemAirPlay)

var airPlayDelegateClass = sync.OnceValue(func() objc.Class {
	class, _ := objc.RegisterClass("BeePlayerAirPlayPickerDelegate", objc.GetClass("NSObject"),
		[]*objc.Protocol{objc.GetProtocol("AVRoutePickerViewDelegate")}, nil, []objc.MethodDef{
			{
				Cmd: objc.RegisterName("routePickerViewWillBeginPresentingRoutes:"),
				Fn: func(_ objc.ID, _ objc.SEL, picker objc.ID) {
					if a := airPlayPickers[picker]; a != nil {
						a.pickerDeadline = time.Time{}
					}
				},
			},
			{
				Cmd: objc.RegisterName("routePickerViewDidEndPresentingRoutes:"),
				Fn: func(_ objc.ID, _ objc.SEL, picker objc.ID) {
					if a := airPlayPickers[picker]; a != nil {
						// The route list can close before the system finishes pairing.
						a.pickerDeadline = time.Now().Add(45 * time.Second)
					}
				},
			},
		})
	return class
})

func (a *systemAirPlay) attachPicker(anchor func() (uintptr, float64, float64)) bool {
	if anchor == nil || airPlayDelegateClass() == 0 {
		return false
	}
	handle, x, y := anchor()
	content := objc.ID(handle).Send(objc.RegisterName("contentView"))
	if content == 0 {
		return false
	}
	bounds := objc.Send[airPlayRect](content, objc.RegisterName("bounds"))
	const size = 32
	if x <= 0 || y <= 0 {
		x, y = bounds.W-44, bounds.H-44
	}
	x = max(0, min(x-size/2, bounds.W-size))
	y = max(0, min(y-size/2, bounds.H-size))
	if !objc.Send[bool](content, objc.RegisterName("isFlipped")) {
		y = max(0, bounds.H-y-size)
	}
	a.picker = airPlayClass("AVRoutePickerView").Send(objc.RegisterName("alloc")).Send(
		objc.RegisterName("initWithFrame:"), airPlayRect{X: bounds.X + x, Y: bounds.Y + y, W: size, H: size})
	if a.picker == 0 {
		return false
	}
	a.delegate = objc.ID(airPlayDelegateClass()).Send(objc.RegisterName("new"))
	airPlayPickers[a.picker] = a
	a.pickerDeadline = time.Now().Add(45 * time.Second)
	a.picker.Send(objc.RegisterName("setDelegate:"), a.delegate)
	a.picker.Send(objc.RegisterName("setPlayer:"), a.player)
	// The existing player menu supplies the visible button. AVKit uses this
	// attached view to position its own route popover in that same window.
	const below = -1 // NSWindowBelow
	content.Send(objc.RegisterName("addSubview:positioned:relativeTo:"), a.picker, below, objc.ID(0))
	return true
}

func (a *systemAirPlay) Control(ctx context.Context, action string, seconds int) (Status, error) {
	status := Status{State: "stopped"}
	var err error
	mygo.RunOnMain(func() {
		if action == "stop" {
			a.close()
			return
		}
		if err = ctx.Err(); err != nil || a.player == 0 {
			return
		}
		if action == "status" {
			status, err = a.status()
			return
		}
		if !a.externalPlayback() {
			return
		}
		switch action {
		case "pause":
			a.player.Send(objc.RegisterName("pause"))
		case "resume":
			a.player.Send(objc.RegisterName("setMuted:"), false)
			a.player.Send(objc.RegisterName("play"))
		case "seek":
			a.seek(seconds)
		default:
			err = fs.ErrInvalid
			return
		}
		status.State = "playing"
	})
	return status, err
}

func (a *systemAirPlay) seek(seconds int) {
	a.player.Send(objc.RegisterName("seekToTime:"), airPlayTime{Value: int64(seconds), Scale: 1, Flags: 1})
}

func (a *systemAirPlay) externalPlayback() bool {
	return objc.Send[bool](a.player, objc.RegisterName("isExternalPlaybackActive"))
}

func (a *systemAirPlay) status() (Status, error) {
	item := a.player.Send(objc.RegisterName("currentItem"))
	itemState := objc.Send[int](item, objc.RegisterName("status"))
	if a.pickerFailed || itemState == 2 { // AVPlayerItemStatusFailed
		return Status{}, errAirPlayPlayback
	}
	if !a.externalPlayback() {
		window := a.picker.Send(objc.RegisterName("window"))
		if a.connected || window == 0 || (!a.pickerDeadline.IsZero() && time.Now().After(a.pickerDeadline)) {
			return Status{State: "stopped"}, nil
		}
		return a.initial, nil
	}
	if itemState != 1 { // AVPlayerItemStatusReadyToPlay
		return a.initial, nil
	}
	if !a.connected {
		a.connected = true
		a.player.Send(objc.RegisterName("pause"))
		a.detachPicker()
		return Status{State: "paused", Duration: int(objc.Send[airPlayTime](item, objc.RegisterName("duration")).seconds())}, nil
	}
	position := objc.Send[airPlayTime](a.player, objc.RegisterName("currentTime")).seconds()
	duration := objc.Send[airPlayTime](item, objc.RegisterName("duration")).seconds()
	state := "playing"
	if objc.Send[int](a.player, objc.RegisterName("timeControlStatus")) == 0 {
		if duration > 0 && position >= duration {
			return Status{State: "stopped"}, nil
		}
		state = "paused"
	}
	return Status{State: state, Position: int(position), Duration: int(duration)}, nil
}

func (a *systemAirPlay) Close() error {
	mygo.RunOnMain(a.close)
	return nil
}

func (a *systemAirPlay) close() {
	a.player.Send(objc.RegisterName("pause"))
	a.player.Send(objc.RegisterName("replaceCurrentItemWithPlayerItem:"), objc.ID(0))
	a.detachPicker()
	a.player.Send(objc.RegisterName("release"))
	a.player = 0
}

func (a *systemAirPlay) detachPicker() {
	delete(airPlayPickers, a.picker)
	a.picker.Send(objc.RegisterName("setDelegate:"), objc.ID(0))
	a.picker.Send(objc.RegisterName("setPlayer:"), objc.ID(0))
	a.picker.Send(objc.RegisterName("removeFromSuperview"))
	a.picker.Send(objc.RegisterName("release"))
	a.delegate.Send(objc.RegisterName("release"))
	a.picker, a.delegate = 0, 0
}
