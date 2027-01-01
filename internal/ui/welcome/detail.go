package welcome

import (
	"context"
	"errors"
	"fmt"
	"html"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/series"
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
	if isBigScreenActive() {
		return currentLayoutTokens().Chrome.CTAHeight
	}
	if isCompactLayout() {
		return 44
	}
	return 48
}

func detailActionSelectFontSize() float32 {
	if tk := currentLayoutTokens(); tk.BigScreen {
		return tk.Type.Control
	}
	if isCompactLayout() {
		return 13.5
	}
	return 14.5
}

func detailActionSelectOpts(heroMode bool, extra ...studio.SelectOpt) []studio.SelectOpt {
	opts := make([]studio.SelectOpt, 0, len(extra)+2)
	opts = append(opts,
		studio.WithSelectImmersive(func() bool { return heroMode }),
		studio.WithSelectFontSize(detailActionSelectFontSize),
	)
	return append(opts, extra...)
}

func detailActionSelectStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.NoShrink(true),
		ui.Animate(detailCardTransition),
		s.Dynamic(func() s.Attr {
			sc := studio.DarkColors
			if colors != nil {
				sc = colors()
			}
			tk := currentLayoutTokens()
			height := detailActionHeight()
			pad := s.Padding(0, 16, 0, 20)
			gap := s.Gap(8)
			maxW := float32(220)
			if isCompactLayout() {
				pad = s.Padding(0, 14, 0, 18)
				gap = s.Gap(7)
				maxW = 180
			} else if tk.BigScreen {
				pad = s.Padding(0, 20, 0, 24)
				gap = s.Gap(10)
				maxW = 280
			}
			return s.Of(
				s.Height(height),
				s.MinHeight(height),
				s.Radius(height/2),
				s.MinWidth(0),
				s.MaxWidth(maxW),
				pad,
				gap,
				bigScreenFocusPillAttr(sc, tk),
			)
		}),
	)
}

func (w *WelcomeWindow) styleDetailActionSelect(el *studio.SelectElement, colors func() studio.Colors) *studio.SelectElement {
	if el == nil {
		return nil
	}
	el.Style(detailActionSelectStyle(colors))
	w.applyHeroActionGlass(el.Element().FocusRing(false), colors, heroActionSecondary)
	return el
}

type heroActionTone uint8

const (
	heroActionSecondary heroActionTone = iota
	heroActionPrimary
	heroActionFavorite
)

func (w *WelcomeWindow) applyHeroActionGlass(el ui.Element, colors func() studio.Colors, tone heroActionTone) {
	el.MaterialFunc(func() ui.Material {
		if w.isReducedGlass() {
			return nil
		}
		dark := colors().Dark
		tint := s.Transparent
		switch tone {
		case heroActionPrimary:
			tint = s.Hex("#000000")
			if dark {
				tint = s.Hex("#FFFFFF")
			}
		case heroActionFavorite:
			tint = s.Hex("#F59E0B").Alpha(0.18)
		case heroActionSecondary:
			if !dark {
				tint = s.Hex("#FFFFFF").Alpha(0.70)
			}
		}
		// On this MyGo version the native cutout clears the interactive rim.
		return glass.Glass{Style: glass.Clear, Tint: tint, Interactive: true}
	}).Style(s.Dynamic(func() s.Attr {
		if w.isReducedGlass() {
			return s.Attr{}
		}
		shadow := s.RGBA(15, 23, 42, 0.13)
		if colors().Dark {
			shadow = s.RGBA(0, 0, 0, 0.24)
		}
		// Keep the fallback border's layout width while glass paints its own rim.
		return s.Of(
			s.BorderColor(s.Transparent),
			s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: shadow}),
			s.Hover(s.BorderColor(s.Transparent), s.Scale(1)),
			s.Pressed(s.Scale(1)),
		)
	}))
}

func detailHeroPrimaryBtnStyle(colors func() studio.Colors, minW, compactMinW, bigMinW float32, pad, compactPad, bigPad s.Attr) s.Attr {
	return s.Of(
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.MaxWidth(s.Fill),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(detailCardTransition),
		s.Dynamic(func() s.Attr {
			sc := studio.DarkColors
			if colors != nil {
				sc = colors()
			}
			tk := currentLayoutTokens()
			height := detailActionHeight()
			sizeAttr := s.Of(s.MinWidth(minW), pad)
			if isCompactLayout() {
				sizeAttr = s.Of(s.MinWidth(compactMinW), compactPad)
			} else if tk.BigScreen {
				sizeAttr = s.Of(s.MinWidth(bigMinW), bigPad)
			}
			sizeAttr = s.Of(sizeAttr, s.Height(height), s.MinHeight(height))
			focusAttr := studio.BigScreenFocusPrimaryCTAAttr(sc, tk)
			if sc.Dark {
				return s.Of(
					sizeAttr,
					s.Background(s.Hex("#FFFFFF")),
					s.TextColor(s.Hex("#0B0D12")),
					s.Shadow(s.BoxShadow{Y: 6, Blur: 24, Color: s.RGBA(0, 0, 0, 0.36)}),
					s.Hover(s.Background(s.Hex("#EEF1F5")), s.Shadow(s.BoxShadow{Y: 8, Blur: 28, Color: s.RGBA(0, 0, 0, 0.44)})),
					s.Pressed(s.Background(s.Hex("#E2E5EA")), s.Scale(0.98)),
					s.Disabled(s.Opacity(0.42)),
					focusAttr,
				)
			}
			return s.Of(
				sizeAttr,
				s.Background(s.Hex("#000000")),
				s.TextColor(s.Hex("#FFFFFF")),
				s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(15, 23, 42, 0.16)}),
				s.Hover(s.Background(s.Hex("#1F2937"))),
				s.Pressed(s.Background(s.Hex("#030712")), s.Scale(0.98)),
				s.Disabled(s.Opacity(0.42)),
				focusAttr,
			)
		}),
	)
}

func (w *WelcomeWindow) heroPlayButton(label func() string, colors func() studio.Colors) ui.Element {
	btn := ui.ButtonBase().FocusRing(false).Label(label).
		Style(s.Gap(10), detailHeroPrimaryBtnStyle(colors, 176, 140, 240,
			s.Padding(0, 28), s.Padding(0, 20), s.Padding(0, 36))).Children(func() {
		welcomeFilledPlayIcon(16, func(dark bool) s.Color {
			if dark {
				return s.Hex("#0B0D12")
			}
			return s.Hex("#FFFFFF")
		})
		ui.Text(label).Style(
			s.MinWidth(0),
			s.Ellipsis("…"),
			s.FontWeight(s.Semibold),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if tk := currentLayoutTokens(); tk.BigScreen {
					return s.FontSize(tk.Type.Control)
				}
				return s.FontSize(15)
			}),
		)
	})
	w.applyHeroActionGlass(btn, colors, heroActionPrimary)
	return btn
}

