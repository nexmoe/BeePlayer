//go:build darwin

package library

import (
	"bytes"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type artworkAPI struct {
	poolPush                func() uintptr
	poolPop                 func(uintptr)
	release                 func(uintptr)
	createData              func(uintptr, *byte, int) uintptr
	createDataNoCopy        func(uintptr, *byte, int, uintptr) uintptr
	createMutable           func(uintptr, int) uintptr
	dataSize                func(uintptr) int
	dataBytes               func(uintptr) *byte
	createString            func(uintptr, string, uint32) uintptr
	createNumber            func(uintptr, int, unsafe.Pointer) uintptr
	createDict              func(uintptr, *uintptr, *uintptr, int, uintptr, uintptr) uintptr
	source                  func(uintptr, uintptr) uintptr
	status                  func(uintptr, int) int32
	thumbnail               func(uintptr, int, uintptr) uintptr
	imageWidth, imageHeight func(uintptr) int
	destination             func(uintptr, uintptr, int, uintptr) uintptr
	addImage                func(uintptr, uintptr, uintptr)
	finalize                func(uintptr) bool

	keyCallbacks, valueCallbacks                     uintptr
	allocatorNull, utiJPEG                           uintptr
	booleanTrue, always, transform, maxSize, quality uintptr
}

// Framework symbols and exported constants are borrowed for the lifetime
// of the process. Missing symbols leave the portable decoder available.
var loadArtworkAPI = sync.OnceValue(func() (api *artworkAPI) {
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
	framework := func(name string) uintptr {
		return open("/System/Library/Frameworks/" + name + ".framework/" + name)
	}
	symbol := func(lib uintptr, name string) uintptr {
		addr, err := purego.Dlsym(lib, name)
		if err != nil {
			panic(err)
		}
		return addr
	}
	constant := func(lib uintptr, name string) uintptr {
		// These symbols are addresses of exported CF object references.
		addr := symbol(lib, name)
		value := **(**uintptr)(unsafe.Pointer(&addr))
		if value == 0 {
			panic(name)
		}
		return value
	}
	cf, cg, io := framework("CoreFoundation"), framework("CoreGraphics"), framework("ImageIO")
	obj := open("/usr/lib/libobjc.A.dylib")
	a := &artworkAPI{}
	bind := purego.RegisterLibFunc
	bind(&a.poolPush, obj, "objc_autoreleasePoolPush")
	bind(&a.poolPop, obj, "objc_autoreleasePoolPop")
	bind(&a.release, cf, "CFRelease")
	bind(&a.createData, cf, "CFDataCreate")
	bind(&a.createDataNoCopy, cf, "CFDataCreateWithBytesNoCopy")
	bind(&a.createMutable, cf, "CFDataCreateMutable")
	bind(&a.dataSize, cf, "CFDataGetLength")
	bind(&a.dataBytes, cf, "CFDataGetBytePtr")
	bind(&a.createString, cf, "CFStringCreateWithCString")
	bind(&a.createNumber, cf, "CFNumberCreate")
	bind(&a.createDict, cf, "CFDictionaryCreate")
	bind(&a.source, io, "CGImageSourceCreateWithData")
	bind(&a.status, io, "CGImageSourceGetStatusAtIndex")
	bind(&a.thumbnail, io, "CGImageSourceCreateThumbnailAtIndex")
	bind(&a.imageWidth, cg, "CGImageGetWidth")
	bind(&a.imageHeight, cg, "CGImageGetHeight")
	bind(&a.destination, io, "CGImageDestinationCreateWithData")
	bind(&a.addImage, io, "CGImageDestinationAddImage")
	bind(&a.finalize, io, "CGImageDestinationFinalize")
	a.keyCallbacks = symbol(cf, "kCFTypeDictionaryKeyCallBacks")
	a.valueCallbacks = symbol(cf, "kCFTypeDictionaryValueCallBacks")
	a.allocatorNull = constant(cf, "kCFAllocatorNull")
	a.booleanTrue = constant(cf, "kCFBooleanTrue")
	a.always = constant(io, "kCGImageSourceCreateThumbnailFromImageAlways")
	a.transform = constant(io, "kCGImageSourceCreateThumbnailWithTransform")
	a.maxSize = constant(io, "kCGImageSourceThumbnailMaxPixelSize")
	a.quality = constant(io, "kCGImageDestinationLossyCompressionQuality")
	const cfUTF8 = 0x08000100
	a.utiJPEG = a.createString(0, "public.jpeg", cfUTF8)
	return a
})

// resizeArtworkTo validates dimensions and skips small originals first.
// ImageIO can subsample JPEGs while decoding directly into a thumbnail.
func resizeArtworkNative(data []byte, edge, quality int) ([]byte, bool) {
	if len(data) == 0 || edge <= 0 || quality < 1 || quality > 100 {
		return nil, false
	}
	// ImageIO can report success for truncated scans. Require JPEG EOI
	// or the complete PNG IEND chunk. Other formats (including animations)
	// and noncanonical endings stay with their registered Go decoders.
	switch {
	case bytes.HasPrefix(data, []byte("\xff\xd8")):
		if !bytes.HasSuffix(data, []byte("\xff\xd9")) {
			return nil, false
		}
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		if !bytes.HasSuffix(data, []byte("\x00\x00\x00\x00IEND\xae\x42\x60\x82")) {
			return nil, false
		}
	default:
		return nil, false
	}
	a := loadArtworkAPI()
	if a == nil {
		return nil, false
	}
	// Autoreleased ImageIO temporaries belong to the calling OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer a.poolPop(a.poolPush())

	input := a.createDataNoCopy(0, &data[0], len(data), a.allocatorNull)
	if input == 0 {
		return nil, false
	}
	defer func() {
		a.release(input)
		runtime.KeepAlive(data)
	}()
	src := a.source(input, 0)
	if src == 0 {
		return nil, false
	}
	defer a.release(src)
	const cfSInt64 = 4
	size := int64(edge)
	limit := a.createNumber(0, cfSInt64, unsafe.Pointer(&size))
	if limit == 0 {
		return nil, false
	}
	defer a.release(limit)
	keys := [...]uintptr{a.always, a.transform, a.maxSize}
	values := [...]uintptr{a.booleanTrue, a.booleanTrue, limit}
	options := a.createDict(0, &keys[0], &values[0], len(keys), a.keyCallbacks, a.valueCallbacks)
	if options == 0 {
		return nil, false
	}
	defer a.release(options)
	thumb := a.thumbnail(src, 0, options)
	if thumb == 0 {
		return nil, false
	}
	defer a.release(thumb)
	// ImageIO may return a partial image even for an incomplete source.
	w, h := a.imageWidth(thumb), a.imageHeight(thumb)
	if a.status(src, 0) != 0 || w <= 0 || h <= 0 || max(w, h) > edge {
		return nil, false
	}
	return a.encodeArtwork(thumb, quality)
}

func (a *artworkAPI) encodeArtwork(thumb uintptr, quality int) ([]byte, bool) {
	out := a.createMutable(0, 0)
	if out == 0 {
		return nil, false
	}
	defer a.release(out)
	uti := a.utiJPEG
	if uti == 0 {
		return nil, false
	}
	dst := a.destination(out, uti, 1, 0)
	if dst == 0 {
		return nil, false
	}
	defer a.release(dst)
	const cfFloat64 = 6
	ratio := float64(quality) / 100
	compression := a.createNumber(0, cfFloat64, unsafe.Pointer(&ratio))
	if compression == 0 {
		return nil, false
	}
	defer a.release(compression)
	key := a.quality
	options := a.createDict(0, &key, &compression, 1, a.keyCallbacks, a.valueCallbacks)
	if options == 0 {
		return nil, false
	}
	defer a.release(options)
	a.addImage(dst, thumb, options)
	if !a.finalize(dst) {
		return nil, false
	}
	n, p := a.dataSize(out), a.dataBytes(out)
	if n <= 0 || n > maxArtworkBytes || p == nil {
		return nil, false
	}
	return bytes.Clone(unsafe.Slice(p, n)), true
}
