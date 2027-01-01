package welcome

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type detailFooterField struct {
	label    string
	value    string
	breakAll bool
	subtle   bool
}

func detailWorkFooterFields(det *MediaDetail, season *Season) []detailFooterField {
	var fields []detailFooterField
	if title := strings.TrimSpace(det.OriginalTitle); title != strings.TrimSpace(det.Title) {
		fields = append(fields, detailFooterField{label: i18n.T("welcome.detail.infoOriginalTitle"), value: title})
	}
	if season != nil && strings.TrimSpace(season.AirDate) != "" {
		fields = append(fields, detailFooterField{label: i18n.T("welcome.detail.infoAirDate"), value: season.AirDate})
	} else if det.Year > 0 {
		fields = append(fields, detailFooterField{label: i18n.T("welcome.library.facetYear"), value: strconv.Itoa(det.Year)})
	}

	var genres, regions, ratings []string
	for _, raw := range det.Genres {
		if genre := detailGenreLabel(raw); genre != "" && !slices.Contains(genres, genre) {
			genres = append(genres, genre)
		}
	}
	for _, raw := range det.Countries {
		if region := localizeLibraryRegion(raw); region != "" && !slices.Contains(regions, region) {
			regions = append(regions, region)
		}
	}
	for _, rating := range resolveDisplayRatings(det.Rating, det.Ratings, effectiveExternalIDs(det), false) {
		tag, score, _, _ := ratingBadgeVisual(rating)
		ratings = append(ratings, firstNonEmptyStr(ratingPlatformName(rating.Source), tag)+" "+score)
	}
	fields = append(fields,
		detailFooterField{label: i18n.T("welcome.library.facetGenre"), value: strings.Join(genres, " · ")},
		detailFooterField{label: i18n.T("welcome.library.facetRegion"), value: strings.Join(regions, " / ")},
		detailFooterField{label: i18n.T("welcome.library.facetRating"), value: strings.Join(ratings, " · ")},
		detailFooterField{label: i18n.T("welcome.detail.roleDirector"), value: strings.Join(det.Directors, " · ")},
		detailFooterField{label: i18n.T("welcome.detail.infoCreator"), value: det.Creator},
		detailFooterField{label: i18n.T("welcome.detail.infoPlatform"), value: platformDisplayName(det.Platform)},
	)
	if det.Kind != MediaVideo && strings.TrimSpace(det.Status) != "" {
		if status := detailStatusLabel(det); status != i18n.T("welcome.nav.series") && status != i18n.T("welcome.nav.movies") {
			fields = append(fields, detailFooterField{label: i18n.T("win.inspector.tab.status"), value: status})
		}
	}
	if season != nil && (season.NextCursor == "" || season.EpisodeCount > 0) {
		if regular, specials := season.episodeCounts(); regular+specials > 0 || season.EpisodeCount > 0 {
			count := max(season.EpisodeCount, regular+specials)
			fields = append(fields, detailFooterField{label: i18n.T("welcome.detail.infoEpisodeCount"), value: strconv.Itoa(count)})
		}
	}
	return availableDetailFooterFields(fields)
}

