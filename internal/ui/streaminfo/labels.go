// Package streaminfo formats the same probe results for the detail and player menus.
package streaminfo

import (
	"fmt"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func Smart() string   { return i18n.T("playbackSource.smart") }
func Testing() string { return i18n.T("playbackSource.testing") }

func Size(result model.StreamSize) string {
	if result.Bytes <= 0 {
		if result.Resolution != "" {
			return result.Resolution
		}
		return "—"
	}
	text := Bytes(result.Bytes)
	if result.UpperBytes > result.Bytes {
		if high := Bytes(result.UpperBytes); high != text {
			text += "–" + high
		}
	}
	if result.Estimated {
		text = "≈" + text
	}
	if result.Resolution != "" {
		text = result.Resolution + " · " + text
	}
	return text
}

func Bytes(b int64) string {
	if b <= 0 {
		return "—"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}
