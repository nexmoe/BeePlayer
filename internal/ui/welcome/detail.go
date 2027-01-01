package welcome

import (
	"context"
	"errors"
	"fmt"
	"html"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var detailCardTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 190 * time.Millisecond,
		Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		Oklab:    true,
	},
	Colors:  true,
	Opacity: true,
	Pose:    true,
}

func detailFavoriteStarColor(dark bool) s.Color {
	if dark {
		return s.Hex("#FBBF24")
	}
	return s.Hex("#F59E0B")
}

func detailHeroGoldColor(bool) s.Color { return s.Hex("#FCD34D") }

func detailHeroPlayDarkColor(bool) s.Color { return s.Hex("#0B0D12") }

func detailBrandIconColor(dark bool) s.Color {
	if dark {
		return studio.DarkColors.Brand
	}
	return studio.LightColors.Brand
}

func detailPositiveIconColor(dark bool) s.Color {
	if dark {
		return studio.DarkColors.Positive
	}
	return studio.LightColors.Positive
}

func detailDangerIconColor(dark bool) s.Color {
	if dark {
		return studio.DarkColors.Danger
	}
	return studio.LightColors.Danger
}

func detailActionHeight() float32 {
	if platform.IsTVOrBigScreen() {
		return BigScreenRowMinHeight
	}
	if isCompactLayout() {
		return 44
	}
	return 48
}

func detailActionSelectStyle() s.Attr {
	return s.Dynamic(func() s.Attr {
		height := detailActionHeight()
		return s.Of(s.Height(height), s.MinHeight(height), s.Radius(height/2))
	})
}

func detailHeroCircleBtnStyle(activeGold bool, colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Padding(0),
		s.BorderWidth(1),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		ui.Animate(detailCardTransition),
		s.Pressed(s.Scale(0.93)),
		s.Dynamic(func() s.Attr {
			sz := detailActionHeight()
			dim := s.Of(s.Width(sz), s.MinWidth(sz), s.Height(sz), s.MinHeight(sz), s.Radius(sz/2))
			dark := colors == nil || colors().Dark
			if activeGold {
				amber := s.Hex("#F59E0B")
				if dark {
					return s.Of(
						dim,
						s.Background(amber.Alpha(0.24)),
						s.BorderColor(s.Hex("#FBBF24").Alpha(0.62)),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: amber.Alpha(0.22)}),
						s.Hover(s.Background(amber.Alpha(0.34)), s.BorderColor(s.Hex("#FCD34D").Alpha(0.78)), s.Scale(1.04)),
					)
				}
				return s.Of(
					dim,
					s.Background(amber.Alpha(0.14)),
					s.BorderColor(amber.Alpha(0.45)),
					s.Hover(s.Background(amber.Alpha(0.22)), s.BorderColor(amber.Alpha(0.62)), s.Scale(1.04)),
				)
			}
			if dark {
				return s.Of(
					dim,
					s.Background(s.RGBA(255, 255, 255, 0.14)),
					s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.28)}),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24)), s.BorderColor(s.RGBA(255, 255, 255, 0.36)), s.Scale(1.04)),
				)
			}
			return s.Of(
				dim,
				s.Background(s.RGBA(255, 255, 255, 0.84)),
				s.BorderColor(s.RGBA(15, 23, 42, 0.14)),
				s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(15, 23, 42, 0.08)}),
				s.Hover(s.Background(s.Hex("#FFFFFF")), s.BorderColor(s.RGBA(15, 23, 42, 0.26)), s.Scale(1.04)),
			)
		}),
	)
}

var welcomeGenericSeasonPattern = regexp.MustCompile(`(?i)^(?:season\s*0*\d+|series\s*0*\d+|s0*\d+|specials?|第\s*[0-9零〇一二两兩三四五六七八九十百千]+\s*[季期部]|特别篇|特別篇|シーズン\s*\d+|시즌\s*\d+)$`)

func isGenericSeasonDisplayLabel(title string, seasonNum int) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return true
	}
	if welcomeGenericSeasonPattern.MatchString(trimmed) {
		return true
	}
	return seasonNum > 0 && trimmed == strconv.Itoa(seasonNum)
}

func normalizeCompareTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ResolveSeasonTitle combines a series title with an optional season-specific
// display title, ignoring generic labels such as "Season 2" or "第 2 季".
func ResolveSeasonTitle(seriesTitle, seasonTitle string, seasonNum int) string {
	seriesTitle = strings.TrimSpace(seriesTitle)
	seasonTitle = strings.TrimSpace(seasonTitle)
	if seasonTitle == "" || isGenericSeasonDisplayLabel(seasonTitle, seasonNum) {
		return seriesTitle
	}
	if seriesTitle == "" {
		return seasonTitle
	}
	normSeries := normalizeCompareTitle(seriesTitle)
	normSeason := normalizeCompareTitle(seasonTitle)
	if normSeries != "" && normSeason != "" {
		if normSeason == normSeries {
			return seriesTitle
		}
		if strings.Contains(normSeason, normSeries) {
			return seasonTitle
		}
	}
	return seriesTitle + " · " + seasonTitle
}

func detailSeasonByNumber(det *MediaDetail, seasonNum int) *Season {
	if det == nil || len(det.Seasons) == 0 {
		return nil
	}
	for i := range det.Seasons {
		if det.Seasons[i].Number == seasonNum {
			return &det.Seasons[i]
		}
	}
	return &det.Seasons[0]
}

func seasonEarliestYear(s *Season) int {
	if s == nil {
		return 0
	}
	if s.Year > 0 {
		return s.Year
	}
	if len(s.AirDate) >= 4 {
		if y, err := strconv.Atoi(s.AirDate[:4]); err == nil && y > 0 {
			return y
		}
	}
	var earliest string
	for _, ep := range s.Episodes {
		if len(ep.AirDate) >= 4 && (earliest == "" || ep.AirDate < earliest) {
			earliest = ep.AirDate
		}
	}
	if len(earliest) >= 4 {
		if y, err := strconv.Atoi(earliest[:4]); err == nil && y > 0 {
			return y
		}
	}
	return 0
}

func seasonEffectiveRuntime(s *Season) time.Duration {
	if s == nil {
		return 0
	}
	if s.Runtime > 0 {
		return s.Runtime
	}
	var total time.Duration
	var count int
	for _, ep := range s.Episodes {
		if ep.Runtime > 0 {
			total += ep.Runtime
			count++
		}
	}
	if count > 0 {
		return total / time.Duration(count)
	}
	return 0
}

func firstSeasonStill(episodes []Episode) string {
	for _, ep := range episodes {
		if strings.TrimSpace(ep.StillKey) != "" {
			return ep.StillKey
		}
	}
	return ""
}

// effectiveDetailForSeason projects a series MediaDetail onto the currently
// selected season so switching seasons updates hero metadata, artwork, ratings,
// cast & crew, stills, and file specs while falling back to series-level values.
func effectiveDetailForSeason(det *MediaDetail, seasonNum int) (*MediaDetail, *Season) {
	if det == nil || det.Kind != MediaSeries || len(det.Seasons) == 0 {
		return det, nil
	}
	activeSeason := detailSeasonByNumber(det, seasonNum)
	if activeSeason == nil {
		return det, nil
	}
	view := *det
	view.Title = ResolveSeasonTitle(det.Title, activeSeason.DisplayTitle, activeSeason.Number)
	if orig := strings.TrimSpace(activeSeason.OriginalTitle); orig != "" && !isGenericSeasonDisplayLabel(orig, activeSeason.Number) {
		view.OriginalTitle = orig
	}
	if yr := seasonEarliestYear(activeSeason); yr > 0 {
		view.Year = yr
	}
	if ov := strings.TrimSpace(activeSeason.Overview); ov != "" {
		view.Overview = ov
	}
	if len(activeSeason.Genres) > 0 {
		view.Genres = activeSeason.Genres
	}
	if st := strings.TrimSpace(activeSeason.Status); st != "" {
		view.Status = st
	}
	if len(activeSeason.Countries) > 0 {
		view.Countries = activeSeason.Countries
	}
	if rt := seasonEffectiveRuntime(activeSeason); rt > 0 {
		view.Runtime = rt
	}
	baseRatings := det.Ratings
	if len(baseRatings) == 0 && det.Rating > 0 {
		if src := ratingSourceFromExternalIDs(det.ExternalIDs); src != "" {
			baseRatings = []MediaRating{{Source: src, Value: det.Rating, Scale: 10}}
		}
	}
	if len(activeSeason.Ratings) > 0 {
		view.Ratings = MergeSeasonRatings(baseRatings, activeSeason.Ratings)
		if activeSeason.Rating > 0 {
			view.Rating = activeSeason.Rating
		} else {
			view.Rating = activeSeason.Ratings[0].Value
		}
	} else if activeSeason.Rating > 0 {
		view.Rating = activeSeason.Rating
		if src := ratingSourceFromExternalIDs(activeSeason.ExternalIDs); src != "" {
			view.Ratings = MergeSeasonRatings(baseRatings, []MediaRating{{Source: src, Value: activeSeason.Rating, Scale: 10}})
		} else if len(baseRatings) == 0 {
			view.Ratings = nil
		} else {
			view.Ratings = baseRatings
		}
	}
	if len(activeSeason.CastMembers) > 0 || len(activeSeason.Directors) > 0 || len(activeSeason.Cast) > 0 {
		view.CastMembers = activeSeason.CastMembers
		view.Directors = activeSeason.Directors
		view.Cast = activeSeason.Cast
	}
	if activeSeason.PosterKey != "" {
		view.PosterKey = activeSeason.PosterKey
	}
	if activeSeason.BackdropKey != "" {
		view.BackdropKey = activeSeason.BackdropKey
	} else if activeSeason.Number > 1 {
		if activeSeason.PosterKey != "" && activeSeason.PosterKey != det.PosterKey {
			view.BackdropKey = ""
		} else if still := firstSeasonStill(activeSeason.Episodes); still != "" {
			view.BackdropKey = still
		}
	}
	var seasonStills []string
	for _, ep := range activeSeason.Episodes {
		if strings.TrimSpace(ep.StillKey) != "" {
			seasonStills = append(seasonStills, ep.StillKey)
		}
	}
	if len(seasonStills) > 0 {
		view.Stills = seasonStills
	}
	if len(activeSeason.ExternalIDs) > 0 {
		merged := maps.Clone(det.ExternalIDs)
		if merged == nil {
			merged = make(map[string]string, len(activeSeason.ExternalIDs))
		}
		for k, v := range activeSeason.ExternalIDs {
			if v != "" {
				merged[k] = v
			}
		}
		view.ExternalIDs = merged
	}
	return &view, activeSeason
}

func detailSmartTargetEpisode(det *MediaDetail) (*Episode, bool) {
	if det == nil || det.Kind != MediaSeries || len(det.Seasons) == 0 {
		return nil, false
	}
	return detailSmartTargetEpisodeInSeasons(det.Seasons)
}

func detailSmartTargetEpisodeForSeason(det *MediaDetail, activeSeason *Season) (*Episode, bool) {
	if det != nil && det.ResumeEpisode != nil && !det.ResumeEpisode.Watched {
		ep := det.ResumeEpisode
		if activeSeason == nil || activeSeason.Number == ep.SeasonNum ||
			!slices.ContainsFunc(activeSeason.Episodes, func(e Episode) bool { return !e.Watched }) {
			return ep, true
		}
	}
	if det != nil && catalogMediaID(det.ID) && det.RemotePath != "" {
		for i := range det.Seasons {
			season := &det.Seasons[i]
			if activeSeason != nil && season.Number != activeSeason.Number {
				continue
			}
			for j := range season.Episodes {
				if season.Episodes[j].RemotePath == det.RemotePath && !season.Episodes[j].Watched {
					return &season.Episodes[j], true
				}
			}
		}
	}
	if activeSeason != nil && len(activeSeason.Episodes) > 0 {
		return detailSmartTargetEpisodeInSeasons([]Season{*activeSeason})
	}
	return detailSmartTargetEpisode(det)
}

func detailSmartTargetEpisodeInSeasons(seasons []Season) (*Episode, bool) {
	if len(seasons) == 0 {
		return nil, false
	}
	// Prefer the most recently played in-progress unwatched episode first.
	var bestInProgress *Episode
	for si := range seasons {
		for ei := range seasons[si].Episodes {
			ep := &seasons[si].Episodes[ei]
			if ep.Progress > 0 && !ep.Watched {
				if bestInProgress == nil || ep.LastPlayedAt.After(bestInProgress.LastPlayedAt) {
					bestInProgress = ep
				}
			}
		}
	}
	if bestInProgress != nil {
		return bestInProgress, true
	}
	// Next prefer the first unwatched episode after the last watched episode,
	// falling back to the first unwatched episode.
	var (
		firstUnwatched     *Episode
		nextAfterWatched   *Episode
		hasLastWatched     bool
		lastWatchedSeason  int
		lastWatchedEpisode int
	)
	for si := range seasons {
		for ei := range seasons[si].Episodes {
			ep := &seasons[si].Episodes[ei]
			if ep.Watched {
				hasLastWatched = true
				lastWatchedSeason, lastWatchedEpisode = ep.SeasonNum, ep.EpisodeNum
				nextAfterWatched = nil
				continue
			}
			if firstUnwatched == nil {
				firstUnwatched = ep
			}
			if hasLastWatched && nextAfterWatched == nil &&
				(ep.SeasonNum > lastWatchedSeason || (ep.SeasonNum == lastWatchedSeason && ep.EpisodeNum > lastWatchedEpisode)) {
				nextAfterWatched = ep
			}
		}
	}
	if nextAfterWatched != nil {
		return nextAfterWatched, true
	}
	if firstUnwatched != nil {
		return firstUnwatched, true
	}
	// Fallback to the first episode.
	for si := range seasons {
		if len(seasons[si].Episodes) > 0 {
			return &seasons[si].Episodes[0], true
		}
	}
	return nil, false
}

