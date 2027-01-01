package components

import (
	"math"
	"strconv"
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
	var buf [32]byte
	b := buf[:0]
	if includeHours || hours > 0 {
		b = strconv.AppendInt(b, hours, 10)
		b = append(b, ':', byte('0'+minutes/10), byte('0'+minutes%10), ':', byte('0'+seconds/10), byte('0'+seconds%10))
	} else {
		b = strconv.AppendInt(b, minutes, 10)
		b = append(b, ':', byte('0'+seconds/10), byte('0'+seconds%10))
	}
	if milliseconds {
		b = append(b, '.', byte('0'+millis/100), byte('0'+(millis/10)%10), byte('0'+millis%10))
	}
	return string(b)
}
