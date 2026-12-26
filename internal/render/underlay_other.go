//go:build !darwin && !windows && !linux

package render

func NewNativeUnderlay(*MPVRenderEngine, func(bool)) (UnderlayHost, error) {
	return nil, ErrUnderlayUnavailable
}
