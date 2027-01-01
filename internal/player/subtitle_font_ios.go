//go:build ios

package player

// libass selects CoreText natively on iOS when mpv font-provider is "auto".
func defaultSubtitleFontProvider(map[string]string) string { return "auto" }