func detailPlayCTALabel(det *MediaDetail) string {
	return detailPlayCTALabelForSeason(det, nil)
}

func detailPlayCTALabelForSeason(det *MediaDetail, activeSeason *Season) string {
	if det == nil {
		return i18n.T("welcome.detail.play")
	}
	if ep, ok := detailSmartTargetEpisodeForSeason(det, activeSeason); ok {
		if ep.Progress > 0 {
			return i18n.Tf("welcome.detail.resumeEpisode", map[string]any{
				"season":  ep.SeasonNum,
				"episode": ep.EpisodeNum,
				"time":    model.FormatVideoTime(ep.Progress.Seconds(), false),
			})
		}
		return i18n.Tf("welcome.detail.playEpisode", map[string]any{
			"season":  ep.SeasonNum,
			"episode": ep.EpisodeNum,
		})
	}
	if det.Position > 0 {
		return i18n.Tf("welcome.detail.resumeAt", map[string]any{
			"time": model.FormatVideoTime(det.Position.Seconds(), false),
		})
	}
	return i18n.T("welcome.detail.play")
}

func detailEpisodeSubtitle(det *MediaDetail) string {
	if det == nil {
		return ""
	}
	if ep, ok := detailSmartTargetEpisode(det); ok {
		code := fmt.Sprintf("S%d E%d", ep.SeasonNum, ep.EpisodeNum)
		if title := strings.TrimSpace(ep.Title); title != "" && !strings.EqualFold(title, code) {
			return code + "  ·  " + title
		}
		return code
	}
	return ""
}

func detailTotalEpisodeCount(det *MediaDetail) int {
	if det == nil {
		return 0
	}
	total := 0
	for _, ssn := range det.Seasons {
		total += len(ssn.Episodes)
	}
	return total
}

func detailEffectiveRuntime(det *MediaDetail) time.Duration {
	if det == nil {
		return 0
	}
	if det.Runtime > 0 {
		return det.Runtime
	}
	if det.Duration > 0 {
		return det.Duration
	}
	for _, ssn := range det.Seasons {
		for _, ep := range ssn.Episodes {
			if ep.Runtime > 0 {
				return ep.Runtime
			}
		}
	}
	return 0
}

func detailIsOngoingStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "returning series", "running", "in production", "continuing", "ongoing":
		return true
	default:
		return false
	}
}

func detailStatusLabel(det *MediaDetail) string {
	if det == nil {
		return ""
	}
	if det.Kind == MediaVideo {
		return platformDisplayName(det.Platform)
	}
	switch strings.ToLower(strings.TrimSpace(det.Status)) {
	case "returning series", "running", "in production", "continuing", "ongoing":
		return i18n.T("welcome.detail.statusOngoing")
	case "ended":
		return i18n.T("welcome.detail.statusEnded")
	case "canceled", "cancelled":
		return i18n.T("welcome.detail.statusCanceled")
	case "released":
		return i18n.T("welcome.detail.statusReleased")
	case "planned", "rumored", "post production", "upcoming", "in development":
		return i18n.T("welcome.detail.statusUpcoming")
	case "to be determined", "tbd":
		if det.Kind == MediaSeries {
			return i18n.T("welcome.nav.series")
		}
		return ""
	}
	if det.Status != "" {
		return strings.TrimSpace(det.Status)
	}
	if det.Kind == MediaSeries {
		return i18n.T("welcome.nav.series")
	}
	if det.Kind == MediaMovie {
		return i18n.T("welcome.nav.movies")
	}
	return ""
}

func detailYearLabel(det *MediaDetail) string {
	if det == nil || det.Year <= 0 {
		return ""
	}
	if det.Kind == MediaSeries && detailIsOngoingStatus(det.Status) {
		return fmt.Sprintf("%d-", det.Year)
	}
	return fmt.Sprintf("%d", det.Year)
}

func detailFormatRuntime(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	mins := int(d.Minutes())
	if mins <= 0 {
		return ""
	}
	isZH := strings.HasPrefix(strings.ToLower(i18n.Locale()), "zh")
	if mins < 60 {
		if isZH {
			return fmt.Sprintf("%d分钟", mins)
		}
		return fmt.Sprintf("%dm", mins)
	}
	h := mins / 60
	m := mins % 60
	if isZH {
		if m == 0 {
			return fmt.Sprintf("%d小时", h)
		}
		return fmt.Sprintf("%d小时%d分钟", h, m)
	}
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

var countryNamesZH = map[string]string{
	"US": "美国", "USA": "美国", "CN": "中国大陆", "CHN": "中国大陆",
	"HK": "中国香港", "TW": "中国台湾", "JP": "日本", "JPN": "日本",
	"KR": "韩国", "KOR": "韩国", "GB": "英国", "UK": "英国", "GBR": "英国",
	"FR": "法国", "FRA": "法国", "DE": "德国", "DEU": "德国",
	"BR": "巴西", "BRA": "巴西", "CA": "加拿大", "CAN": "加拿大",
	"AU": "澳大利亚", "AUS": "澳大利亚", "ES": "西班牙", "ESP": "西班牙",
	"IT": "意大利", "ITA": "意大利", "IN": "印度", "IND": "印度",
	"TH": "泰国", "THA": "泰国", "SE": "瑞典", "SWE": "瑞典",
	"DK": "丹麦", "DNK": "丹麦", "NO": "挪威", "NOR": "挪威",
	"MX": "墨西哥", "MEX": "墨西哥", "RU": "俄罗斯", "RUS": "俄罗斯",
	"PL": "波兰", "NL": "荷兰", "BE": "比利时", "IE": "爱尔兰",
	"NZ": "新西兰", "SG": "新加坡", "MY": "马来西亚", "ID": "印度尼西亚",
	"PH": "菲律宾", "VN": "越南", "TR": "土耳其", "AR": "阿根廷",
	"CO": "哥伦比亚", "ZA": "南非", "IL": "以色列", "CH": "瑞士",
	"AT": "奥地利", "CZ": "捷克", "HU": "匈牙利", "FI": "芬兰",
	"PT": "葡萄牙", "GR": "希腊",
}

var countryNamesEN = map[string]string{
	"US": "United States", "USA": "United States", "CN": "China", "CHN": "China",
	"HK": "Hong Kong", "TW": "Taiwan", "JP": "Japan", "JPN": "Japan",
	"KR": "South Korea", "KOR": "South Korea", "GB": "United Kingdom", "UK": "United Kingdom", "GBR": "United Kingdom",
	"FR": "France", "FRA": "France", "DE": "Germany", "DEU": "Germany",
	"BR": "Brazil", "BRA": "Brazil", "CA": "Canada", "CAN": "Canada",
	"AU": "Australia", "AUS": "Australia", "ES": "Spain", "ESP": "Spain",
	"IT": "Italy", "ITA": "Italy", "IN": "India", "IND": "India",
	"TH": "Thailand", "THA": "Thailand", "SE": "Sweden", "SWE": "Sweden",
	"DK": "Denmark", "DNK": "Denmark", "NO": "Norway", "NOR": "Norway",
	"MX": "Mexico", "MEX": "Mexico", "RU": "Russia", "RUS": "Russia",
	"PL": "Poland", "NL": "Netherlands", "BE": "Belgium", "IE": "Ireland",
	"NZ": "New Zealand", "SG": "Singapore", "MY": "Malaysia", "ID": "Indonesia",
	"PH": "Philippines", "VN": "Vietnam", "TR": "Turkey", "AR": "Argentina",
	"CO": "Colombia", "ZA": "South Africa", "IL": "Israel", "CH": "Switzerland",
	"AT": "Austria", "CZ": "Czechia", "HU": "Hungary", "FI": "Finland",
	"PT": "Portugal", "GR": "Greece",
}

func detailLocalizeCountries(countries []string) string {
	if len(countries) == 0 {
		return ""
	}
	isZH := strings.HasPrefix(strings.ToLower(i18n.Locale()), "zh")
	out := make([]string, 0, min(len(countries), 2))
	for _, raw := range countries {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		upper := strings.ToUpper(raw)
		name := raw
		if isZH {
			if mapped, ok := countryNamesZH[upper]; ok {
				name = mapped
			}
		} else {
			if mapped, ok := countryNamesEN[upper]; ok {
				name = mapped
			}
		}
		out = append(out, name)
		if len(out) >= 2 {
			break
		}
	}
	return strings.Join(out, " / ")
}

func ratingSourcePriority(source string) int {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "douban":
		return 0
	case "imdb":
		return 1
	case "rotten_tomatoes":
		return 2
	case "metacritic":
		return 3
	case "bangumi":
		return 4
	case "tmdb":
		return 5
	case "tvmaze":
		return 6
	default:
		return 10
	}
}

func ratingBadgeVisual(r MediaRating) (tag string, scoreText string, bg, fg s.Color) {
	src := strings.ToLower(strings.TrimSpace(r.Source))
	bg = s.Hex("#F5C518")
	fg = s.Hex("#0A0A0A")
	switch src {
	case "douban":
		tag = welcomeText("Douban", "豆瓣")
		bg = s.Hex("#00B51D")
		fg = s.Hex("#FFFFFF")
	case "imdb":
		tag = "IMDb"
		bg = s.Hex("#F5C518")
		fg = s.Hex("#0A0A0A")
	case "rotten_tomatoes":
		tag = "RT"
		bg = s.Hex("#FA320A")
		fg = s.Hex("#FFFFFF")
	case "metacritic":
		tag = "MC"
		switch {
		case r.Value >= 61:
			bg = s.Hex("#66CC33")
			fg = s.Hex("#0A0A0A")
		case r.Value >= 40:
			bg = s.Hex("#FFCC33")
			fg = s.Hex("#0A0A0A")
		default:
			bg = s.Hex("#FF3B30")
			fg = s.Hex("#FFFFFF")
		}
	case "bangumi":
		tag = "BGM"
		bg = s.Hex("#F09199")
		fg = s.Hex("#0A0A0A")
	case "tmdb":
		tag = "TMDB"
		bg = s.Hex("#01B4E4")
		fg = s.Hex("#0A0A0A")
	case "tvmaze":
		tag = "TVmaze"
		bg = s.Hex("#3C948B")
		fg = s.Hex("#FFFFFF")
	default:
		tag = strings.ToUpper(src)
		if tag == "" {
			tag = "TMDB"
		}
	}

	if lbl := strings.TrimSpace(r.Label); lbl != "" {
		scoreText = lbl
	} else if r.Scale >= 100 {
		if src == "rotten_tomatoes" {
			scoreText = fmt.Sprintf("%.0f%%", r.Value)
		} else {
			scoreText = fmt.Sprintf("%.0f", r.Value)
		}
	} else {
		scoreText = fmt.Sprintf("%.1f", r.Value)
	}
	return tag, scoreText, bg, fg
}

func ratingSourceFromExternalIDs(externalIDs map[string]string) string {
	if len(externalIDs) == 0 {
		return ""
	}
	switch {
	case strings.TrimSpace(externalIDs["douban"]) != "":
		return "douban"
	case strings.TrimSpace(externalIDs["tmdb"]) != "":
		return "tmdb"
	case strings.TrimSpace(externalIDs["bangumi"]) != "":
		return "bangumi"
	case strings.TrimSpace(externalIDs["imdb"]) != "":
		return "imdb"
	case strings.TrimSpace(externalIDs["tvmaze"]) != "":
		return "tvmaze"
	default:
		return ""
	}
}

// MergeSeasonRatings overlays season-specific ratings onto series-level ratings
// by source, so providers without per-season ratings (e.g. Douban, IMDb/OMDb)
// remain visible while season-capable providers (e.g. Bangumi, TMDB) override
// their matching source with the active season's score.
func MergeSeasonRatings(seriesRatings, seasonRatings []MediaRating) []MediaRating {
	if len(seasonRatings) == 0 {
		return seriesRatings
	}
	if len(seriesRatings) == 0 {
		return seasonRatings
	}
	out := make([]MediaRating, 0, len(seriesRatings)+len(seasonRatings))
	idxBySource := make(map[string]int, len(seriesRatings)+len(seasonRatings))
	for _, r := range seriesRatings {
		src := strings.ToLower(strings.TrimSpace(r.Source))
		if src == "" || r.Value <= 0 {
			continue
		}
		if _, exists := idxBySource[src]; !exists {
			idxBySource[src] = len(out)
			out = append(out, r)
		}
	}
	for _, r := range seasonRatings {
		src := strings.ToLower(strings.TrimSpace(r.Source))
		if src == "" || r.Value <= 0 {
			continue
		}
		if idx, exists := idxBySource[src]; exists {
			out[idx] = r
		} else {
			idxBySource[src] = len(out)
			out = append(out, r)
		}
	}
	return out
}

