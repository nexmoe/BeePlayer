//go:build darwin

package ffmpeg

import (
	"context"
	"math"
	"runtime"
	"structs"
	"sync"
	"unicode/utf8"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Use typed, non-variadic objc_msgSend bindings for all by-value structs.
// purego handles CMTime indirectly on arm64 and on the stack on amd64.
// Flattening it into integers would shift actualTime and error on both.
type posterTime struct {
	_     structs.HostLayout
	Value int64
	Scale int32
	Flags uint32
	Epoch int64
}
type posterSize struct {
	_    structs.HostLayout
	W, H float64
}
type posterRect struct {
	_          structs.HostLayout
	X, Y, W, H float64
}
type dataRange struct {
	_                structs.HostLayout
	Location, Length int
}

type posterAPI struct {
	poolPush                   func() uintptr
	poolPop                    func(uintptr)
	setSize                    func(objc.ID, objc.SEL, posterSize)
	setTime                    func(objc.ID, objc.SEL, posterTime)
	copyImage                  func(objc.ID, objc.SEL, posterTime, *posterTime, *objc.ID) uintptr
	seconds                    func(posterTime) float64
	imageWidth, imageHeight    func(uintptr) int
	imageRelease               func(uintptr)
	createRGB                  func() uintptr
	releaseRGB                 func(uintptr)
	createBitmap               func(*byte, int, int, int, int, uintptr, uint32) uintptr
	draw                       func(uintptr, posterRect, uintptr)
	releaseContext             func(uintptr)
	createData                 func(uintptr, int) uintptr
	dataSize                   func(uintptr) int
	dataBytes                  func(uintptr, dataRange, *byte)
	release                    func(uintptr)
	destination                func(uintptr, objc.ID, int, uintptr) uintptr
	addImage                   func(uintptr, uintptr, uintptr)
	finalize                   func(uintptr) bool
	asset, generator, url, str objc.ID
}

// Only the framework handles and class objects are process-lifetime. A
// missing library, symbol, or unsupported calling convention disables the path.
var loadPosterAPI = sync.OnceValue(func() (api *posterAPI) {
	defer func() {
		if recover() != nil {
			api = nil
		}
	}()
	open := func(path string) uintptr {
		h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			panic(err)
		}
		return h
	}
	framework := func(name string) uintptr { return open("/System/Library/Frameworks/" + name + ".framework/" + name) }
	obj := open("/usr/lib/libobjc.A.dylib")
	cf, cg, cm, io := framework("CoreFoundation"), framework("CoreGraphics"), framework("CoreMedia"), framework("ImageIO")
	framework("AVFoundation")
	a := &posterAPI{}
	bind := purego.RegisterLibFunc
	bind(&a.poolPush, obj, "objc_autoreleasePoolPush")
	bind(&a.poolPop, obj, "objc_autoreleasePoolPop")
	bind(&a.setSize, obj, "objc_msgSend")
	bind(&a.setTime, obj, "objc_msgSend")
	bind(&a.copyImage, obj, "objc_msgSend")
	bind(&a.seconds, cm, "CMTimeGetSeconds")
	bind(&a.imageWidth, cg, "CGImageGetWidth")
	bind(&a.imageHeight, cg, "CGImageGetHeight")
	bind(&a.imageRelease, cg, "CGImageRelease")
	bind(&a.createRGB, cg, "CGColorSpaceCreateDeviceRGB")
	bind(&a.releaseRGB, cg, "CGColorSpaceRelease")
	bind(&a.createBitmap, cg, "CGBitmapContextCreate")
	bind(&a.draw, cg, "CGContextDrawImage")
	bind(&a.releaseContext, cg, "CGContextRelease")
	bind(&a.createData, cf, "CFDataCreateMutable")
	bind(&a.dataSize, cf, "CFDataGetLength")
	bind(&a.dataBytes, cf, "CFDataGetBytes")
	bind(&a.release, cf, "CFRelease")
	bind(&a.destination, io, "CGImageDestinationCreateWithData")
	bind(&a.addImage, io, "CGImageDestinationAddImage")
	bind(&a.finalize, io, "CGImageDestinationFinalize")
	a.asset = objc.ID(objc.GetClass("AVURLAsset"))
	a.generator = objc.ID(objc.GetClass("AVAssetImageGenerator"))
	a.url = objc.ID(objc.GetClass("NSURL"))
	a.str = objc.ID(objc.GetClass("NSString"))
	if a.asset == 0 || a.generator == 0 || a.url == 0 || a.str == 0 || a.seconds(posterTime{Value: 750, Scale: 600, Flags: 1}) != 1.25 {
		return nil
	}
	return a
})

func (a *posterAPI) string(s string) objc.ID {
	return a.str.Send(objc.RegisterName("stringWithUTF8String:"), s)
}

