package player

import "strings"

// DisplayTitle keeps the source's program name independent of mpv's changing
// media-title (often just the last segment of a signed stream URL).
func (s *Snapshot) DisplayTitle(useMediaTitle bool) string {
	if s.catalogTitle != "" {
		return s.catalogTitle
	}
	if title := strings.TrimSpace(s.MediaTitle); useMediaTitle && usableTitle(title) {
		return title
	}
	if title := strings.TrimSpace(s.Title); usableTitle(title) {
		return title
	}
	if s.CurrentURL == "" {
		return ""
	}
	return mediaFilename(s.CurrentURL)
}

func usableTitle(title string) bool {
	return title != "" && !strings.Contains(title, "://")
}

func (s *Snapshot) setPlaybackTitle(location string, m *TrackedMedia) {
	s.catalogTitle = ""
	s.Title = mediaFilename(location)
	if m == nil || !usableTitle(strings.TrimSpace(m.Title)) {
		return
	}
	s.Title = strings.TrimSpace(m.Title)
	s.catalogTitle = s.Title
	// Keep the short episode label for playlist rows. The window and Now
	// Playing also need the series name when the playlist is hidden.
	if show := strings.TrimSpace(m.Subtitle); m.SeriesID != "" && usableTitle(show) && !strings.HasPrefix(s.Title, show) {
		episode := s.Title
		if code, label, ok := strings.Cut(episode, " · "); ok && strings.HasPrefix(code, "S01E") && strings.HasPrefix(label, "第") && (strings.HasSuffix(label, "集") || strings.HasSuffix(label, "期")) {
			episode = label
		}
		s.catalogTitle = show + " · " + episode
	}
}