func resolveDisplayRatings(rating float64, ratings []MediaRating, externalIDs map[string]string, compact bool) []MediaRating {
	var out []MediaRating
	if len(ratings) > 0 {
		out = make([]MediaRating, 0, len(ratings))
		seen := make(map[string]bool, len(ratings))
		for _, r := range ratings {
			src := strings.ToLower(strings.TrimSpace(r.Source))
			if src == "" || r.Value <= 0 || seen[src] {
				continue
			}
			seen[src] = true
			r.Source = src
			out = append(out, r)
		}
		// Stable sort by display priority.
		for i := 1; i < len(out); i++ {
			for j := i; j > 0 && ratingSourcePriority(out[j].Source) < ratingSourcePriority(out[j-1].Source); j-- {
				out[j], out[j-1] = out[j-1], out[j]
			}
		}
		if compact && len(out) > 2 {
			out = out[:2]
		}
		return out
	}
	if rating <= 0 {
		return nil
	}
	src := ratingSourceFromExternalIDs(externalIDs)
	if src == "" {
		src = "tmdb"
	}
	return []MediaRating{{Source: src, Value: rating, Scale: 10}}
}

func renderCinemaRatingBadges(rating float64, ratings []MediaRating, externalIDs map[string]string, compact bool, colors func() studio.Colors) {
	items := resolveDisplayRatings(rating, ratings, externalIDs, compact)
	if len(items) == 0 {
		return
	}

	tagFontSize := float32(11)
	scoreFontSize := float32(14.5)
	padV, padH := float32(2), float32(6)
	groupGap := float32(12)
	if compact {
		tagFontSize = 10
		scoreFontSize = 13.5
		padV, padH = 1.5, 5
		groupGap = 9
	}

	rowStyle := []s.Attr{
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Gap(groupGap),
	}
	if compact {
		rowStyle = append(rowStyle, s.NoShrink(true))
	} else {
		rowStyle = append(rowStyle, s.Wrap(true))
	}

	ui.Row().
		Role(ui.RoleNone).
		Style(rowStyle...).
		Children(func() {
			for _, item := range items {
				providerTag, scoreText, badgeBg, badgeFg := ratingBadgeVisual(item)
				ui.Row().
					Role(ui.RoleNone).
					Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(5), s.NoShrink(true)).
					Children(func() {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(padV, padH),
								s.Radius(4),
								s.Background(badgeBg),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
							).Children(func() {
							ui.Text(providerTag).Style(
								s.FontSize(tagFontSize),
								s.FontWeight(s.Bold),
								s.LetterSpacing(-0.2),
								s.SingleLine(true),
								s.NoShrink(true),
								s.TextColor(badgeFg),
							)
						})
						ui.Text(scoreText).Style(
							s.FontSize(scoreFontSize),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if colors == nil || colors().Dark {
									return s.TextColor(s.RGBA(255, 255, 255, 0.96))
								}
								return s.TextColor(s.Hex("#111827"))
							}),
						)
					})
			}
		})
}

func renderHeroDotSeparator(colors func() studio.Colors) {
	ui.Text("•").
		Role(ui.RoleNone).
		Style(
			s.FontSize(13),
			s.FontWeight(s.Medium),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if colors == nil || colors().Dark {
					return s.TextColor(s.RGBA(255, 255, 255, 0.45))
				}
				return s.TextColor(s.RGBA(17, 24, 39, 0.36))
			}),
		)
}

func renderHeroGlassSpecBadge(text, label, tone string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	bg := s.RGBA(255, 255, 255, 0.13)
	border := s.RGBA(255, 255, 255, 0.20)
	fg := s.RGBA(255, 255, 255, 0.92)
	switch tone {
	case "positive":
		bg = s.RGBA(16, 185, 129, 0.22)
		border = s.RGBA(52, 211, 153, 0.45)
		fg = s.Hex("#A7F3D0")
	case "brand":
		bg = studio.AccentBlue.Alpha(0.24)
		border = studio.AccentBlue.Alpha(0.48)
		fg = s.Hex("#BFDBFE")
	case "warning":
		bg = s.RGBA(245, 158, 11, 0.22)
		border = s.RGBA(251, 191, 36, 0.45)
		fg = s.Hex("#FDE68A")
	case "danger":
		bg = s.RGBA(239, 68, 68, 0.22)
		border = s.RGBA(248, 113, 113, 0.45)
		fg = s.Hex("#FECACA")
	}
	box := ui.Box().
		Style(
			s.Height(22),
			s.Padding(0, 8),
			s.Radius(5),
			s.BorderWidth(1),
			s.Background(bg),
			s.BorderColor(border),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
		)
	if label != "" {
		box.Label(label)
	}
	box.Children(func() {
		ui.Text(text).Style(
			s.FontSize(11),
			s.FontWeight(s.Semibold),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.TextColor(fg),
		)
	})
}

func detailMonogram(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "?"
	}
	for _, r := range trimmed {
		return string(unicode.ToUpper(r))
	}
	return "?"
}

var detailCastTintPalette = []s.Color{
	studio.AccentBlue,
	studio.AccentViolet,
	studio.AccentPink,
	studio.AccentOrange,
	studio.AccentGreen,
	studio.AccentCyan,
}

func detailCastTint(name string) s.Color {
	var h uint32
	for _, r := range name {
		h = h*31 + uint32(r)
	}
	return detailCastTintPalette[int(h)%len(detailCastTintPalette)]
}

func (w *WelcomeWindow) detailEvalCtx(det *MediaDetail) map[string]any {
	ctx := w.slotEvalCtx()
	if det != nil {
		ctx["mediaId"] = det.ID
		ctx["mediaKind"] = string(det.Kind)
		ctx["title"] = det.Title
		ctx["year"] = det.Year
		ctx["favorite"] = det.Favorite
		ctx["isOffline"] = det.IsOffline
		ctx["sourceId"] = det.SourceID
	}
	return ctx
}

