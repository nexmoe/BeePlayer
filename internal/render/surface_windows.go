//go:build windows

package render

import (
	"errors"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func newPlatformSurface(lib *mpv.Library, handle uintptr, wake func()) (FrameSurface, error) {
	return NewSoftwareSurface(lib, handle, wake)
}

// SharedTextureProducer is the extension boundary for a D3D11 producer. It
// owns the shared NT handle and its keyed mutex until Close returns. Draw must
// finish writing before returning and retain the texture until Close. Its
// changed result must be true when the texture identity has been recreated.
type SharedTextureProducer interface {
	Draw(width, height int) (handle uintptr, changed bool, err error)
	ReadRGBA(dst []byte) []byte
	Close() error
}

// SharedTextureSurface exposes a producer's D3D11 texture to MyGo. A new
// handle is registered whenever the producer recreates its texture.
type SharedTextureSurface struct {
	producer SharedTextureProducer
	handle   uintptr
	texture  *video.SharedTexture
}

func NewSharedTextureSurface(p SharedTextureProducer) (*SharedTextureSurface, error) {
	if p == nil {
		return nil, errors.New("nil D3D11 producer")
	}
	return &SharedTextureSurface{producer: p}, nil
}
func (s *SharedTextureSurface) Update() uint64 { return 1 }
func (s *SharedTextureSurface) Render(w, h int) (ui.VideoPicture, error) {
	if w <= 0 || h <= 0 {
		return ui.VideoPicture{}, errors.New("invalid texture size")
	}
	handle, changed, err := s.producer.Draw(w, h)
	if err != nil {
		return ui.VideoPicture{}, err
	}
	if handle == 0 {
		return ui.VideoPicture{}, errors.New("empty D3D11 texture")
	}
	if s.texture == nil || handle != s.handle || changed {
		s.handle = handle
		s.texture = video.ShareTexture(handle)
	}
	return video.PictureD3D11(s.texture, w, h, s.producer.ReadRGBA), nil
}
func (s *SharedTextureSurface) Close() {
	if s.producer != nil {
		_ = s.producer.Close()
		s.producer = nil
	}
	s.texture = nil
	s.handle = 0
}
