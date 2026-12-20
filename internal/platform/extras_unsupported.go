//go:build linux || windows

package platform

import "context"

func (platformExtras) SupportsLiveText() bool { return false }
func (p platformExtras) RecognizeText(pixels []byte, w, h int) ([]TextRegion, error) {
	return p.RecognizeTextContext(context.Background(), pixels, w, h)
}
func (platformExtras) RecognizeTextContext(context.Context, []byte, int, int) ([]TextRegion, error) {
	return nil, ErrUnsupported
}
func (platformExtras) SupportsForceTouch() bool       { return false }
func (platformExtras) SupportsTouchBar() bool         { return false }
func (platformExtras) SupportsLegacyFullScreen() bool { return false }