func (w *WelcomeWindow) renderDetailView(viewCtx context.Context, mediaID string, colors func() studio.Colors) {
	catalog := w.catalogDetailSession(mediaID)
	sizes := newVersionSizes(viewCtx)
	scroll := w.scrollFor("detail")
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Media Detail View").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(0, 0, PagePadBottom, 0),
			s.Gap(32),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			if w.deps.Library == nil {
				return
			}
			baseDet, ok := w.deps.Library.GetDetail(mediaID)
			if catalog != nil {
				baseDet = catalog.update(w, baseDet)
				ok = baseDet != nil
			}
			if !ok || baseDet == nil {
				emptystate.Render(emptystate.Config{
					Label:        "Detail Missing Card",
					FillHeight:   true,
					Style:        s.MinHeight(s.Percent(100)),
					Illustration: emptystate.MediaIllustration(),
					Title:        i18n.T("welcome.detail.notFound"),
					Colors:       studio.EmptyStatePalette(colors),
				})
				return
			}

			slots := w.pluginSlots()

			// 1. Season-reactive Editorial Hero Stage + Metadata + Overview + Actions
			ui.Dynamic(func() {
				det, activeSeason := effectiveDetailForSeason(baseDet, w.detailSeason.Get())
				evalCtx := w.detailEvalCtx(det)

				// Shared helper: renders the reference-style 4-tier left-aligned Hero metadata, overview & action stack.
				renderHeroContent := func(heroMode bool) {
					// 1. Clean Commanding Display Title (flush-left on 108 DIP rail; Magic Move glides seamlessly from Home Hero)
					titleAttrs := []s.Attr{
						s.Width(s.Fill),
						s.FontWeight(s.Bold),
						s.LetterSpacing(-0.9),
						s.LineHeight(1.12),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(44)
							if w.isBigScreen() {
								fs = 48
							} else if isCompactLayout() {
								fs = 28
							}
							if heroMode && colors().Dark {
								return s.Of(
									s.FontSize(fs),
									s.TextColor(s.Hex("#FFFFFF")),
									ui.TextShadow(0, 2, 20, s.RGBA(0, 0, 0, 0.55)),
								)
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
						}),
					}
					if heroMode && det.ID != "" && w.detailCoverTag.Peek() == "" {
						titleAttrs = append(titleAttrs, ui.Animate(heroTitleMatchTransition(det.ID)))
					}
					ui.Text(det.Title).
						Role(ui.RoleNone).
						Label("Detail Hero Title").
						Style(titleAttrs...)

					// 2. Primary Metadata Row: Genres • Year • [IMDb/BGM/TMDB] Rating
					countryLbl := detailLocalizeCountries(det.Countries)
					var displayGenres []string
					for _, g := range det.Genres {
						g = strings.TrimSpace(g)
						if g == "" || (countryLbl != "" && strings.EqualFold(g, countryLbl)) {
							continue
						}
						displayGenres = append(displayGenres, g)
						if len(displayGenres) >= 3 {
							break
						}
					}
					ui.Row().
						Role(ui.RoleNone).
						Label("Detail Meta Primary").
						Style(
							s.Width(s.Fill),
							s.Margin(14, 0, 0, 0),
							s.Wrap(true),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Gap(10),
						).Children(func() {
						primaryColor := func() s.Color {
							if heroMode && colors().Dark {
								return s.RGBA(255, 255, 255, 0.88)
							}
							return s.Hex("#374151")
						}
						if det.Kind == MediaVideo {
							if plat := platformDisplayName(det.Platform); plat != "" {
								if heroMode && colors().Dark {
									renderHeroGlassSpecBadge(plat, "", "brand")
								} else {
									ui.Badge(plat).Style(studio.BadgeStyle(colors, "brand"))
								}
							}
							var meta []string
							if creator := strings.TrimSpace(det.Creator); creator != "" {
								meta = append(meta, creator)
							}
							if det.Year > 0 {
								meta = append(meta, fmt.Sprintf("%d", det.Year))
							}
							dur := det.Runtime
							if dur <= 0 {
								dur = det.Duration
							}
							if dur > 0 {
								meta = append(meta, model.FormatVideoTime(dur.Seconds(), false))
							}
							if len(displayGenres) > 0 {
								meta = append(meta, strings.Join(displayGenres, " · "))
							}
							if len(meta) > 0 {
								ui.Text(strings.Join(meta, "  ·  ")).Style(
									s.FontSize(15),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(primaryColor()) }),
								)
							}
							if det.Rating > 0 || len(det.Ratings) > 0 {
								renderHeroDotSeparator(colors)
								renderCinemaRatingBadges(det.Rating, det.Ratings, det.ExternalIDs, false, colors)
							}
						} else {
							hasPrev := false
							if len(displayGenres) > 0 {
								ui.Text(strings.Join(displayGenres, " • ")).Style(
									s.FontSize(15),
									s.FontWeight(s.Medium),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(primaryColor()) }),
								)
								hasPrev = true
							}
							if yr := detailYearLabel(det); yr != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(yr).Style(
									s.FontSize(15),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(primaryColor()) }),
								)
								hasPrev = true
							}
							if det.Rating > 0 || len(det.Ratings) > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								renderCinemaRatingBadges(det.Rating, det.Ratings, det.ExternalIDs, false, colors)
							}
						}
					})

					// 3. Secondary Metadata Row: [Bordered Status Pill] • Runtime • Country
					statusLbl := detailStatusLabel(det)
					runtimeLbl := ""
					if det.Kind != MediaVideo {
						runtimeLbl = detailFormatRuntime(detailEffectiveRuntime(det))
					}

					var pluginMetaMuts []pluginui.SlotMutation
					if slots != nil {
						metaRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailMeta, nil, evalCtx)
						for _, it := range metaRes.Items {
							if it.Mutation != nil {
								pluginMetaMuts = append(pluginMetaMuts, *it.Mutation)
							}
						}
						pluginMetaMuts = append(pluginMetaMuts, metaRes.SlotAugments...)
					}

					hasSecondary := (det.Kind != MediaVideo && (statusLbl != "" || runtimeLbl != "" || countryLbl != "")) ||
						det.IsOffline || det.IsDownloading || det.ScrapeLocked || len(pluginMetaMuts) > 0

					if hasSecondary {
						ui.Row().
							Role(ui.RoleNone).
							Label("Detail Meta Secondary").
							Style(
								s.Width(s.Fill),
								s.Margin(10, 0, 0, 0),
								s.Wrap(true),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(10),
							).Children(func() {
							secColor := func() s.Color {
								if heroMode && colors().Dark {
									return s.RGBA(255, 255, 255, 0.86)
								}
								return s.Hex("#374151")
							}
							hasPrev := false
							if det.Kind != MediaVideo && statusLbl != "" {
								ui.Box().
									Role(ui.RoleNone).
									Label("Detail Status Pill").
									Style(
										s.Height(28),
										s.Padding(0, 11),
										s.Radius(6),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
										s.Dynamic(func() s.Attr {
											sc := colors()
											if heroMode && sc.Dark {
												return s.Of(
													s.Background(s.RGBA(255, 255, 255, 0.06)),
													s.BorderColor(s.RGBA(255, 255, 255, 0.44)),
												)
											}
											return s.Of(
												s.Background(s.RGBA(15, 23, 42, 0.03)),
												s.BorderColor(s.RGBA(15, 23, 42, 0.24)),
											)
										}),
									).Children(func() {
									ui.Text(statusLbl).Style(
										s.FontSize(13),
										s.FontWeight(s.Medium),
										s.SingleLine(true),
										s.Dynamic(func() s.Attr {
											sc := colors()
											if heroMode && sc.Dark {
												return s.TextColor(s.RGBA(255, 255, 255, 0.94))
											}
											return s.TextColor(sc.TextPrimary)
										}),
									)
								})
								hasPrev = true
							}
							if runtimeLbl != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(runtimeLbl).Style(
									s.FontSize(15),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(secColor()) }),
								)
								hasPrev = true
							}
							if countryLbl != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(countryLbl).Style(
									s.FontSize(15),
									s.FontWeight(s.Medium),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(secColor()) }),
								)
								hasPrev = true
							}

							// Lightweight state & plugin micro-pills (technical specs live cleanly in bottom footer)
							if det.IsOffline {
								offlineLabel := "✓ " + i18n.T("welcome.badge.offline")
								if det.EpisodeCount > 0 && det.OfflineCount > 0 && det.OfflineCount < det.EpisodeCount {
									offlineLabel = fmt.Sprintf("✓ %d/%d %s", det.OfflineCount, det.EpisodeCount, i18n.T("welcome.badge.offline"))
								}
								if heroMode && colors().Dark {
									renderHeroGlassSpecBadge(offlineLabel, "Detail Offline Badge", "positive")
								} else {
									ui.Badge(offlineLabel).
										Label("Detail Offline Badge").
										Style(studio.BadgeStyle(colors, "positive"), s.FontFeatures("tnum"))
								}
							}
							if det.IsDownloading {
								if heroMode && colors().Dark {
									renderHeroGlassSpecBadge(i18n.T("welcome.badge.downloading"), "Detail Downloading Badge", "brand")
								} else {
									ui.Badge(i18n.T("welcome.badge.downloading")).
										Label("Detail Downloading Badge").
										Style(studio.BadgeStyle(colors, "brand"))
								}
							}
							if det.ScrapeLocked {
								if heroMode && colors().Dark {
									renderHeroGlassSpecBadge(i18n.T("welcome.detail.matchLocked"), "", "brand")
								} else {
									ui.Badge(i18n.T("welcome.detail.matchLocked")).Style(studio.BadgeStyle(colors, "brand"))
								}
							}

							for _, mut := range pluginMetaMuts {
								mt := mut
								if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
									if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
										pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
											"mediaId": det.ID,
										}))
										continue
									}
								}
								txt := firstNonEmptyStr(mt.Surface.Badge, mt.Surface.Title)
								if txt == "" {
									continue
								}
								if heroMode && colors().Dark {
									renderHeroGlassSpecBadge(txt, "Detail Plugin Meta "+txt, mutationBadgeTone(mt))
								} else {
									ui.Badge(txt).
										Label("Detail Plugin Meta " + txt).
										Style(studio.BadgeStyle(colors, mutationBadgeTone(mt)))
								}
							}
						})
					}

					// 4. Synopsis / Overview (strictly left-aligned, airy line-height, expandable)
					if overview := html.UnescapeString(det.Overview); overview != "" {
						needsExpand := len([]rune(overview)) > 110 || strings.Contains(overview, "\n")
						ui.Column().Style(s.Width(s.Fill), s.Margin(18, 0, 0, 0), s.Align(s.Start), s.Gap(4)).Children(func() {
							ui.Dynamic(func() {
								expanded := w.detailOverviewExpanded.Get()
								attrs := []s.Attr{
									s.Width(s.Fill),
									s.FontSize(15),
									s.LineHeight(1.64),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										if heroMode && colors().Dark {
											return s.TextColor(s.RGBA(255, 255, 255, 0.84))
										}
										return s.TextColor(s.Hex("#4B5563"))
									}),
								}
								if !expanded && needsExpand {
									attrs = append(attrs, s.MaxLines(3), s.Ellipsis("…"))
								}
								ui.Text(overview).
									Role(ui.RoleNone).
									Label("Detail Overview Text").
									Style(attrs...)

								if needsExpand {
									toggleLabel := i18n.T("welcome.detail.more")
									if expanded {
										toggleLabel = i18n.T("welcome.detail.less")
									}
									ui.ButtonBase().
										Label(toggleLabel).
										OnClick(func() { w.detailOverviewExpanded.Set(!expanded) }).
										Style(
											s.Padding(2, 0),
											s.Cursor(s.CursorPointer),
											ui.Animate(studio.RowTransition),
											s.Dynamic(func() s.Attr {
												sc := colors()
												if heroMode && sc.Dark {
													return s.Of(
														s.TextColor(s.RGBA(255, 255, 255, 0.68)),
														s.Hover(s.TextColor(s.Hex("#FFFFFF"))),
													)
												}
												return s.Of(
													s.TextColor(sc.Brand),
													s.Hover(s.TextColor(sc.TextPrimary)),
												)
											}),
										).Children(func() {
										ui.Text(toggleLabel).Style(s.FontSize(13), s.FontWeight(s.Medium))
									})
								}
							})
						})
					}

					// 4. Primary Action Row: Uniform 48 DIP Capsule Play CTA + Circular Action Buttons (flush-left, no duplicate SxEx text above)
					moreOpen := ui.NewSignal(false)
					ui.Row().
						Role(ui.RoleNone).
						Label("Detail Hero Actions").
						Style(
							s.Width(s.Fill),
							s.Margin(24, 0, 0, 0),
							s.Wrap(true),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Gap(12),
						).Children(func() {
						// Iconic Capsule Play CTA Button (White on Dark, Crisp Ink on Light)
						if catalog.playable() {
							playLabel := detailPlayCTALabelForSeason(det, activeSeason)
							playBtn := ui.ButtonBase().
								Label(playLabel).
								OnClick(func() { w.playDetailMediaForSeason(det, activeSeason) }).
								OnFocus(func(in bool) {
									if in {
										w.rememberFocus("detail:"+mediaID, "play-cta")
									}
								}).
								Style(
									s.Radius(999),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Gap(10),
									s.NoShrink(true),
									s.Cursor(s.CursorPointer),
									ui.Animate(detailCardTransition),
									s.Dynamic(func() s.Attr {
										height := detailActionHeight()
										sizeAttr := s.Of(s.MinWidth(176), s.Padding(0, 28))
										if isCompactLayout() {
											sizeAttr = s.Of(s.MinWidth(140), s.Padding(0, 20))
										}
										sizeAttr = s.Of(sizeAttr, s.Height(height), s.MinHeight(height))
										focusAttr := bigScreenFocusAttr(colors(), w.scaleTokens())
										if colors().Dark {
											return s.Of(
												sizeAttr,
												s.Background(s.Hex("#FFFFFF")),
												s.TextColor(s.Hex("#0B0D12")),
												s.Shadow(s.BoxShadow{Y: 6, Blur: 24, Color: s.RGBA(0, 0, 0, 0.36)}),
												s.Hover(s.Background(s.Hex("#EEF1F5")), s.Shadow(s.BoxShadow{Y: 8, Blur: 28, Color: s.RGBA(0, 0, 0, 0.44)})),
												s.Pressed(s.Background(s.Hex("#E2E5EA")), s.Scale(0.98)),
												focusAttr,
											)
										}
										return s.Of(
											sizeAttr,
											s.Background(s.Hex("#111827")),
											s.TextColor(s.Hex("#FFFFFF")),
											s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(15, 23, 42, 0.16)}),
											s.Hover(s.Background(s.Hex("#1F2937"))),
											s.Pressed(s.Background(s.Hex("#030712")), s.Scale(0.98)),
											focusAttr,
										)
									}),
								).Children(func() {
								welcomeFilledPlayIcon(16, func(dark bool) s.Color {
									if dark {
										return s.Hex("#0B0D12")
									}
									return s.Hex("#FFFFFF")
								})
								ui.Text(playLabel).Style(
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										fs := float32(15)
										if w.isBigScreen() {
											fs = w.scaleTokens().BodyFontSize
										}
										return s.FontSize(fs)
									}),
								)
							})
							w.registerFocusElement("detail:"+mediaID, "play-cta", playBtn, true, func() { w.playDetailMediaForSeason(det, activeSeason) })

						}
						w.renderDetailOrigins(mediaID, colors)
						catalog.renderStatus(w, colors)
						if catalog != nil && catalog.playable() && len(det.Versions) == 0 {
							w.renderCatalogVersions(det, activeSeason, sizes, colors)
						}
						// Circular Frosted Favorite Button (Kubai star outline -> golden filled star)
						favLabel := i18n.T("welcome.detail.favorite")
						if det.Favorite {
							favLabel = i18n.T("welcome.detail.favorited")
						}
						favBtn := ui.ButtonBase().
							Label(favLabel).
							Tooltip(favLabel).
							OnClick(func() {
								_, _ = w.deps.Library.ToggleFavorite(det.ID)
								w.Refresh()
							})
						if heroMode {
							favBtn.Style(detailHeroCircleBtnStyle(det.Favorite, colors))
						} else {
							favBtn.Style(
								studio.SecondaryBtnStyle(colors),
								s.Width(48),
								s.Height(48),
								s.Padding(0),
								s.Radius(24),
								s.Align(s.Center),
								s.Justify(s.Center),
							)
						}
						favBtn.Children(func() {
							if det.Favorite {
								welcomeFilledStarIcon(19, detailFavoriteStarColor)
							} else {
								welcomeLineIcon("star", 19, 1.9, func(dark bool) s.Color {
									if dark {
										return s.Hex("#FFFFFF")
									}
									return s.Hex("#111827")
								})
							}
						})

						// Circular Frosted More Actions (⋯) Button + unified tvOS MenuBase menu
						if catalog == nil {
							moreLabel := i18n.T("welcome.detail.moreActions")
							moreBtn := ui.ButtonBase().
								Label(moreLabel).
								Tooltip(moreLabel)
							if heroMode {
								moreBtn.Style(detailHeroCircleBtnStyle(false, colors))
							} else {
								moreBtn.Style(
									studio.SecondaryBtnStyle(colors),
									s.Width(48),
									s.Height(48),
									s.Padding(0),
									s.Radius(24),
									s.Align(s.Center),
									s.Justify(s.Center),
								)
							}
							moreBtn.Children(func() {
								welcomeMoreDotsIcon(19, func(dark bool) s.Color {
									if dark {
										return s.Hex("#FFFFFF")
									}
									return s.Hex("#111827")
								})
							})

							studio.AttachMenu(moreBtn, moreOpen, "Detail More Actions Menu", 232, colors, func(m *studio.MenuBuilder) {
								showDownload := !det.IsOffline && !det.IsDownloading && w.deps.Downloads != nil && det.SourceID != "" && det.RemotePath != ""
								showOfflineSection := det.IsOffline || det.IsDownloading || showDownload
								showSourceURL := det.SourceURL != "" && w.deps.Actions.OpenExternalURL != nil

								if det.IsOffline {
									m.Item(i18n.T("welcome.detail.viewDownloads"), false, func() {
										w.SelectNav(NavDownloads)
									}, func() {
										welcomeLineIcon("check", 14.5, 2.0, detailPositiveIconColor)
										ui.Text(i18n.T("welcome.detail.viewDownloads")).Role(ui.RoleNone).Style(
											s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.TextAlign(s.Start),
										)
									})
									if det.OfflineTaskID != "" && w.deps.Downloads != nil {
										taskID := det.OfflineTaskID
										m.Item(i18n.T("welcome.detail.removeOffline"), true, func() {
											_ = w.deps.Downloads.Delete(taskID)
											w.Refresh()
										}, func() {
											welcomeLineIcon("trash", 14.5, 1.75, detailDangerIconColor)
											ui.Text(i18n.T("welcome.detail.removeOffline")).Role(ui.RoleNone).Style(
												s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.TextAlign(s.Start),
											)
										})
									}
								} else if det.IsDownloading {
									el := m.Item(i18n.T("welcome.detail.downloadingProgress"), false, func() {
										w.SelectNav(NavDownloads)
									}, func() {
										welcomeLineIcon("download", 14.5, 1.85, detailBrandIconColor)
										ui.Text(i18n.T("welcome.detail.downloadingProgress")).Role(ui.RoleNone).Style(
											s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.TextAlign(s.Start),
										)
									})
									el.Style(s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }))
								} else if showDownload {
									m.Item(i18n.T("welcome.detail.download"), false, func() {
										_ = w.deps.Downloads.Enqueue(det.SourceID, det.RemotePath, det.Title)
										w.Refresh()
									}, func() {
										welcomeLineIcon("download", 14.5, 1.75, studio.MutedIconColor)
										ui.Text(i18n.T("welcome.detail.download")).Role(ui.RoleNone).Style(
											s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.TextAlign(s.Start),
										)
									})
								}

								if showSourceURL {
									sourceURL := det.SourceURL
									m.Item(i18n.T("welcome.detail.openSourceURL"), false, func() {
										w.deps.Actions.OpenExternalURL(sourceURL)
									}, func() {
										welcomeLineIcon("external", 14.5, 1.75, studio.MutedIconColor)
										ui.Text(i18n.T("welcome.detail.openSourceURL")).Role(ui.RoleNone).Style(
											s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.TextAlign(s.Start),
										)
									})
								}

								if showOfflineSection || showSourceURL {
									m.Separator()
								}

								m.Item(i18n.T("welcome.detail.rematch"), false, func() {
									w.openRematchDialog(viewCtx, det.ID, det.Title)
								}, func() {
									welcomeLineIcon("refresh", 14.5, 1.75, studio.MutedIconColor)
									ui.Text(i18n.T("welcome.detail.rematch")).Role(ui.RoleNone).Style(
										s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.TextAlign(s.Start),
									)
								})

								lockLabel := i18n.T("welcome.detail.lockMatch")
								lockWeight := s.Medium
								if det.ScrapeLocked {
									lockLabel = i18n.T("welcome.detail.unlockMatch")
									lockWeight = s.Semibold
								}
								lockEl := m.Item(lockLabel, false, func() {
									_ = w.deps.Library.SetScrapeLocked(det.ID, !det.ScrapeLocked)
									w.Refresh()
								}, func() {
									if det.ScrapeLocked {
										welcomeLineIcon("unlock", 14.5, 1.75, detailBrandIconColor)
									} else {
										welcomeLineIcon("lock", 14.5, 1.75, studio.MutedIconColor)
									}
									ui.Text(lockLabel).Role(ui.RoleNone).Style(
										s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(lockWeight), s.SingleLine(true), s.TextAlign(s.Start),
									)
									if det.ScrapeLocked {
										welcomeLineIcon("check", 14, 2.2, detailBrandIconColor)
									}
								})
								if det.ScrapeLocked {
									lockEl.Style(s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }))
								}
							}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 8})

						}
						// Multi-version frosted pill selector when > 1 version exists
						if catalog != nil && catalog.playable() && len(det.Versions) > 0 {
							w.renderCatalogVersions(det, activeSeason, sizes, colors)
						} else if catalog == nil && len(det.Versions) > 1 {
							vals := make([]string, len(det.Versions))
							lbls := make(map[string]string, len(det.Versions))
							known := make(map[string]int64, len(det.Versions))
							for i, v := range det.Versions {
								vals[i] = v.ID
								known[v.ID] = v.Size
								lbl := v.Label
								if lbl == "" {
									lbl = v.Resolution + " " + v.VideoCodec
								}
								if v.IsLocalCopy {
									lbl += " (" + i18n.T("welcome.badge.offline") + ")"
								}
								lbls[v.ID] = strings.TrimSpace(lbl)
							}
							// A catalog refresh can replace the underlying file. Keep the
							// trigger, file information and play action on the same route.
							if _, ok := lbls[w.detailVersion.Peek()]; !ok {
								w.detailVersion.Set(vals[0])
							}
							verSel := studio.SelectNamed(w.detailVersion, vals, func(id string) string {
								if lbl, ok := lbls[id]; ok {
									return lbl
								}
								return id
							}, colors, studio.WithSelectMenuMinWidth(332), studio.WithSelectImmersive(func() bool { return heroMode }),
								studio.WithSelectMenuDetail(func() { sizes.load(w, det) }, func(id string) string {
									if known[id] > 0 {
										return formatBytes(known[id])
									}
									return firstNonEmptyStr(sizes.label(id).Get(), "—")
								})).Label(i18n.T("welcome.detail.version"))
							if heroMode {
								verSel.Style(
									s.Height(48),
									s.MinHeight(48),
									s.Padding(0, 18),
									s.Radius(24),
								)
							}
						}

						if catalog == nil {
							w.renderDetailScrapeStatus(baseDet, colors)
						}

						// Plugin-contributed action buttons (welcome.detail.actions)
						if slots != nil {
							actRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailActions, []pluginui.BuiltinItem{
								{ID: "play", AnchorID: pluginui.AnchorWelcomeDetailPlay},
								{ID: "favorite", AnchorID: pluginui.AnchorWelcomeDetailFavorite},
							}, evalCtx)
							var actMuts []pluginui.SlotMutation
							for _, it := range actRes.Items {
								if it.Mutation != nil {
									actMuts = append(actMuts, *it.Mutation)
								}
								actMuts = append(actMuts, it.Augments...)
							}
							actMuts = append(actMuts, actRes.SlotAugments...)
							for _, mut := range actMuts {
								mt := mut
								if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
									if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
										pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
											"mediaId": det.ID,
										}))
										continue
									}
								}
								lbl := firstNonEmptyStr(mt.Surface.Title, mt.ID)
								icon := firstNonEmptyStr(mt.Surface.Icon, "sparkles")
								pBtn := ui.ButtonBase().
									Label(lbl).
									Tooltip(mt.Surface.Tooltip).
									OnClick(func() {
										payload := map[string]any{
											"mediaId":   det.ID,
											"mediaKind": string(det.Kind),
											"title":     det.Title,
										}
										for k, v := range mt.Surface.Meta {
											if _, exists := payload[k]; !exists {
												payload[k] = v
											}
										}
										w.emitPluginAction(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, pluginui.SlotWelcomeDetailActions), firstNonEmptyStr(mt.Surface.Action, mt.ID), payload)
										if mt.Surface.Route != "" && mt.Surface.Action == "" {
											w.NavigatePluginRoute(mt.Surface.Route)
										}
									})
								if heroMode {
									pBtn.Style(
										s.Height(48),
										s.MinHeight(48),
										s.Padding(0, 18),
										s.Radius(999),
										s.BorderWidth(1),
										s.Gap(7),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
										s.Cursor(s.CursorPointer),
										s.Background(s.RGBA(255, 255, 255, 0.14)),
										s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
										s.TextColor(s.Hex("#FFFFFF")),
										ui.Animate(studio.RowTransition),
										s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24)), s.BorderColor(s.RGBA(255, 255, 255, 0.34))),
									).Children(func() {
										welcomeLineIcon(icon, 14, 1.8, whiteIconColor)
										ui.Text(lbl).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
									})
								} else {
									pBtn.Style(
										studio.SecondaryBtnStyle(colors),
										s.Height(36),
										s.Padding(0, 14),
										s.Radius(999),
										s.Gap(6),
										s.Align(s.Center),
										s.Justify(s.Center),
									).Children(func() {
										welcomeLineIcon(icon, 13.5, 1.75, studio.MutedIconColor)
										ui.Text(lbl).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
									})
								}
							}
						}
					})
				}

				// 1. Transparent Editorial Hero Stage floating seamlessly over the unified full-window cover backdrop
				// (all media kinds — Movie, Series, and MediaVideo — share renderFullWindowBackdrop / renderDetailCoverMorphLayer + renderBackdropScrims).
				renderBuiltinHero := func(extraOverlays []pluginui.SlotMutation) {
					hasBackdrop := det.BackdropKey != ""
					showFramedPoster := !hasBackdrop && det.PosterKey != "" && det.Kind != MediaVideo
					var heroSig *ui.Signal[*ui.Bitmap]
					if showFramedPoster {
						heroBmp, heroResolved := w.peekHeroPoster(det.PosterKey)
						heroSig = ui.NewSignal(heroBmp)
						if !heroResolved {
							disposed := false
							ui.OnCleanup(func() { disposed = true })
							w.requestHeroArtwork(viewCtx, det.PosterKey, func(bmp *ui.Bitmap) {
								w.poster.post(func() {
									if !disposed && bmp != nil {
										heroSig.Set(bmp)
									}
								})
							})
						}
					}

					ui.Box().
						Role(ui.RoleNone).
						Label("Detail Hero Stage").
						Style(
							s.Position(s.Relative),
							s.Width(s.Fill),
							s.NoShrink(true),
							s.Direction(s.Vertical),
							s.Align(s.Stretch),
							s.Justify(s.End),
							s.Background(s.Transparent),
							s.Dynamic(func() s.Attr {
								if isCompactLayout() {
									if platform.IsShortViewport(viewportSize().Height) {
										return s.MinHeight(290)
									}
									return s.MinHeight(340)
								}
								if isMobileShortLandscape() {
									return s.MinHeight(370)
								}
								return s.MinHeight(480)
							}),
						).Children(func() {
						// When only vertical poster artwork is available (no wide backdrop), display the crisp
						// framed 2:3 poster subtly on the right stage on desktop (stacked inline above title on compact).
						if showFramedPoster {
							ui.Show(func() bool { return !isCompactLayout() && heroSig.Get() != nil }, func() {
								ui.Box().
									Role(ui.RoleNone).
									Label("Detail Hero Poster").
									PassThrough(true).
									Style(
										s.Position(s.Absolute),
										s.Right(studio.ContentPadX+16),
										s.Bottom(24),
										s.ZIndex(2),
										s.Width(180),
										s.AspectRatio(2.0/3.0),
										s.Radius(12),
										s.BorderWidth(1),
										s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
										s.Overflow(s.Clip),
										s.Shadow(s.BoxShadow{Y: 16, Blur: 36, Color: s.RGBA(0, 0, 0, 0.55)}),
									).Children(func() {
									ui.Image(func() ui.ImageSource { return heroSig.Get() }).
										Fit(ui.Cover).
										Style(s.Position(s.Absolute), s.Insets(0))
								})
							})
						}

						// Strictly Left-Aligned Editorial Hero Content Column with generous top whitespace (128 DIP desktop, 76 DIP compact)
						ui.Column().
							Role(ui.RoleNone).
							Label("Detail Hero Content").
							Style(
								s.Position(s.Relative),
								s.ZIndex(3),
								s.Width(s.Fill),
								s.Align(s.Start),
								s.Dynamic(func() s.Attr {
									if isCompactLayout() {
										px := currentPagePadX()
										topPad := compactDetailHeroTopPad(viewportTitleBar())
										return s.Padding(topPad, px, 16, px)
									}
									if isMobileShortLandscape() {
										return s.Padding(84, studio.ContentPadX, 16, studio.ContentPadX)
									}
									return s.Padding(128, studio.ContentPadX, 16, studio.ContentPadX)
								}),
							).Children(func() {
							if showFramedPoster {
								ui.Show(func() bool { return isCompactLayout() && heroSig.Get() != nil }, func() {
									ui.Box().
										Role(ui.RoleNone).
										Style(
											s.Width(104),
											s.AspectRatio(2.0/3.0),
											s.Margin(0, 0, 14, 0),
											s.Radius(10),
											s.BorderWidth(1),
											s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
											s.Overflow(s.Clip),
											s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.45)}),
										).Children(func() {
										ui.Image(func() ui.ImageSource { return heroSig.Get() }).
											Fit(ui.Cover).
											Style(s.Position(s.Absolute), s.Insets(0))
									})
								})
							}
							ui.Column().
								Role(ui.RoleNone).
								Style(
									s.Width(s.Fill),
									s.MaxWidth(600),
									s.Align(s.Start),
									s.Gap(0),
								).Children(func() {
								renderHeroContent(true)
							})
						})

						// Optional plugin hero overlays anchored bottom-right
						if len(extraOverlays) > 0 {
							ui.Row().
								Style(
									s.Position(s.Absolute),
									s.Right(studio.ContentPadX),
									s.Bottom(24),
									s.ZIndex(4),
									s.Gap(8),
								).Children(func() {
								for _, mut := range extraOverlays {
									mt := mut
									if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
										if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
											pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{"mediaId": det.ID}))
											continue
										}
									}
									if txt := firstNonEmptyStr(mt.Surface.Badge, mt.Surface.Title); txt != "" {
										renderHeroGlassSpecBadge(txt, "", mutationBadgeTone(mt))
									}
								}
							})
						}
					})
				}

				heroReplaced := false
				if slots != nil {
					heroRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailHero, []pluginui.BuiltinItem{
						{ID: "hero", AnchorID: "builtin:welcome.detail.hero"},
					}, evalCtx)
					if heroRes.ReplacedBy != nil {
						rep := *heroRes.ReplacedBy
						if rep.Surface.Mode == pluginui.SurfaceModeWebView {
							surfID := firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID, "welcome.detail.hero")
							if host := w.resolveWebViewHost(rep.PluginID, surfID, rep.Surface.Entry); host != nil {
								heroReplaced = true
								ui.Box().Label("Plugin Detail Hero").Style(s.Width(s.Fill), s.Padding(60, studio.ContentPadX, 0, studio.ContentPadX)).Children(func() {
									studio.StudioCard("Plugin Detail Hero Card", colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
										w.renderWelcomeWebView(host, "Plugin Detail Hero WebView", 280, colors)
									})
								})
							} else {
								renderBuiltinHero(nil)
							}
						} else if surf, ok := w.resolveSDUISurface(rep.PluginID, firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID)); ok {
							heroReplaced = true
							ui.Box().Style(s.Width(s.Fill), s.Padding(60, studio.ContentPadX, 0, studio.ContentPadX)).Children(func() {
								w.renderSDUIWithFallback(surf, w.sduiRenderContext(colors, rep.PluginID, surf.SurfaceID, map[string]any{
									"mediaId": det.ID,
								}), func() {
									heroReplaced = false
									renderBuiltinHero(nil)
								})
							})
						} else {
							renderBuiltinHero(nil)
						}
					} else {
						var overlays []pluginui.SlotMutation
						for _, it := range heroRes.Items {
							if it.Mutation != nil {
								overlays = append(overlays, *it.Mutation)
							}
							overlays = append(overlays, it.Augments...)
						}
						overlays = append(overlays, heroRes.SlotAugments...)
						renderBuiltinHero(overlays)
					}
				} else {
					renderBuiltinHero(nil)
				}

				// Fallback left-aligned editorial band only when a plugin replaces the entire built-in hero.
				if heroReplaced {
					ui.Column().
						Role(ui.RoleNone).
						Label("Detail Info Band").
						Style(
							s.Width(s.Fill),
							s.Align(s.Start),
							s.Gap(10),
							s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
						).Children(func() {
						renderHeroContent(false)
					})
				}
			})

			det := baseDet
			evalCtx := w.detailEvalCtx(det)

			// 2. Compact Inline TMDB Setup Hint (when no movie/TV scraper is configured)
			if det.Kind == MediaMovie || det.Kind == MediaSeries {
				st := w.deps.Library.ScraperStatus()
				if !st.HasMovieSeriesScraper && len(det.ExternalIDs) == 0 {
					ui.Box().Style(
						s.Width(s.Fill),
						s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
					).Children(func() {
						w.renderTMDBSetupHint("Detail TMDB Setup Hint", 0, false, colors)
					})
				}
			}

			// 3. Horizontal 16:9 Episode Card Shelf (Seasons & Episodes, flush-left at 28 DIP desktop / 16 DIP compact)
			if len(det.Seasons) > 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Gap(18),
					s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
				).Children(func() {
					// Sleek flush-left Season tab bar backed by ui.TabsBase (horizontally scrollable on compact)
					initSeasonIdx := 0
					for idx, season := range det.Seasons {
						if season.Number == w.detailSeason.Peek() {
							initSeasonIdx = idx
							break
						}
					}
					seasonIdx := ui.NewSignal(initSeasonIdx)
					ui.Watch(w.detailSeason.Get, func(cur, _ int) {
						for idx, season := range det.Seasons {
							if season.Number == cur {
								if seasonIdx.Peek() != idx {
									seasonIdx.Set(idx)
								}
								return
							}
						}
					})
					seasonParts := ui.TabsBase(seasonIdx)
					seasonParts.List.
						Label("Detail Season Tabs").
						Scrollbars(false).
						OnChange(func() {
							idx := seasonIdx.Peek()
							if idx >= 0 && idx < len(det.Seasons) {
								sn := det.Seasons[idx].Number
								if w.detailSeason.Peek() != sn {
									w.detailSeason.Set(sn)
									w.detailOverviewExpanded.Set(false)
									w.detailEpisodeQuery.Set("")
									w.detailEpisodePage.Set(initialEpisodePageForSeason(&det.Seasons[idx], w.detailEpisodeDesc.Peek()))
								}
							}
						}).
						Style(
							s.Direction(s.Horizontal),
							s.Width(s.Fill),
							s.Gap(24),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.BorderWidth(0, 0, 1, 0),
							s.Dynamic(func() s.Attr {
								if isCompactLayout() {
									return s.Of(s.Overflow(s.ScrollX), s.BorderColor(colors().Hairline))
								}
								return s.BorderColor(colors().Hairline)
							}),
						).Children(func() {
						for _, season := range det.Seasons {
							sn := season.Number
							title := season.Title
							if title == "" {
								title = i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": sn})
							}
							epCount := len(season.Episodes)
							seasonParts.Tab().
								Label(title).
								Style(
									s.Direction(s.Vertical),
									s.Align(s.Start),
									s.Justify(s.Start),
									s.Padding(4, 0, 0, 0),
									s.Gap(7),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										sc := colors()
										if w.detailSeason.Get() == sn {
											return s.TextColor(sc.TextPrimary)
										}
										return s.Of(
											s.TextColor(sc.TextSecondary),
											s.Hover(s.TextColor(sc.TextPrimary)),
											s.Focused(s.TextColor(sc.TextPrimary)),
										)
									}),
								).Children(func() {
								ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(6)).Children(func() {
									ui.Text(title).Role(ui.RoleNone).Style(
										s.FontSize(14.5),
										s.SingleLine(true),
										s.Dynamic(func() s.Attr {
											if w.detailSeason.Get() == sn {
												return s.FontWeight(s.Semibold)
											}
											return s.FontWeight(s.Medium)
										}),
									)
									if epCount > 0 {
										ui.Text(fmt.Sprintf("%d", epCount)).Role(ui.RoleNone).Style(
											s.FontSize(11.5),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
										)
									}
								})
								ui.Box().
									Role(ui.RoleNone).
									Style(
										s.Width(s.Fill),
										s.Height(2.5),
										s.Radius(1.5),
										ui.Animate(studio.RowTransition),
										s.Dynamic(func() s.Attr {
											if w.detailSeason.Get() == sn {
												return s.Background(colors().TextPrimary)
											}
											return s.Background(s.Transparent)
										}),
									)
							})
						}
					})

					// Selected season episodes: horizontal 16:9 shelf for short seasons (<= 24 eps),
					// high-density paged Episode Navigator for large seasons (> 24 eps).
					ui.Dynamic(func() {
						curNum := w.detailSeason.Get()
						var activeSeason *Season
						for i := range det.Seasons {
							if det.Seasons[i].Number == curNum {
								activeSeason = &det.Seasons[i]
								break
							}
						}
						if activeSeason == nil && len(det.Seasons) > 0 {
							activeSeason = &det.Seasons[0]
						}
						if activeSeason == nil {
							return
						}
						if len(activeSeason.Episodes) > largeEpisodeThreshold {
							w.renderLargeSeasonEpisodes(viewCtx, det, activeSeason, colors)
							return
						}
						shelfKey := fmt.Sprintf("detail:episodes:%s:s%d", det.ID, activeSeason.Number)
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:      shelfKey,
							label:    "Detail Episodes Row",
							gap:      16,
							stepPx:   480,
							arrowTop: 48,
						}, colors, func() {
							for i, ep := range activeSeason.Episodes {
								art := w.shelfArtwork(viewCtx, shelfKey, i, func() float32 { return shelfCardWidth(252, 208, 28) + 16 },
									ep.StillKey, activeSeason.BackdropKey, det.BackdropKey, activeSeason.PosterKey, det.PosterKey)
								w.renderEpisodeCard(det, ep, art, colors)
							}
						})
					})
				})
			}

			// 4. Cast & Crew Horizontal Portrait Strip ("相关演员", circular 88×88 headshots + "饰 Character")
			ui.Dynamic(func() {
				det, activeSeason := effectiveDetailForSeason(baseDet, w.detailSeason.Get())
				castKey := "detail:cast:" + det.ID
				if activeSeason != nil {
					castKey = fmt.Sprintf("detail:cast:%s:s%d", det.ID, activeSeason.Number)
				}
				if len(det.CastMembers) > 0 || len(det.Directors) > 0 || len(det.Cast) > 0 {
					type creditItem struct {
						name       string
						subtitle   string
						profileKey string
					}
					seenCredit := make(map[string]bool)
					credits := make([]creditItem, 0, len(det.CastMembers)+len(det.Directors)+len(det.Cast))
					for _, cm := range det.CastMembers {
						name := strings.TrimSpace(cm.Name)
						if name == "" || seenCredit[name] {
							continue
						}
						seenCredit[name] = true
						sub := ""
						if ch := strings.TrimSpace(cm.Character); ch != "" {
							sub = i18n.Tf("welcome.detail.asCharacter", map[string]any{"character": ch})
						} else if strings.EqualFold(cm.Role, "director") {
							sub = i18n.T("welcome.detail.roleDirector")
						} else if r := strings.TrimSpace(cm.Role); r != "" && !strings.EqualFold(r, "cast") {
							sub = r
						} else {
							sub = i18n.T("welcome.detail.roleCast")
						}
						credits = append(credits, creditItem{name: name, subtitle: sub, profileKey: cm.ProfileKey})
					}
					for _, d := range det.Directors {
						if name := strings.TrimSpace(d); name != "" && !seenCredit[name] {
							seenCredit[name] = true
							credits = append(credits, creditItem{name: name, subtitle: i18n.T("welcome.detail.roleDirector")})
						}
					}
					for _, actor := range det.Cast {
						if name := strings.TrimSpace(actor); name != "" && !seenCredit[name] {
							seenCredit[name] = true
							credits = append(credits, creditItem{name: name, subtitle: i18n.T("welcome.detail.roleCast")})
						}
					}
					if len(credits) > 0 {
						ui.Column().Style(
							s.Width(s.Fill),
							s.Gap(16),
							s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
						).Children(func() {
							w.sectionHeader(i18n.T("welcome.detail.castAndCrew"), len(credits), "", nil, colors)
							w.renderHorizontalShelf(horizontalShelfOpts{
								key:      castKey,
								label:    "Detail Cast Row",
								gap:      20,
								stepPx:   480,
								arrowTop: 28,
							}, colors, func() {
								for _, cr := range credits {
									item := cr
									tint := detailCastTint(item.name)
									monogram := detailMonogram(item.name)

									var profileSig *ui.Signal[*ui.Bitmap]
									if item.profileKey != "" {
										pBmp, pResolved := w.peekPoster("art:" + item.profileKey)
										profileSig = ui.NewSignal(pBmp)
										if !pResolved && w.deps.ArtworkLoader != nil {
											disposed := false
											ui.OnCleanup(func() { disposed = true })
											w.requestArtwork(viewCtx, item.profileKey, func(bmp *ui.Bitmap) {
												w.poster.post(func() {
													if !disposed && bmp != nil {
														profileSig.Set(bmp)
													}
												})
											})
										}
									}

									ui.Column().
										Role(ui.RoleNone).
										Label("Cast Member "+item.name).
										Style(
											s.Width(96),
											s.NoShrink(true),
											s.Align(s.Center),
											s.Gap(10),
										).Children(func() {
										// 88×88 Circular Actor Portrait (real TMDB headshot or soft tinted monogram fallback)
										ui.Box().
											Role(ui.RoleNone).
											Style(
												s.Position(s.Relative),
												s.Width(88),
												s.Height(88),
												s.Radius(44),
												s.BorderWidth(1),
												s.Overflow(s.Clip),
												s.Align(s.Center),
												s.Justify(s.Center),
												s.Dynamic(func() s.Attr {
													sc := colors()
													if profileSig != nil && profileSig.Get() != nil {
														return s.Of(
															s.Background(sc.TileSurface),
															s.BorderColor(sc.CardBorder),
														)
													}
													if sc.Dark {
														return s.Of(
															ui.GradientFill(ui.LinearGradient{
																Angle: 145,
																Stops: []ui.GradientStop{
																	{Color: tint.Alpha(0.28), At: 0.0},
																	{Color: tint.Alpha(0.10), At: 1.0},
																},
															}),
															s.BorderColor(tint.Alpha(0.36)),
														)
													}
													return s.Of(
														ui.GradientFill(ui.LinearGradient{
															Angle: 145,
															Stops: []ui.GradientStop{
																{Color: tint.Alpha(0.16), At: 0.0},
																{Color: tint.Alpha(0.06), At: 1.0},
															},
														}),
														s.BorderColor(tint.Alpha(0.24)),
													)
												}),
											).Children(func() {
											if profileSig != nil {
												ui.Show(func() bool { return profileSig.Get() != nil }, func() {
													ui.Image(func() ui.ImageSource { return profileSig.Get() }).
														Fit(ui.Cover).
														Style(s.Position(s.Absolute), s.Insets(0))
												}, func() {
													ui.Text(monogram).Style(
														s.FontSize(26),
														s.FontWeight(s.Semibold),
														s.Dynamic(func() s.Attr { return s.TextColor(tint) }),
													)
												})
											} else {
												ui.Text(monogram).Style(
													s.FontSize(26),
													s.FontWeight(s.Semibold),
													s.Dynamic(func() s.Attr { return s.TextColor(tint) }),
												)
											}
										})

										ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(3)).Children(func() {
											ui.Text(item.name).Style(
												s.Width(s.Fill),
												s.FontSize(13),
												s.FontWeight(s.Semibold),
												s.LineHeight(1.30),
												s.MaxLines(2),
												s.Ellipsis("…"),
												s.TextAlign(s.Center),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
											)
											if item.subtitle != "" {
												ui.Text(item.subtitle).Style(
													s.Width(s.Fill),
													s.FontSize(12),
													s.LineHeight(1.30),
													s.MaxLines(2),
													s.Ellipsis("…"),
													s.TextAlign(s.Center),
													s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
												)
											}
										})
									})
								}
							})
						})
					}
				}
			})

			// 5. Plugin Detail Sections & Stills Gallery (flush-left at 28 DIP)
			var sections []DetailSection
			if w.deps.DetailSections != nil {
				sections = append(sections, w.deps.DetailSections(det)...)
			}
			if slots != nil {
				secRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailSections, nil, evalCtx)
				for _, it := range secRes.Items {
					if it.Mutation == nil {
						continue
					}
					m := *it.Mutation
					mode := string(m.Surface.Mode)
					if mode == "" {
						mode = string(pluginui.SurfaceModeSDUI)
					}
					sections = append(sections, DetailSection{
						ID:        m.ID,
						Title:     firstNonEmptyStr(m.Surface.Title, m.ID),
						PluginID:  m.PluginID,
						SurfaceID: firstNonEmptyStr(m.Surface.SurfaceID, m.ID),
						Mode:      mode,
						Entry:     m.Surface.Entry,
					})
				}
			}
			if len(sections) > 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Gap(12),
					s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
				).Children(func() {
					for _, section := range sections {
						w.renderPluginDetail(viewCtx, section, colors)
					}
				})
			}

			ui.Dynamic(func() {
				det, activeSeason := effectiveDetailForSeason(baseDet, w.detailSeason.Get())
				stillsKey := "detail:stills:" + det.ID
				if activeSeason != nil {
					stillsKey = fmt.Sprintf("detail:stills:%s:s%d", det.ID, activeSeason.Number)
				}
				if len(det.Stills) > 0 {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Gap(12),
						s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
					).Children(func() {
						w.sectionHeader(i18n.T("welcome.detail.stills"), len(det.Stills), "", nil, colors)
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:      stillsKey,
							label:    "Detail Stills Row",
							gap:      14,
							stepPx:   480,
							arrowTop: 48,
						}, colors, func() {
							for idx, key := range det.Stills {
								stSig := w.shelfArtwork(viewCtx, stillsKey, idx, func() float32 {
									if isCompactLayout() {
										return 204 + 14
									}
									return 228 + 14
								}, key)
								ui.Box().
									Label(fmt.Sprintf("Still %d", idx+1)).
									Style(
										s.Position(s.Relative),
										s.AspectRatio(16.0/9.0),
										s.Radius(10),
										s.BorderWidth(1),
										s.Overflow(s.Clip),
										s.NoShrink(true),
										s.Align(s.Center),
										s.Justify(s.Center),
										ui.Animate(detailCardTransition),
										s.Dynamic(func() s.Attr {
											sc := colors()
											wStill := float32(228)
											if isCompactLayout() {
												wStill = 204
											}
											return s.Of(
												s.Width(wStill),
												s.Background(sc.TileSurface),
												s.BorderColor(sc.CardBorder),
												s.Hover(s.BorderColor(sc.WellHoverBorder), s.Y(-2)),
											)
										}),
									).Children(func() {
									ui.Show(func() bool { return stSig.Get() != nil }, func() {
										ui.Image(func() ui.ImageSource { return stSig.Get() }).
											Fit(ui.Cover).
											Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
									}, func() {
										welcomeLineIcon("film", 22, 1.5, studio.SubtleIconColor)
									})
								})
							}
						})
					})
				}
			})

			// 6. Subtle File Path / Technical Info Footer (flush-left at 28 DIP)
			w.renderDetailFileFooter(baseDet, sizes, colors)
		})
	})
}

