package player

import (
	"math"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func videoParamInt(params map[string]any, name string) int {
	n, _ := params[name].(int64)
	return int(n)
}

// VideoDisplaySize is the size after mpv's filters, crop and pixel aspect
// correction. mpv describes rotation separately from the display dimensions.
func (s Snapshot) VideoDisplaySize() (int, int) {
	w, h, rotation := s.DisplayWidth, s.DisplayHeight, s.DisplayRotation
	if w <= 0 || h <= 0 {
		w, h, rotation = s.VideoWidth, s.VideoHeight, s.VideoRotation
		if w <= 0 || h <= 0 {
			return 0, 0
		}
		w, h = correctPixelAspect(w, h, s.VideoAspect*float64(h)/float64(w))
	} else if crop, ok := model.ParseGeometry(s.Crop); ok {
		// Explicit video-crop is applied in the output stage and can change
		// without updating video-out-params. Reuse the filtered pixel aspect
		// to get the display size of the selected source rectangle.
		cw := croppedLength(s.outputVideoWidth, crop.W, crop.X, crop.XSign)
		ch := croppedLength(s.outputVideoHeight, crop.H, crop.Y, crop.YSign)
		if cw > 0 && ch > 0 {
			w, h = correctPixelAspect(cw, ch, s.outputPixelAspect)
		}
	}
	if rotation%180 == 90 || rotation%180 == -90 {
		return h, w
	}
	return w, h
}

// croppedLength accepts mpv's optional crop size and offset on one axis.
// A missing size extends to the edge. Invalid crops are ignored by mpv.
func croppedLength(length int, size, offset, sign string) int {
	if length <= 0 {
		return 0
	}
	n := length
	if size != "" && size != "0" {
		var err error
		n, err = strconv.Atoi(size)
		if err != nil || n <= 0 || n > length {
			return 0
		}
	}
	if offset != "" {
		start, err := strconv.Atoi(offset)
		if err != nil || (sign == "-" && start != 0) || start < 0 || start >= length {
			return 0
		}
		if size == "" || size == "0" {
			return length - start
		}
		if n > length-start {
			return 0
		}
	}
	return n
}

func correctPixelAspect(w, h int, par float64) (int, int) {
	if par > 0 && !math.IsInf(par, 0) {
		if par > 1 {
			w = max(1, int(float64(w)*par))
		} else if par < 1 {
			h = max(1, int(float64(h)/par))
		}
	}
	return w, h
}
