//go:build ios

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"runtime"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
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
		if handler != 0 {
			handler.Send(objc.RegisterName("release"))
		}
		if request != 0 {
			request.Send(objc.RegisterName("release"))
		}
		return nil, errors.New("could not create Vision text request")
	}
	defer handler.Send(objc.RegisterName("release"))
	defer request.Send(objc.RegisterName("release"))
	const recognitionLevelFast = 1
	request.Send(objc.RegisterName("setRecognitionLevel:"), recognitionLevelFast)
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

func (platformExtras) SupportsForceTouch() bool       { return false }
func (platformExtras) SupportsTouchBar() bool         { return false }
func (platformExtras) SupportsLegacyFullScreen() bool { return false }
func (platformExtras) IsDarkSystemTheme() bool        { return mygo.Theme.IsDark() }

func readSystemDetails() SystemDetails {
	var info SystemDetails
	if ver, err := unix.Sysctl("kern.osproductversion"); err == nil && ver != "" {
		info.OSVersion = "iOS " + ver
	} else {
		info.OSVersion = "iOS"
	}
	if model, err := unix.Sysctl("hw.machine"); err == nil && model != "" {
		info.CPU = model
	} else {
		info.CPU = runtime.GOARCH
	}
	info.RAMBytes, _ = unix.SysctlUint64("hw.memsize")
	info.GPU = "Apple GPU (Metal)"
	return info
}