func (w *WelcomeWindow) renderDetailFileFooter(baseDet *MediaDetail, sizes *versionSizes, colors func() studio.Colors) {
	ui.Dynamic(func() {
		det, activeSeason := effectiveDetailForSeason(baseDet, w.detailSeason.Get())
		selVerID := w.detailVersion.Get()
		var selVer *MediaVersion
		for i := range det.Versions {
			if det.Versions[i].ID == selVerID {
				selVer = &det.Versions[i]
				break
			}
		}
		online := catalogMediaID(det.ID)
		if online {
			choices, series := catalogVersionChoices(det, activeSeason)
			if series {
				selVerID = w.episodeRoute.Get()
			}
			selVer = &choices[0]
			for i := 1; i < len(choices); i++ {
				if catalogChoiceKey(choices[i], series) == selVerID {
					selVer = &choices[i]
					break
				}
			}
		} else if selVer == nil && len(det.Versions) > 0 {
			selVer = &det.Versions[0]
		}

		// Resolve primary video file details (Version -> Active Season Target Episode -> MediaDetail fallback)
		var (
			fullPath   string
			fileName   string
			srcKind    SourceKind
			srcName    string
			srcID      string
			fileSize   int64
			runtime    time.Duration
			specTokens []string
		)
		if selVer != nil {
			fullPath = strings.TrimSpace(selVer.Path)
			if fullPath != "" {
				fileName = path.Base(strings.ReplaceAll(fullPath, "\\", "/"))
			} else {
				fileName = strings.TrimSpace(selVer.Label)
			}
			srcID = selVer.SourceID
			srcKind = selVer.SourceKind
			srcName = selVer.SourceName
			fileSize = selVer.Size
			runtime = selVer.Duration
			for _, tok := range []string{selVer.Resolution, selVer.VideoCodec, selVer.HDRFormat, selVer.AudioCodec} {
				if t := strings.TrimSpace(tok); t != "" {
					specTokens = append(specTokens, t)
				}
			}
		}
		if fullPath == "" {
			if ep, ok := detailSmartTargetEpisodeForSeason(det, activeSeason); ok && strings.TrimSpace(ep.RemotePath) != "" {
				fullPath = strings.TrimSpace(ep.RemotePath)
				fileName = path.Base(strings.ReplaceAll(fullPath, "\\", "/"))
				srcID = ep.SourceID
				srcKind = ep.SourceKind
				srcName = ep.SourceName
				fileSize = ep.FileSize
				if runtime <= 0 {
					runtime = ep.Runtime
				}
				if len(specTokens) == 0 && strings.TrimSpace(ep.CodecSummary) != "" {
					specTokens = append(specTokens, strings.TrimSpace(ep.CodecSummary))
				}
			}
		}
		if fullPath == "" && strings.TrimSpace(det.RemotePath) != "" {
			fullPath = strings.TrimSpace(det.RemotePath)
			fileName = path.Base(strings.ReplaceAll(fullPath, "\\", "/"))
		}
		if srcID == "" {
			srcID = det.SourceID
		}
		if srcKind == "" {
			srcKind = det.SourceKind
		}
		if srcName == "" {
			srcName = det.SourceName
		}
		if (srcKind == "" || srcName == "") && srcID != "" {
			if src, ok := w.findSource(srcID); ok {
				if srcKind == "" {
					srcKind = src.Kind
				}
				if srcName == "" {
					srcName = src.Name
				}
			}
		}
		if fileSize <= 0 && len(det.Versions) < 2 {
			fileSize = det.FileSize
		}
		if runtime <= 0 {
			runtime = detailEffectiveRuntime(det)
		}
		if len(specTokens) == 0 {
			if det.Resolution != "" {
				specTokens = append(specTokens, det.Resolution)
			}
			if det.CodecSummary != "" {
				specTokens = append(specTokens, det.CodecSummary)
			} else {
				for _, tok := range []string{det.HDRFormat, det.AudioFormat} {
					if t := strings.TrimSpace(tok); t != "" {
						specTokens = append(specTokens, t)
					}
				}
			}
		}

		if online && selVer != nil {
			// Opaque catalog paths are not user-facing filenames.
			if selVer.PlayURL == "" {
				return
			}
			fullPath, fileName = "", selVer.Label
		}

		// Line 2: Source location ("SMB: 我的 SMB - /Torrent/真实的人类.../")
		locationLine := ""
		if fullPath != "" || srcName != "" {
			cleanFull := strings.ReplaceAll(fullPath, "\\", "/")
			dirPart := ""
			if cleanFull != "" {
				d := path.Dir(cleanFull)
				if d != "" && d != "." && d != "/" {
					if !strings.HasPrefix(d, "/") {
						d = "/" + d
					}
					if !strings.HasSuffix(d, "/") {
						d += "/"
					}
					dirPart = d
				}
			}
			var srcPrefix string
			if srcKind != "" {
				badge := sourceKindBadgeLabel(srcKind)
				if srcName != "" {
					srcPrefix = badge + ": " + srcName
				} else {
					srcPrefix = badge
				}
			} else if srcName != "" {
				srcPrefix = srcName
			}
			switch {
			case srcPrefix != "" && dirPart != "":
				locationLine = srcPrefix + " - " + dirPart
			case srcPrefix != "":
				locationLine = srcPrefix
			case dirPart != "":
				locationLine = dirPart
			}
		}

		// Line 3: Duration + Codec/Specs + File Size ("47分钟  2160p HEVC  1.41 GB")
		var line3Parts []string
		if rt := detailFormatRuntime(runtime); rt != "" {
			line3Parts = append(line3Parts, rt)
		}
		if len(specTokens) > 0 {
			line3Parts = append(line3Parts, strings.Join(specTokens, " · "))
		}
		if fileSize > 0 {
			line3Parts = append(line3Parts, formatBytes(fileSize))
		} else if selVer != nil && (online || len(det.Versions) > 1) {
			if text := sizes.label(selVer.ID).Get(); text != "" && text != "…" && text != "—" {
				line3Parts = append(line3Parts, text)
			}
		}
		specLine := strings.Join(line3Parts, "  ·  ")

		if fileName == "" && locationLine == "" && specLine == "" {
			return
		}

		ui.Column().
			Role(ui.RoleNone).
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Gap(16),
				s.Dynamic(func() s.Attr {
					px := currentPagePadX()
					return s.Padding(12, px, 0, px)
				}),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(s.Fill),
					s.Height(1),
					s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
				)
			ui.Column().
				Role(ui.RoleNone).
				Label("Detail File Footer").
				Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6)).
				Children(func() {
					if fileName != "" {
						ui.Text(fileName).
							Role(ui.RoleNone).
							Label("Detail File Name").
							Style(
								s.Width(s.Fill),
								s.FontSize(13),
								s.FontWeight(s.Regular),
								s.FontFeatures("tnum"),
								s.LineHeight(1.42),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
					}
					if locationLine != "" {
						ui.Text(locationLine).
							Role(ui.RoleNone).
							Label("Detail File Location").
							Style(
								s.Width(s.Fill),
								s.FontSize(13),
								s.FontWeight(s.Regular),
								s.LineHeight(1.42),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
					}
					if specLine != "" {
						ui.Text(specLine).
							Role(ui.RoleNone).
							Label("Detail File Specs").
							Style(
								s.Width(s.Fill),
								s.FontSize(13),
								s.FontWeight(s.Regular),
								s.FontFeatures("tnum"),
								s.LineHeight(1.42),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
					}
				})
		})
	})
}

