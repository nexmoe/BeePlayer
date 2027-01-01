package library

import (
	"regexp"
	"strings"
)

// Only strip explicit presentation suffixes. A number, country, cut, sequel,
// or parenthesized subtitle can be an essential part of a movie's name.
var pluginEdition = regexp.MustCompile(`(?i)\s*(?:[（(【\[]\s*((?:[0-9]{3,4}p|[48]K|HLS|MP4|DASH|粤语版?|國語版?|国语版?|普通话版?|英語版?|英语版?|原声版?)(?:[ /·+-]+(?:[0-9]{3,4}p|[48]K|HLS|MP4|DASH))*)\s*[）)】\]]|((?:粤语|国语|國語|普通话|英語|英语|原声)版))$`)

// PluginMovieTitle returns the common title and a label for the source picker.
func PluginMovieTitle(title string) (string, string) {
	title = strings.TrimSpace(title)
	var parts []string
	for {
		match := pluginEdition.FindStringSubmatchIndex(title)
		if match == nil || match[0] == 0 {
			break
		}
		label := strings.Trim(strings.TrimSpace(title[match[0]:]), "（(【[）)】] ")
		parts = append(parts, label)
		title = strings.TrimSpace(title[:match[0]])
	}
	return title, strings.Join(parts, " · ")
}

func scrapeTitle(item MediaItem) string {
	if item.Kind == "movie" && DecodeMediaMetadata(item.MetadataJSON).PluginLibrary != nil {
		title, _ := PluginMovieTitle(item.Title)
		return title
	}
	return item.Title
}

// Compare the original title from detail, ignoring punctuation and spacing.
func samePluginMovieTitle(original string, titles []string) bool {
	key := func(t string) string { return strings.ReplaceAll(normalizedText(t, false), " ", "") }
	want := key(original)
	if want == "" {
		return false
	}
	for _, title := range titles {
		if key(title) == want {
			return true
		}
	}
	return false
}
