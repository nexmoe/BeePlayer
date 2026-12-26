package wlbridge

import "errors"

// Capabilities must be populated from the compositor's advertised globals
// and color-management events. Merely finding a Wayland socket does not
// imply that a foreign surface can be parented or that HDR is available.
type Capabilities struct {
	CompositorVersion, SubcompositorVersion, DMABufVersion, ColorManagerVersion uint32
	ParentSurfaceAvailable, PQ, BT2020, MasteringLuminance                      bool
}

// SDR checks the prerequisites for a DMA-BUF subsurface. The parent surface
// must be addressable on the same upstream Wayland connection.
func (c Capabilities) SDR() error {
	if c.CompositorVersion == 0 || c.SubcompositorVersion == 0 {
		return errors.New("Wayland subsurfaces unavailable")
	}
	if c.DMABufVersion < 3 {
		return errors.New("Wayland DMA-BUF version 3 is required")
	}
	if !c.ParentSurfaceAvailable {
		return errors.New("parent surface is unavailable on the proxy connection")
	}
	return nil
}

func (c Capabilities) HDR() error {
	if err := c.SDR(); err != nil {
		return err
	}
	if c.ColorManagerVersion == 0 {
		return errors.New("Wayland color management unavailable")
	}
	if !c.PQ || !c.BT2020 || !c.MasteringLuminance {
		return errors.New("required PQ, BT.2020, or mastering luminance capability unavailable")
	}
	return nil
}