func (w *WelcomeWindow) detailPlaybackFooterFields(det *MediaDetail, season *Season, sizes *versionSizes) (fields, fileFields []detailFooterField) {
	choices, series := catalogVersionChoices(det, season)
	selectedKey := w.detailVersion.Get()
	if series {
		selectedKey = w.episodeRoute.Get()
	}
	selected := choices[0]
	for _, version := range choices[1:] {
		if catalogChoiceKey(version, series) == selectedKey {
			selected = version
			break
		}
	}
	var ep *Episode
	if series {
		ep, _ = detailSelectedEpisode(det, season, selectedKey)
		if selected.Automatic && selectedKey != "" {
			var available bool
			selected, available = episodeRouteVersion(ep, selectedKey)
			if !available {
				return nil, nil
			}
		}
	}

	online := catalogMediaID(det.ID)
	if online && selected.PlayURL == "" {
		return nil, nil
	}

	runtime := selected.Duration
	if runtime <= 0 && ep != nil {
		runtime = ep.Runtime
	}
	if runtime <= 0 {
		runtime = detailEffectiveRuntime(det)
	}
	size := ""
	if selected.Size > 0 {
		size = formatBytes(selected.Size)
	} else if selected.Automatic && len(det.Versions) < 2 && det.FileSize > 0 {
		size = formatBytes(det.FileSize)
	} else if online || len(choices) > 2 {
		if label := sizes.label(selected.ID).Get(); label != "…" && label != "—" {
			size = label
		}
	}

	sourceID, sourceName, sourceKind := selected.SourceID, selected.SourceName, selected.SourceKind
	if sourceID == "" || sourceID == det.SourceID {
		sourceID = firstNonEmptyStr(sourceID, det.SourceID)
		sourceName = firstNonEmptyStr(sourceName, det.SourceName)
		if sourceKind == "" {
			sourceKind = det.SourceKind
		}
	}
	if sourceID != "" && (sourceName == "" || sourceKind == "") {
		if src, ok := w.findSource(sourceID); ok {
			sourceName = firstNonEmptyStr(sourceName, src.Name)
			if sourceKind == "" {
				sourceKind = src.Kind
			}
		}
	}
	sourceType := sourceKindBadgeLabel(sourceKind)
	switch sourceKind {
	case SourceLocal:
		sourceType = i18n.T("welcome.badge.local")
	case SourcePlugin:
		sourceType = i18n.T("menu.plugin")
	}
	sourceName = strings.TrimSpace(sourceName)
	if sourceName == "" {
		sourceName = sourceType
	} else if sourceType != "" && !strings.EqualFold(sourceName, sourceType) {
		sourceName += " · " + sourceType
	}
	versionName := ""
	if !selected.Automatic || selected.PlayURL != "" && (online || len(choices) > 2) {
		versionName = selected.Label
		if selected.IsLocalCopy {
			versionName = firstNonEmptyStr(versionName, i18n.T("welcome.badge.offline"))
		}
	}
	episodeLabel := ""
	if ep != nil {
		switch {
		case ep.SeasonNum > 0 && ep.EpisodeNum > 0:
			episodeLabel = i18n.Tf("welcome.detail.playEpisode", map[string]any{"season": ep.SeasonNum, "episode": ep.EpisodeNum})
		case ep.EpisodeNum > 0:
			episodeLabel = i18n.Tf("player.specialEpisode", map[string]any{"episode": ep.EpisodeNum})
		default:
			episodeLabel = ep.Title
		}
	}

	fullPath := selected.Path
	codecs := ""
	if selected.Automatic && ep != nil {
		fullPath = firstNonEmptyStr(fullPath, ep.RemotePath)
		if selected.VideoCodec == "" && selected.AudioCodec == "" {
			codecs = ep.CodecSummary
		}
	}
	if selected.Automatic && len(det.Versions) < 2 {
		fullPath = firstNonEmptyStr(fullPath, det.RemotePath)
		selected.Resolution = firstNonEmptyStr(selected.Resolution, det.Resolution)
		if firstNonEmptyStr(selected.VideoCodec, selected.AudioCodec, codecs) == "" {
			codecs = det.CodecSummary
		}
		if strings.TrimSpace(codecs) == "" {
			selected.HDRFormat = firstNonEmptyStr(selected.HDRFormat, det.HDRFormat)
			selected.AudioCodec = firstNonEmptyStr(selected.AudioCodec, det.AudioFormat)
		}
	}
	fileName, folder := "", ""
	fullPath = strings.ReplaceAll(strings.TrimSpace(fullPath), "\\", "/")
	// Online routes carry provider IDs rather than file paths.
	if fullPath != "" && !strings.Contains(fullPath, "://") && (!online || isIndexedVersion(selected)) {
		fileName = path.Base(fullPath)
		if dir := path.Dir(fullPath); dir != "." {
			folder = dir
		}
	}
	fields = []detailFooterField{
		{label: i18n.T("welcome.detail.infoSource"), value: sourceName},
		{label: i18n.T("welcome.detail.infoVersion"), value: versionName},
		{label: i18n.T("welcome.detail.infoEpisode"), value: episodeLabel},
		{label: i18n.T("win.inspector.duration"), value: detailFooterRuntime(runtime)},
		{label: i18n.T("win.inspector.resolution"), value: selected.Resolution},
		{label: i18n.T("win.inspector.hdrFormat"), value: selected.HDRFormat},
		{label: i18n.T("win.inspector.videoCodec"), value: selected.VideoCodec},
		{label: i18n.T("win.inspector.audioCodec"), value: selected.AudioCodec},
		{label: i18n.T("welcome.detail.infoCodecs"), value: codecs},
		{label: i18n.T("win.inspector.fileSize"), value: size},
	}
	fileFields = []detailFooterField{
		{label: i18n.T("welcome.detail.infoFileName"), value: fileName, breakAll: true},
		{label: i18n.T("welcome.sourceForm.localPath"), value: folder, breakAll: true, subtle: true},
	}
	return availableDetailFooterFields(fields), availableDetailFooterFields(fileFields)
}

