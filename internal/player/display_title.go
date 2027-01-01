package player

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
)

var (
	episodeCodePrefixRe = regexp.MustCompile(`^S(\d+)E(\d+)$`)
	genericZHSeasonEpRe = regexp.MustCompile(`^第\s*0*(\d+)\s*[季部]\s*第?\s*0*(\d+)\s*([集话話期回])$`)
	genericZHEpRe       = regexp.MustCompile(`^第\s*0*(\d+)\s*([集话話期回])$`)
	genericSeasonEpRe   = regexp.MustCompile(`(?i)^s0*(\d+)\s*e0*(\d+)$`)
	genericEpNumRe      = regexp.MustCompile(`(?i)^(?:episodes?\s*0*(\d+)|ep\.?\s*0*(\d+)|e0*(\d+)|0*(\d+)\s*화|0*(\d+))$`)
)

// DisplayTitle keeps the source's program name independent of mpv's changing
// media-title (often just the last segment of a signed stream URL).
func (s *Snapshot) DisplayTitle(useMediaTitle bool) string {
	if s.catalogTitle != "" {
		episode := FormatEpisodeDisplayTitle(s.catalogTitle)
		if s.catalogShow != "" && !strings.HasPrefix(episode, s.catalogShow) {
			return s.catalogShow + " · " + episode
		}
		return episode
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

// FormatEpisodeDisplayTitle formats a canonical episode title such as
// "S01E01 · 第01集" or "S02E04 · The River" into a localized season-and-episode
// label (e.g. "第1季 第1集" in zh-Hans, "S01E01" in en), dropping redundant
// generic episode-number suffixes while preserving meaningful episode titles.
func FormatEpisodeDisplayTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	code, rest, hasSep := strings.Cut(trimmed, " · ")
	if !hasSep {
		code = trimmed
	}
	m := episodeCodePrefixRe.FindStringSubmatch(code)
	if len(m) != 3 {
		return trimmed
	}
	season, err1 := strconv.Atoi(m[1])
	episode, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || (season <= 0 && episode <= 0) {
		return trimmed
	}

	rest = strings.TrimSpace(rest)
	isGeneric, zhUnit := isGenericEpisodeLabel(rest, season, episode)
	label := formatSeasonEpisodeLabel(season, episode, zhUnit)
	if rest == "" || isGeneric {
		return label
	}
	return label + " · " + rest
}

func formatSeasonEpisodeLabel(season, episode int, zhUnit string) string {
	loc := i18n.Match(i18n.Locale())
	switch {
	case season > 0 && episode > 0:
		seasonArg, episodeArg := strconv.Itoa(season), strconv.Itoa(episode)
		if loc == i18n.LangEnglish {
			seasonArg = fmt.Sprintf("%02d", season)
			episodeArg = fmt.Sprintf("%02d", episode)
		}
		label := i18n.Tf("player.seasonEpisode", map[string]any{
			"season":  seasonArg,
			"episode": episodeArg,
		})
		if loc == i18n.LangChineseSimplified && zhUnit == "期" && strings.HasSuffix(label, "集") {
			label = strings.TrimSuffix(label, "集") + "期"
		}
		return label
	case episode > 0:
		label := i18n.Tf("player.specialEpisode", map[string]any{
			"episode": strconv.Itoa(episode),
		})
		if loc == i18n.LangChineseSimplified && zhUnit == "期" && strings.HasSuffix(label, "集") {
			label = strings.TrimSuffix(label, "集") + "期"
		}
		return label
	default:
		return i18n.Tf("player.seasonOnly", map[string]any{
			"season": strconv.Itoa(season),
		})
	}
}

func isGenericEpisodeLabel(rest string, season, episode int) (bool, string) {
	if rest == "" {
		return true, ""
	}
	if m := genericZHSeasonEpRe.FindStringSubmatch(rest); len(m) == 4 {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && sNum == season && eNum == episode {
			return true, m[3]
		}
	}
	if m := genericZHEpRe.FindStringSubmatch(rest); len(m) == 3 {
		if eNum, err := strconv.Atoi(m[1]); err == nil && (episode <= 0 || eNum == episode) {
			return true, m[2]
		}
	}
	if m := genericSeasonEpRe.FindStringSubmatch(rest); len(m) == 3 {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && sNum == season && eNum == episode {
			return true, ""
		}
	}
	if m := genericEpNumRe.FindStringSubmatch(rest); len(m) > 1 {
		for _, grp := range m[1:] {
			if grp == "" {
				continue
			}
			if eNum, err := strconv.Atoi(grp); err == nil && (episode <= 0 || eNum == episode) {
				return true, ""
			}
		}
	}
	return false, ""
}

func usableTitle(title string) bool {
	return title != "" && !strings.Contains(title, "://")
}

func (s *Snapshot) setPlaybackTitle(location string, m *TrackedMedia) {
	s.catalogTitle = ""
	s.catalogShow = ""
	s.Title = mediaFilename(location)
	if m == nil || !usableTitle(strings.TrimSpace(m.Title)) {
		return
	}
	s.Title = strings.TrimSpace(m.Title)
	s.catalogTitle = s.Title
	// Keep the short episode label for playlist rows. The window and Now
	// Playing also need the series name when the playlist is hidden.
	if show := strings.TrimSpace(m.Subtitle); m.SeriesID != "" && usableTitle(show) && !strings.HasPrefix(s.Title, show) {
		s.catalogShow = show
	}
}