func nativePoster(ctx context.Context, path string, width int, seek float64, pixels *model.Thumbnail) (thumbnailFrame, error) {
	if err := ctx.Err(); err != nil {
		return thumbnailFrame{}, err
	}
	if width <= 0 || width > 16384 || !(seek >= 0 && seek < math.MaxInt64/600.0) || !utf8.ValidString(path) {
		return thumbnailFrame{}, errNativeFallback
	}
	// Autorelease pools and their objects are thread-local, even across
	// blocking VideoToolbox calls where the Go scheduler can migrate a goroutine.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := loadPosterAPI()
	if a == nil {
		return thumbnailFrame{}, errNativeFallback
	}
	defer a.poolPop(a.poolPush())
	sel := objc.RegisterName
	name := a.string(path)
	if name == 0 {
		return thumbnailFrame{}, errNativeFallback
	}
	url := a.url.Send(sel("fileURLWithPath:"), name)
	if url == 0 {
		return thumbnailFrame{}, errNativeFallback
	}
	asset := a.asset.Send(sel("URLAssetWithURL:options:"), url, objc.ID(0))
	trackSEL := sel("tracksWithMediaType:")
	if !objc.Send[bool](asset, sel("respondsToSelector:"), trackSEL) {
		return thumbnailFrame{}, errNativeFallback
	}
	tracks := asset.Send(trackSEL, a.string("vide")) // AVMediaTypeVideo
	if tracks.Send(sel("count")) != 1 {
		return thumbnailFrame{}, errNativeFallback
	}
	generator := a.generator.Send(sel("assetImageGeneratorWithAsset:"), asset)
	copySEL := sel("copyCGImageAtTime:actualTime:error:")
	if !objc.Send[bool](generator, sel("respondsToSelector:"), copySEL) {
		return thumbnailFrame{}, errNativeFallback
	}
	generator.Send(sel("setAppliesPreferredTrackTransform:"), true)
	maxHeight := min(width, (64<<20)/width)
	a.setSize(generator, sel("setMaximumSize:"), posterSize{W: float64(width), H: float64(maxHeight)})
	requested := posterTime{Value: int64(math.Round(seek * 600)), Scale: 600, Flags: 1}
	tolerance := posterTime{Value: 300, Scale: 600, Flags: 1}
	if seek == 0 {
		tolerance.Value = 0
	}

	a.setTime(generator, sel("setRequestedTimeToleranceBefore:"), tolerance)
	a.setTime(generator, sel("setRequestedTimeToleranceAfter:"), tolerance)
	if err := ctx.Err(); err != nil {
		return thumbnailFrame{}, err
	}
	var actual posterTime
	img := a.copyImage(generator, copySEL, requested, &actual, nil)
	if img == 0 {
		return thumbnailFrame{}, errNativeFallback
	}
	defer a.imageRelease(img)
	if err := ctx.Err(); err != nil {
		return thumbnailFrame{}, err
	}
	w, h := a.imageWidth(img), a.imageHeight(img)
	size, ok := pixelBytes(w, h)
	timestamp := a.seconds(actual)
	if !ok || w > width || h > maxHeight || !(timestamp >= 0 && math.Abs(timestamp-seek) <= 0.51) {
		return thumbnailFrame{}, errNativeFallback
	}
	data := a.jpeg(img)
	if len(data) == 0 {
		return thumbnailFrame{}, errNativeFallback
	}
	if pixels != nil {
		rgba := a.rgba(img, w, h, size)
		if rgba == nil {
			return thumbnailFrame{}, errNativeFallback
		}
		*pixels = model.Thumbnail{RealTime: timestamp, Width: w, Height: h, RGBA: rgba}
	}
	if err := ctx.Err(); err != nil {
		return thumbnailFrame{}, err
	}
	return thumbnailFrame{timestamp: timestamp, data: data}, nil
}

func (a *posterAPI) jpeg(img uintptr) []byte {
	data := a.createData(0, 0)
	if data == 0 {
		return nil
	}
	defer a.release(data)
	dest := a.destination(data, a.string("public.jpeg"), 1, 0)
	if dest == 0 {
		return nil
	}
	defer a.release(dest)
	a.addImage(dest, img, 0)
	if !a.finalize(dest) {
		return nil
	}
	n := a.dataSize(data)
	if n <= 0 || n > 32<<20 {
		return nil
	}
	out := make([]byte, n)
	a.dataBytes(data, dataRange{Length: n}, &out[0])
	return out
}

func (a *posterAPI) rgba(img uintptr, w, h, n int) []byte {
	space := a.createRGB()
	if space == 0 {
		return nil
	}
	defer a.releaseRGB(space)
	buf := make([]byte, n)
	// The bitmap retains this pointer until CGContextRelease.
	var pin runtime.Pinner
	pin.Pin(&buf[0])
	defer pin.Unpin()
	const premultipliedLastBigEndian = 1 | 1<<14
	bitmap := a.createBitmap(&buf[0], w, h, 8, w*4, space, premultipliedLastBigEndian)
	if bitmap == 0 {
		return nil
	}
	defer a.releaseContext(bitmap)
	a.draw(bitmap, posterRect{W: float64(w), H: float64(h)}, img)
	return buf
}