func (w *WelcomeWindow) renderEpisodeCard(det *MediaDetail, ep Episode, stillSig *ui.Signal[*ui.Bitmap], colors func() studio.Colors) {
	w.renderEpisodeCardSized(det, ep, stillSig, false, colors)
}

func (w *WelcomeWindow) renderEpisodeCardSized(det *MediaDetail, ep Episode, stillSig *ui.Signal[*ui.Bitmap], fillWidth bool, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	epCode := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
	epTitle, _ := episodeDisplayTitle(ep)
	epHeadline := episodeCardHeadline(ep)
	progressPct := episodeProgressPct(ep)

	cardWidthAttr := s.Of(
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			return s.Width(shelfCardWidth(252, 208, 28))
		}),
	)
	if fillWidth {
		cardWidthAttr = s.Width(s.Fill)
	}

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			cardWidthAttr,
		).Children(func() {
		ui.ButtonBase().
			Label(epCode+" "+epTitle).
			OnClick(func() {
				w.playEpisode(&ep)
			}).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.Gap(8),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			// 16:9 Still Thumbnail Box
			ui.Box().
				Role(ui.RoleNone).
				Label("Episode Thumb "+epCode).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(11),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(detailCardTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if hovered.Get() {
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Y(-2),
								s.Shadow(s.BoxShadow{Y: 8, Blur: 20, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return stillSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return stillSig.Get() }).
						Fit(ui.Cover).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					ui.Text(epCode).Role(ui.RoleNone).Style(s.FontSize(22), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
				})

				// Subtle bottom gradient scrim (only rendered when still artwork is loaded)
				ui.Show(func() bool { return stillSig.Get() != nil }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(46),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.62), At: 1.0},
								},
							}),
						)
				})

				// Center hover play indicator
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Box().
						PassThrough(true).
						Style(
							s.Width(38),
							s.Height(38),
							s.Radius(19),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(10, 12, 16, 0.72)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.30)),
							ui.Animate(detailCardTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Of(s.Opacity(1), s.Scale(1.0))
								}
								return s.Of(s.Opacity(0), s.Scale(0.88))
							}),
						).Children(func() {
						welcomeFilledPlayIcon(13, whiteIconColor)
					})
				})

				// Top-left offline / downloading pill
				if ep.IsOffline {
					renderOfflineMicroBadge(
						"Episode Offline Badge "+epCode,
						i18n.T("welcome.badge.offline"),
						s.Position(s.Absolute),
						s.Top(7),
						s.Left(7),
						s.ZIndex(2),
					)
				} else if ep.IsDownloading {
					renderDownloadingMicroBadge(
						"Episode Downloading Badge "+epCode,
						i18n.T("welcome.badge.downloading"),
						s.Position(s.Absolute),
						s.Top(7),
						s.Left(7),
						s.ZIndex(2),
					)
				}

				// Top-right watched check badge (hidden while hover actions are visible)
				if ep.Watched {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(7),
							s.Right(7),
							s.ZIndex(2),
							s.Width(20),
							s.Height(20),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(studio.LightColors.Positive.Alpha(0.92)),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Opacity(0)
								}
								return s.Opacity(1)
							}),
						).Children(func() {
						welcomeLineIcon("check", 11, 2.2, whiteIconColor)
					})
				}

				// Bottom-right runtime pill
				if ep.Runtime > 0 {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(7),
							s.Bottom(8),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
						).Children(func() {
						ui.Text(model.FormatVideoTime(ep.Runtime.Seconds(), false)).Style(
							s.FontSize(10),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
					})
				}

				// Bottom 3.5px progress bar when partially watched
				if progressPct > 0 {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.ZIndex(3),
							s.Height(3.5),
							s.Background(s.RGBA(255, 255, 255, 0.22)),
						).Children(func() {
						ui.Box().Style(
							s.Width(s.Percent(progressPct)),
							s.Height(3.5),
							s.Background(studio.AccentBlue),
						)
					})
				}
			})

			// Fixed-height Title + 2-Line Overview slot below thumbnail (flush-left, zero CLS across episodes)
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(4)).Children(func() {
				ui.Text(epHeadline).
					Role(ui.RoleNone).
					Label("Episode Title "+epCode).
					Style(
						s.Width(s.Fill),
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				ui.Box().
					Role(ui.RoleNone).
					Style(s.Width(s.Fill), s.Height(34), s.Overflow(s.Clip), s.Align(s.Start), s.Justify(s.Start)).
					Children(func() {
						if ov := strings.TrimSpace(ep.Overview); ov != "" {
							ui.Text(ov).Style(
								s.Width(s.Fill),
								s.FontSize(12),
								s.LineHeight(1.42),
								s.MaxLines(2),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						}
					})
			})
		})

		// Hover action buttons neatly tucked at top-right of thumbnail
		ui.Show(func() bool { return hovered.Get() }, func() {
			ui.Row().
				Style(
					s.Position(s.Absolute),
					s.Top(7),
					s.Right(7),
					s.ZIndex(3),
					s.Gap(4),
					s.Align(s.Center),
				).Children(func() {
				watchLabel := i18n.T("welcome.detail.markWatched")
				if ep.Watched {
					watchLabel = i18n.T("welcome.detail.markUnwatched")
				}
				ui.ButtonBase().
					Label(watchLabel+" "+epCode).
					Tooltip(watchLabel).
					OnClick(func() {
						if w.deps.Library != nil {
							_ = w.deps.Library.MarkWatched(det.ID, ep.ID, !ep.Watched)
							w.Refresh()
						}
					}).
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(6),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(0, 0, 0, 0.72)),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(0, 0, 0, 0.88))),
					).Children(func() {
					welcomeLineIcon("check", 12, 2.0, func(bool) s.Color {
						if ep.Watched {
							return studio.LightColors.Positive
						}
						return s.Hex("#FFFFFF")
					})
				})

				if w.deps.Downloads != nil && ep.SourceID != "" && ep.RemotePath != "" && !ep.IsOffline && !ep.IsDownloading {
					ui.ButtonBase().
						Label(i18n.T("welcome.detail.download")+" "+epCode).
						Tooltip(i18n.T("welcome.detail.download")).
						OnClick(func() {
							_ = w.deps.Downloads.Enqueue(ep.SourceID, ep.RemotePath, det.Title+" "+epCode)
							w.Refresh()
						}).
						Style(
							s.Width(24),
							s.Height(24),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(0, 0, 0, 0.72)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(0, 0, 0, 0.88))),
						).Children(func() {
						welcomeLineIcon("download", 12, 1.9, whiteIconColor)
					})
				}
			})
		})
	})
}