func detailHeroSecondaryPillStyle(heroMode bool, colors func() studio.Colors, heightFn func() float32, pad, compactPad, bigPad s.Attr) s.Attr {
	return s.Of(
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.MaxWidth(s.Fill),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(detailCardTransition),
		s.Dynamic(func() s.Attr {
			sc := studio.DarkColors
			if colors != nil {
				sc = colors()
			}
			tk := currentLayoutTokens()
			height := detailActionHeight()
			if heightFn != nil {
				height = heightFn()
			}
			padAttr := pad
			if isCompactLayout() {
				padAttr = compactPad
			} else if tk.BigScreen {
				padAttr = bigPad
			}
			sizeAttr := s.Of(s.Height(height), s.MinHeight(height), padAttr)
			focusAttr := bigScreenFocusPillAttr(sc, tk)
			if heroMode {
				if sc.Dark {
					return s.Of(
						sizeAttr,
						s.BorderWidth(1),
						s.Background(s.RGBA(255, 255, 255, 0.14)),
						s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
						s.TextColor(s.Hex("#FFFFFF")),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.28)}),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24)), s.BorderColor(s.RGBA(255, 255, 255, 0.36))),
						s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.28)), s.Scale(0.98)),
						s.Disabled(s.Opacity(0.42)),
						focusAttr,
					)
				}
				return s.Of(
					sizeAttr,
					s.BorderWidth(1),
					s.Background(s.RGBA(255, 255, 255, 0.84)),
					s.BorderColor(s.RGBA(15, 23, 42, 0.14)),
					s.TextColor(s.Hex("#111827")),
					s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(15, 23, 42, 0.08)}),
					s.Hover(s.Background(s.Hex("#FFFFFF")), s.BorderColor(s.RGBA(15, 23, 42, 0.26))),
					s.Pressed(s.Scale(0.98)),
					s.Disabled(s.Opacity(0.42)),
					focusAttr,
				)
			}
			bg, hover, active := studio.PillSurfaceColors(sc)
			return s.Of(
				sizeAttr,
				s.BorderWidth(0),
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Pressed(s.Background(active), s.Scale(0.98)),
				s.Disabled(s.Opacity(0.42)),
				focusAttr,
			)
		}),
	)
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
			sc := studio.DarkColors
			if colors != nil {
				sc = colors()
			}
			tk := currentLayoutTokens()
			sz := detailActionHeight()
			dim := s.Of(s.Width(sz), s.MinWidth(sz), s.Height(sz), s.MinHeight(sz), s.Radius(sz/2))
			dark := sc.Dark
			focusAttr := bigScreenFocusPillAttr(sc, tk)
			if activeGold {
				amber := s.Hex("#F59E0B")
				if dark {
					return s.Of(
						dim,
						s.Background(amber.Alpha(0.24)),
						s.BorderColor(s.Hex("#FBBF24").Alpha(0.62)),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: amber.Alpha(0.22)}),
						s.Hover(s.Background(amber.Alpha(0.34)), s.BorderColor(s.Hex("#FCD34D").Alpha(0.78)), s.Scale(1.04)),
						focusAttr,
					)
				}
				return s.Of(
					dim,
					s.Background(amber.Alpha(0.14)),
					s.BorderColor(amber.Alpha(0.45)),
					s.Hover(s.Background(amber.Alpha(0.22)), s.BorderColor(amber.Alpha(0.62)), s.Scale(1.04)),
					focusAttr,
				)
			}
			if dark {
				return s.Of(
					dim,
					s.Background(s.RGBA(255, 255, 255, 0.14)),
					s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.28)}),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24)), s.BorderColor(s.RGBA(255, 255, 255, 0.36)), s.Scale(1.04)),
					focusAttr,
				)
			}
			return s.Of(
				dim,
				s.Background(s.RGBA(255, 255, 255, 0.84)),
				s.BorderColor(s.RGBA(15, 23, 42, 0.14)),
				s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(15, 23, 42, 0.08)}),
				s.Hover(s.Background(s.Hex("#FFFFFF")), s.BorderColor(s.RGBA(15, 23, 42, 0.26)), s.Scale(1.04)),
				focusAttr,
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
		if base, n, _, explicit := series.ParseTitle(seasonTitle); explicit && n == seasonNum && normalizeCompareTitle(base) == normSeries {
			return seasonTitle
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
	view.Title = detailSeasonHeading(det.Title, activeSeason)
	if orig := strings.TrimSpace(activeSeason.OriginalTitle); orig != "" && !isGenericSeasonDisplayLabel(orig, activeSeason.Number) {
		view.OriginalTitle = orig
	}
	if yr := seasonEarliestYear(activeSeason); yr > 0 {
		view.Year = yr
	}
	if ov := strings.TrimSpace(activeSeason.Overview); ov != "" {
		view.Overview = ov
	} else if activeSeason.CatalogUnloaded && !seasonHasIndexedVersion(activeSeason) {
		view.Overview = ""
	}
	if len(activeSeason.Genres) > 0 {
		view.Genres = activeSeason.Genres
	}
	if st := strings.TrimSpace(activeSeason.Status); st != "" {
		view.Status = st
	}
	if activeSeason.CombinedParts {
		if n, _ := activeSeason.episodeCounts(); n > 0 {
			view.Status = i18n.Tf("welcome.card.totalEpisodes", map[string]any{"count": n})
		}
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
	} else if activeSeason.Number > 1 || catalogMediaID(det.ID) {
		if activeSeason.PosterKey != "" && activeSeason.PosterKey != det.PosterKey {
			view.BackdropKey = ""
		} else if view.BackdropKey == "" && view.PosterKey == "" {
			view.BackdropKey = firstSeasonStill(activeSeason.Episodes)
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
	} else if len(det.Stills) > 0 && len(det.Seasons) > 1 {
		// Keep standalone series stills, but exclude episode images the
		// library aggregated from other seasons.
		episodeKeys := make(map[string]bool)
		for _, season := range det.Seasons {
			for _, ep := range season.Episodes {
				if ep.StillKey != "" {
					episodeKeys[ep.StillKey] = true
				}
			}
		}
		if len(episodeKeys) > 0 {
			view.Stills = slices.DeleteFunc(slices.Clone(det.Stills), func(key string) bool { return episodeKeys[key] })
		}
	}
	baseIDs := effectiveExternalIDs(det)
	view.ExternalIDs = baseIDs
	if len(activeSeason.ExternalIDs) > 0 {
		merged := maps.Clone(baseIDs)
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
	if activeSeason != nil && len(activeSeason.Episodes) == 0 && (activeSeason.CatalogUnloaded || activeSeason.UnavailableReason != "") {
		return nil, false
	}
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
			if !ep.unavailable && ep.Progress > 0 && !ep.Watched {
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
			if ep.unavailable {
				continue
			}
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
				(ep.SeasonNum > lastWatchedSeason || (ep.SeasonNum == lastWatchedSeason && (ep.Special || ep.EpisodeNum > lastWatchedEpisode))) {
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
	// Fallback to the first playable episode.
	for si := range seasons {
		for i := range seasons[si].Episodes {
			if ep := &seasons[si].Episodes[i]; !ep.unavailable {
				return ep, true
			}
		}
	}
	return nil, false
}

func detailPlayCTALabel(det *MediaDetail) string {
	return detailPlayCTALabelForSeason(det, nil)
}

func detailPlayCTALabelForSeason(det *MediaDetail, activeSeason *Season) string {
	ep, _ := detailSmartTargetEpisodeForSeason(det, activeSeason)
	return detailPlayCTALabelForEpisode(det, ep)
}

func detailPlayCTALabelForEpisode(det *MediaDetail, ep *Episode) string {
	if det == nil {
		return i18n.T("welcome.detail.play")
	}
	return heroPlayLabel(det.Position, ep)
}

func heroPlayLabel(position time.Duration, ep *Episode) string {
	if ep != nil {
		if ep.SeasonNum <= 0 {
			if ep.EpisodeNum > 0 {
				label := i18n.Tf("player.specialEpisode", map[string]any{"episode": ep.EpisodeNum})
				if ep.Progress > 0 {
					return label + " " + model.FormatVideoTime(ep.Progress.Seconds(), false)
				}
				return label
			}
			if title := strings.TrimSpace(ep.Title); title != "" {
				if ep.Progress > 0 {
					return title + " " + model.FormatVideoTime(ep.Progress.Seconds(), false)
				}
				return title
			}
		} else if ep.EpisodeNum <= 0 {
			seasonLabel := i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": ep.SeasonNum})
			if title := strings.TrimSpace(ep.Title); title != "" {
				label := seasonLabel + " · " + title
				if ep.Progress > 0 {
					return label + " " + model.FormatVideoTime(ep.Progress.Seconds(), false)
				}
				return label
			}
		}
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
	if position > 0 {
		return i18n.Tf("welcome.detail.resumeAt", map[string]any{
			"time": model.FormatVideoTime(position.Seconds(), false),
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
		return localizeCatalogEpisodeStatus(strings.TrimSpace(det.Status))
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
	if mins < 60 {
		return i18n.Tf("welcome.detail.runtimeMinutes", map[string]any{"minutes": mins})
	}
	h, m := mins/60, mins%60
	if m == 0 {
		return i18n.Tf("welcome.detail.runtimeHours", map[string]any{"hours": h})
	}
	return i18n.Tf("welcome.detail.runtimeFull", map[string]any{"hours": h, "minutes": m})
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
		tag = i18n.T("welcome.detail.douban")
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
			if src == "" || src == "tvmaze" || r.Value <= 0 || seen[src] {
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
		if strings.TrimSpace(externalIDs["tvmaze"]) != "" {
			return nil
		}
		src = "tmdb"
	}
	return []MediaRating{{Source: src, Value: rating, Scale: 10}}
}

func effectiveExternalIDs(det *MediaDetail) map[string]string {
	if det == nil {
		return nil
	}
	if len(det.ExternalIDs) > 0 {
		return det.ExternalIDs
	}
	return det.MediaCard.ExternalIDs
}

func numericExternalID(raw string) string {
	id := strings.TrimSpace(raw)
	if id == "" {
		return ""
	}
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil || n == 0 {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

func imdbExternalID(raw string) string {
	id := strings.TrimSpace(raw)
	if len(id) <= 2 || !strings.EqualFold(id[:2], "tt") {
		return ""
	}
	digits := id[2:]
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return ""
		}
	}
	return "tt" + digits
}

func ratingPlatformName(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "douban":
		return i18n.T("welcome.detail.douban")
	case "imdb":
		return "IMDb"
	case "tmdb":
		return "TMDB"
	case "bangumi":
		return "Bangumi"
	default:
		return ""
	}
}

func ratingPlatformURL(source string, kind MediaKind, externalIDs map[string]string) string {
	if len(externalIDs) == 0 {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "douban":
		if id := numericExternalID(externalIDs["douban"]); id != "" {
			return "https://movie.douban.com/subject/" + id + "/"
		}
	case "imdb":
		id := imdbExternalID(externalIDs["imdb"])
		if id == "" {
			id = imdbExternalID(externalIDs["omdb"])
		}
		if id != "" {
			return "https://www.imdb.com/title/" + id + "/"
		}
	case "tmdb":
		id := numericExternalID(externalIDs["tmdb"])
		if id == "" {
			return ""
		}
		switch kind {
		case MediaMovie:
			return "https://www.themoviedb.org/movie/" + id
		case MediaSeries:
			return "https://www.themoviedb.org/tv/" + id
		}
	case "bangumi":
		if id := numericExternalID(externalIDs["bangumi"]); id != "" {
			return "https://bgm.tv/subject/" + id
		}
	}
	return ""
}

func renderRatingBadgeContent(item MediaRating, tagFontSize, scoreFontSize, padV, padH float32, colors func() studio.Colors) {
	providerTag, scoreText, badgeBg, badgeFg := ratingBadgeVisual(item)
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
			s.FontWeight(s.Bold),
			s.LetterSpacing(-0.2),
			s.SingleLine(true),
			s.NoShrink(true),
			s.TextColor(badgeFg),
			s.Dynamic(func() s.Attr {
				fs := tagFontSize
				if tk := currentLayoutTokens(); tk.BigScreen {
					fs = tk.Type.Badge
				}
				return s.FontSize(fs)
			}),
		)
	})
	ui.Text(scoreText).Style(
		s.FontWeight(s.Semibold),
		s.FontFeatures("tnum"),
		s.SingleLine(true),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			fs := scoreFontSize
			if tk := currentLayoutTokens(); tk.BigScreen {
				fs = tk.Type.Meta
			}
			if colors == nil || colors().Dark {
				return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.96)))
			}
			return s.Of(s.FontSize(fs), s.TextColor(s.Hex("#111827")))
		}),
	)
}

// renderCinemaRatingBadgeItems emits each individual "[Provider] Score" badge
// directly as an atomic non-shrinking inline Row so parent wrapping metadata
// rows can wrap cleanly between badges without ever splitting a badge from its score.
func renderCinemaRatingBadgeItems(rating float64, ratings []MediaRating, externalIDs map[string]string, compact bool, colors func() studio.Colors) {
	renderCinemaRatingBadgeItemsWithAction(rating, ratings, externalIDs, "", compact, colors, nil)
}

func renderCinemaRatingBadgeItemsWithAction(rating float64, ratings []MediaRating, externalIDs map[string]string, kind MediaKind, compact bool, colors func() studio.Colors, onOpenURL func(string)) {
	items := resolveDisplayRatings(rating, ratings, externalIDs, compact)
	if len(items) == 0 {
		return
	}

	tagFontSize := float32(11)
	scoreFontSize := float32(14.5)
	padV, padH := float32(2), float32(6)
	if compact {
		tagFontSize = 10
		scoreFontSize = 13.5
		padV, padH = 1.5, 5
	}

	for _, item := range items {
		targetURL := ""
		if onOpenURL != nil {
			targetURL = ratingPlatformURL(item.Source, kind, externalIDs)
		}
		if targetURL != "" {
			platformName := ratingPlatformName(item.Source)
			actionLabel := i18n.Tf("welcome.detail.openPlatformPage", map[string]any{"platform": platformName})
			ui.ButtonBase().
				FocusRing(false).
				Label(actionLabel).
				Tooltip(actionLabel).
				OnClick(func() { onOpenURL(targetURL) }).
				Style(
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Gap(5),
					s.NoShrink(true),
					s.Padding(2, 5),
					s.Radius(6),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Pressed(s.Scale(0.96)),
					s.Dynamic(func() s.Attr {
						sc := studio.DarkColors
						if colors != nil {
							sc = colors()
						}
						focusAttr := bigScreenFocusPillAttr(sc, currentLayoutTokens())
						if sc.Dark {
							return s.Of(
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
								focusAttr,
							)
						}
						return s.Of(
							s.Hover(s.Background(s.RGBA(15, 23, 42, 0.08))),
							focusAttr,
						)
					}),
				).Children(func() {
				renderRatingBadgeContent(item, tagFontSize, scoreFontSize, padV, padH, colors)
			})
			continue
		}
		ui.Row().
			Role(ui.RoleNone).
			Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(5), s.NoShrink(true)).
			Children(func() {
				renderRatingBadgeContent(item, tagFontSize, scoreFontSize, padV, padH, colors)
			})
	}
}

