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
			return dxgiPQ2020, metadata
		}
	}
	return 0, nil
}