func (w *WelcomeWindow) playDetailMedia(det *MediaDetail) {
	w.playDetailMediaForSeason(det, nil)
}

func (w *WelcomeWindow) playDetailMediaForSeason(det *MediaDetail, activeSeason *Season) {
	if det == nil {
		return
	}
	if ep, ok := detailSmartTargetEpisodeForSeason(det, activeSeason); ok && (ep.PlayURL != "" || len(ep.Versions) > 0) {
		w.playEpisode(ep)
		return
	}
	selVer := w.detailVersion.Peek()
	for _, v := range det.Versions {
		if v.ID == selVer && v.PlayURL != "" {
			w.playURL(v.PlayURL)
			return
		}
	}
	if det.PlayURL != "" {
		w.playURL(det.PlayURL)
		return
	}
	if activeSeason != nil && len(activeSeason.Episodes) > 0 {
		w.playURL(activeSeason.Episodes[0].PlayURL)
		return
	}
	if len(det.Seasons) > 0 && len(det.Seasons[0].Episodes) > 0 {
		w.playURL(det.Seasons[0].Episodes[0].PlayURL)
	}
}

func (w *WelcomeWindow) closeRematchDialog() {
	w.rematchSeq.Add(1)
	w.rematchOpen.Set(false)
	w.rematchLoading.Set(false)
	w.rematchApplying.Set("")
}

