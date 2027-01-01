//go:build (!darwin || ios) && !windows && (!linux || android)

package render

func NewNativeUnderlay(*MPVRenderEngine, func(bool)) (UnderlayHost, error) {
	return nil, ErrUnderlayUnavailable
}
