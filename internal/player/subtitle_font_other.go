//go:build !darwin && !ios && !android

package player

// libass auto selects DirectWrite on Windows and system Fontconfig on Linux.
func defaultSubtitleFontProvider(map[string]string) string { return "auto" }