func (w *WelcomeWindow) openRematchDialog(viewCtx context.Context, mediaID, initialTitle string) {
	w.rematchMediaID.Set(mediaID)
	w.rematchQuery.Set(initialTitle)
	w.rematchLock.Set(true)
	w.rematchCandidates.Set(nil)
	w.rematchError.Set("")
	w.rematchNoScrapers.Set(false)
	w.rematchApplying.Set("")
	w.rematchSearched.Set(false)
	w.rematchOpen.Set(true)
	w.searchRematch(viewCtx)
}

func (w *WelcomeWindow) searchRematch(viewCtx context.Context) {
	if w.deps.Library == nil {
		return
	}
	mediaID := w.rematchMediaID.Peek()
	if mediaID == "" {
		return
	}
	query := strings.TrimSpace(w.rematchQuery.Peek())
	seq := w.rematchSeq.Add(1)
	w.rematchLoading.Set(true)
	w.rematchError.Set("")
	w.rematchNoScrapers.Set(false)
	w.rematchSearched.Set(false)

	go func() {
		ctx := viewCtx
		if ctx == nil {
			ctx = context.Background()
		}
		candidates, err := w.deps.Library.SearchRematch(ctx, mediaID, query)
		w.poster.post(func() {
			if w.rematchSeq.Load() != seq || !w.rematchOpen.Peek() {
				return
			}
			w.rematchLoading.Set(false)
			w.rematchSearched.Set(true)
			if err != nil {
				w.rematchCandidates.Set(nil)
				if errors.Is(err, ErrNoScrapers) {
					w.rematchNoScrapers.Set(true)
					return
				}
				w.rematchError.Set(err.Error())
				return
			}
			w.rematchNoScrapers.Set(false)
			w.rematchError.Set("")
			w.rematchCandidates.Set(candidates)
		})
	}()
}

func (w *WelcomeWindow) applyRematchCandidate(viewCtx context.Context, cand RematchCandidate) {
	if w.deps.Library == nil || w.rematchApplying.Peek() != "" {
		return
	}
	mediaID := w.rematchMediaID.Peek()
	if mediaID == "" {
		return
	}
	lock := w.rematchLock.Peek()
	candKey := cand.ProviderID + ":" + cand.ExternalID
	seq := w.rematchSeq.Add(1)
	w.rematchApplying.Set(candKey)
	w.rematchError.Set("")

	go func() {
		ctx := viewCtx
		if ctx == nil {
			ctx = context.Background()
		}
		err := w.deps.Library.ApplyRematch(ctx, mediaID, cand.ProviderID, cand.ExternalID, lock)
		w.poster.post(func() {
			if w.rematchSeq.Load() != seq {
				return
			}
			w.rematchApplying.Set("")
			if err != nil {
				if errors.Is(err, ErrNoScrapers) {
					w.rematchNoScrapers.Set(true)
					return
				}
				w.rematchError.Set(err.Error())
				return
			}
			w.closeRematchDialog()
			w.Refresh()
		})
	}()
}

func (w *WelcomeWindow) renderRematchDialog(viewCtx context.Context, colors func() studio.Colors) {
	studio.ModalDialog(w.rematchOpen, colors, studio.DialogOptions{
		Label:      "Rematch Dialog",
		Title:      i18n.T("welcome.rematch.title"),
		ShowClose:  true,
		CloseLabel: i18n.T("welcome.rematch.close"),
		OnClose:    func() { w.closeRematchDialog() },
		Width:      580,
		MaxHeight:  640,
		ScrollBody: true,
		BodyLabel:  "Rematch Results",
		BodyGap:    12,
		HeaderExtra: func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(10),
			).Children(func() {
				studio.PillSearchField(w.rematchQuery, colors, studio.PillSearchFieldOptions{
					Label:       i18n.T("welcome.detail.rematchPlaceholder"),
					Placeholder: i18n.T("welcome.detail.rematchPlaceholder"),
					ClearLabel:  i18n.T("welcome.clearSearch"),
					OnSubmit:    func() { w.searchRematch(viewCtx) },
					ExtraStyle:  s.Of(s.Grow(1), s.MinWidth(0)),
				})
				studio.Button(i18n.T("welcome.rematch.searchBtn"), studio.ButtonPrimary, colors, func() {
					w.searchRematch(viewCtx)
				})
			})
		},
		Body: func() {
			ui.Dynamic(func() {
				if w.rematchLoading.Get() {
					studio.SoftCard("Rematch Loading Card", colors, s.Of(s.Padding(32, 20), s.Align(s.Center), s.Gap(8)), func() {
						welcomeLineIcon("search", 20, 1.65, studio.SubtleIconColor)
						ui.Text(i18n.T("welcome.rematch.searching")).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
					return
				}

				if w.rematchNoScrapers.Get() {
					emptystate.Render(emptystate.Config{
						Label:        "Rematch No Scrapers Card",
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("welcome.rematch.noScrapersTitle"),
						Description:  i18n.T("welcome.rematch.noScrapersDesc"),
						Colors:       studio.EmptyStatePalette(colors),
						Actions: []emptystate.Action{
							{Label: i18n.T("welcome.rematch.openLibrarySettings"), Primary: true, OnClick: func() {
								w.closeRematchDialog()
								w.OpenSettings("library")
							}},
						},
						Compact: true,
					})
					return
				}

				studio.DialogErrorBanner(w.rematchError.Get, colors, "Rematch Error Banner")

				candidates := w.rematchCandidates.Get()
				if len(candidates) == 0 {
					if w.rematchSearched.Get() && w.rematchError.Get() == "" {
						emptystate.Render(emptystate.Config{
							Label:        "Rematch Empty Card",
							Illustration: emptystate.SearchIllustration(),
							Title:        i18n.T("welcome.rematch.noResultsTitle"),
							Description:  i18n.T("welcome.rematch.noResultsHint"),
							Colors:       studio.EmptyStatePalette(colors),
							Compact:      true,
						})
					}
					return
				}

				studio.SoftCard("Rematch Candidates Card", colors, s.Attr{}, func() {
					for i, cand := range candidates {
						if i > 0 {
							w.cardDivider(colors)
						}
						w.renderRematchCandidateRow(viewCtx, cand, colors)
					}
				})
			})
		},
		FooterLeading: func() {
			studio.Checkbox(w.rematchLock, i18n.T("welcome.rematch.lockAfterApply"), colors).
				Label(i18n.T("welcome.rematch.lockAfterApply"))
		},
		Footer: func() {
			studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, colors, func() {
				w.closeRematchDialog()
			})
		},
	})
}

func (w *WelcomeWindow) renderRematchCandidateRow(viewCtx context.Context, cand RematchCandidate, colors func() studio.Colors) {
	candKey := cand.ProviderID + ":" + cand.ExternalID
	providerLabel := cand.ProviderName
	if providerLabel == "" {
		providerLabel = cand.ProviderID
	}

	posterBmp, posterResolved := w.peekPoster("art:" + cand.PosterURL)
	posterSig := ui.NewSignal(posterBmp)
	if !posterResolved && cand.PosterURL != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, cand.PosterURL, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					posterSig.Set(bmp)
				}
			})
		})
	}

	ui.Row().
		Label("Rematch Candidate "+cand.Title).
		Style(
			s.Width(s.Fill),
			s.Align(s.Start),
			s.Justify(s.Start),
			s.Gap(12),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Padding(10, 14), s.Wrap(true), s.Hover(s.Background(colors().HoverBg)))
				}
				return s.Of(s.Padding(12, studio.CardPadX), s.Hover(s.Background(colors().HoverBg)))
			}),
		).Children(func() {
		// 46x68 2:3 Poster Thumbnail (borderless rounded)
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(46),
				s.Height(68),
				s.Radius(8),
				s.BorderWidth(0),
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().TileSurface)
				}),
			).Children(func() {
			ui.Show(func() bool { return posterSig.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return posterSig.Get() }).
					Fit(ui.Cover).
					Style(s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				welcomeLineIcon("film", 18, 1.5, studio.SubtleIconColor)
			})
		})

		// Candidate Metadata Column
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Text(cand.Title).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Semibold),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				if cand.Year > 0 {
					ui.Text(fmt.Sprintf("%d", cand.Year)).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
				if providerLabel != "" {
					ui.Badge(providerLabel).Style(
						studio.BadgeStyle(colors, "brand"),
						s.Height(18),
						s.Padding(0, 6),
						s.FontSize(10),
						s.NoShrink(true),
					)
				}
			})
			if cand.OriginalTitle != "" && cand.OriginalTitle != cand.Title {
				ui.Text(cand.OriginalTitle).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
			if cand.Overview != "" {
				ui.Text(cand.Overview).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.LineHeight(1.4),
					s.MaxLines(2),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
				)
			}
		})

		// Right-aligned Apply Button
		ui.ButtonBase().
			Label(i18n.T("welcome.detail.rematchApply")+" "+cand.Title).
			OnClick(func() { w.applyRematchCandidate(viewCtx, cand) }).
			Style(
				studio.SecondaryBtnStyle(colors),
				s.Height(28),
				s.MinHeight(28),
				s.Padding(0, 12),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).Children(func() {
			ui.Text(func() string {
				if w.rematchApplying.Get() == candKey {
					return i18n.T("welcome.rematch.applying")
				}
				return i18n.T("welcome.detail.rematchApply")
			}).Style(s.FontSize(12), s.FontWeight(s.Medium))
		})
	})
}