func availableDetailFooterFields(fields []detailFooterField) []detailFooterField {
	return slices.DeleteFunc(fields, func(field detailFooterField) bool {
		return strings.TrimSpace(field.value) == ""
	})
}

func detailFooterRuntime(runtime time.Duration) string {
	if runtime >= time.Second && runtime < time.Minute {
		return model.FormatVideoTime(runtime.Seconds(), false)
	}
	return detailFormatRuntime(runtime)
}

func (w *WelcomeWindow) renderDetailFooter(det *MediaDetail, season *Season, sizes *versionSizes, platformOnly, initialLoading bool, colors func() studio.Colors) {
	work := detailWorkFooterFields(det, season)
	var playback, file []detailFooterField
	if !platformOnly {
		playback, file = w.detailPlaybackFooterFields(det, season, sizes)
	}
	if len(playback) == 0 {
		if duration := detailFooterRuntime(detailEffectiveRuntime(det)); duration != "" {
			work = append(work, detailFooterField{label: i18n.T("win.inspector.duration"), value: duration})
		}
	}
	if len(work)+len(playback)+len(file) == 0 {
		if initialLoading && !platformOnly {
			renderDetailFooterSkeleton(colors)
		}
		return
	}

	ui.Column().Role(ui.RoleNone).Style(
		s.Width(s.Fill),
		s.Align(s.Start),
		s.Dynamic(func() s.Attr {
			gap := float32(22)
			if w.layoutTokens().BigScreen {
				gap = 28
			}
			return s.Of(
				s.Gap(gap),
				s.Padding(4, homePagePadRight(), 0, homePagePadLeft()),
			)
		}),
	).Children(func() {
		ui.Box().Role(ui.RoleNone).Style(
			s.Width(s.Fill),
			s.Height(1),
			s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
		)
		if len(work) > 0 {
			w.renderDetailFooterSection("Detail Work Footer", i18n.T("welcome.detail.infoTitle"), work, nil, colors)
		}
		if len(playback)+len(file) > 0 {
			w.renderDetailFooterSection("Detail File Footer", i18n.T("welcome.detail.infoPlayback"), playback, file, colors)
		}
	})
}

func (w *WelcomeWindow) renderDetailFooterSection(label, title string, fields, fileFields []detailFooterField, colors func() studio.Colors) {
	renderField := func(field detailFooterField) {
		ui.Column().Role(ui.RoleNone).Style(
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Align(s.Start),
			s.Gap(2),
		).Children(func() {
			ui.Text(field.label).Role(ui.RoleNone).Style(
				s.Width(s.Fill),
				s.TextAlign(s.Start),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					fs := float32(11.5)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.Badge
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
				}),
			)
			valStyle := []s.Attr{
				s.Width(s.Fill),
				s.TextAlign(s.Start),
				s.LineHeight(1.42),
				s.FontFeatures("tnum"),
				s.FontWeight(s.Regular),
				s.Dynamic(func() s.Attr {
					sc := colors()
					tk := w.layoutTokens()
					fs := float32(13)
					color := sc.TextPrimary
					if field.subtle {
						fs = 12.5
						color = sc.TextSecondary
					}
					if tk.BigScreen {
						fs = tk.Type.Meta
						if field.subtle {
							fs = tk.Type.Badge
						}
					}
					return s.Of(s.FontSize(fs), s.TextColor(color))
				}),
			}
			if field.breakAll {
				valStyle = append(valStyle, s.BreakAll(true))
			}
			ui.Text(field.value).Role(ui.RoleNone).Style(valStyle...)
		})
	}

	ui.Column().Label(label).Role(ui.RoleNone).Style(
		s.Width(s.Fill),
		s.Align(s.Start),
		s.Dynamic(func() s.Attr {
			if w.layoutTokens().BigScreen {
				return s.Gap(14)
			}
			return s.Gap(12)
		}),
	).Children(func() {
		w.sectionHeader(title, 0, "", nil, colors)
		if len(fields) > 0 {
			ui.Box().Role(ui.RoleNone).Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					if w.layoutTokens().BigScreen {
						return s.Of(s.GapX(28), s.GapY(14), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(220))))
					}
					if isCompactLayout() {
						return s.Of(s.GapX(16), s.GapY(10), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(128))))
					}
					return s.Of(s.GapX(24), s.GapY(12), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(180))))
				}),
			).Children(func() {
				for _, field := range fields {
					renderField(field)
				}
			})
		}
		if len(fileFields) > 0 {
			ui.Column().Role(ui.RoleNone).Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					if w.layoutTokens().BigScreen {
						return s.Gap(12)
					}
					return s.Gap(10)
				}),
			).Children(func() {
				for _, field := range fileFields {
					renderField(field)
				}
			})
		}
	})
}
