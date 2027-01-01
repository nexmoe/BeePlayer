package render

const (
	dxgiRGBA16Float = 10
	dxgiRGB10A2     = 24
	dxgiLinear709   = 1
	dxgiPQ2020      = 12
)

type dxgiHDR10 struct {
	Red, Green, Blue, White    [2]uint16
	MaxMastering, MinMastering uint32
	MaxCLL, MaxFALL            uint16
}

func dxgiPresentation(format uint32, hdr bool, metadata *dxgiHDR10) (space uint32, signal *dxgiHDR10) {
	switch format {
	case dxgiRGBA16Float:
		return dxgiLinear709, nil
	case dxgiRGB10A2:
		if hdr {
			// DXGI uses whole nits for the maximum and 0.0001 nits for the
			// minimum. Never send a contradictory packet or mutate the source.
			if m := metadata; m != nil && (m.MaxFALL > m.MaxCLL ||
				uint64(m.MinMastering) > uint64(m.MaxMastering)*10000 ||
				m.MaxMastering > 10000 || m.MaxCLL > 10000) {
				return dxgiPQ2020, nil
			}
			return dxgiPQ2020, metadata
		}
	}
	return 0, nil
}
