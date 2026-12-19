//go:build linux || windows

package platform

func (platformExtras) SupportsLiveText() bool { return false }
func (platformExtras) RecognizeText([]byte, int, int) ([]TextRegion, error) {
	return nil, ErrUnsupported
}
func (platformExtras) SupportsForceTouch() bool       { return false }
func (platformExtras) SupportsTouchBar() bool         { return false }
func (platformExtras) SupportsLegacyFullScreen() bool { return false }
