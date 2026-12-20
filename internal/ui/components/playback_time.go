package components

import (
	"fmt"
	"math"
)

func FormatPlaybackTime(sec float64, includeHours, milliseconds bool) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) || sec >= float64(math.MaxInt64)/1000 {
		sec = 0
	}
	total := int64(sec)
	var millis int64
	if milliseconds {
		ticks := int64(sec * 1000)
		total, millis = ticks/1000, ticks%1000
	}
	hours, minutes, seconds := total/3600, total%3600/60, total%60
	var text string
	if includeHours || hours > 0 {
		text = fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	} else {
		text = fmt.Sprintf("%d:%02d", minutes, seconds)
	}
	if milliseconds {
		text += fmt.Sprintf(".%03d", millis)
	}
	return text
}
