package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"
)

var visionAvailable = sync.OnceValue(func() bool {
	_, err := purego.Dlopen("/System/Library/Frameworks/Vision.framework/Vision", purego.RTLD_LOCAL|purego.RTLD_NOW)
	return err == nil && objc.GetClass("VNRecognizeTextRequest") != 0 && objc.GetClass("VNImageRequestHandler") != 0
})

func (platformExtras) SupportsLiveText() bool { return visionAvailable() }

func (p platformExtras) RecognizeText(pixels []byte, w, h int) ([]TextRegion, error) {
	return p.RecognizeTextContext(context.Background(), pixels, w, h)
}

// RecognizeTextContext runs Vision synchronously on the calling worker.
func (p platformExtras) RecognizeTextContext(ctx context.Context, pixels []byte, w, h int) ([]TextRegion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !p.SupportsLiveText() {
		return nil, ErrUnsupported
	}
	if w <= 0 || h <= 0 || w > (64<<20)/h || len(pixels) != w*h*4 {
		return nil, errors.New("invalid RGBA screenshot dimensions")
	}
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&encoded, &image.RGBA{Pix: pixels, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endPool := cocoaPool()
	defer endPool()
	data := objc.ID(objc.GetClass("NSData")).Send(objc.RegisterName("dataWithBytes:length:"), &encoded.Bytes()[0], encoded.Len())
	handler := objc.ID(objc.GetClass("VNImageRequestHandler")).Send(objc.RegisterName("alloc")).
		Send(objc.RegisterName("initWithData:options:"), data, objc.ID(0))
	request := objc.ID(objc.GetClass("VNRecognizeTextRequest")).Send(objc.RegisterName("new"))
	if handler == 0 || request == 0 {
		handler.Send(objc.RegisterName("release"))
		request.Send(objc.RegisterName("release"))
		return nil, errors.New("could not create Vision text request")
	}
	defer handler.Send(objc.RegisterName("release"))
	defer request.Send(objc.RegisterName("release"))
	// The accurate recognizer can stall while compiling its ANE model on
	// first use. The fast recognizer avoids that path and provides line boxes.
	const recognitionLevelFast = 1
	request.Send(objc.RegisterName("setRecognitionLevel:"), recognitionLevelFast)
	canceled := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		defer close(canceled)
		endPool := cocoaPool()
		defer endPool()
		request.Send(objc.RegisterName("cancel"))
	})
	defer func() {
		if !stopCancel() {
			<-canceled
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	requests := objc.ID(objc.GetClass("NSArray")).Send(objc.RegisterName("arrayWithObject:"), request)
	var nativeErr objc.ID
	ok := objc.Send[bool](handler, objc.RegisterName("performRequests:error:"), requests, &nativeErr)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ok {
		detail := objc.Send[string](nativeErr.Send(objc.RegisterName("localizedDescription")), objc.RegisterName("UTF8String"))
		return nil, fmt.Errorf("Vision text recognition failed: %s", detail)
	}
	results := request.Send(objc.RegisterName("results"))
	count := objc.Send[uint](results, objc.RegisterName("count"))
	var regions []TextRegion

	for i := uint(0); i < count; i++ {
		observation := results.Send(objc.RegisterName("objectAtIndex:"), i)
		text := observation.Send(objc.RegisterName("topCandidates:"), uint(1)).Send(objc.RegisterName("firstObject"))
		if text == 0 {
			continue
		}
		b := objc.Send[cocoaRect](observation, objc.RegisterName("boundingBox"))
		x, y := clampUnit(b.X), clampUnit(1-b.Y-b.H)
		right, bottom := clampUnit(b.X+b.W), clampUnit(1-b.Y)
		value := strings.TrimSpace(objc.Send[string](text.Send(objc.RegisterName("string")), objc.RegisterName("UTF8String")))
		if value == "" || !(right > x && bottom > y) {
			continue
		}
		regions = append(regions, TextRegion{
			Text: value, X: x, Y: y, Width: right - x, Height: bottom - y,
			Confidence: objc.Send[float32](text, objc.RegisterName("confidence")),
		})
	}
	return regions, nil
}

type cocoaRect struct{ X, Y, W, H float64 }

func clampUnit(n float64) float64 { return math.Max(0, math.Min(1, n)) }

func cocoaPool() func() {
	runtime.LockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	return func() {
		pool.Send(objc.RegisterName("drain"))
		runtime.UnlockOSThread()
	}
}

var hasForceTouch = sync.OnceValue(func() bool {
	out, _ := commandOutput("/usr/sbin/ioreg", "-r", "-c", "AppleMultitouchDevice", "-d", "1", "-w", "0")
	return strings.Contains(out, `"ForceSupported" = Yes`)
})

func (platformExtras) SupportsForceTouch() bool { return hasForceTouch() }

func (platformExtras) SupportsTouchBar() bool {
	model, _ := unix.Sysctl("hw.model")
	switch model {
	case "MacBookPro13,2", "MacBookPro13,3", "MacBookPro14,2", "MacBookPro14,3",
		"MacBookPro15,1", "MacBookPro15,2", "MacBookPro15,3", "MacBookPro15,4",
		"MacBookPro16,1", "MacBookPro16,2", "MacBookPro16,3", "MacBookPro16,4",
		"MacBookPro17,1", "Mac14,7":
		return true
	}
	return false
}

func (platformExtras) SupportsLegacyFullScreen() bool { return true }

func (platformExtras) IsDarkSystemTheme() bool {
	out, _ := commandOutput("/usr/bin/defaults", "read", "-g", "AppleInterfaceStyle")
	return strings.EqualFold(out, "dark")
}

func setDefaultPlayer(exts []string) error {
	endPool := cocoaPool()
	defer endPool()
	bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
	bundleID := bundle.Send(objc.RegisterName("bundleIdentifier"))
	if bundleID == 0 {
		return fmt.Errorf("BeePlayer needs a registered application bundle: %w", ErrUnsupported)
	}
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return err
	}
	defer purego.Dlclose(lib)
	var preferredType func(objc.ID, objc.ID, objc.ID) objc.ID
	var setDefault func(objc.ID, uint32, objc.ID) int32
	for _, binding := range []struct {
		symbol string
		fn     any
	}{
		{"UTTypeCreatePreferredIdentifierForTag", &preferredType}, {"LSSetDefaultRoleHandlerForContentType", &setDefault},
	} {
		addr, err := purego.Dlsym(lib, binding.symbol)
		if err != nil {
			return fmt.Errorf("Launch Services: %w: %v", ErrUnsupported, err)
		}
		purego.RegisterFunc(binding.fn, addr)
	}
	nsstring := func(value string) objc.ID {
		return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), value)
	}
	tag := nsstring("public.filename-extension")
	var errs []error
	for _, ext := range exts {
		uti := preferredType(tag, nsstring(ext), 0)
		if uti == 0 {
			errs = append(errs, fmt.Errorf("no content type for .%s", ext))
			continue
		}
		const viewerRole = 2
		status := setDefault(uti, viewerRole, bundleID)
		uti.Send(objc.RegisterName("release"))
		if status != 0 {
			errs = append(errs, fmt.Errorf("set default viewer for .%s: Launch Services status %d", ext, status))
		}
	}
	return errors.Join(errs...)
}

func readSystemDetails() SystemDetails {
	var info SystemDetails
	info.OSVersion, _ = commandOutput("/usr/bin/sw_vers", "-productVersion")
	info.CPU, _ = unix.Sysctl("machdep.cpu.brand_string")
	info.RAMBytes, _ = unix.SysctlUint64("hw.memsize")
	data, _ := commandOutput("/usr/sbin/system_profiler", "SPDisplaysDataType", "-json")
	var gpu struct {
		Displays []struct {
			Model string `json:"sppci_model"`
			Cores string `json:"sppci_cores"`
		} `json:"SPDisplaysDataType"`
	}
	if json.Unmarshal([]byte(data), &gpu) == nil {
		var names []string
		for _, display := range gpu.Displays {
			if display.Model != "" {
				name := display.Model
				if n, err := strconv.Atoi(display.Cores); err == nil && n > 0 {
					name += fmt.Sprintf(" (%d cores)", n)
				}
				names = append(names, name)
			}
		}
		info.GPU = strings.Join(names, ", ")
	}
	return info
}