func renderCinemaRatingBadges(rating float64, ratings []MediaRating, externalIDs map[string]string, compact bool, colors func() studio.Colors) {
	items := resolveDisplayRatings(rating, ratings, externalIDs, compact)
	if len(items) == 0 {
		return
	}

	groupGap := float32(12)
	if compact {
		groupGap = 9
	}

	rowStyle := []s.Attr{
		s.Align(s.Center),
		s.Justify(s.Start),
		s.GapX(groupGap),
		s.GapY(6),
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
			renderCinemaRatingBadgeItems(rating, ratings, externalIDs, compact, colors)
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
			s.Radius(5),
			s.BorderWidth(1),
			s.Background(bg),
			s.BorderColor(border),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if isBigScreenActive() {
					return s.Of(s.Height(30), s.Padding(0, 12), s.Radius(7))
				}
				return s.Of(s.Height(22), s.Padding(0, 8))
			}),
		)
	if label != "" {
		box.Label(label)
	}
	box.Children(func() {
		ui.Text(text).Style(
			s.FontWeight(s.Bold),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.TextColor(fg),
			s.Dynamic(func() s.Attr {
				if tk := currentLayoutTokens(); tk.BigScreen {
					return s.FontSize(tk.Type.Badge)
				}
				return s.Of(s.FontSize(11), s.FontWeight(s.Semibold))
			}),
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

func (w *WelcomeWindow) detailScrapeStateForSeason(det *MediaDetail, active *Season) DetailScrapeState {
	if det == nil {
		return 0
	}
	season := 0
	if active != nil {
		season = active.Number
	}
	if lib, ok := w.deps.Library.(interface {
		DetailScrapeState(*MediaDetail, int) DetailScrapeState
	}); ok {
		return lib.DetailScrapeState(det, season)
	}
	return det.ScrapeState
}

type detailRevision struct{ data, plugins, catalog uint64 }

type detailPresentation struct {
	detail                *MediaDetail
	plugins, catalog      uint64
	locale                string
	hasSources, needsTMDB bool
}

// The playback controls and episode navigator use the same routes and
// episode progress. Editorial enrichment can arrive independently.
func sameDetailPlayback(a, b detailPresentation) bool {
	x, y := a.detail, b.detail
	if a.catalog != b.catalog || a.plugins != b.plugins || a.locale != b.locale || a.hasSources != b.hasSources || len(x.Seasons) != len(y.Seasons) {
		return false
	}
	withoutEditorial := func(det *MediaDetail) MediaDetail {
		out := *det
		out.Overview, out.MediaCard.Overview, out.Tagline = "", "", ""
		out.Genres, out.Countries, out.Directors, out.Cast, out.Stills = nil, nil, nil, nil, nil
		out.CastMembers, out.Seasons = nil, nil
		return out
	}
	if !reflect.DeepEqual(withoutEditorial(x), withoutEditorial(y)) {
		return false
	}
	for i := range x.Seasons {
		left, right := x.Seasons[i], y.Seasons[i]
		left.Overview, right.Overview = "", ""
		left.Cast, right.Cast, left.Directors, right.Directors = nil, nil, nil, nil
		left.CastMembers, right.CastMembers = nil, nil
		if !reflect.DeepEqual(left, right) {
			return false
		}
	}
	return true
}

type detailHeading struct {
	id, title, logo, locale string
	ambient                 bool
}

type detailEditorial struct {
	detail                            *MediaDetail
	catalogStatus                     catalogDetailStatus
	scraping, loading, initialLoading bool
	hasSources                        bool
	plugins                           uint64
	locale                            string
}

func sameDetailEditorial(a, b detailEditorial) bool {
	x, y := a.detail, b.detail
	a.detail, b.detail = nil, nil
	return a == b &&
		x.ID == y.ID && x.Kind == y.Kind && x.Title == y.Title && x.Year == y.Year &&
		x.Creator == y.Creator && x.Platform == y.Platform && x.SourceID == y.SourceID &&
		x.Rating == y.Rating && slices.Equal(x.Ratings, y.Ratings) && maps.Equal(effectiveExternalIDs(x), effectiveExternalIDs(y)) &&
		slices.Equal(x.Genres, y.Genres) && slices.Equal(x.Countries, y.Countries) &&
		x.Status == y.Status && x.Overview == y.Overview && x.Runtime == y.Runtime && x.Duration == y.Duration &&
		detailEffectiveRuntime(x) == detailEffectiveRuntime(y) &&
		x.Favorite == y.Favorite && x.IsOffline == y.IsOffline && x.IsDownloading == y.IsDownloading &&
		x.ScrapeLocked == y.ScrapeLocked && x.OfflineCount == y.OfflineCount && x.EpisodeCount == y.EpisodeCount
}

type detailCredits struct {
	key, locale     string
	members         []CastMember
	directors, cast []string
	loading         bool
}

type detailStills struct {
	key, locale string
	keys        []string
}

func detailShelfKey(section, id string, season *Season) string {
	if season == nil {
		return "detail:" + section + ":" + id
	}
	return fmt.Sprintf("detail:%s:%s:s%d", section, id, season.Number)
}

func (w *WelcomeWindow) detailRevision(catalog *catalogDetailSession) detailRevision {
	rev := detailRevision{data: w.dataRev.Get(), plugins: w.pluginRev.Get()}
	if catalog != nil {
		rev.catalog = catalog.rev.Get()
	}
	return rev
}

func (w *WelcomeWindow) renderDetailView(viewCtx context.Context, mediaID string, colors func() studio.Colors) {
	catalog := w.catalogDetailSession(mediaID)
	locale := i18n.Locale()
	sizes := newVersionSizes(viewCtx)
	similarTitles := make(recommendationTitles)
	var reviews detailReviews
	ui.OnCleanup(reviews.stop)
	versionMenuOpen := ui.NewSignal(false)
	moreOpen := ui.NewSignal(false)
	// Recreating the hero also recreates its select, even if the new
	// trigger inherits an open signal. Keep the mounted controls until
	// dismissal, then render once with the latest background revisions.
	var shown detailRevision
	renderRevision := ui.NewMemo(func() detailRevision {
		if !versionMenuOpen.Get() && !moreOpen.Get() {
			shown = w.detailRevision(catalog)
		}
		return shown
	})
	// A global refresh can come from playback, artwork or a different item.
	// Keep the mounted detail when its presentation is equal to the last one.
	presentation := ui.NewMemoFunc(func() detailPresentation {
		rev := renderRevision.Get()
		return ui.Untrack(func() detailPresentation {
			next := detailPresentation{plugins: rev.plugins, catalog: rev.catalog, locale: i18n.Locale()}
			if w.deps.Library == nil {
				return next
			}
			base, ok := w.cachedDetail(rev.data, mediaID)
			if next.locale != locale {
				locale = next.locale
				if catalog != nil && catalog.source != "" {
					catalog.cancelLoad()
					season := 0
					if catalog.detail != nil && len(catalog.detail.Seasons) > 1 {
						season = w.detailSeason.Peek()
					}
					catalog.load(w, season, catalogOpen)
				} else if catalog == nil && ok {
					w.enrichDetailSeason(base, w.detailSeason.Peek(), true)
				}
			}
			if catalog != nil {
				base = catalog.update(w, base)
				ok = base != nil
			}
			if ok && base != nil {
				next.detail = base
				next.hasSources = w.hasConfiguredSources()
				next.needsTMDB = (base.Kind == MediaMovie || base.Kind == MediaSeries) && len(base.ExternalIDs) == 0 &&
					!w.deps.Library.ScraperStatus().HasMovieSeriesScraper
			}
			return next
		})
	}, func(a, b detailPresentation) bool { return reflect.DeepEqual(a, b) })
	scrapeState := ui.NewMemo(func() DetailScrapeState {
		_ = renderRevision.Get()
		base := presentation.Get().detail
		return w.detailScrapeStateForSeason(base, detailSeasonByNumber(base, w.detailSeason.Get()))
	})
	heroBackdrop := ui.NewMemo(func() detailBackdropPresentation {
		base := presentation.Get().detail
		det, season := effectiveDetailForSeason(base, w.detailSeason.Get())
		art := detailBackdropPresentation{mediaID: mediaID}
		if det != nil {
			cover := detailHeroArtwork(det, season, w.episodeRoute.Get())
			art.title = det.Title
			art.artKey = cover.key()
			art.ambientFallback = cover.usesPosterBackdrop(det.Kind)
		}
		return art
	})
	ui.Watch(heroBackdrop.Get, func(art, _ detailBackdropPresentation) {
		if w.detailID.Peek() == mediaID {
			w.detailBackdrop.Set(art)
		}
	})
	ui.OnCleanup(func() {
		if w.detailBackdrop.Peek().mediaID == mediaID {
			w.detailBackdrop.Set(detailBackdropPresentation{})
		}
	})
	var discover func(context.Context, string, int)
	if catalog != nil {
		if lib, ok := w.deps.Library.(interface {
			DiscoverCatalogDetailRoutes(context.Context, string, int)
		}); ok {
			discover = lib.DiscoverCatalogDetailRoutes
		}
	} else {
		if lib, ok := w.deps.Library.(interface {
			DiscoverIndexedDetailRoutes(context.Context, string, int)
		}); ok {
			discover = lib.DiscoverIndexedDetailRoutes
		}
	}
	discoveringSeason := ui.NewSignal(-1)
	if discover != nil {
		var cancel context.CancelFunc
		type detailRouteQuery struct {
			id        string
			season    int
			revision  uint64
			refresh   uint64
			platforms string
		}
		var last detailRouteQuery
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
		ui.Effect(func() {
			next := detailRouteQuery{id: mediaID, season: w.detailSeason.Get()}
			loadRoutes := discover
			if catalog != nil {
				catalog.rev.Get()
				season := detailSeasonByNumber(catalog.detail, next.season)
				primarySeason := season != nil && season.Number == next.season
				// A pinned internal route or a restored episode list doesn't
				// answer whether this work is available on another platform.
				for _, src := range w.catalogSources() {
					if src.ExternalOnly {
						next.platforms += src.ID + ":" + strconv.FormatUint(src.Revision, 10) + "\x00"
					}
				}
				platforms := next.platforms != ""
				if catalog.skipDiscovery && !platforms {
					loadRoutes = nil
					if lib, ok := w.deps.Library.(interface {
						RestoreCatalogDetailRoutes(context.Context, string, int)
					}); ok {
						loadRoutes = lib.RestoreCatalogDetailRoutes
					}
				}
				if catalog.detail == nil || catalog.detail.Live || loadRoutes == nil || !platforms &&
					(!catalog.loaded || catalog.busy || catalog.err != nil || catalog.seasonErr[next.season] != nil ||
						primarySeason && season.CatalogUnloaded || w.detailVersion.Get() != "" || primarySeason && w.episodeRoute.Get() != "") {
					if cancel != nil {
						cancel()
						cancel = nil
						w.poster.postIfBound(func() { discoveringSeason.Set(-1) })
					}
					return
				}
				next.id, next.revision = catalog.routeID, catalog.revision
				next.refresh = catalog.refreshGeneration
			}
			if next == last {
				return
			}
			last = next
			if cancel != nil {
				cancel()
			}
			var ctx context.Context
			ctx, cancel = context.WithCancel(sizes.ctx)
			w.poster.postIfBound(func() {
				if ctx.Err() == nil {
					discoveringSeason.Set(next.season)
				}
			})
			go func() {
				loadRoutes(ctx, next.id, next.season)
				w.poster.postIfBound(func() {
					if ctx.Err() == nil {
						discoveringSeason.Set(-1)
					}
				})
			}()
		})
	}
	var episodeStills episodeStillHistory
	scroll := w.scrollFor("detail")
	seasonScroll := ui.NewScrollState()
	seasonOffset := ui.NewSignal(float32(0))
	view := ui.ScrollView().TrackScroll(scroll).Label("Media Detail View").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	)
	viewport := view.Size()
	content := func() {
		if w.deps.Library == nil {
			return
		}
		ui.Show(func() bool { return presentation.Get().detail != nil }, func() {
			// Keep the last usable snapshot until the visible branch is
			// removed, even if the provider temporarily has no record.
			visible := presentation.Peek()
			visiblePresentation := func() detailPresentation {
				if next := presentation.Get(); next.detail != nil {
					visible = next
				}
				return visible
			}
			type selectedDetail struct {
				detail *MediaDetail
				season *Season
			}
			active := ui.NewMemoFunc(func() selectedDetail {
				det, season := effectiveDetailForSeason(visiblePresentation().detail, w.detailSeason.Get())
				return selectedDetail{det, season}
			}, func(a, b selectedDetail) bool { return reflect.DeepEqual(a, b) })
			activeDetail := func() (*MediaDetail, *Season) {
				current := active.Get()
				return current.detail, current.season
			}
			playback := ui.NewMemoFunc(visiblePresentation, sameDetailPlayback)

			tabsFor := func(det *MediaDetail) ([]detailSeasonTab, bool) {
				platformOnly := (len(det.ExternalTargets) > 0 || catalog != nil && catalog.externalOnly) &&
					len(det.Seasons) == 0 && det.PlayURL == "" && !slices.ContainsFunc(det.Versions, playableVersion)
				if platformOnly {
					return nil, true
				}
				return w.detailSeasonTabs(det), false
			}
			w.bindAgentDetail(mediaID, func() *MediaDetail { return presentation.Peek().detail })
			reserveSeasonSpace := ui.NewMemo(func() bool {
				det := visiblePresentation().detail
				tabs, platformOnly := tabsFor(det)
				return len(tabs) > 1 || det.Kind == MediaSeries && catalog != nil && !platformOnly
			})
			heading := ui.NewMemo(func() detailHeading {
				base := visiblePresentation().detail
				det, _ := activeDetail()
				title := detailHeading{title: det.Title, id: det.ID, ambient: heroBackdrop.Get().ambientFallback, locale: visiblePresentation().locale}
				title.logo = heroLogoKey(det.Title, "", base)
				return title
			})

			// Keep the artwork, headings and shelves mounted as the data for
			// each part of the detail page arrives.
			metadata := ui.NewMemoFunc(func() detailEditorial {
				det, season := activeDetail()
				rev := visiblePresentation()
				return detailEditorial{
					detail: det, catalogStatus: catalog.statusForSeason(season),
					scraping: scrapeState.Get() == DetailScraping, loading: catalog.isLoading(season),
					initialLoading: catalog.isInitialLoading(), plugins: rev.plugins, locale: rev.locale, hasSources: rev.hasSources,
				}
			}, sameDetailEditorial)

			renderHeroText := func(heroMode bool) {
				ui.Dynamic(func() {
					title := heading.Get()

					// 1. Clean Commanding Display Title (flush-left on 108 DIP rail; Magic Move glides seamlessly from Home Hero)
					titleAttrs := []s.Attr{
						s.Width(s.Fill),
						s.FontWeight(s.Bold),
						s.LetterSpacing(-0.9),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(44)
							lh := float32(1.12)
							var extra s.Attr
							if tk := w.layoutTokens(); tk.BigScreen {
								fs = tk.Type.DisplayHero
							} else if isCompactLayout() {
								fs = 28
								if vw := viewportWidth(); vw > 0 && vw < 430 {
									fs = 26
								}
								lh = 1.18
								extra = s.Of(s.MaxLines(3), s.Ellipsis("…"))
							}
							if heroMode && colors().Dark {
								return s.Of(
									s.FontSize(fs),
									s.LineHeight(lh),
									extra,
									s.TextColor(s.Hex("#FFFFFF")),
									ui.TextShadow(0, 2, 20, s.RGBA(0, 0, 0, 0.55)),
								)
							}
							return s.Of(s.FontSize(fs), s.LineHeight(lh), extra, s.TextColor(colors().TextPrimary))
						}),
					}
					var matchID, logoKey string
					if heroMode {
						logoKey = title.logo
						if w.detailCoverTag.Peek() == "" && !w.isMobileDetailPresentation() {
							matchID = title.id
						}
					}
					w.renderHeroTitle(viewCtx, title.title, logoKey, matchID, true, title.ambient, titleAttrs...)
				})
				ui.Dynamic(func() {
					state := metadata.Get()
					det, status := state.detail, state.catalogStatus
					isScraping := state.scraping
					slots := w.pluginSlots()
					evalCtx := w.detailEvalCtx(det)

					// 2. Primary Metadata Row: Genres • Year • [IMDb/BGM/TMDB] Rating
					countryLbl := detailLocalizeCountries(det.Countries)
					var displayGenres []string
					for _, g := range det.Genres {
						g = detailGenreLabel(g)
						if g == "" || strings.EqualFold(g, countryLbl) || slices.Contains(displayGenres, g) {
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
							s.MinHeight(24),
							s.Margin(14, 0, 0, 0),
							s.Wrap(true),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.GapX(10),
							s.GapY(6),
						).Children(func() {
						primaryColor := func() s.Color {
							if heroMode && colors().Dark {
								return s.RGBA(255, 255, 255, 0.88)
							}
							return s.Hex("#374151")
						}
						metaTokenStyle := s.Of(
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.NoShrink(true),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr {
								fs := float32(15)
								if w.isBigScreen() {
									fs = 17.5
								}
								return s.Of(s.FontSize(fs), s.TextColor(primaryColor()))
							}),
						)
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
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										fs := float32(15)
										if w.isBigScreen() {
											fs = 17.5
										}
										return s.Of(s.FontSize(fs), s.TextColor(primaryColor()))
									}),
								)
							}
							if det.Rating > 0 || len(det.Ratings) > 0 {
								if len(meta) > 0 {
									renderHeroDotSeparator(colors)
								}
								renderCinemaRatingBadgeItemsWithAction(det.Rating, det.Ratings, effectiveExternalIDs(det), det.Kind, false, colors, w.deps.Actions.OpenExternalURL)
							} else if platformDisplayName(det.Platform) == "" && len(meta) == 0 && (state.initialLoading || isScraping) {
								renderDetailPrimaryMetaSkeleton(heroMode, colors)
							}
						} else {
							hasPrev := false
							if len(displayGenres) > 0 {
								ui.Text(strings.Join(displayGenres, " • ")).Style(
									s.FontWeight(s.Medium),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										fs := float32(15)
										if w.isBigScreen() {
											fs = 17.5
										}
										return s.Of(s.FontSize(fs), s.TextColor(primaryColor()))
									}),
								)
								hasPrev = true
							}
							if yr := detailYearLabel(det); yr != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(yr).Style(metaTokenStyle)
								hasPrev = true
							}
							if det.Rating > 0 || len(det.Ratings) > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								renderCinemaRatingBadgeItemsWithAction(det.Rating, det.Ratings, effectiveExternalIDs(det), det.Kind, false, colors, w.deps.Actions.OpenExternalURL)
							} else if !hasPrev && (state.initialLoading || isScraping) {
								renderDetailPrimaryMetaSkeleton(heroMode, colors)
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

					hasExplicitSecondary := (det.Kind != MediaVideo && (strings.TrimSpace(det.Status) != "" || runtimeLbl != "" || countryLbl != "")) ||
						det.IsOffline || det.IsDownloading || det.ScrapeLocked || len(pluginMetaMuts) > 0
					hasSecondary := (det.Kind != MediaVideo && (statusLbl != "" || runtimeLbl != "" || countryLbl != "")) ||
						det.IsOffline || det.IsDownloading || det.ScrapeLocked || len(pluginMetaMuts) > 0
					if !hasExplicitSecondary && (state.initialLoading || isScraping) && det.Kind != MediaVideo {
						hasSecondary = false
					}

					if hasSecondary {
						ui.Row().
							Role(ui.RoleNone).
							Label("Detail Meta Secondary").
							Style(
								s.Width(s.Fill),
								s.MinHeight(28),
								s.Margin(10, 0, 0, 0),
								s.Wrap(true),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.GapX(10),
								s.GapY(6),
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
										s.Radius(6),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
										s.Dynamic(func() s.Attr {
											sc := colors()
											dim := s.Of(s.Height(28), s.Padding(0, 11))
											if w.isBigScreen() {
												dim = s.Of(s.Height(36), s.Padding(0, 14))
											}
											if heroMode && sc.Dark {
												return s.Of(
													dim,
													s.Background(s.RGBA(255, 255, 255, 0.06)),
													s.BorderColor(s.RGBA(255, 255, 255, 0.44)),
												)
											}
											return s.Of(
												dim,
												s.Background(s.RGBA(15, 23, 42, 0.03)),
												s.BorderColor(s.RGBA(15, 23, 42, 0.24)),
											)
										}),
									).Children(func() {
									ui.Text(statusLbl).Style(
										s.FontWeight(s.Medium),
										s.SingleLine(true),
										s.Dynamic(func() s.Attr {
											sc := colors()
											fs := float32(13)
											if tk := w.layoutTokens(); tk.BigScreen {
												fs = tk.Type.Badge
											}
											if heroMode && sc.Dark {
												return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.94)))
											}
											return s.Of(s.FontSize(fs), s.TextColor(sc.TextPrimary))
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
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										fs := float32(15)
										if w.isBigScreen() {
											fs = 17.5
										}
										return s.Of(s.FontSize(fs), s.TextColor(secColor()))
									}),
								)
								hasPrev = true
							}
							if countryLbl != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(countryLbl).Style(
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										fs := float32(15)
										if w.isBigScreen() {
											fs = 17.5
										}
										return s.Of(s.FontSize(fs), s.TextColor(secColor()))
									}),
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
					} else if (state.initialLoading || isScraping) && det.Kind != MediaVideo {
						renderDetailSecondaryMetaSkeleton(heroMode, colors)
					}

					// 4. Synopsis / Overview (strictly left-aligned, airy line-height, expandable)
					if overview := html.UnescapeString(det.Overview); overview != "" {
						needsExpand := len([]rune(overview)) > 110 || strings.Contains(overview, "\n")
						ui.Column().Style(s.Width(s.Fill), s.Margin(18, 0, 0, 0), s.Align(s.Start), s.Gap(4)).Children(func() {
							ui.Dynamic(func() {
								expanded := w.detailOverviewExpanded.Get()
								attrs := []s.Attr{
									s.Width(s.Fill),
									s.LineHeight(1.64),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										fs := float32(15)
										if tk := w.layoutTokens(); tk.BigScreen {
											fs = tk.Type.Body
										}
										if heroMode && colors().Dark {
											return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.86)))
										}
										return s.Of(s.FontSize(fs), s.TextColor(s.Hex("#4B5563")))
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
										FocusRing(false).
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
										ui.Text(toggleLabel).Style(
											s.FontWeight(s.Medium),
											s.Dynamic(func() s.Attr {
												if tk := w.layoutTokens(); tk.BigScreen {
													return s.Of(s.FontSize(tk.Type.Control), s.FontWeight(s.Semibold))
												}
												return s.FontSize(13)
											}),
										)
									})
								}
							})
						})
					} else if state.loading || isScraping {
						renderDetailOverviewSkeleton(heroMode, colors)
					}

					if status.label != "" && !state.loading {
						ui.Text(status.label).Label("Catalog Detail Status").Style(
							s.Width(s.Fill), s.Margin(16, 0, 0, 0), s.FontSize(14), s.LineHeight(1.4),
							s.Dynamic(func() s.Attr {
								if status.failed {
									return s.TextColor(colors().Warning)
								}
								return s.TextColor(colors().TextSecondary)
							}),
						)
					}
				})
			}
			renderHeroContent := func(heroMode bool) {
				// Keep the synopsis at reading width. Give the controls room
				// for the season's scrape status before they wrap.
				if heroMode {
					ui.Column().
						Role(ui.RoleNone).
						Style(
							s.Width(s.Fill),
							s.Align(s.Start),
							s.Gap(0),
							s.Dynamic(func() s.Attr {
								if w.isBigScreen() {
									return s.MaxWidth(840)
								}
								return s.MaxWidth(600)
							}),
						).Children(func() {
						renderHeroText(true)
					})
					// Keep actions steady as catalog metadata and synopses arrive.
					ui.Show(func() bool { return catalog != nil || reserveSeasonSpace.Get() }, func() {
						ui.Box().Role(ui.RoleNone).Style(s.Grow(1))
					})
				} else {
					renderHeroText(false)
				}
				ui.Dynamic(func() {
					baseDet := playback.Get().detail
					det, activeSeason := effectiveDetailForSeason(baseDet, w.detailSeason.Get())
					status := catalog.statusForSeason(activeSeason)
					slots := w.pluginSlots()
					evalCtx := w.detailEvalCtx(det)

					// 4. Primary action row.
					// Internal playback (Play + route selector) always leads on the left as the single primary CTA
					// when playable inside BeePlayer; external streaming platforms stay cleanly grouped below.
					internal := catalog.playableForDetail(det, activeSeason)
					externalTargets := orderedExternalTargets(det.ExternalTargets, det.SourceID)
					hasPrimaryExternal := !internal && len(externalTargets) > 0
					separateExternalRow := internal && len(externalTargets) > 0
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
							s.Dynamic(func() s.Attr { return s.MinHeight(detailActionHeight()) }),
						).Children(func() {
						if internal {
							playLabel := func() string {
								ep, _ := detailSelectedEpisode(det, activeSeason, w.episodeRoute.Get())
								return w.internalPlayLabel(det, ep)
							}
							// Keep the internal Play button and its route selector tightly paired on the left
							// so the route pill visually belongs to internal playback and never orphans on wrap.
							ui.Row().
								Role(ui.RoleNone).
								Label("Detail Internal Playback Group").
								Style(
									s.Wrap(true),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.MaxWidth(s.Fill),
									s.Dynamic(func() s.Attr {
										if isCompactLayout() {
											return s.Gap(6)
										}
										return s.Gap(8)
									}),
								).Children(func() {
								var playBtn ui.Element
								playBtn = w.heroPlayButton(playLabel, colors).
									OnClick(func() {
										w.capturePlayerLaunchOrigin(playBtn, 22)
										w.playDetailMediaForSeason(det, activeSeason)
									}).
									OnFocus(func(in bool) {
										if in {
											w.rememberFocus("detail:"+mediaID, "play-cta")
										}
									})
								w.registerFocusElement("detail:"+mediaID, "play-cta", playBtn, true, func() { w.playDetailMediaForSeason(det, activeSeason) })
								w.renderCatalogVersions(catalog, det, activeSeason, sizes, versionMenuOpen, heroMode, colors)
							})
						} else if hasPrimaryExternal {
							w.renderExternalPlayButton(mediaID, externalTargets[0], true, heroMode, false, colors)
							for _, ref := range externalTargets[1:] {
								w.renderExternalPlayButton(mediaID, ref, false, heroMode, false, colors)
							}
						} else if catalog.isLoading(activeSeason) {
							renderDetailActionLoadingSkeleton(det, heroMode, colors, status.label)
						}
						catalog.renderStatusActions(w, status, colors)
						favLabel := i18n.T("welcome.detail.favorite")
						favTone := heroActionSecondary
						if det.Favorite {
							favLabel = i18n.T("welcome.detail.favorited")
							favTone = heroActionFavorite
						}
						favBtn := w.tvButton("favorite", func() {
							_, _ = w.deps.Library.ToggleFavorite(det.ID)
							w.Refresh()
						}).FocusRing(false).Label(favLabel).Tooltip(favLabel)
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
						w.applyHeroActionGlass(favBtn, colors, favTone)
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

						showMoreMatchActions := catalog == nil || (!det.Live && (det.Kind == MediaMovie || det.Kind == MediaSeries))
						canRefresh := catalog.canRefresh(activeSeason, status)
						isRefreshing := canRefresh && catalog.isRefreshing(activeSeason)
						detailCircleBtnStyle := func() s.Attr {
							if heroMode {
								return detailHeroCircleBtnStyle(false, colors)
							}
							return s.Of(
								studio.SecondaryBtnStyle(colors),
								s.Width(48),
								s.Height(48),
								s.Padding(0),
								s.Radius(24),
								s.Align(s.Center),
								s.Justify(s.Center),
							)
						}

						// Circular Frosted More Actions (⋯) Button + unified tvOS MenuBase menu
						// (shows a circular spinner while a user-initiated catalog refresh is in flight).
						if isRefreshing && !catalog.revalidating {
							spinner := ui.Box().Style(detailCircleBtnStyle()).Children(func() {
								ui.Spinner().Label(i18n.T("common.refreshing")).Style(s.Width(16), s.Height(16))
							})
							w.applyHeroActionGlass(spinner, colors, heroActionSecondary)
						} else if catalog == nil || (canRefresh && (!catalog.busy || catalog.revalidating)) || (catalog != nil && catalog.partial) {
							moreLabel := i18n.T("welcome.detail.moreActions")
							moreBtn := ui.ButtonBase().
								FocusRing(false).
								Label(moreLabel).
								Tooltip(moreLabel).
								Style(detailCircleBtnStyle())
							w.applyHeroActionGlass(moreBtn, colors, heroActionSecondary)
							moreBtn.Children(func() {
								welcomeMoreDotsIcon(19, func(dark bool) s.Color {
									if dark {
										return s.Hex("#FFFFFF")
									}
									return s.Hex("#111827")
								})
							})

							w.registerFocusElement("detail:"+mediaID, "more", moreBtn, false, func() { moreOpen.Set(true) })
							width := float32(232)
							if w.isBigScreen() {
								width = 340
								moreBtn.Style(s.Dynamic(func() s.Attr { return bigScreenFocusPillAttr(colors(), w.layoutTokens()) }))
							}
							studio.AttachMenu(moreBtn, moreOpen, "Detail More Actions Menu", width, colors, func(m *studio.MenuBuilder) {
								m.BindTVItems(w.bindTVMenu(moreOpen))
								req, showDownload := w.selectedDownload(det, nil, "")
								offline, downloading, taskID := det.IsOffline, det.IsDownloading, det.OfflineTaskID
								if id := w.detailVersion.Peek(); id != "" && det.Kind != MediaSeries {
									offline, downloading, taskID = false, false, ""
									for _, v := range det.Versions {
										if v.ID == id {
											offline, downloading, taskID = v.IsLocalCopy, v.IsDownloading, v.OfflineTaskID
											break
										}
									}
								}
								showOfflineSection := internal && showMoreMatchActions && (offline || downloading || showDownload)
								showSourceURL := showMoreMatchActions && catalog == nil && det.SourceURL != "" && w.deps.Actions.OpenExternalURL != nil

								if canRefresh {
									if isRefreshing {
										refreshingLabel := i18n.T("common.refreshing")
										el := m.Item(refreshingLabel, false, func() {}, func() {
											ui.Spinner().Label(refreshingLabel).Style(s.Width(14.5), s.Height(14.5))
											ui.Text(refreshingLabel).Role(ui.RoleNone).Style(
												s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.TextAlign(s.Start),
											)
										})
										el.Style(s.Cursor(s.CursorDefault))
									} else {
										refreshLabel := i18n.T("common.refresh")
										m.Item(refreshLabel, false, func() {
											catalog.triggerRefresh(w, status)
										}, func() {
											welcomeLineIcon("refresh", 14.5, 1.75, studio.MutedIconColor)
											ui.Text(refreshLabel).Role(ui.RoleNone).Style(
												s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.TextAlign(s.Start),
											)
										})
									}
									if showOfflineSection || showSourceURL || showMoreMatchActions {
										m.Separator()
									}
								}

								if showOfflineSection {
									if offline {
										m.Item(i18n.T("welcome.detail.viewDownloads"), false, func() {
											w.SelectNav(NavDownloads)
										}, func() {
											welcomeLineIcon("check", 14.5, 2.0, detailPositiveIconColor)
											ui.Text(i18n.T("welcome.detail.viewDownloads")).Role(ui.RoleNone).Style(
												s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"), s.TextAlign(s.Start),
											)
										})
										if taskID != "" && w.deps.Downloads != nil {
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
									} else if downloading {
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
										w.renderDownloadChoice(m, req)
									}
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

								if (showOfflineSection || showSourceURL) && showMoreMatchActions {
									m.Separator()
								}

								if showMoreMatchActions {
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
								}
							}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 8})

						}
						if catalog == nil || catalog.loaded && !det.Live && (det.Kind == MediaMovie || det.Kind == MediaSeries) {
							w.renderDetailScrapeStatus(baseDet, activeSeason, scrapeState.Get(), colors)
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
									FocusRing(false).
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
										s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
										ui.Animate(studio.RowTransition),
										s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24)), s.BorderColor(s.RGBA(255, 255, 255, 0.34))),
									).Children(func() {
										welcomeLineIcon(icon, 14, 1.8, func(bool) s.Color { return colors().TextPrimary })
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
								w.applyHeroActionGlass(pBtn, colors, heroActionSecondary)
							}
						}
					})
					if separateExternalRow {
						ui.Row().
							Role(ui.RoleNone).
							Label("Detail External Platforms").
							Style(
								s.Width(s.Fill),
								s.Margin(12, 0, 0, 0),
								s.Wrap(true),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										return s.Gap(12)
									}
									return s.Gap(8)
								}),
							).Children(func() {
							for _, ref := range externalTargets {
								w.renderExternalPlayButton(mediaID, ref, false, heroMode, true, colors)
							}
						})
					}
				})
			}

			framedPoster := ui.NewMemo(func() string {
				art := heroBackdrop.Get()
				if art.ambientFallback {
					return art.artKey
				}
				return ""
			})
			heroSlot := ui.NewMemoFunc(func() pluginui.ResolvedSlot {
				_ = visiblePresentation().plugins
				if slots := w.pluginSlots(); slots != nil {
					det, _ := activeDetail()
					return slots.ResolveSlot(pluginui.SlotWelcomeDetailHero, []pluginui.BuiltinItem{
						{ID: "hero", AnchorID: "builtin:welcome.detail.hero"},
					}, w.detailEvalCtx(det))
				}
				return pluginui.ResolvedSlot{}
			}, func(a, b pluginui.ResolvedSlot) bool { return reflect.DeepEqual(a, b) })
			ui.Dynamic(func() {
				// 1. Transparent Editorial Hero Stage floating seamlessly over the unified full-window cover backdrop
				// (all media kinds — Movie, Series, and MediaVideo — share renderFullWindowBackdrop / renderDetailCoverMorphLayer + renderBackdropScrims).
				renderBuiltinHero := func(extraOverlays []pluginui.SlotMutation) {
					showFramedPoster := ui.NewMemo(func() bool { return framedPoster.Get() != "" })
					heroSig := ui.NewSignal(artworkSlot{}).OwnedWrite()
					ui.DynamicOn(framedPoster.Get, func(key string) {
						if key == "" {
							heroSig.Set(artworkSlot{})
							return
						}
						poster := w.loadHeroArtwork(viewCtx, key, heroSig.Peek().bmp == nil)
						ui.Watch(poster.Get, func(next, _ artworkSlot) {
							if next.bmp == nil {
								next.bmp = heroSig.Peek().bmp
							}
							heroSig.Set(next)
						})
					})
					renderPoster := func() {
						ui.Show(func() bool { return heroSig.Get().Ready() }, func() {
							ui.Image(func() ui.ImageSource { return heroSig.Get().bmp }).
								Fit(ui.Cover).
								Style(s.Position(s.Absolute), s.Insets(0))
						}, func() {
							ui.Show(func() bool { return heroSig.Get().Loading() }, func() {
								renderDetailArtworkShimmerOverlay(10, colors)
							})
						})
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
							s.Justify(s.Start),
							s.Background(s.Transparent),
							s.Dynamic(func() s.Attr {
								if reserveSeasonSpace.Get() && !w.isBigScreen() {
									// Reserve space for a longer collapsed synopsis across seasons.
									bodyHeight := float32(308)
									if isCompactLayout() {
										bodyHeight = 344
									} else if catalog != nil {
										bodyHeight = 392
									}
									return s.MinHeight(heroTopPad(viewportTitleBar()) + bodyHeight)
								}
								if isFoldableUnfoldedPortrait() {
									return s.MinHeight(460)
								}
								if isCompactLayout() {
									if isFoldableCoverPosture() {
										return s.MinHeight(324)
									}
									if platform.IsShortViewport(viewportSize().Height) {
										return s.MinHeight(348)
									}
									return s.MinHeight(424)
								}
								if isMobileShortLandscape() {
									return s.MinHeight(388)
								}
								return s.MinHeight(548)
							}),
						).Children(func() {
						// When only vertical poster artwork is available (no wide backdrop), display the crisp
						// framed 2:3 poster subtly on the right stage on desktop & iPhone Duo unfolded portrait
						// (stacked inline above title on narrow phones).
						showRightStagePoster := func() bool {
							return showFramedPoster.Get() && (!isCompactLayout() || isFoldableUnfoldedPortrait()) && (heroSig.Get().Ready() || heroSig.Get().Loading())
						}
						ui.Show(showRightStagePoster, func() {
							ui.Box().
								Role(ui.RoleNone).
								Label("Detail Hero Poster").
								PassThrough(true).
								Style(
									s.Position(s.Absolute),
									s.Bottom(24),
									s.ZIndex(2),
									s.AspectRatio(2.0/3.0),
									s.Radius(12),
									s.BorderWidth(1),
									s.Overflow(s.Clip),
									s.Shadow(s.BoxShadow{Y: 16, Blur: 36, Color: s.RGBA(0, 0, 0, 0.55)}),
									s.Dynamic(func() s.Attr {
										posterW := float32(180)
										if w.isBigScreen() {
											posterW = 216
										} else if isFoldableUnfoldedPortrait() {
											posterW = 144
										}
										rightAttr := s.Of(s.Right(homePagePadRight()+16), s.Width(posterW))
										if colors().Dark {
											return s.Of(rightAttr, s.BorderColor(s.RGBA(255, 255, 255, 0.22)))
										}
										return s.Of(rightAttr, s.BorderColor(s.RGBA(15, 23, 42, 0.12)))
									}),
								).Children(renderPoster)
						})

						// Align the Detail editorial block with the Home Hero.
						ui.Column().
							Role(ui.RoleNone).
							Label("Detail Hero Content").
							Style(
								s.Position(s.Relative),
								s.ZIndex(3),
								s.Width(s.Fill),
								s.Grow(1),
								s.Align(s.Start),
								s.Dynamic(func() s.Attr {
									padL := homePagePadLeft()
									rightPad := homePagePadRight()
									tb := viewportTitleBar()
									topPad := heroTopPad(tb)
									tk := w.layoutTokens()
									if tk.BigScreen {
										_, headerHeight := tvBrowseHeaderMetrics(tk, tb, w.useCustomWindowControls())
										topPad += headerHeight
									}
									if isCompactLayout() {
										if showFramedPoster.Get() && isFoldableUnfoldedPortrait() {
											rightPad += 176
										}
										return s.Padding(topPad, rightPad, 16, padL)
									}
									if showFramedPoster.Get() {
										posterGap := float32(220)
										if tk.BigScreen {
											posterGap = 256
										}
										rightPad += posterGap
									}
									return s.Padding(topPad, rightPad, 20, padL)
								}),
							).Children(func() {
							ui.Show(func() bool {
								return showFramedPoster.Get() && isCompactLayout() && !isFoldableUnfoldedPortrait()
							}, func() {
								ui.Box().
									Role(ui.RoleNone).
									Style(
										s.Width(104),
										s.AspectRatio(2.0/3.0),
										s.Margin(0, 0, 14, 0),
										s.Radius(10),
										s.BorderWidth(1),
										s.Overflow(s.Clip),
										s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.45)}),
										s.Dynamic(func() s.Attr {
											sc := colors()
											border := s.RGBA(15, 23, 42, 0.12)
											if sc.Dark {
												border = s.RGBA(255, 255, 255, 0.22)
											}
											return s.Of(s.Background(sc.TileSurface), s.BorderColor(border))
										}),
									).Children(renderPoster)
							})
							renderHeroContent(true)
						})

						// Optional plugin hero overlays anchored bottom-right
						if len(extraOverlays) > 0 {
							ui.Row().
								Style(
									s.Position(s.Absolute),
									s.Bottom(24),
									s.ZIndex(4),
									s.Gap(8),
									s.Dynamic(func() s.Attr { return s.Right(homePagePadRight()) }),
								).Children(func() {
								for _, mut := range extraOverlays {
									mt := mut
									if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
										if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
											pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{"mediaId": mediaID}))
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
				heroRes := heroSlot.Get()
				if heroRes.ReplacedBy != nil {
					rep := *heroRes.ReplacedBy
					if rep.Surface.Mode == pluginui.SurfaceModeWebView {
						surfID := firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID, "welcome.detail.hero")
						if host := w.resolveWebViewHost(rep.PluginID, surfID, rep.Surface.Entry); host != nil {
							heroReplaced = true
							ui.Box().Label("Plugin Detail Hero").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
								return s.Padding(60, homePagePadRight(), 0, homePagePadLeft())
							})).Children(func() {
								studio.StudioCard("Plugin Detail Hero Card", colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
									w.renderWelcomeWebView(host, "Plugin Detail Hero WebView", 280, colors)
								})
							})
						} else {
							renderBuiltinHero(nil)
						}
					} else if surf, ok := w.resolveSDUISurface(rep.PluginID, firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID)); ok {
						heroReplaced = true
						ui.Box().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
							return s.Padding(60, homePagePadRight(), 0, homePagePadLeft())
						})).Children(func() {
							w.renderSDUIWithFallback(surf, w.sduiRenderContext(colors, rep.PluginID, surf.SurfaceID, map[string]any{
								"mediaId": mediaID,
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

				// Fallback left-aligned editorial band only when a plugin replaces the entire built-in hero.
				if heroReplaced {
					ui.Column().
						Role(ui.RoleNone).
						Label("Detail Info Band").
						Style(
							s.Width(s.Fill),
							s.Align(s.Start),
							s.Gap(10),
							s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
						).Children(func() {
						renderHeroContent(false)
					})
				}
			})

			// 2. Compact Inline TMDB Setup Hint (when no movie/TV scraper is configured)
			ui.Show(func() bool { return visiblePresentation().needsTMDB }, func() {
				ui.Box().Style(
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
				).Children(func() {
					w.renderTMDBSetupHint("Detail TMDB Setup Hint", 0, false, colors)
				})
			})

			// 3. Horizontal 16:9 Episode Card Shelf (Seasons & Episodes, flush-left at 28 DIP desktop / 16 DIP compact)
			ui.Dynamic(func() {
				det := playback.Get().detail
				tabs, platformOnly := tabsFor(det)
				if len(tabs) > 0 {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Gap(18),
						s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
					).Children(func() {
						initSeasonIdx := 0
						for idx, tab := range tabs {
							if tab.active(det.ID, w.detailSeason.Peek()) {
								initSeasonIdx = idx
								break
							}
						}
						seasonIdx := ui.NewSignal(initSeasonIdx)
						seasonEls := make([]ui.Element, len(tabs))
						revealSeason := func(idx int) {
							if idx >= 0 && idx < len(seasonEls) && seasonEls[idx].Valid() {
								seasonEls[idx].ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
							}
						}
						selectSeasonIdx := func(idx int) {
							if idx >= 0 && idx < len(tabs) {
								tab := tabs[idx]
								if tab.local == nil {
									if !tab.active(det.ID, w.detailSeason.Peek()) {
										mobileHapticSelection()
										w.openHomeCard(seriesChoice(tab.entries, ""), w.detailCoverTag.Peek())
									}
									return
								}
								sn := tab.local.Number
								if w.detailSeason.Peek() != sn {
									mobileHapticSelection()
									if catalog != nil {
										if catalog.busy && catalog.busySeason != sn {
											catalog.cancelLoad()
										}
										catalog.skipDiscovery = false
									}
									seasonOffset.Set(scroll.Y())
									w.detailSeason.Set(sn)
									w.detailOverviewExpanded.Set(false)
									w.detailEpisodeQuery.Set("")
									w.detailEpisodePage.Set(initialEpisodePageForSeason(tab.local, w.detailEpisodeDesc.Peek()))
									if catalog != nil && (tab.local.CatalogUnloaded || tab.local.NextCursor != "") {
										catalog.ensureSeason(w, sn)
									} else {
										w.enrichDetailSeason(det, sn, false)
									}
								}
								revealSeason(idx)
							}
						}
						seasonBarTransition := &ui.Transition{
							Animation: tvTabPillSpring,
							Match:     detailSeasonTabIndicatorMatch{mediaID: det.ID},
						}
						ui.Row().
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.MinWidth(0),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Gap(12),
								s.BorderWidth(0, 0, 1, 0),
								s.Dynamic(func() s.Attr {
									return s.BorderColor(colors().Hairline)
								}),
							).Children(func() {
							ui.Box().
								Role(ui.RoleNone).
								Label("Detail Season Tabs Strip").
								Scrollbars(false).
								TrackScroll(seasonScroll).
								OnScroll(w.shelfScrollHandler(seasonScroll, scroll)).
								Style(
									s.Grow(1),
									s.MinWidth(0),
									s.Overflow(s.ScrollX),
								).Children(func() {
								seasonParts := ui.TabsBase(seasonIdx)
								seasonList := seasonParts.List.
									Label("Detail Season Tabs").
									OnChange(func() {
										selectSeasonIdx(seasonIdx.Peek())
									}).
									Style(
										s.Position(s.Relative),
										s.MinHeight(33), // Fits the part picker and its bottom margin.
										s.Direction(s.Horizontal),
										s.Dynamic(func() s.Attr {
											if isCompactLayout() {
												return s.Gap(14)
											}
											return s.Gap(24)
										}),
										s.Align(s.Stretch),
										s.Justify(s.Start),
										s.NoShrink(true),
									)
								seasonListSize := seasonList.Size()
								ui.Watch(seasonListSize.Get, func(_, _ ui.Size) {
									revealSeason(seasonIdx.Peek())
								})
								ui.Watch(w.detailSeason.Get, func(cur, prev int) {
									for idx, tab := range tabs {
										if tab.active(det.ID, cur) {
											if seasonIdx.Peek() != idx {
												seasonIdx.Set(idx)
											}
											if cur != prev {
												revealSeason(idx)
											}
											return
										}
									}
								})
								studio.AttachTabBarScrub(
									seasonList,
									func() int { return len(tabs) },
									func(idx int) (ui.Rect, bool) {
										if idx < 0 || idx >= len(seasonEls) || !seasonEls[idx].Valid() {
											return ui.Rect{}, false
										}
										return seasonEls[idx].Bounds(), true
									},
									func() int { return seasonIdx.Peek() },
									func(idx int) {
										if idx >= 0 && idx < len(tabs) && seasonIdx.Peek() != idx {
											seasonIdx.Set(idx)
											selectSeasonIdx(idx)
										}
									},
									func() bool { return seasonScroll.MaxX() <= 1 },
								)
								seasonList.Children(func() {
									countStyle := s.Of(s.SingleLine(true), s.FontSize(11.5), s.FontWeight(s.Medium), s.FontFeatures("tnum"))
									lastKnownCount := ""
									for sIdx, tab := range tabs {
										si := sIdx
										sn := tab.number
										title := ""
										epCount := ""
										var placeholderWidth float32
										if season := tab.local; season != nil {
											if len(tab.entries) == 0 {
												title = season.Title
											}
											epCount = season.tabCount()
											if epCount != "" {
												lastKnownCount = epCount
											} else if season.CatalogUnloaded && si+1 < len(tabs) && lastKnownCount != "" {
												// Until the count arrives, use the previous count to limit movement
												// of following tabs. Visible counts always take their natural width.
												if layout := ui.Current().ShapeText(lastKnownCount, countStyle, 0); layout != nil {
													placeholderWidth = layout.Width
												}
											}
										}
										if title == "" {
											if sn == 0 {
												title = i18n.T("welcome.detail.specials")
											} else {
												title = i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": sn})
											}
										}
										sTab := seasonParts.Tab().
											FocusRing(false).
											Label(title).
											Style(
												s.Position(s.Relative),
												s.NoShrink(true),
												s.ZIndex(1),
												s.Direction(s.Vertical),
												s.Align(s.Start),
												s.Justify(s.Start),
												s.Padding(4, 0, 9.5, 0),
												s.Cursor(s.CursorPointer),
												ui.Animate(studio.NavTransition),
												s.Dynamic(func() s.Attr {
													sc := colors()
													if seasonIdx.Get() == si {
														return s.TextColor(sc.TextPrimary)
													}
													return s.Of(
														s.TextColor(sc.TextSecondary),
														s.Hover(s.TextColor(sc.TextPrimary)),
														s.Focused(s.TextColor(sc.TextPrimary)),
													)
												}),
											)
										seasonEls[si] = sTab
										w.bindTVTab(sTab, "season:"+strconv.Itoa(sn), func() bool { return seasonIdx.Get() == si }, func() { selectSeasonIdx(si) }, colors)
										sTab.Style(s.Dynamic(func() s.Attr {
											if tk := w.layoutTokens(); tk.BigScreen {
												return s.Of(s.MinHeight(tk.Chrome.UnderlineTabHeight), s.Padding(0, 14), s.Justify(s.Center))
											}
											return s.Attr{}
										}))
										sTab.Children(func() {
											ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(6)).Children(func() {
												ui.Text(title).Role(ui.RoleNone).Style(
													s.Dynamic(func() s.Attr {
														if tk := w.layoutTokens(); tk.BigScreen {
															return s.FontSize(tk.Type.Control)
														}
														return s.FontSize(14.5)
													}),
													s.SingleLine(true),
													s.FontWeight(s.Semibold),
												)
												if epCount != "" {
													ui.Text(epCount).Role(ui.RoleNone).Style(
														countStyle,
														s.Dynamic(func() s.Attr {
															if tk := w.layoutTokens(); tk.BigScreen {
																return s.Of(s.FontSize(tk.Type.Meta), s.TextColor(colors().TextSecondary))
															}
															return s.TextColor(colors().TextMuted)
														}),
													)
												} else if placeholderWidth > 0 {
													ui.Box().Role(ui.RoleNone).Style(s.Width(placeholderWidth))
												}
											})
											// Shared-element spring underline: stays flush with the bottom divider
											// and glides smoothly across tab switches even when async catalog/data
											// updates rebuild the detail view.
											ui.Show(func() bool { return seasonIdx.Get() == si }, func() {
												ui.Box().
													Role(ui.RoleNone).
													Label("Detail Season Tabs Active Bar").
													PassThrough(true).
													Style(
														s.Position(s.Absolute),
														s.Left(0),
														s.Right(0),
														s.Bottom(0),
														s.Height(2.5),
														s.Radius(1.5),
														s.ZIndex(2),
														ui.Animate(seasonBarTransition),
														s.Dynamic(func() s.Attr { return s.Background(colors().TextPrimary) }),
													)
											})
										})
									}
								})
							})
							ui.Dynamic(func() {
								w.renderSeasonParts(tabs[seasonIdx.Get()], det.ID, colors)
							})
							ui.Dynamic(func() {
								curSeason := detailSeasonByNumber(det, w.detailSeason.Get())
								if catalog.isPaginatingSeason(curSeason) && curSeason != nil && len(curSeason.Episodes) > 0 {
									ui.Box().Role(ui.RoleNone).Style(s.Padding(0, 0, 5, 0), s.NoShrink(true)).Children(func() {
										renderDetailPaginationBanner(len(curSeason.Episodes), colors)
									})
								}
							})
						})

						// Selected season episodes: horizontal 16:9 shelf for short seasons (<= 24 eps),
						// high-density paged Episode Navigator for large seasons (> 24 eps).
						ui.Dynamic(func() {
							curNum := w.detailSeason.Get()
							_ = w.episodeRoute.Get() // The download action follows the pinned version.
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
								if catalog.isInitialLoading() {
									renderDetailSeasonEpisodesSkeleton(nil, colors)
								}
								return
							}
							if len(activeSeason.Episodes) == 0 {
								if catalog.isSeasonLoading(activeSeason) || discoveringSeason.Get() == activeSeason.Number {
									renderDetailSeasonEpisodesSkeleton(activeSeason, colors)
								} else {
									ui.Box().
										Role(ui.RoleNone).
										Label("Detail Season Empty Placeholder").
										Style(
											s.Width(s.Fill),
											s.MinHeight(140),
											s.Radius(12),
											s.BorderWidth(1),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Dynamic(func() s.Attr {
												sc := colors()
												return s.Of(
													s.Background(sc.TileSurface),
													s.BorderColor(sc.CardBorder),
												)
											}),
										).Children(func() {
										msg := activeSeason.UnavailableReason
										if catalog != nil && catalog.seasonErr[activeSeason.Number] != nil {
											msg = catalogDetailFailure(catalog.seasonErr[activeSeason.Number])
										}
										if msg == "" {
											msg = i18n.T("welcome.detail.noEpisodes")
										}
										ui.Text(msg).Style(
											s.FontSize(13.5),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
										)
									})
								}
								return
							}
							isScraping := scrapeState.Get() == DetailScraping
							paginating := catalog.isPaginatingSeason(activeSeason)
							regular, _ := activeSeason.episodeCounts()
							activeSeason = activeSeason.timeline()
							if regular > largeEpisodeThreshold || regular == 0 && len(activeSeason.Episodes) > largeEpisodeThreshold {
								w.renderLargeSeasonEpisodes(viewCtx, &episodeStills, det, activeSeason, paginating, isScraping, colors)
								return
							}
							const detailEpisodesShelfPageSize = 10
							eps := activeSeason.Episodes
							initLimit := min(len(eps), detailEpisodesShelfPageSize)
							if targetEp, ok := detailSmartTargetEpisodeInSeasons([]Season{*activeSeason}); ok && targetEp != nil {
								for i := range eps {
									if sameEpisode(&eps[i], targetEp) {
										if i+3 > initLimit {
											initLimit = min(len(eps), i+3)
										}
										break
									}
								}
							}
							shelfKey := fmt.Sprintf("detail:episodes:%s:s%d", det.ID, activeSeason.Number)
							epLimit := ui.NewSignal(initLimit)
							epScroll := w.scrollFor("shelf:" + shelfKey)
							if len(eps) > initLimit {
								ui.Watch(func() bool {
									if epLimit.Get() >= len(eps) {
										return false
									}
									maxX := epScroll.MaxX()
									return maxX > 0 && epScroll.X() >= maxX-360
								}, func(nearEnd, _ bool) {
									if nearEnd {
										if cur := epLimit.Peek(); cur < len(eps) {
											epLimit.Set(min(cur+detailEpisodesShelfPageSize, len(eps)))
										}
									}
								})
							}
							type indexedEpisode struct {
								idx int
								ep  Episode
							}
							visibleEpisodes := func() []indexedEpisode {
								n := min(epLimit.Get(), len(eps))
								out := make([]indexedEpisode, n)
								for i := range n {
									out[i] = indexedEpisode{idx: i, ep: eps[i]}
								}
								return out
							}
							w.renderHorizontalShelf(horizontalShelfOpts{
								key:            shelfKey,
								label:          "Detail Episodes Row",
								gap:            16,
								stepPx:         480,
								arrowTop:       48,
								bleedUnderRail: true,
							}, scroll, colors, func() {
								ui.For(visibleEpisodes, func(ie indexedEpisode) int { return ie.idx }, func(ie indexedEpisode) {
									visible := w.shelfArtworkVisible(shelfKey, ie.idx, func() float32 { return shelfCardWidth(252, 208, 28) + 16 })
									art := w.episodeArtwork(viewCtx, &episodeStills, ie.ep, visible,
										activeSeason.BackdropKey, det.BackdropKey, activeSeason.PosterKey, det.PosterKey)
									w.renderEpisodeCardSized(det, ie.ep, art, false, isScraping, colors)
								})
								if paginating {
									renderDetailEpisodesTrailingSkeleton(2, false, colors)
								}
							})
						})
					})
				} else if !platformOnly && catalog.isInitialLoading() && det.Kind == MediaSeries {
					renderDetailEpisodesSectionSkeleton(colors)
				}
			})

			// 4. Cast & Crew Horizontal Portrait Strip ("相关演员", circular 88×88 headshots + "饰 Character")
			creditsView := ui.NewMemoFunc(func() detailCredits {
				det, season := activeDetail()
				view := detailCredits{key: detailShelfKey("cast", det.ID, season), locale: visiblePresentation().locale,
					members: det.CastMembers, directors: det.Directors, cast: det.Cast}
				if len(view.members)+len(view.directors)+len(view.cast) == 0 && (det.Kind == MediaSeries || det.Kind == MediaMovie) {
					view.loading = catalog.isInitialLoading() || scrapeState.Get() == DetailScraping
				}
				return view
			}, func(a, b detailCredits) bool { return reflect.DeepEqual(a, b) })
			ui.Dynamic(func() {
				view := creditsView.Get()
				castKey := view.key
				if len(view.members)+len(view.directors)+len(view.cast) > 0 {
					type creditItem struct {
						name       string
						subtitle   string
						profileKey string
					}
					seenCredit := make(map[string]bool)
					credits := make([]creditItem, 0, len(view.members)+len(view.directors)+len(view.cast))
					for _, cm := range view.members {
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
						} else if r := strings.TrimSpace(cm.Role); r != "" && !strings.EqualFold(r, "cast") && !strings.EqualFold(r, "actor") {
							sub = r
						} else {
							sub = i18n.T("welcome.detail.roleCast")
						}
						credits = append(credits, creditItem{name: name, subtitle: sub, profileKey: cm.ProfileKey})
					}
					for _, d := range view.directors {
						if name := strings.TrimSpace(d); name != "" && !seenCredit[name] {
							seenCredit[name] = true
							credits = append(credits, creditItem{name: name, subtitle: i18n.T("welcome.detail.roleDirector")})
						}
					}
					for _, actor := range view.cast {
						if name := strings.TrimSpace(actor); name != "" && !seenCredit[name] {
							seenCredit[name] = true
							credits = append(credits, creditItem{name: name, subtitle: i18n.T("welcome.detail.roleCast")})
						}
					}
					if len(credits) > 0 {
						const detailCastShelfPageSize = 14
						castLimit := ui.NewSignal(min(len(credits), detailCastShelfPageSize))
						castScroll := w.scrollFor("shelf:" + castKey)
						if len(credits) > detailCastShelfPageSize {
							ui.Watch(func() bool {
								if castLimit.Get() >= len(credits) {
									return false
								}
								maxX := castScroll.MaxX()
								return maxX > 0 && castScroll.X() >= maxX-240
							}, func(nearEnd, _ bool) {
								if nearEnd {
									if cur := castLimit.Peek(); cur < len(credits) {
										castLimit.Set(min(cur+detailCastShelfPageSize, len(credits)))
									}
								}
							})
						}
						type indexedCredit struct {
							idx  int
							item creditItem
						}
						visibleCredits := func() []indexedCredit {
							n := min(castLimit.Get(), len(credits))
							out := make([]indexedCredit, n)
							for i := range n {
								out[i] = indexedCredit{idx: i, item: credits[i]}
							}
							return out
						}
						ui.Column().Style(
							s.Width(s.Fill),
							s.Gap(16),
							s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
						).Children(func() {
							w.sectionHeader(i18n.T("welcome.detail.castAndCrew"), len(credits), "", nil, colors)
							w.renderHorizontalShelf(horizontalShelfOpts{
								key:            castKey,
								label:          "Detail Cast Row",
								gap:            20,
								stepPx:         480,
								arrowTop:       28,
								bleedUnderRail: true,
							}, scroll, colors, func() {
								ui.For(visibleCredits, func(ic indexedCredit) int { return ic.idx }, func(ic indexedCredit) {
									item := ic.item
									monogram := detailMonogram(item.name)

									var profileSig *ui.Signal[artworkSlot]
									if item.profileKey != "" {
										profileSig = w.shelfArtwork(viewCtx, castKey, ic.idx, func() float32 { return 96 + 20 }, item.profileKey)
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
										// 88×88 Circular Actor Portrait (real TMDB headshot or neutral borderless monogram fallback)
										renderMonogram := func() {
											ui.Text(monogram).Style(
												s.FontSize(26),
												s.FontWeight(s.Medium),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
											)
										}
										ui.Box().
											Role(ui.RoleNone).
											Style(
												s.Position(s.Relative),
												s.Width(88),
												s.Height(88),
												s.Radius(44),
												s.Overflow(s.Clip),
												s.Align(s.Center),
												s.Justify(s.Center),
												s.Dynamic(func() s.Attr {
													sc := colors()
													if sc.Dark {
														return s.Background(sc.TileSurface)
													}
													return s.Background(sc.MutedBg)
												}),
											).Children(func() {
											if profileSig != nil {
												ui.Show(func() bool { return profileSig.Get().Ready() }, func() {
													ui.Image(func() ui.ImageSource { return profileSig.Get().bmp }).
														Fit(ui.Cover).
														Style(s.Position(s.Absolute), s.Insets(0))
												}, func() {
													ui.Show(func() bool { return profileSig.Get().Loading() }, func() {
														renderDetailArtworkShimmerOverlay(44, colors)
													}, renderMonogram)
												})
											} else {
												renderMonogram()
											}
										})

										ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(3)).Children(func() {
											ui.Text(item.name).Style(
												s.Width(s.Fill),
												s.FontWeight(s.Semibold),
												s.LineHeight(1.30),
												s.MaxLines(2),
												s.Ellipsis("…"),
												s.TextAlign(s.Center),
												s.Dynamic(func() s.Attr {
													fs := float32(13)
													if tk := w.layoutTokens(); tk.BigScreen {
														fs = tk.Type.CardTitle
													}
													return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
												}),
											)
											if item.subtitle != "" {
												ui.Text(item.subtitle).Style(
													s.Width(s.Fill),
													s.LineHeight(1.30),
													s.MaxLines(2),
													s.Ellipsis("…"),
													s.TextAlign(s.Center),
													s.Dynamic(func() s.Attr {
														fs := float32(12)
														if tk := w.layoutTokens(); tk.BigScreen {
															fs = tk.Type.Meta
														}
														return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
													}),
												)
											}
										})
									})
								})
							})
						})
					}
				} else if view.loading {
					renderDetailCastSkeleton(colors)
				}
			})

			// 5. Plugin Detail Sections & Stills Gallery (flush-left at 28 DIP)
			ui.Dynamic(func() {
				state := visiblePresentation()
				det := state.detail
				slots := w.pluginSlots()
				evalCtx := w.detailEvalCtx(det)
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
						s.Dynamic(func() s.Attr {
							return s.Of(s.Gap(w.mediaSectionGap()), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
						}),
					).Children(func() {
						for _, section := range sections {
							w.renderPluginDetail(viewCtx, section, colors)
						}
					})
				}
			})

			stillsView := ui.NewMemoFunc(func() detailStills {
				det, season := activeDetail()
				stills := det.Stills
				if len(stills) == 0 && det.Kind == MediaMovie && !det.Live && det.BackdropKey != "" && det.BackdropKey != det.PosterKey {
					// Older library entries only kept the primary landscape image.
					stills = []string{det.BackdropKey}
				}
				return detailStills{detailShelfKey("stills", det.ID, season), visiblePresentation().locale, stills}
			}, func(a, b detailStills) bool {
				return a.key == b.key && a.locale == b.locale && slices.Equal(a.keys, b.keys)
			})
			ui.Dynamic(func() {
				view := stillsView.Get()
				stillsKey, stills := view.key, view.keys
				if len(stills) > 0 {
					const detailStillsShelfPageSize = 12
					stillsLimit := ui.NewSignal(min(len(stills), detailStillsShelfPageSize))
					stillsScroll := w.scrollFor("shelf:" + stillsKey)
					if len(stills) > detailStillsShelfPageSize {
						ui.Watch(func() bool {
							if stillsLimit.Get() >= len(stills) {
								return false
							}
							maxX := stillsScroll.MaxX()
							return maxX > 0 && stillsScroll.X() >= maxX-360
						}, func(nearEnd, _ bool) {
							if nearEnd {
								if cur := stillsLimit.Peek(); cur < len(stills) {
									stillsLimit.Set(min(cur+detailStillsShelfPageSize, len(stills)))
								}
							}
						})
					}
					type indexedStill struct {
						idx int
						key string
					}
					visibleStills := func() []indexedStill {
						n := min(stillsLimit.Get(), len(stills))
						out := make([]indexedStill, n)
						for i := range n {
							out[i] = indexedStill{idx: i, key: stills[i]}
						}
						return out
					}
					ui.Column().Style(
						s.Width(s.Fill),
						s.Gap(12),
						s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
					).Children(func() {
						w.sectionHeader(i18n.T("welcome.detail.stills"), len(stills), "", nil, colors)
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:            stillsKey,
							label:          "Detail Stills Row",
							gap:            14,
							stepPx:         480,
							arrowTop:       48,
							bleedUnderRail: true,
						}, scroll, colors, func() {
							ui.For(visibleStills, func(st indexedStill) int { return st.idx }, func(st indexedStill) {
								idx, key := st.idx, st.key
								stSig := w.shelfArtwork(viewCtx, stillsKey, idx, func() float32 {
									if isCompactLayout() {
										return 204 + 14
									}
									return 228 + 14
								}, key)
								w.tvButton(fmt.Sprintf("still:%d", idx), func() { w.gallery.show(stills, idx) }).
									Label(fmt.Sprintf("Still %d", idx+1)).
									Tooltip(i18n.T("welcome.detail.previewStill")).
									Style(
										s.Cursor(s.CursorPointer), s.Padding(0),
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
									ui.Show(func() bool { return stSig.Get().Ready() }, func() {
										ui.Image(func() ui.ImageSource { return stSig.Get().bmp }).
											Fit(ui.Cover).
											Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
									}, func() {
										ui.Show(func() bool { return stSig.Get().Loading() }, func() {
											renderDetailArtworkShimmerOverlay(10, colors)
										}, func() {
											welcomeLineIcon("film", 22, 1.5, studio.SubtleIconColor)
										})
									})
								})
							})
						})
					})
				}
			})

			ui.Dynamic(func() {
				det, _ := activeDetail()
				reviews.render(w, viewCtx, det, colors)
			})
			w.renderSimilarTitles(sizes.ctx, activeDetail, func() uint64 { return renderRevision.Get().data }, similarTitles, colors)

			ui.Dynamic(func() {
				det, season := activeDetail()
				_, platformOnly := tabsFor(visiblePresentation().detail)
				w.renderDetailFooter(det, season, sizes, platformOnly, catalog.isInitialLoading(), colors)
			})
		}, func() {
			emptystate.Render(emptystate.Config{
				Label:        "Detail Missing Card",
				FillHeight:   true,
				Style:        s.MinHeight(s.Percent(100)),
				Illustration: emptystate.MediaIllustration(),
				Title:        i18n.T("welcome.detail.notFound"),
				Colors:       studio.EmptyStatePalette(colors),
			})
		})
	}
	view.Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.Of(s.Gap(w.mediaSectionGap()), s.Padding(0, 0, w.pageBottomPadding(), 0))
			}),
			s.Dynamic(func() s.Attr {
				// Keep the current offset reachable when the next season has
				// fewer sections. Release the extra space as the user scrolls up.
				if y := seasonOffset.Get(); y > 0 {
					return s.MinHeight(viewport.Get().Height + min(y, scroll.Y()))
				}
				return s.Attr{}
			}),
		).Children(content)
	})
}

func (w *WelcomeWindow) renderEpisodeCard(det *MediaDetail, ep Episode, stillSig *ui.Signal[artworkSlot], colors func() studio.Colors) {
	w.renderEpisodeCardSized(det, ep, stillSig, false, false, colors)
}

func (w *WelcomeWindow) renderEpisodeCardSized(det *MediaDetail, ep Episode, stillSig *ui.Signal[artworkSlot], fillWidth, scraping bool, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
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
	if ep.unavailable {
		renderUnavailableSpecial(ep, true, colors, cardWidthAttr)
		return
	}

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			cardWidthAttr,
		).Children(func() {
		var epBtn ui.Element
		play := func() {
			w.capturePlayerLaunchOrigin(epBtn, 12)
			w.playEpisode(&ep)
		}
		epBtn = ui.ButtonBase().
			FocusRing(false).
			Label(epCode + " " + epTitle).
			Busy(func() bool { return stillSig.Get().Loading() }).
			OnFocus(focused.Set).
			OnClick(play)
		w.registerFocusElement(w.currentFocusScope(), "episode:"+epCode, epBtn, false, play)
		epBtn.ContextMenu(w.episodeContextMenu(det, ep, epCode, play)).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.Gap(8),
				s.Cursor(s.CursorPointer),
				ui.Animate(detailCardTransition),
				s.Dynamic(func() s.Attr {
					return studio.BigScreenFocusCardLiftAttr(w.layoutTokens(), focused.Get())
				}),
			).Children(func() {
			// 16:9 Still Thumbnail Box
			ui.Box().
				Role(ui.RoleNone).
				Label("Episode Thumb "+epCode).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(detailCardTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						if tk.BigScreen && focused.Get() {
							return s.Of(
								s.Radius(tk.Card.Radius),
								s.BorderWidth(0),
								s.Background(sc.TileSurface),
								studio.BigScreenFocusShadow(sc, tk),
							)
						}
						if hovered.Get() || focused.Get() {
							return s.Of(
								s.Radius(tk.Card.Radius),
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Y(-2),
								s.Shadow(s.BoxShadow{Y: 8, Blur: 20, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Radius(tk.Card.Radius),
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return stillSig.Get().Ready() }, func() {
					ui.Image(func() ui.ImageSource { return stillSig.Get().bmp }).
						Fit(ui.Cover).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					ui.Show(func() bool { return stillSig.Get().Loading() }, func() {
						renderDetailArtworkShimmerOverlay(11, colors)
					}, func() {
						if scraping {
							detailShimmerBox("", 11, false, true, colors, s.Position(s.Absolute), s.Insets(0)).PassThrough(true)
						}
						ui.Text(epCode).Role(ui.RoleNone).Style(
							s.Position(s.Relative),
							s.ZIndex(1),
							s.FontSize(22),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					})
				})
				// Keep the fallback visible while the actual episode still downloads.
				ui.Show(func() bool { return stillSig.Get().Ready() && stillSig.Get().Loading() }, func() {
					ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(8), s.Right(8),
						s.ZIndex(2), s.Radius(12), s.Padding(4), s.Dynamic(func() s.Attr { return s.Background(colors().TileSurface) })).
						Children(func() { artworkSpinner(16) })
				})

				// Subtle bottom gradient scrim (only rendered when still artwork is loaded)
				ui.Show(func() bool { return stillSig.Get().Ready() }, func() {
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

				// Center Liquid Glass play indicator (clicking directly launches the player)
				w.renderCardPlayOverlay("Episode Play Overlay "+epCode, hovered.Get, 38)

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

				if ep.Watched {
					renderCardWatchedBadge("Episode Watched Badge "+epCode, 7, 7)
				}

				// Bottom-right runtime pill
				if ep.Runtime > 0 {
					bottomInset := float32(7)
					if progressPct > 0 {
						bottomInset = 10
					}
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(7),
							s.Bottom(bottomInset),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
						).Children(func() {
						ui.Text(model.FormatVideoTime(ep.Runtime.Seconds(), false)).Style(
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
							s.Dynamic(func() s.Attr {
								if tk := w.layoutTokens(); tk.BigScreen {
									return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
								}
								return s.FontSize(10)
							}),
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

				studio.RenderBigScreenFocusRingOverlay(
					func() bool { return w.isBigScreen() && focused.Get() },
					func() float32 { return w.layoutTokens().Card.Radius },
					colors,
				)
			})

			// Fixed-height Title + 2-Line Overview slot below thumbnail (flush-left, zero CLS across episodes)
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(4)).Children(func() {
				ui.Text(epHeadline).
					Role(ui.RoleNone).
					Label("Episode Title "+epCode).
					Style(
						s.Width(s.Fill),
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(13.5)
							if tk := w.layoutTokens(); tk.BigScreen {
								fs = tk.Type.CardTitle
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
						}),
					)
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.Overflow(s.Clip),
						s.Align(s.Start),
						s.Justify(s.Start),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.Height(48)
							}
							return s.Height(34)
						}),
					).
					Children(func() {
						if ov := strings.TrimSpace(ep.Overview); ov != "" {
							ui.Text(ov).Style(
								s.Width(s.Fill),
								s.LineHeight(1.42),
								s.MaxLines(2),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									fs := float32(12)
									if tk := w.layoutTokens(); tk.BigScreen {
										fs = tk.Type.Meta
									}
									return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
								}),
							)
						} else if scraping {
							ui.Column().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6), s.Padding(2, 0, 0, 0)).Children(func() {
								detailShimmerBox("", 4, false, false, colors, s.Width(s.Percent(90)), s.Height(10))
								detailShimmerBox("", 4, false, false, colors, s.Width(s.Percent(62)), s.Height(10))
							})
						}
					})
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
	if ep, ok := detailSelectedEpisode(det, activeSeason, w.episodeRoute.Peek()); ok && (ep.PlayURL != "" || len(ep.Versions) > 0) {
		w.playEpisode(ep)
		return
	}
	selVer := w.detailVersion.Peek()
	for _, v := range det.Versions {
		if v.ID == selVer && v.PlayURL != "" {
			raw := v.PlayURL
			if !v.Automatic {
				raw = model.PinPlaybackSource(raw)
			}
			w.playURL(raw)
			return
		}
	}
	if selVer != "" {
		w.showSelectedSourceUnavailable()
		return
	}
	if det.PlayURL != "" {
		w.playURL(det.PlayURL)
		return
	}
	for _, v := range det.Versions {
		if v.PlayURL != "" {
			w.playURL(v.PlayURL)
			return
		}
	}
	if activeSeason != nil && len(activeSeason.Episodes) > 0 {
		w.playEpisode(&activeSeason.Episodes[0])
		return
	}
	if len(det.Seasons) > 0 && len(det.Seasons[0].Episodes) > 0 {
		w.playEpisode(&det.Seasons[0].Episodes[0])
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

	posterSig := w.loadCardArtwork(viewCtx, cand.PosterURL)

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
			ui.Show(func() bool { return posterSig.Get().Ready() }, func() {
				ui.Image(func() ui.ImageSource { return posterSig.Get().bmp }).
					Fit(ui.Cover).
					Style(s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				ui.Show(func() bool { return posterSig.Get().Loading() }, func() {
					artworkSpinner(16)
				}, func() {
					welcomeLineIcon("film", 18, 1.5, studio.SubtleIconColor)
				})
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
			FocusRing(false).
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
