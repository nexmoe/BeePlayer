package welcome

import (
	"context"
	"fmt"
	"html"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var spotlightExpandTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 240 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	Width:   true,
	Colors:  true,
	Opacity: true,
	Radius:  true,
	Shadow:  true,
	Pose:    true,
}

// spotlightSurfaceTransition animates visual surface properties (colors, radius, shadow)
// on an inner fill child of an expanding spotlight card without re-animating Width or Position,
// preventing double-spring lag between the outer card frame and its inner artwork surface.
var spotlightSurfaceTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 240 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	Colors:  true,
	Opacity: true,
	Radius:  true,
	Shadow:  true,
}

var spotlightOverlayFadeTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 150 * time.Millisecond,
		Ease:     ui.EaseOut,
	},
	ExitDuration: 100 * time.Millisecond,
	Opacity:      true,
}

var (
	continueSECodeRe     = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(\/\\])s(\d{1,3})[ ._\-]*e(\d{1,4})(?:[vV]\d+)?(?:$|[^0-9])`)
	continueCrossCodeRe  = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(\/\\])(\d{1,2})x(\d{1,4})(?:$|[^0-9])`)
	continueZHSeasonEpRe = regexp.MustCompile(`第\s*(\d{1,3})\s*[季部][^\d\n]{0,8}第\s*(\d{1,4})\s*[集话話]`)
	continueSeasonDirRe  = regexp.MustCompile(`(?i)(?:^|[/\\])(?:season[ ._\-]*|s)(\d{1,3})[/\\]|(?:^|[/\\])第\s*(\d{1,3})\s*[季部][/\\]`)
	continueEpOnlyRe     = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(\/\\])(?:ep|e)[ ._\-]*(\d{1,4})(?:$|[^0-9])|第\s*(\d{1,4})\s*[集话話]`)
)

func parseContinueEpisodeCode(code string) (season, episode int, ok bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return 0, 0, false
	}
	if m := continueSECodeRe.FindStringSubmatch(code); m != nil {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && eNum > 0 {
			return sNum, eNum, true
		}
	}
	if m := continueCrossCodeRe.FindStringSubmatch(code); m != nil {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && eNum > 0 {
			return sNum, eNum, true
		}
	}
	if m := continueZHSeasonEpRe.FindStringSubmatch(code); m != nil {
		sNum, err1 := strconv.Atoi(m[1])
		eNum, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && eNum > 0 {
			return sNum, eNum, true
		}
	}
	return 0, 0, false
}

func parseContinueEpisodeFromText(raw string) (season, episode int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, 0, false
	}
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		if decoded, err := url.PathUnescape(u.Path); err == nil && decoded != "" {
			raw = decoded
		} else {
			raw = u.Path
		}
	}
	if sNum, eNum, parsed := parseContinueEpisodeCode(raw); parsed {
		return sNum, eNum, true
	}
	if dm := continueSeasonDirRe.FindStringSubmatch(raw); dm != nil {
		sStr := dm[1]
		if sStr == "" {
			sStr = dm[2]
		}
		if sNum, err := strconv.Atoi(sStr); err == nil {
			if em := continueEpOnlyRe.FindStringSubmatch(raw); em != nil {
				eStr := em[1]
				if eStr == "" {
					eStr = em[2]
				}
				if eNum, err := strconv.Atoi(eStr); err == nil && eNum > 0 {
					return sNum, eNum, true
				}
			}
		}
	}
	return 0, 0, false
}

func continueDetailEpisode(item ContinueItem, det *MediaDetail) *Episode {
	if det == nil || item.EpisodeID == "" {
		return nil
	}
	if ep := det.ResumeEpisode; ep != nil && ep.ID == item.EpisodeID {
		return ep
	}
	for _, season := range det.Seasons {
		if i := slices.IndexFunc(season.Episodes, func(ep Episode) bool { return ep.ID == item.EpisodeID }); i >= 0 {
			return &season.Episodes[i]
		}
	}
	return nil
}

func resolveContinueSeasonEpisode(item ContinueItem, det *MediaDetail) (season, episode int, ok bool) {
	if item.EpisodeNum > 0 {
		return item.SeasonNum, item.EpisodeNum, true
	}
	if ep := continueDetailEpisode(item, det); ep != nil && ep.EpisodeNum > 0 {
		return ep.SeasonNum, ep.EpisodeNum, true
	}
	if sNum, eNum, parsed := parseContinueEpisodeCode(item.EpisodeCode); parsed {
		return sNum, eNum, true
	}
	if item.MediaID == "" {
		if sNum, eNum, parsed := parseContinueEpisodeFromText(item.URL); parsed {
			return sNum, eNum, true
		}
		if sNum, eNum, parsed := parseContinueEpisodeFromText(item.Title); parsed {
			return sNum, eNum, true
		}
	}
	return 0, 0, false
}

func continueSpotlightPlayLabel(item ContinueItem, det *MediaDetail) string {
	if ep := continueDetailEpisode(item, det); ep != nil {
		resume := *ep
		resume.Progress = item.Position
		return heroPlayLabel(item.Position, &resume)
	}
	if season, episode, ok := resolveContinueSeasonEpisode(item, nil); ok {
		return heroPlayLabel(item.Position, &Episode{SeasonNum: season, EpisodeNum: episode, Progress: item.Position})
	}
	return heroPlayLabel(item.Position, nil)
}

func formatContinueEpisodeLabel(season, episode int) string {
	if episode <= 0 {
		return ""
	}
	if season > 0 {
		return i18n.Tf("welcome.detail.playEpisode", map[string]any{
			"season":  season,
			"episode": episode,
		})
	}
	return i18n.Tf("player.specialEpisode", map[string]any{"episode": episode})
}

func continueEpisodeLabel(item ContinueItem, det *MediaDetail) string {
	if sNum, eNum, ok := resolveContinueSeasonEpisode(item, det); ok {
		return formatContinueEpisodeLabel(sNum, eNum)
	}
	return strings.TrimSpace(item.EpisodeCode)
}

func continueEpisodeSubtitle(item ContinueItem, det *MediaDetail, epLabel string) string {
	epTitle := strings.TrimSpace(item.Subtitle)
	if epTitle == "" && det != nil && item.EpisodeID != "" {
		for _, ssn := range det.Seasons {
			for _, ep := range ssn.Episodes {
				if ep.ID == item.EpisodeID {
					epTitle = strings.TrimSpace(ep.Title)
					break
				}
			}
		}
	}
	if epLabel == "" {
		return ""
	}
	if item.MediaID == "" {
		return epLabel
	}
	if epTitle == "" ||
		strings.EqualFold(epTitle, epLabel) ||
		strings.EqualFold(epTitle, strings.TrimSpace(item.EpisodeCode)) ||
		strings.EqualFold(epTitle, strings.TrimSpace(item.Title)) {
		return epLabel
	}
	if _, _, isRawCode := parseContinueEpisodeCode(epTitle); isRawCode && len(epTitle) <= 10 {
		return epLabel
	}
	return epLabel + " · " + epTitle
}

func continueSourceBadge(item ContinueItem) string {
	if name := strings.TrimSpace(item.SourceName); name != "" {
		return name
	}
	if badge := strings.TrimSpace(item.SourceBadge); badge != "" {
		return badge
	}
	if item.SourceKind == SourceLocal {
		return i18n.T("welcome.badge.local")
	}
	if item.SourceKind != "" {
		return sourceKindBadgeLabel(item.SourceKind)
	}
	return ""
}

func canonicalLocalPath(raw string) string {
	p, ok := localHistoryPath(raw)
	if !ok || p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	if eval, err := filepath.EvalSymlinks(clean); err == nil && eval != "" {
		return eval
	}
	return clean
}

func (w *WelcomeWindow) resolveHistoryMetadata(urls []string) map[string]HistoryMetadata {
	if len(urls) == 0 || w.deps.Library == nil {
		return nil
	}
	resolver, ok := w.deps.Library.(HistoryMetadataProvider)
	if !ok {
		return nil
	}
	return resolver.ResolveHistoryMetadata(urls)
}

func continuePlayingBadgeText(item ContinueItem) string {
	if !item.IsPlaying {
		return ""
	}
	if dev := item.PlayingDeviceSummary(); dev != "" {
		return i18n.Tf("welcome.badge.playingOn", map[string]any{"device": dev})
	}
	return i18n.T("welcome.badge.playing")
}

func continuePlayingTooltip(item ContinueItem) string {
	if !item.IsPlaying {
		return ""
	}
	if names := item.PlayingDeviceNames(); len(names) > 0 {
		return i18n.Tf("welcome.badge.playingOn", map[string]any{"device": strings.Join(names, ", ")})
	}
	return i18n.T("welcome.badge.playing")
}

func (w *WelcomeWindow) renderContinuePlayingPill(item ContinueItem, compact bool, maxW float32) {
	label := continuePlayingBadgeText(item)
	if label == "" {
		return
	}
	iconSz := float32(9)
	padV, padH := float32(3), float32(8)
	radius := float32(7)
	gap := float32(5)
	if compact {
		iconSz = 8
		padV, padH = 2, 6
		radius = 5
		gap = 4
	}
	attrs := []s.Attr{
		s.Padding(padV, padH),
		s.Radius(radius),
		s.Align(s.Center),
		s.Gap(gap),
		s.NoShrink(true),
		s.Background(studio.AccentBlue.Alpha(0.92)),
	}
	if maxW > 0 {
		attrs = append(attrs, s.MaxWidth(maxW))
	}
	row := ui.Row().
		Role(ui.RoleNone).
		PassThrough(true).
		Style(attrs...)
	if tip := continuePlayingTooltip(item); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				welcomeFilledPlayIcon(iconSz, func(bool) s.Color { return s.Hex("#FFFFFF") })
			})
		ui.Text(label).
			Role(ui.RoleNone).
			Label("Continue Playing "+item.Title).
			Style(
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextColor(s.Hex("#FFFFFF")),
				s.Dynamic(func() s.Attr {
					if tk := w.layoutTokens(); tk.BigScreen {
						return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
					}
					if compact {
						return s.Of(s.FontSize(10), s.FontWeight(s.Semibold))
					}
					return s.Of(s.FontSize(11), s.FontWeight(s.Semibold))
				}),
			)
	})
}

func shouldReplaceContinueItem(cur, cand ContinueItem) bool {
	if cand.IsPlaying != cur.IsPlaying {
		return cand.IsPlaying
	}
	if cand.IsPlaying && cur.IsPlaying {
		if cand.PlayingUpdatedAt.After(cur.PlayingUpdatedAt) {
			return true
		}
		if cur.PlayingUpdatedAt.After(cand.PlayingUpdatedAt) {
			return false
		}
	}
	if cand.LastPlayedAt.After(cur.LastPlayedAt) {
		return true
	}
	if cur.LastPlayedAt.After(cand.LastPlayedAt) {
		return false
	}
	return cur.IsNextUp && !cand.IsNextUp
}

func activeSessionsForHistoryEntry(sessions []ActivePlaybackSession, rawURL, localKey string) []ActivePlaybackSession {
	if len(sessions) == 0 {
		return nil
	}
	var matched []ActivePlaybackSession
	for _, sess := range sessions {
		if rawURL != "" && (sess.URL == rawURL || sess.MediaKey == rawURL) {
			matched = append(matched, sess)
			continue
		}
		if localKey != "" {
			if lp := canonicalLocalPath(sess.LocalPath); lp != "" && lp == localKey {
				matched = append(matched, sess)
				continue
			}
			if lp := canonicalLocalPath(sess.URL); lp != "" && lp == localKey {
				matched = append(matched, sess)
			}
		}
	}
	return matched
}

func applyActiveSessionsToContinueItem(ci *ContinueItem, sessions []ActivePlaybackSession) {
	for _, sess := range sessions {
		ci.IsPlaying = true
		ci.IsNextUp = false
		if sess.UpdatedAt.After(ci.PlayingUpdatedAt) {
			ci.PlayingUpdatedAt = sess.UpdatedAt
		}
		dev := ActivePlaybackDevice{
			DeviceID:        sess.DeviceID,
			DeviceName:      sess.DeviceName,
			Platform:        sess.Platform,
			IsCurrentDevice: sess.IsCurrentDevice,
			UpdatedAt:       sess.UpdatedAt,
		}
		exists := false
		for i := range ci.PlayingDevices {
			if ci.PlayingDevices[i].DeviceID == dev.DeviceID {
				exists = true
				if dev.UpdatedAt.After(ci.PlayingDevices[i].UpdatedAt) {
					ci.PlayingDevices[i] = dev
				}
				break
			}
		}
		if !exists {
			ci.PlayingDevices = append(ci.PlayingDevices, dev)
		}
	}
}

// mergedContinueItems combines unfinished local/network history entries and library
// Continue Watching / Next Up items sorted by most recently played, keeping only
// the most recently played entry per media item (e.g. one episode per series).
func (w *WelcomeWindow) mergedContinueItems() []ContinueItem {
	seenURL := make(map[string]struct{})
	seenLocal := make(map[string]struct{})
	indexByEpisode := make(map[string]int)
	indexByMedia := make(map[string]int)
	var items []ContinueItem

	recordItem := func(pos int, c ContinueItem, localKey string) {
		if c.URL != "" {
			seenURL[c.URL] = struct{}{}
		}
		if localKey != "" {
			seenLocal[localKey] = struct{}{}
		} else if lp := canonicalLocalPath(c.LocalPath); lp != "" {
			seenLocal[lp] = struct{}{}
		} else if lp := canonicalLocalPath(c.URL); lp != "" {
			seenLocal[lp] = struct{}{}
		}
		if c.EpisodeID != "" {
			indexByEpisode[c.EpisodeID] = pos
		}
		if c.MediaID != "" {
			indexByMedia[c.MediaID] = pos
		}
	}

	if w.deps.Library != nil {
		for _, c := range w.deps.Library.ContinueWatching() {
			if c.EpisodeID != "" {
				if pos, dup := indexByEpisode[c.EpisodeID]; dup {
					if shouldReplaceContinueItem(items[pos], c) {
						items[pos] = c
						recordItem(pos, c, "")
					}
					continue
				}
			}
			if c.MediaID != "" {
				if pos, dup := indexByMedia[c.MediaID]; dup {
					if shouldReplaceContinueItem(items[pos], c) {
						items[pos] = c
						recordItem(pos, c, "")
					}
					continue
				}
			}
			pos := len(items)
			items = append(items, c)
			recordItem(pos, c, "")
		}
	}

	var activeSessions []ActivePlaybackSession
	if provider, ok := w.deps.Library.(ActivePlaybackProvider); ok {
		activeSessions = provider.ActivePlaybacks()
	}

	recent := w.recentEntries()
	candURLs := make([]string, 0, len(recent))
	for _, e := range recent {
		localKey := canonicalLocalPath(e.URL)
		playing := len(activeSessionsForHistoryEntry(activeSessions, e.URL, localKey)) > 0
		if !playing {
			if e.Duration <= 0 || e.Progress <= 0 {
				continue
			}
			ratio := float64(e.Progress) / float64(e.Duration)
			if ratio < 0.02 || ratio >= 0.96 {
				continue
			}
		}
		if e.URL != "" {
			candURLs = append(candURLs, e.URL)
		}
	}
	resolvedMeta := w.resolveHistoryMetadata(candURLs)

	for _, e := range recent {
		if _, dup := seenURL[e.URL]; dup {
			continue
		}
		localKey := canonicalLocalPath(e.URL)
		if localKey != "" {
			if _, dup := seenLocal[localKey]; dup {
				continue
			}
		}
		matchedActive := activeSessionsForHistoryEntry(activeSessions, e.URL, localKey)
		if len(matchedActive) == 0 {
			if e.Duration <= 0 || e.Progress <= 0 {
				continue
			}
			ratio := float64(e.Progress) / float64(e.Duration)
			if ratio < 0.02 || ratio >= 0.96 {
				continue
			}
		}
		replaceIdx := -1
		meta, hasMeta := resolvedMeta[e.URL]
		if meta.HideFromContinue && len(matchedActive) == 0 {
			continue
		}
		if hasMeta {
			if meta.PlayURL != "" {
				if _, dup := seenURL[meta.PlayURL]; dup {
					continue
				}
			}
			if meta.EpisodeID != "" {
				if pos, dup := indexByEpisode[meta.EpisodeID]; dup {
					if !items[pos].IsNextUp || items[pos].LastPlayedAt.After(e.Date) {
						continue
					}
					replaceIdx = pos
				}
			}
			if replaceIdx < 0 && meta.MediaID != "" {
				if pos, dup := indexByMedia[meta.MediaID]; dup {
					if !e.Date.After(items[pos].LastPlayedAt) {
						continue
					}
					replaceIdx = pos
				}
			}
		}

		badge := i18n.T("welcome.badge.local")
		kind := SourceLocal
		if e.IsNetwork {
			badge = i18n.T("welcome.badge.network")
			kind = SourceWebDAV
		}
		rem := e.Duration - e.Progress
		if rem < 0 {
			rem = 0
		}
		ci := ContinueItem{
			ID:           "hist:" + e.URL,
			Title:        e.Name,
			Subtitle:     formatRecentHint(e),
			URL:          e.URL,
			LocalPath:    localKey,
			SourceKind:   kind,
			SourceBadge:  badge,
			Position:     e.Progress,
			Duration:     e.Duration,
			Remaining:    rem,
			LastPlayedAt: e.Date,
			IsLocal:      !e.IsNetwork,
			IsNetwork:    e.IsNetwork,
		}
		if hasMeta && meta.MediaID != "" {
			ci.MediaID = meta.MediaID
			ci.EpisodeID = meta.EpisodeID
			if strings.TrimSpace(meta.Title) != "" {
				ci.Title = meta.Title
			}
			ci.Subtitle = meta.Subtitle
			ci.SeasonNum = meta.SeasonNum
			ci.EpisodeNum = meta.EpisodeNum
			ci.EpisodeCode = meta.EpisodeCode
			ci.PosterKey = meta.PosterKey
			ci.BackdropKey = meta.BackdropKey
			ci.EpisodeStillKey = meta.EpisodeStillKey
			ci.SourceID = meta.SourceID
			ci.SourceName = meta.SourceName
			ci.SourceBadge = ""
			if meta.SourceKind != "" {
				ci.SourceKind = meta.SourceKind
			}
			if meta.PlayURL != "" {
				ci.URL = meta.PlayURL
			}
		}
		if len(matchedActive) > 0 {
			applyActiveSessionsToContinueItem(&ci, matchedActive)
		}
		if replaceIdx >= 0 {
			items[replaceIdx] = ci
			recordItem(replaceIdx, ci, localKey)
			seenURL[e.URL] = struct{}{}
			continue
		}
		pos := len(items)
		items = append(items, ci)
		recordItem(pos, ci, localKey)
		seenURL[e.URL] = struct{}{}
	}

	slices.SortStableFunc(items, func(a, b ContinueItem) int {
		if a.IsPlaying != b.IsPlaying {
			if a.IsPlaying {
				return -1
			}
			return 1
		}
		if a.IsPlaying && b.IsPlaying {
			if a.PlayingUpdatedAt.After(b.PlayingUpdatedAt) {
				return -1
			}
			if b.PlayingUpdatedAt.After(a.PlayingUpdatedAt) {
				return 1
			}
		}
		if a.LastPlayedAt.After(b.LastPlayedAt) {
			return -1
		}
		if b.LastPlayedAt.After(a.LastPlayedAt) {
			return 1
		}
		return 0
	})
	return items
}

func countNonVideoCards(lists ...[]MediaCard) int {
	seen := make(map[string]bool)
	count := 0
	for _, list := range lists {
		for _, c := range list {
			if c.ID == "" || c.Kind == MediaVideo || seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			count++
		}
	}
	return count
}

func (w *WelcomeWindow) historySpotlightCards() []MediaCard {
	if w == nil || w.deps.Library == nil {
		return nil
	}
	recent := w.recentEntries()
	if len(recent) == 0 {
		return nil
	}
	urls := make([]string, 0, min(len(recent), 24))
	seenURL := make(map[string]bool, min(len(recent), 24))
	for _, e := range recent {
		if e.URL == "" || seenURL[e.URL] {
			continue
		}
		seenURL[e.URL] = true
		urls = append(urls, e.URL)
		if len(urls) >= 24 {
			break
		}
	}
	metaMap := w.resolveHistoryMetadata(urls)
	if len(metaMap) == 0 {
		return nil
	}
	var cards []MediaCard
	seenID := make(map[string]bool)
	for _, u := range urls {
		meta, ok := metaMap[u]
		if !ok || meta.MediaID == "" || meta.HideFromContinue || seenID[meta.MediaID] {
			continue
		}
		seenID[meta.MediaID] = true
		if det, ok := w.deps.Library.GetDetail(meta.MediaID); ok && det != nil && det.ID != "" {
			cards = append(cards, det.MediaCard)
		}
	}
	return cards
}

// buildSpotlightItems selects up to 12 cinematic showcase items for the Home Hero Spotlight,
// prioritizing movies, series, favorites & catalog works with backdrops/posters, high ratings, and recent additions.
func buildSpotlightItems(recentlyAdded, favorites, movies, series, all, videos, historyCards, catalogCards []MediaCard) []MediaCard {
	seenID := make(map[string]bool)
	var pool []MediaCard
	appendUnique := func(list []MediaCard, nonVideoOnly bool) {
		for _, c := range list {
			if c.ID == "" || seenID[c.ID] {
				continue
			}
			if nonVideoOnly && c.Kind == MediaVideo {
				continue
			}
			seenID[c.ID] = true
			pool = append(pool, c)
		}
	}

	// Prefer movies, series, favorites, custom categories & catalog works over short web videos.
	appendUnique(recentlyAdded, true)
	appendUnique(favorites, true)
	appendUnique(movies, true)
	appendUnique(series, true)
	appendUnique(all, true)
	appendUnique(historyCards, true)
	pool = UniqueWorkCards(pool)
	if len(pool) < 12 && len(catalogCards) > 0 {
		for _, c := range catalogCards {
			if c.ID == "" || c.Kind == MediaVideo || seenID[c.ID] {
				continue
			}
			seenID[c.ID] = true
			pool = append(pool, c)
		}
		pool = UniqueWorkCards(pool)
	}
	if len(pool) == 0 {
		appendUnique(recentlyAdded, false)
		appendUnique(favorites, false)
		appendUnique(all, false)
		appendUnique(historyCards, false)
		appendUnique(videos, false)
		appendUnique(catalogCards, false)
		pool = UniqueWorkCards(pool)
	}
	if len(pool) == 0 {
		return nil
	}

	score := func(c MediaCard) int {
		sc := 0
		if c.Kind != MediaVideo {
			sc += 15
		}
		if c.BackdropKey != "" {
			sc += 40
		}
		if c.PosterKey != "" {
			sc += 20
		}
		if c.Rating > 0 {
			sc += int(c.Rating * 3)
		}
		if c.Favorite {
			sc += 12
		}
		if strings.TrimSpace(c.Overview) != "" {
			sc += 4
		}
		if len(c.Tags) > 0 {
			sc += 6
		}
		return sc
	}
	slices.SortStableFunc(pool, func(a, b MediaCard) int {
		sa, sb := score(a), score(b)
		if sa != sb {
			return sb - sa
		}
		return b.AddedAt.Compare(a.AddedAt)
	})
	if len(pool) > 12 {
		pool = pool[:12]
	}
	return pool
}

const tvHomeTopGap float32 = 24

func (w *WelcomeWindow) renderHomeView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavHome)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Home Feed").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				bottom := w.pageBottomPadding()
				if w.hasHomeSpotlight() {
					return s.Padding(0, 0, bottom, 0)
				}
				if w.isBigScreen() {
					return s.Padding(tvHomeTopGap, 0, bottom, 0)
				}
				return s.Padding(PagePadTop, 0, bottom, 0)
			}),
		).Children(emptystate.Viewport(s.Dynamic(func() s.Attr {
		return s.Gap(w.mediaSectionGap())
	}), func() {
		ui.Dynamic(func() {
			rev := w.dataRev.Get()
			_ = w.pluginRev.Get()
			chartReturn := w.tvChartReturn
			w.tvChartReturn = nil
			continueItems := w.cachedContinueItems(rev)

			var all, recentlyAdded, movies, series, videos, favorites []MediaCard
			if w.deps.Library != nil {
				all = w.cachedCategoryMedia(rev, CategoryAll)
				recentlyAdded = w.cachedRecentlyAdded(rev, 16)
				movies = w.cachedCategoryMedia(rev, CategoryMovies)
				series = w.cachedCategoryMedia(rev, CategorySeries)
				videos = w.cachedCategoryMedia(rev, CategoryVideos)
				favorites = w.cachedCategoryMedia(rev, CategoryFavorites)
			}
			// External indexes already have their own catalog shelves.
			srcs := slices.DeleteFunc(slices.Clone(w.sources()), func(src SourceItem) bool { return src.Kind.IsStreaming() })
			localSpotlightItems := w.cachedSpotlightItems(rev)
			useContinueHero := len(continueItems) > 0
			hasDynamicSpotlight := func() bool {
				return len(w.effectiveSpotlightItems(rev)) > 0
			}
			hasHero := func() bool {
				return useContinueHero || hasDynamicSpotlight()
			}
			resolved, catalogRows := w.homeSections()
			hasSources := w.hasConfiguredSources() || len(w.catalogSources()) > 0
			builtinLibraryShelves, extraLibraryShelves := w.homeLibraryShelves(resolved, catalogRows, all, movies, series, videos)
			hasExtraOrCatalogShelf := len(extraLibraryShelves) > 0
			hasHomeCatalog := len(catalogRows) > 0 || len(extraLibraryShelves) > 0
			if !hasExtraOrCatalogShelf {
				for _, shelf := range builtinLibraryShelves {
					if shelf.catalog != nil {
						hasExtraOrCatalogShelf = true
						hasHomeCatalog = true
						break
					}
				}
			}
			// Queue large chart lists before they start the catalog request timeout.
			homeRequests := make(chan struct{}, 4)
			isEmptyHome := func() bool {
				return !hasSources && !hasHero() &&
					len(recentlyAdded) == 0 && len(movies) == 0 &&
					len(series) == 0 && len(videos) == 0 &&
					len(favorites) == 0 && len(all) == 0
			}

			wrapPadded := func(fn func()) {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						tk := w.layoutTokens()
						return s.Of(s.Gap(tk.Space.ShelfHeaderGap), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
					}),
				).Children(fn)
			}

			renderSpotlightSection := func() {
				if useContinueHero {
					return
				}
				if len(localSpotlightItems) == 0 && !hasHomeCatalog && len(w.catalogSources()) > 0 {
					w.mountSpotlightCatalogFallback(viewCtx, homeRequests)
				}
				ui.Dynamic(func() {
					items := w.effectiveSpotlightItems(rev)
					if len(items) == 0 {
						return
					}
					w.renderHomeSpotlight(viewCtx, items, colors)
				})
			}

			renderContinueSection := func(asTopHero bool) {
				if len(continueItems) == 0 {
					return
				}
				if asTopHero {
					w.renderContinueHeroSpotlight(viewCtx, continueItems, colors)
					return
				}
				wrapPadded(func() {
					w.homeShelfHeader("home:continue",
						i18n.T("welcome.home.continueWatching"),
						len(continueItems),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavRecents) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:            "home:continue",
						label:          "Continue Watching Row",
						gap:            16,
						stepPx:         520,
						arrowTop:       52,
						bleedUnderRail: true,
					}, scroll, colors, func() {
						for _, ci := range continueItems {
							w.continueWideCard(viewCtx, ci, colors)
						}
					})
				})
			}

			renderQuickOpenSection := func() {
				ui.Show(isEmptyHome, func() {
					fillHeight := !slices.ContainsFunc(resolved.Items, func(item pluginui.ResolvedItem) bool {
						return !item.IsBuiltin()
					}) && !hasExtraOrCatalogShelf
					w.renderEmptyHomeOnboarding(colors, fillHeight)
				}, func() {
					ui.Show(func() bool { return !hasSources && !w.quickOpenDismissed.Get() }, func() {
						wrapPadded(func() {
							w.renderQuickOpenCard(colors)
						})
					})
				})
			}

			renderFavoritesSection := func() {
				if len(favorites) == 0 {
					return
				}
				var favPosters, favVideos []MediaCard
				for _, card := range favorites {
					if card.Kind == MediaVideo {
						favVideos = append(favVideos, card)
					} else {
						favPosters = append(favPosters, card)
					}
				}
				videoOnlyFav := len(favPosters) == 0 && len(favVideos) > 0
				shownFav := favPosters
				if videoOnlyFav {
					shownFav = favVideos
				}
				if len(shownFav) == 0 {
					return
				}
				wrapPadded(func() {
					w.homeShelfHeader("home:favorites",
						i18n.T("welcome.nav.favorites"),
						len(shownFav),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavFavorites) },
						colors,
					)
					stepPx := float32(492)
					arrowTop := float32(94)
					if videoOnlyFav {
						stepPx = 520
						arrowTop = 54
					}
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:            "home:favorites",
						label:          "Favorites Featured Row",
						gap:            16,
						stepPx:         stepPx,
						arrowTop:       arrowTop,
						bleedUnderRail: true,
					}, scroll, colors, func() {
						for _, card := range shownFav[:min(len(shownFav), 16)] {
							if videoOnlyFav {
								w.videoRowItem(viewCtx, "home:favorites", card, colors)
							} else {
								w.posterRowItem(viewCtx, "home:favorites", card, colors)
							}
						}
					})
				})
			}

			renderRecentlyAddedSection := func() {
				if len(recentlyAdded) == 0 {
					return
				}
				var recentPosters, recentVideos []MediaCard
				hasChannels := false
				for _, card := range recentlyAdded {
					if card.Kind == MediaVideo {
						hasChannels = hasChannels || hasLiveCategory(&card)
						recentVideos = append(recentVideos, card)
					} else {
						recentPosters = append(recentPosters, card)
					}
				}
				videoOnlyRecent := len(recentPosters) == 0 && len(recentVideos) > 0
				shownRecent := recentPosters
				if videoOnlyRecent {
					shownRecent = recentVideos
				}
				if len(shownRecent) == 0 {
					return
				}
				wrapPadded(func() {
					w.homeShelfHeader("home:recent",
						i18n.T("welcome.home.recentlyAdded"),
						len(shownRecent),
						i18n.T("welcome.action.viewAll"),
						func() {
							if videoOnlyRecent && !hasChannels {
								w.libraryCategory.Set(CategoryVideos)
							} else {
								w.libraryCategory.Set(CategoryAll)
							}
							w.SelectNav(NavAllMedia)
						},
						colors,
					)
					stepPx := float32(492)
					arrowTop := float32(94)
					if videoOnlyRecent {
						stepPx = 520
						arrowTop = 54
					}
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:            "home:recently-added",
						label:          "Recently Added Row",
						gap:            16,
						stepPx:         stepPx,
						arrowTop:       arrowTop,
						bleedUnderRail: true,
					}, scroll, colors, func() {
						for _, card := range shownRecent {
							if videoOnlyRecent {
								w.videoRowItem(viewCtx, "home:recent", card, colors)
							} else {
								w.posterRowItem(viewCtx, "home:recent", card, colors)
							}
						}
					})
				})
			}

			renderMoviesSection := func() {
				if shelf, ok := builtinLibraryShelves[CategoryMovies]; ok {
					w.renderHomeLibraryShelf(viewCtx, shelf, homeRequests, colors)
				}
			}

			renderSeriesSection := func() {
				if shelf, ok := builtinLibraryShelves[CategorySeries]; ok {
					w.renderHomeLibraryShelf(viewCtx, shelf, homeRequests, colors)
				}
			}

			renderVideosSection := func() {
				if shelf, ok := builtinLibraryShelves[CategoryVideos]; ok {
					w.renderHomeLibraryShelf(viewCtx, shelf, homeRequests, colors)
				}
			}

			renderSourcesOverviewSection := func() {
				if len(srcs) == 0 {
					return
				}
				wrapPadded(func() {
					w.sectionHeader(
						i18n.T("welcome.home.sourcesOverview"),
						len(srcs),
						i18n.T("welcome.action.addSource"),
						w.showSourceChoices,
						colors,
					)
					ui.Box().
						Label("Sources Overview Grid").
						Style(
							s.Width(s.Fill),
							s.GapX(12),
							s.GapY(12),
							s.Align(s.Start),
							s.Dynamic(func() s.Attr {
								if isFoldableUnfoldedPortrait() {
									return s.Columns(s.Repeat(2, s.Fr(1)))
								}
								if isCompactLayout() {
									return s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260)))
								}
								if tk := w.layoutTokens(); tk.BigScreen {
									return s.Of(s.Columns(s.RepeatAutoFill(s.Fr(1).Min(300))), s.GapX(tk.Space.GridGap), s.GapY(tk.Space.GridGap))
								}
								return s.Columns(s.RepeatAutoFill(s.Fr(1).Min(210)))
							}),
						).Children(func() {
						for _, src := range srcs {
							item := src
							w.tvButton("source:"+item.ID, func() { w.OpenSource(item.ID) }).
								FocusRing(false).
								Label("Source Overview "+item.Name).
								Tooltip(sourceRowTooltip(item)).
								Style(
									s.Position(s.Relative),
									s.Overflow(s.Clip),
									s.Width(s.Fill),
									s.BorderWidth(studio.CardBorderWidth),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(12),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										sc := colors()
										tk := w.layoutTokens()
										border := sc.CardBorder
										if item.Status == SourceScanning {
											border = sc.Brand.Alpha(0.32)
										} else if item.Status == SourceError {
											border = sc.Danger.Alpha(0.35)
										}
										pad := s.Padding(12, studio.CardPadX)
										if tk.BigScreen {
											pad = s.Padding(18, 22)
										}
										return s.Of(
											pad,
											s.Radius(tk.Card.Radius),
											s.Background(sc.CardBg),
											s.BorderColor(border),
											s.Hover(s.Background(sc.HoverBg), s.BorderColor(sc.WellHoverBorder)),
											studio.BigScreenFocusCardAttr(sc, tk),
										)
									}),
								).Children(func() {
								renderSourceTile(w.sourcePluginIcon(item.Kind, item.Config.PluginID), "Overview "+item.ID, 24, nil, colors)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
										ui.Text(item.Name).
											Role(ui.RoleNone).
											Label("Source Overview Title "+item.Name).
											Style(
												s.MinWidth(0),
												s.SingleLine(true),
												s.Ellipsis("…"),
												s.TextAlign(s.Start),
												s.Dynamic(func() s.Attr {
													tk := w.layoutTokens()
													fs := float32(13)
													weight := s.Medium
													if tk.BigScreen {
														fs = tk.Type.CardTitle
														weight = s.Semibold
													}
													return s.Of(s.FontSize(fs), s.FontWeight(weight), s.TextColor(colors().TextPrimary))
												}),
											)
										if item.Status == SourceScanning {
											renderPulsingDot(5, func() s.Color { return colors().Brand })
										} else if item.Status == SourceError {
											ui.Box().
												Role(ui.RoleNone).
												Style(
													s.Width(6),
													s.Height(6),
													s.Radius(3),
													s.NoShrink(true),
													s.Dynamic(func() s.Attr { return s.Background(colors().Danger) }),
												)
										}
									})
									switch item.Status {
									case SourceScanning:
										prog := effectiveScanProgress(item)
										ui.Text(formatScanProgressText(prog)).Style(
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr {
												fs := float32(11.5)
												if tk := w.layoutTokens(); tk.BigScreen {
													fs = tk.Type.Meta
												}
												return s.Of(s.FontSize(fs), s.TextColor(colors().Brand))
											}),
										)
									case SourceError:
										errText := strings.TrimSpace(item.LastError)
										if errText == "" {
											errText = i18n.T("welcome.sources.statusError")
										} else {
											errText = i18n.T("welcome.sources.statusError") + " · " + errText
										}
										ui.Text(errText).Style(
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr {
												fs := float32(11.5)
												if tk := w.layoutTokens(); tk.BigScreen {
													fs = tk.Type.Meta
												}
												return s.Of(s.FontSize(fs), s.TextColor(colors().Danger))
											}),
										)
									default:
										meta := sourceKindBadgeLabel(item.Kind)
										if item.ItemCount > 0 {
											meta += " · " + i18n.Tf("welcome.sources.itemCount", map[string]any{"count": item.ItemCount})
										}
										if rel := formatRelativeScanTime(item.LastScanAt); rel != "" {
											meta += " · " + rel
										}
										ui.Text(meta).Style(
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr {
												fs := float32(11.5)
												if tk := w.layoutTokens(); tk.BigScreen {
													fs = tk.Type.Meta
												}
												return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
											}),
										)
									}
								})
								welcomeLineIcon("chevron-right", 14, 1.75, studio.SubtleIconColor)

								if item.Status == SourceScanning {
									prog := effectiveScanProgress(item)
									ui.Box().
										Role(ui.RoleNone).
										Label("Source Overview Progress "+item.ID).
										PassThrough(true).
										Style(
											s.Position(s.Absolute),
											s.Left(0),
											s.Right(0),
											s.Bottom(0),
											s.Height(2.5),
											s.Overflow(s.Clip),
											s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
										).Children(func() {
										if prog.ScrapeTotal > 0 {
											ui.Box().
												Role(ui.RoleNone).
												Style(
													s.Height(2.5),
													s.Width(s.Percent(scrapeProgressPercent(prog))),
													s.Dynamic(func() s.Attr { return s.Background(colors().Brand) }),
												)
										} else {
											renderIndeterminateBar(2.5, colors)
										}
									})
								}
							})
						}
					})
				})
			}

			renderBanners := func() {
				hasTMDBHint := func() bool {
					_, show := w.shouldShowTMDBSetupHint()
					return show && (len(movies) > 0 || len(series) > 0)
				}
				hasDefaultBanner := func() bool {
					return !isEmptyHome() && w.shouldShowDefaultPlayerBanner()
				}
				hasAnyBanner := func() bool {
					return hasDefaultBanner() || hasTMDBHint()
				}
				ui.Show(hasAnyBanner, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Gap(12),
						s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
					).Children(func() {
						if !useContinueHero {
							ui.Show(func() bool { return !isEmptyHome() }, func() {
								w.renderDefaultPlayerBannerSlot(colors)
							})
						} else {
							w.renderDefaultPlayerBannerSlot(colors)
						}
						w.renderTMDBSetupHintSlot("Home TMDB Setup Hint", nil, colors)
					})
				})
			}

			renderBuiltinSection := func(anchorID string, continueAsHero bool) {
				switch anchorID {
				case "builtin:welcome.home.spotlight":
					renderSpotlightSection()
					ui.Show(func() bool { return !useContinueHero && hasHero() }, renderBanners)
				case pluginui.AnchorWelcomeHomeContinueWatching:
					renderContinueSection(continueAsHero)
					if continueAsHero {
						renderBanners()
					}
				case "builtin:welcome.home.quickOpen":
					renderQuickOpenSection()
				case "builtin:welcome.home.recents", pluginui.AnchorWelcomeHomeRecentlyPlayed:
					// Reserved anchor for plugin placement relative to recents.
				case pluginui.AnchorWelcomeHomeRecentlyAdded:
					renderRecentlyAddedSection()
				case "builtin:welcome.home.movies":
					renderMoviesSection()
				case "builtin:welcome.home.series":
					renderSeriesSection()
				case "builtin:welcome.home.videos":
					renderVideosSection()
				case "builtin:welcome.home.favorites":
					renderFavoritesSection()
				case "builtin:welcome.home.sources":
					renderSourcesOverviewSection()
				}
			}

			renderAllBuiltinSections := func() {
				ui.Show(func() bool { return !hasHero() }, renderBanners)
				renderContinueSection(useContinueHero)
				if useContinueHero {
					renderBanners()
				}
				renderSpotlightSection()
				ui.Show(func() bool { return !useContinueHero && hasHero() }, renderBanners)
				renderQuickOpenSection()
				renderRecentlyAddedSection()
				renderMoviesSection()
				renderSeriesSection()
				renderVideosSection()
				renderFavoritesSection()
				renderSourcesOverviewSection()
			}

			if resolved.ReplacedBy != nil {
				rep := *resolved.ReplacedBy
				if rep.Surface.Mode == pluginui.SurfaceModeWebView {
					surfID := firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID, "welcome.home")
					if host := w.resolveWebViewHost(rep.PluginID, surfID, rep.Surface.Entry); host != nil {
						wrapPadded(func() {
							studio.StudioCard("Plugin Home WebView Card", colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
								w.renderWelcomeWebView(host, "Plugin Home WebView", 0, colors)
							})
						})
						return
					}
					renderAllBuiltinSections()
					return
				}
				surf, ok := w.resolveSDUISurface(rep.PluginID, firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID))
				if !ok {
					renderAllBuiltinSections()
					return
				}
				wrapPadded(func() {
					w.renderSDUIWithFallback(surf, w.sduiRenderContext(colors, rep.PluginID, surf.SurfaceID, nil), renderAllBuiltinSections)
				})
				return
			}

			continueFirst := useContinueHero && len(resolved.Items) > 0 &&
				resolved.Items[0].IsBuiltin() &&
				resolved.Items[0].AnchorID == pluginui.AnchorWelcomeHomeContinueWatching

			ui.Show(func() bool { return !hasHero() || (useContinueHero && !continueFirst) }, renderBanners)
			renderExtraLibraryShelves := func() {
				for _, shelf := range extraLibraryShelves {
					w.renderHomeLibraryShelf(viewCtx, shelf, homeRequests, colors)
				}
			}

			libraryShelvesAfter := -1
			for idx, it := range resolved.Items {
				if !it.IsBuiltin() {
					continue
				}
				switch it.AnchorID {
				case pluginui.AnchorWelcomeHomeRecentlyAdded, "builtin:welcome.home.movies", "builtin:welcome.home.series", "builtin:welcome.home.videos":
					libraryShelvesAfter = idx
				}
			}

			libraryShelvesRendered := false
			for i := 0; i < len(resolved.Items); {
				idx := i
				it := resolved.Items[i]
				i++
				if it.IsBuiltin() {
					renderBuiltinSection(it.AnchorID, continueFirst)
					if idx == libraryShelvesAfter {
						renderExtraLibraryShelves()
						libraryShelvesRendered = true
					}
					continue
				}
				if row, ok := catalogRows[it.AnchorID]; ok {
					if row.ranking {
						// Only coalesce adjacent cards after all slot placements have
						// resolved. Built-ins and other plugins retain their positions.
						start := i - 1
						for i < len(resolved.Items) && catalogRows[resolved.Items[i].AnchorID].ranking {
							i++
						}
						w.renderHomeRankings(viewCtx, resolved.Items[start:i], catalogRows, homeRequests, chartReturn, colors)
						continue
					}
					w.renderCatalogHomeSection(viewCtx, it.AnchorID, row, homeRequests, nil, colors)
					continue
				}
				if it.Mutation != nil {
					mut := *it.Mutation
					wrapPadded(func() {
						w.renderPluginHomeSection(mut, colors)
					})
				}
			}
			if !libraryShelvesRendered {
				renderExtraLibraryShelves()
			}
		})
	}))
}

func (w *WelcomeWindow) spotlightContentSpacing() s.Attr {
	topPad := heroTopPad(viewportTitleBar())
	sectionGap := w.mediaSectionGap()
	if isCompactLayout() {
		gap := sectionGap
		if isFoldableCoverPosture() {
			gap = 12
		} else if platform.IsShortViewport(viewportSize().Height) {
			gap = 16
		}
		return s.Of(s.Padding(topPad, 0, 8, 0), s.Gap(gap))
	}
	if isMobileShortLandscape() {
		return s.Of(s.Padding(topPad, 0, 6, 0), s.Gap(16))
	}
	if w.isBigScreen() {
		spacing := s.Of(s.Padding(topPad, 0, 8, 0), s.Gap(16))
		// Avoid a half-visible next shelf heading just above the footer on
		// short displays (including 16:10 handhelds).
		if h := viewportHeight(); h < tvCompactHeroHeight {
			tk := w.layoutTokens()
			return s.Of(spacing, s.MinHeight(h-tk.Chrome.HeaderHeight-sectionGap))
		}
		return spacing
	}
	return s.Of(s.Padding(topPad, 0, 8, 0), s.Gap(sectionGap))
}

const spotlightActionMargin = 12

func (w *WelcomeWindow) renderSpotlightActions(playLabel, playURL string, openDetail func(), colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Spotlight Actions").
		Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Gap(8),
			s.Dynamic(func() s.Attr {
				margin := float32(spotlightActionMargin)
				if isCompactLayout() || isMobileShortLandscape() || w.isBigScreen() && viewportHeight() < tvCompactHeroHeight {
					margin = 10
				}
				return s.Of(s.MinHeight(detailActionHeight()), s.Margin(margin, 0, 0, 0))
			}),
		).Children(func() {
		if playURL != "" {
			var btn ui.Element
			play := func() {
				w.rememberFocus(homeTVScope, "hero:play")
				w.capturePlayerLaunchOrigin(btn, detailActionHeight()/2)
				w.playURL(playURL)
			}
			btn = w.heroPlayButton(func() string { return playLabel }, colors).Style(s.NoShrink(false)).OnClick(play)
			w.registerFocusElement(homeTVScope, "hero:play", btn, false, play)
		}
		if openDetail != nil {
			label := i18n.T("welcome.spotlight.learnMore")
			open := func() {
				w.rememberFocus(homeTVScope, "hero:details")
				openDetail()
			}
			btn := ui.ButtonBase().FocusRing(false).Label(label).Tooltip(label).OnClick(open).
				Style(detailHeroCircleBtnStyle(false, colors)).Children(func() {
				welcomeLineIcon("chevron-right", 19, 1.9, func(dark bool) s.Color {
					if dark {
						return s.Hex("#FFFFFF")
					}
					return s.Hex("#111827")
				})
			})
			w.applyHeroActionGlass(btn, colors, heroActionSecondary)
			w.registerFocusElement(homeTVScope, "hero:details", btn, false, open)
		}
	})
}

// renderContinueHeroSpotlight places the user's Continue Watching feed directly at
// the top of Home over the full-window cover backdrop with a fixed-height Zero-CLS
// editorial lockup and an interactive spring-animated Expanding Showcase Strip.
func (w *WelcomeWindow) renderContinueHeroSpotlight(viewCtx context.Context, items []ContinueItem, colors func() studio.Colors) {
	if len(items) == 0 {
		return
	}
	shown := items
	if len(shown) > 16 {
		shown = shown[:16]
	}
	ui.Box().
		Role(ui.RoleNone).
		Label("Home Hero Spotlight").
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Background(s.Transparent),
		).Children(func() {
		ui.Column().
			Role(ui.RoleNone).
			Label("Spotlight Content").
			Style(
				s.Position(s.Relative),
				s.ZIndex(3),
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Dynamic(w.spotlightContentSpacing),
			).Children(func() {
			// A. Left-Aligned Editorial Lockup (MinHeight preserves calm visual stability without clipping wrapped metadata or CJK text)
			ui.Box().
				Role(ui.RoleNone).
				Label("Spotlight Editorial Box").
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Direction(s.Vertical),
					s.Align(s.Start),
					s.Justify(s.Start),
					s.Dynamic(func() s.Attr {
						padL := homePagePadLeft()
						padR := homePagePadRight()
						if isCompactLayout() {
							h := float32(150)
							if isFoldableCoverPosture() {
								h = 126
							} else if platform.IsShortViewport(viewportSize().Height) {
								h = 134
							}
							return s.Of(s.MinHeight(h), s.Padding(0, padR, 0, padL))
						}
						if isMobileShortLandscape() {
							return s.Of(s.MinHeight(128), s.Padding(0, padR, 0, padL))
						}
						tk := w.layoutTokens()
						if tk.BigScreen && viewportHeight() < tvCompactHeroHeight {
							return s.Padding(0, padR, 0, padL)
						}
						return s.Of(s.MinHeight(tk.Card.HeroEditorialMinH), s.Padding(0, padR, 0, padL))
					}),
				).Children(func() {
				lastContinueKey := ""
				ui.Dynamic(func() {
					rawIdx := w.spotlightIdx.Get()
					idx := ((rawIdx % len(shown)) + len(shown)) % len(shown)
					ci := shown[idx]
					curKey := ci.ID + "|" + ci.MediaID + "|" + ci.URL
					animateEditorial := w.isBigScreenPeek() && lastContinueKey != "" && lastContinueKey != curKey
					lastContinueKey = curKey
					w.bindAgentPage(NavHome, func(fields map[string]any) {
						fields["continueWatching"] = agentText(ci.Title)
						fields["subtitle"] = agentText(ci.Subtitle)
						fields["positionSec"], fields["durationSec"] = ci.Position.Seconds(), ci.Duration.Seconds()
					})

					var det *MediaDetail
					if ci.MediaID != "" && w.deps.Library != nil {
						if d, ok := w.cachedDetail(w.dataRev.Peek(), ci.MediaID); ok && d != nil {
							det = d
						}
					}

					title := ci.Title
					overview := strings.TrimSpace(ci.Subtitle)
					var (
						kindText    string
						year        int
						status      string
						rating      float64
						ratings     []MediaRating
						externalIDs map[string]string
					)
					if det != nil {
						switch det.Kind {
						case MediaMovie:
							kindText = i18n.T("welcome.nav.movies")
						case MediaSeries:
							kindText = i18n.T("welcome.nav.series")
						case MediaVideo:
							kindText = platformDisplayName(det.Platform)
						}
						year = det.Year
						status = det.Status
						rating = det.Rating
						ratings = det.Ratings
						externalIDs = det.ExternalIDs
						if ov := strings.TrimSpace(html.UnescapeString(det.Overview)); ov != "" {
							overview = ov
						} else if ci.EpisodeID != "" {
							for _, season := range det.Seasons {
								found := false
								for _, ep := range season.Episodes {
									if ep.ID == ci.EpisodeID && strings.TrimSpace(ep.Overview) != "" {
										overview = strings.TrimSpace(html.UnescapeString(ep.Overview))
										found = true
										break
									}
								}
								if found {
									break
								}
							}
						}
					}
					if kindText == "" {
						kindText = continueSourceBadge(ci)
					}

					editorialAttrs := []s.Attr{
						s.Width(s.Fill),
						s.Align(s.Start),
						s.Gap(0),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.MaxWidth(840)
							}
							return s.MaxWidth(560)
						}),
					}
					if animateEditorial {
						editorialAttrs = append(editorialAttrs,
							ui.Animate(studio.BigScreenPageTransition),
							s.Enter(s.Opacity(0), s.Y(6)),
						)
					}
					ui.Column().
						Role(ui.RoleNone).
						Style(editorialAttrs...).Children(func() {
						w.renderSpotlightTitle(viewCtx, ci.MediaID, title, heroLogoKey(title, "", det), colors)

						// 2. Responsive Metadata Row: wraps cleanly at atomic token boundaries on narrow viewports (zero horizontal clipping)
						ui.Row().
							Label("Spotlight Meta Row").
							Style(
								s.Width(s.Fill),
								s.Margin(10, 0, 0, 0),
								s.NoShrink(true),
								s.Wrap(true),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										return s.Of(s.MinHeight(34), s.GapX(14), s.GapY(8))
									}
									return s.Of(s.MinHeight(24), s.GapX(10), s.GapY(6))
								}),
							).Children(func() {
							metaColor := func() s.Attr {
								if colors().Dark {
									return s.TextColor(s.RGBA(255, 255, 255, 0.84))
								}
								return s.TextColor(s.Hex("#374151"))
							}
							metaStyle := func(baseFS float32) s.Attr {
								return s.Dynamic(func() s.Attr {
									fs := baseFS
									if tk := w.layoutTokens(); tk.BigScreen {
										fs = tk.Type.Meta
									}
									return s.Of(s.FontSize(fs), metaColor())
								})
							}
							hasPrev := false
							if kindText != "" {
								ui.Text(kindText).Style(
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									metaStyle(14.5),
								)
								hasPrev = true
							}
							if year > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								yrStr := fmt.Sprintf("%d", year)
								if det != nil && det.Kind == MediaSeries && detailIsOngoingStatus(status) {
									yrStr += "-"
								}
								ui.Text(yrStr).Style(
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									metaStyle(14.5),
								)
								hasPrev = true
							}
							if rating > 0 || len(ratings) > 0 {
								renderCinemaRatingBadgeItems(rating, ratings, externalIDs, true, colors)
								hasPrev = true
							}
							if epLabel := continueEpisodeLabel(ci, det); epLabel != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(epLabel).
									Role(ui.RoleNone).
									Label("Spotlight Episode").
									Style(
										s.FontWeight(s.Semibold),
										s.FontFeatures("tnum"),
										s.SingleLine(true),
										s.NoShrink(true),
										metaStyle(14),
									)
								hasPrev = true
							}
							if remStr := formatRemaining(ci.Remaining); remStr != "" {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(remStr).Style(
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									metaStyle(14),
								)
							}
						})

						if playingStr := continuePlayingBadgeText(ci); playingStr != "" {
							ui.Row().
								Role(ui.RoleNone).
								Style(
									s.Align(s.Center),
									s.Gap(6),
									s.NoShrink(true),
									s.Radius(999),
									s.Dynamic(func() s.Attr {
										sc := colors()
										bg := studio.AccentBlue.Alpha(0.11)
										if sc.Dark {
											bg = studio.AccentBlue.Alpha(0.22)
										}
										if w.isBigScreen() {
											return s.Of(s.Margin(12, 0, 0, 0), s.Padding(6, 14), s.Background(bg))
										}
										return s.Of(s.Margin(8, 0, 0, 0), s.Padding(4, 10), s.Background(bg))
									}),
								).Children(func() {
								ui.Box().
									Role(ui.RoleNone).
									Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).
									Children(func() {
										welcomeFilledPlayIcon(9, func(dark bool) s.Color {
											if dark {
												return s.Hex("#93C5FD")
											}
											return studio.AccentBlue
										})
									})
								ui.Text(playingStr).
									Role(ui.RoleNone).
									Label("Spotlight Playing").
									Style(
										s.FontWeight(s.Medium),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.Dynamic(func() s.Attr {
											fs := float32(12.5)
											if tk := w.layoutTokens(); tk.BigScreen {
												fs = tk.Type.Meta
											}
											if colors().Dark {
												return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.94)))
											}
											return s.Of(s.FontSize(fs), s.TextColor(studio.AccentBlue))
										}),
									)
							})
						}

						// 3. 2-Line Synopsis / Subtitle Slot (MinHeight + MaxLines(2) without clipping height so CJK line 2 is never sliced)
						ui.Box().
							Role(ui.RoleNone).
							Label("Spotlight Synopsis").
							Style(
								s.Width(s.Fill),
								s.NoShrink(true),
								s.Align(s.Start),
								s.Justify(s.Start),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										if viewportHeight() < tvCompactHeroHeight {
											return s.Of(s.Height(0), s.Overflow(s.Clip))
										}
										return s.Of(s.Margin(14, 0, 0, 0), s.MinHeight(68))
									}
									if isCompactLayout() {
										return s.Of(s.Margin(10, 0, 0, 0), s.MinHeight(48))
									}
									return s.Of(s.Margin(14, 0, 0, 0), s.MinHeight(48))
								}),
							).Children(func() {
							if ov := strings.TrimSpace(overview); ov != "" {
								ui.Text(ov).Style(
									s.Width(s.Fill),
									s.LineHeight(1.56),
									s.MaxLines(2),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										tk := w.layoutTokens()
										fs := float32(14)
										if tk.BigScreen {
											fs = tk.Type.Body
										}
										if colors().Dark {
											return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.84)))
										}
										return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
									}),
								)
							}
						})

						var openDetail func()
						if ci.MediaID != "" && w.deps.Library != nil {
							openDetail = func() { w.OpenDetail(ci.MediaID) }
						}
						w.renderSpotlightActions(continueSpotlightPlayLabel(ci, det), ci.URL, openDetail, colors)
					})
				})
			})

			// B. Continue Watching Expanding Showcase Strip
			ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				return s.Gap(w.layoutTokens().Space.ShelfHeaderGap)
			})).Children(func() {
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(12),
						s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
					).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
							ui.Text(i18n.T("welcome.home.continueWatching")).
								Label("Section Title "+i18n.T("welcome.home.continueWatching")).
								Style(
									s.LetterSpacing(-0.3),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										tk := w.layoutTokens()
										weight := s.Semibold
										if tk.BigScreen {
											weight = s.Bold
										}
										return s.Of(s.FontSize(tk.Type.SectionTitle), s.FontWeight(weight), s.TextColor(colors().TextPrimary))
									}),
								)
							ui.Text(fmt.Sprintf("%d", len(items))).Style(
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.Dynamic(func() s.Attr {
									tk := w.layoutTokens()
									fs := float32(13)
									if tk.BigScreen {
										fs = tk.Type.Meta
									}
									return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
								}),
							)
						})

						w.homeShelfButton("home:continue", func() { w.SelectNav(NavRecents) }).
							FocusRing(false).
							Label(i18n.T("welcome.action.viewAll")).
							Style(
								s.Gap(4),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(studio.RowTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									tk := w.layoutTokens()
									if tk.BigScreen {
										return s.Of(
											s.Height(42),
											s.Padding(0, 16),
											s.Radius(12),
											s.TextColor(sc.TextSecondary),
											s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
											bigScreenFocusPillAttr(sc, tk),
										)
									}
									return s.Of(
										s.Height(26),
										s.Padding(0, 6),
										s.Radius(6),
										s.TextColor(sc.TextSecondary),
										s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
									)
								}),
							).Children(func() {
							ui.Dynamic(func() {
								tk := w.layoutTokens()
								fs := float32(12.5)
								weight := s.Medium
								iconSz := float32(13)
								if tk.BigScreen {
									fs = tk.Type.Control
									weight = s.Semibold
									iconSz = 18
								}
								ui.Text(i18n.T("welcome.action.viewAll")).Style(
									s.FontSize(fs),
									s.FontWeight(weight),
									s.SingleLine(true),
								)
								welcomeLineIcon("chevron-right", iconSz, 1.85, studio.SubtleIconColor)
							})
						})
					})

				// Fixed-height Showcase Strip container (zero vertical CLS across hover transitions)
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							return s.Height(spotlightStripHeight())
						}),
					).
					Children(func() {
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:            "home:continue",
							label:          "Continue Watching Row",
							gap:            14,
							stepPx:         492,
							arrowTop:       94,
							usePagePadX:    true,
							bleedUnderRail: true,
						}, w.scrollFor(NavHome), colors, func() {
							for i, item := range shown {
								w.renderContinueHeroCard(viewCtx, i, len(shown), item, colors)
							}
						})
					})
			})
		})
	})
}

func continuePosterSourceURL(item ContinueItem) string {
	if lp := strings.TrimSpace(item.LocalPath); lp != "" {
		return lp
	}
	return strings.TrimSpace(item.URL)
}

func (w *WelcomeWindow) renderContinueHeroCard(viewCtx context.Context, idx, total int, item ContinueItem, colors func() studio.Colors) {
	isActive := func() bool {
		if total <= 0 {
			return false
		}
		raw := w.spotlightIdx.Get()
		cur := ((raw % total) + total) % total
		return cur == idx
	}
	isActivePeek := func() bool {
		if total <= 0 {
			return false
		}
		raw := w.spotlightIdx.Peek()
		cur := ((raw % total) + total) % total
		return cur == idx
	}

	det, ok := w.cachedDetail(w.dataRev.Peek(), item.MediaID)
	hasDetail := ok && det != nil
	art := continueHeroArtwork(item, det)
	epLabel := continueEpisodeLabel(item, det)
	epSub := continueEpisodeSubtitle(item, det, epLabel)

	posterSourceURL := continuePosterSourceURL(item)
	posterSig := w.loadCardArtwork(viewCtx, art.poster)
	var backdropSig *ui.Signal[artworkSlot]
	if art.key() == "" {
		backdropSig = w.loadHistoryArtwork(viewCtx, model.HistoryEntry{
			URL: posterSourceURL, Name: item.Title, Progress: item.Position, Duration: item.Duration,
			IsNetwork: item.IsNetwork && strings.TrimSpace(item.LocalPath) == "",
		})
	} else {
		backdropSig = w.loadHeroArtwork(viewCtx, art.backdrop, true)
	}

	progressPct := item.ProgressRatio() * 100
	if progressPct > 0 && progressPct < 4 {
		progressPct = 4
	}
	sourceBadge := continueSourceBadge(item)

	loading := func() bool {
		poster, backdrop := posterSig.Get(), backdropSig.Get()
		return !poster.Ready() && !backdrop.Ready() && (poster.Loading() || backdrop.Loading())
	}
	var btn ui.Element
	openCard := func() {
		// Continue Watching launches playback directly into the player (no detour to Detail).
		if item.URL != "" {
			w.capturePlayerLaunchOrigin(btn, 16)
			w.playURL(item.URL)
			return
		}
		if hasDetail && item.MediaID != "" {
			w.OpenDetail(item.MediaID)
		}
	}

	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	scope := "nav:" + NavHome
	focusKey := "continue:" + item.ID
	if focusKey == "continue:" {
		focusKey = fmt.Sprintf("continue:%d", idx)
	}

	canHover := func() bool { return !w.isBigScreenPeek() && !platform.IsMobile() && ui.Current().Preferences().Hover() }
	var hoverActivated, expandOnly bool

	btn = ui.ButtonBase().
		FocusRing(false).
		Label("Continue "+item.Title).
		Busy(loading).
		OnHover(func(in bool) {
			if !in || !canHover() {
				hovered.Set(false)
				hoverActivated = false
				return
			}
			hovered.Set(true)
			if !isActivePeek() {
				hoverActivated = true
				w.spotlightIdx.Set(idx)
			}
		}).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				// Native focus may briefly land on a card as the player is unmounted.
				if w.restoringSpotlightAction() {
					return
				}
				// A finger can still start scrolling after focus moves. Wait for a tap.
				if !isActivePeek() && (canHover() || btn.FocusVisible() || w.isBigScreenPeek()) {
					w.spotlightIdx.Set(idx)
				}
				w.focusCard(btn, w.continueContextTarget(item, scope, focusKey))
			} else {
				w.clearFocusedCard(focusKey)
			}
		}).
		// Observe without capturing horizontal drags from the shelf. A touch on
		// a hybrid device can synthesize a hover before the press arrives.
		ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				expandOnly = !isActivePeek() || (ev.Pointer == ui.PointerTouch && hoverActivated)
			} else if ev.Canceled || ev.Kind == ui.InputKeyDown {
				expandOnly = false
			}
		}).
		OnClick(func() {
			if expandOnly || !isActivePeek() {
				expandOnly = false
				w.spotlightIdx.Set(idx)
				return
			}
			openCard()
		}).
		Style(
			s.Position(s.Relative),
			s.NoShrink(true),
			s.Align(s.Stretch),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(spotlightExpandTransition),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				activeW, inactiveW, cardH := spotlightCardMetrics()
				dim := s.Of(s.Width(inactiveW), s.Height(cardH))
				if isActive() {
					dim = s.Of(s.Width(activeW), s.Height(cardH))
				}
				return s.Of(dim, studio.BigScreenFocusCardLiftAttr(tk, focused.Get()))
			}),
		)
	w.registerTVTarget(gamepadTarget{Element: btn, scope: scope, key: focusKey, shelf: "home:continue", primary: idx == 0, activate: openCard, spotlightActive: isActivePeek})
	w.attachContinueCardContextMenu(btn, item, hasDetail, scope, focusKey)

	btn.Children(func() {
		activeBmp := func() *ui.Bitmap {
			if isActive() {
				if b := backdropSig.Get().bmp; b != nil {
					return b
				}
			}
			if p := posterSig.Get().bmp; p != nil {
				return p
			}
			return backdropSig.Get().bmp
		}
		activeImg := func() ui.ImageSource {
			if b := activeBmp(); b != nil {
				return b
			}
			return nil
		}

		// Inner thumbnail surface (1px border so Continue Image fills W-2 x H-2 cleanly)
		ui.Box().
			Role(ui.RoleNone).
			Label("Continue Thumb "+item.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
				ui.Animate(spotlightSurfaceTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					tk := w.layoutTokens()
					surfaceBg := sc.TileSurface
					if sc.Dark {
						surfaceBg = s.Hex("#141822")
					}
					if tk.BigScreen && focused.Get() {
						return s.Of(
							s.Radius(tk.Card.Radius),
							s.BorderWidth(0),
							s.Background(surfaceBg),
							studio.BigScreenFocusShadow(sc, tk),
						)
					}
					if isActive() {
						if tk.BigScreen {
							if sc.Dark {
								return s.Of(
									s.Radius(tk.Card.Radius),
									s.BorderWidth(1),
									s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
									s.Background(s.Hex("#141822")),
									s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.42)}),
								)
							}
							return s.Of(
								s.Radius(tk.Card.Radius),
								s.BorderWidth(1),
								s.BorderColor(sc.CardBorder),
								s.Background(sc.TileSurface),
								s.Shadow(s.BoxShadow{Y: 8, Blur: 20, Color: s.RGBA(15, 23, 42, 0.14)}),
							)
						}
						if sc.Dark {
							return s.Of(
								s.Radius(14),
								s.BorderColor(s.RGBA(255, 255, 255, 0.24)),
								s.Background(s.Hex("#141822")),
								s.Shadow(s.BoxShadow{Y: 14, Blur: 32, Color: s.RGBA(0, 0, 0, 0.56)}),
							)
						}
						return s.Of(
							s.Radius(14),
							s.BorderColor(s.RGBA(15, 23, 42, 0.16)),
							s.Background(sc.TileSurface),
							s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: s.RGBA(15, 23, 42, 0.22)}),
						)
					}
					if sc.Dark {
						return s.Of(
							s.Radius(12),
							s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							s.Background(s.Hex("#141822")),
							s.Hover(s.BorderColor(s.RGBA(255, 255, 255, 0.42))),
						)
					}
					return s.Of(
						s.Radius(12),
						s.BorderColor(s.RGBA(15, 23, 42, 0.12)),
						s.Background(sc.TileSurface),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(15, 23, 42, 0.08)}),
						s.Hover(s.BorderColor(s.RGBA(15, 23, 42, 0.34))),
					)
				}),
			).Children(func() {
			ui.Show(func() bool { return activeBmp() != nil }, func() {
				ui.Image(activeImg).
					Fit(ui.Cover).
					Label("Continue Image "+item.Title).
					Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
			}, func() {
				iconName := "film"
				if isAudioFilename(posterSourceURL) {
					iconName = "music"
				}
				renderCinemaPlaceholderCover(cinemaPlaceholderOpts{
					title:   item.Title,
					icon:    iconName,
					loading: loading,
					bottomGap: func() float32 {
						if isActive() {
							return 34
						}
						return 26
					},
					compact: func() bool { return !isActive() },
				}, colors)
			})

			// Smooth 3-stop Oklab bottom scrim (only over artwork or dark theme so light placeholders stay crisp)
			ui.Show(func() bool { return activeBmp() != nil || colors().Dark }, func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(0),
						s.Right(0),
						s.Bottom(0),
						s.Height(92),
						s.ZIndex(1),
						ui.GradientFill(ui.LinearGradient{
							Angle: 180,
							Oklab: true,
							Stops: []ui.GradientStop{
								{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
								{Color: s.RGBA(0, 0, 0, 0.20), At: 0.46},
								{Color: s.RGBA(0, 0, 0, 0.76), At: 1.0},
							},
						}),
					)
			})

			// Top-left frosted source / next-up pills on expanded active card (no 01/02/03 rank clutter)
			ui.Show(func() bool { return isActive() && (sourceBadge != "" || item.IsNextUp) }, func() {
				ui.Row().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(10),
						s.Left(10),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Gap(6),
						ui.Animate(spotlightOverlayFadeTransition),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
					if sourceBadge != "" {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(3, 8),
								s.Radius(7),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
								s.Background(s.RGBA(12, 14, 18, 0.52)),
							).Children(func() {
							ui.Text(sourceBadge).Style(
								s.FontWeight(s.Bold),
								s.TextColor(s.RGBA(255, 255, 255, 0.92)),
								s.Dynamic(func() s.Attr {
									if tk := w.layoutTokens(); tk.BigScreen {
										return s.FontSize(tk.Type.Badge)
									}
									return s.Of(s.FontSize(11), s.FontWeight(s.Medium))
								}),
							)
						})
					}
					if item.IsNextUp {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(3, 8),
								s.Radius(7),
								s.Background(studio.AccentBlue.Alpha(0.88)),
							).Children(func() {
							ui.Text(i18n.T("welcome.badge.nextUp")).Style(
								s.FontWeight(s.Bold),
								s.TextColor(s.Hex("#FFFFFF")),
								s.Dynamic(func() s.Attr {
									if tk := w.layoutTokens(); tk.BigScreen {
										return s.FontSize(tk.Type.Badge)
									}
									return s.Of(s.FontSize(11), s.FontWeight(s.Semibold))
								}),
							)
						})
					}
				})
			})

			// Top-right live playing device pill on expanded active card
			ui.Show(func() bool { return isActive() && item.IsPlaying }, func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(10),
						s.Right(10),
						s.ZIndex(2),
						ui.Animate(spotlightOverlayFadeTransition),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
					w.renderContinuePlayingPill(item, false, 240)
				})
			})

			// Top-left compact playing device pill on collapsed card
			ui.Show(func() bool { return !isActive() && item.IsPlaying }, func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Left(8),
						s.ZIndex(2),
						ui.Animate(spotlightOverlayFadeTransition),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
					w.renderContinuePlayingPill(item, true, 134)
				})
			})

			// Keep the play affordance visible on the expanded card without hover input.
			if item.URL != "" {
				w.renderCardPlayOverlay("Continue Hero Play Overlay "+item.Title, func() bool {
					return isActive() && (!canHover() || hovered.Get())
				}, 42)
			}

			// Bottom-left crisp title (+ season/episode subtitle for series) & bottom-right remaining pill
			ui.Show(isActive, func() {
				ui.Row().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(14),
						s.Right(14),
						s.Bottom(12),
						s.ZIndex(2),
						s.Align(s.End),
						s.Justify(s.SpaceBetween),
						s.Gap(10),
						ui.Animate(spotlightOverlayFadeTransition),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
					ui.Column().
						Role(ui.RoleNone).
						Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).
						Children(func() {
							ui.Text(item.Title).
								Role(ui.RoleNone).
								Label("Continue Title "+item.Title).
								Style(
									s.Width(s.Fill),
									s.FontWeight(s.Semibold),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										sc := colors()
										tk := w.layoutTokens()
										fs := float32(15.5)
										if tk.BigScreen {
											fs = tk.Type.CardTitle
										}
										if activeBmp() != nil || sc.Dark {
											col := s.Hex("#FFFFFF")
											if tk.BigScreen && sc.Dark && !focused.Get() {
												col = s.RGBA(255, 255, 255, 0.84)
											}
											return s.Of(
												s.FontSize(fs),
												s.TextColor(col),
												ui.TextShadow(0, 1, 10, s.RGBA(0, 0, 0, 0.65)),
											)
										}
										return s.Of(s.FontSize(fs), s.TextColor(sc.TextPrimary))
									}),
								)
							if epSub != "" {
								ui.Text(epSub).
									Role(ui.RoleNone).
									Label("Continue Episode "+item.Title).
									Style(
										s.Width(s.Fill),
										s.FontWeight(s.Medium),
										s.FontFeatures("tnum"),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.TextAlign(s.Start),
										s.Dynamic(func() s.Attr {
											fs := float32(12)
											if tk := w.layoutTokens(); tk.BigScreen {
												fs = tk.Type.Meta
											}
											if activeBmp() != nil || colors().Dark {
												return s.Of(
													s.FontSize(fs),
													s.TextColor(s.RGBA(255, 255, 255, 0.88)),
													ui.TextShadow(0, 1, 8, s.RGBA(0, 0, 0, 0.65)),
												)
											}
											return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
										}),
									)
							}
						})
					if remStr := formatRemaining(item.Remaining); remStr != "" {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(3, 8),
								s.Radius(6),
								s.NoShrink(true),
								s.Background(s.RGBA(10, 12, 16, 0.66)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
							).Children(func() {
							ui.Text(remStr).Style(
								s.FontWeight(s.Bold),
								s.FontFeatures("tnum"),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.Dynamic(func() s.Attr {
									if tk := w.layoutTokens(); tk.BigScreen {
										return s.FontSize(tk.Type.Badge)
									}
									return s.Of(s.FontSize(10.5), s.FontWeight(s.Medium))
								}),
							)
						})
					}
				})
			}, func() {
				// Collapsed card: display crisp season/episode pill on artwork cards, or stacked episode + title on placeholders
				ui.Show(func() bool { return activeBmp() != nil }, func() {
					if epLabel != "" {
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Left(8),
								s.Bottom(11),
								s.MaxWidth(150),
								s.ZIndex(2),
								s.Padding(3, 8),
								s.Radius(6),
								s.Background(s.RGBA(10, 12, 16, 0.74)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.18)),
								ui.Animate(spotlightOverlayFadeTransition),
								s.Enter(s.Opacity(0)),
								s.Exit(s.Opacity(0)),
							).Children(func() {
							ui.Text(epLabel).
								Role(ui.RoleNone).
								Label("Continue Episode "+item.Title).
								Style(
									s.FontWeight(s.Bold),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.TextColor(s.RGBA(255, 255, 255, 0.96)),
									s.Dynamic(func() s.Attr {
										if tk := w.layoutTokens(); tk.BigScreen {
											return s.FontSize(tk.Type.Badge)
										}
										return s.Of(s.FontSize(10.5), s.FontWeight(s.Semibold))
									}),
								)
						})
					}
				}, func() {
					ui.Column().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(10),
							s.Right(10),
							s.Bottom(11),
							s.ZIndex(2),
							s.Align(s.Start),
							s.Gap(2),
						).Children(func() {
						if epLabel != "" {
							ui.Text(epLabel).
								Role(ui.RoleNone).
								Label("Continue Episode "+item.Title).
								Style(
									s.Width(s.Fill),
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										fs := float32(10.5)
										if tk := w.layoutTokens(); tk.BigScreen {
											fs = tk.Type.Badge
										}
										if colors().Dark {
											return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.78)))
										}
										return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
									}),
								)
						}
						ui.Text(item.Title).
							Role(ui.RoleNone).
							Label("Continue Title "+item.Title).
							Style(
								s.Width(s.Fill),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									fs := float32(12)
									if tk := w.layoutTokens(); tk.BigScreen {
										fs = tk.Type.Meta
									}
									if colors().Dark {
										return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.90)))
									}
									return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
								}),
							)
					})
				})
			})

			// Playback progress bar along the bottom edge
			if progressPct > 0 {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(0),
						s.Right(0),
						s.Bottom(0),
						s.Height(3.5),
						s.ZIndex(3),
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

		// Desktop-only inset focus border overlay for the expanded active card.
		// In Big Screen mode, the single crisp overlay ring inside Continue Thumb owns focus borders.
		ui.Show(func() bool { return !w.isBigScreen() && isActive() }, func() {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.Radius(14),
					s.BorderWidth(2),
					s.ZIndex(4),
					ui.Animate(spotlightOverlayFadeTransition),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						if colors().Dark {
							return s.BorderColor(s.Hex("#FFFFFF"))
						}
						return s.BorderColor(s.Hex("#111827"))
					}),
				)
		})
	})
}

func spotlightPlayback(card MediaCard, det *MediaDetail) (playURL, label string) {
	if det == nil {
		position := card.Position
		if card.Watched {
			position = 0
		}
		return card.PlayURL, heroPlayLabel(position, nil)
	}
	playURL, versions := det.PlayURL, det.Versions
	ep, ok := detailSmartTargetEpisodeForSeason(det, nil)
	if ok {
		playURL, versions = ep.PlayURL, ep.Versions
	}
	if playURL == "" {
		if i := slices.IndexFunc(versions, playableVersion); i >= 0 {
			playURL = versions[i].PlayURL
		}
	}
	return firstNonEmptyStr(playURL, card.PlayURL), heroPlayLabel(det.Position, ep)
}

// renderHomeSpotlight renders an editorial zero-CLS Hero Stage over the full-window
// ambient cover backdrop paired with an interactive spring-animated Expanding Poster
// Showcase Strip: hovering any vertical 2:3 poster smoothly expands it into a wide
// white-bordered 16:9 backdrop card and updates the full-window backdrop, title, rating
// & synopsis above with 0.00 DIP vertical layout shift.
func (w *WelcomeWindow) renderHomeSpotlight(viewCtx context.Context, items []MediaCard, colors func() studio.Colors) {
	if len(items) == 0 {
		return
	}
	ui.Box().
		Role(ui.RoleNone).
		Label("Home Hero Spotlight").
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Background(s.Transparent),
		).Children(func() {
		// Foreground Stage: Generous Top Whitespace + Fixed-Height Zero-CLS Editorial Lockup + Expanding Showcase Strip
		ui.Column().
			Role(ui.RoleNone).
			Label("Spotlight Content").
			Style(
				s.Position(s.Relative),
				s.ZIndex(3),
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Dynamic(w.spotlightContentSpacing),
			).Children(func() {
			// A. Left-Aligned Editorial Lockup (MinHeight preserves calm visual stability without clipping wrapped metadata or CJK text)
			ui.Box().
				Role(ui.RoleNone).
				Label("Spotlight Editorial Box").
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Direction(s.Vertical),
					s.Align(s.Start),
					s.Justify(s.Start),
					s.Dynamic(func() s.Attr {
						padL := homePagePadLeft()
						padR := homePagePadRight()
						if isCompactLayout() {
							h := float32(150)
							if isFoldableCoverPosture() {
								h = 126
							} else if platform.IsShortViewport(viewportSize().Height) {
								h = 134
							}
							return s.Of(s.MinHeight(h), s.Padding(0, padR, 0, padL))
						}
						if isMobileShortLandscape() {
							return s.Of(s.MinHeight(128), s.Padding(0, padR, 0, padL))
						}
						tk := w.layoutTokens()
						if tk.BigScreen && viewportHeight() < tvCompactHeroHeight {
							return s.Padding(0, padR, 0, padL)
						}
						return s.Of(s.MinHeight(tk.Card.HeroEditorialMinH), s.Padding(0, padR, 0, padL))
					}),
				).Children(func() {
				lastSpotlightKey := ""
				ui.Dynamic(func() {
					rawIdx := w.spotlightIdx.Get()
					idx := ((rawIdx % len(items)) + len(items)) % len(items)
					card := items[idx]
					curKey := card.ID + "|" + card.Title
					animateEditorial := w.isBigScreenPeek() && lastSpotlightKey != "" && lastSpotlightKey != curKey
					lastSpotlightKey = curKey
					w.bindAgentPage(NavHome, func(fields map[string]any) {
						fields["featuredTitle"], fields["featuredYear"] = agentText(card.Title), card.Year
						fields["featuredTitles"] = agentTitles(items)
					})

					var det *MediaDetail
					if w.deps.Library != nil {
						if d, ok := w.cachedDetail(w.dataRev.Peek(), card.ID); ok && d != nil {
							det = d
						}
					}

					title := card.Title
					overview := html.UnescapeString(card.Overview)
					genres := card.Genres
					status := card.Status
					rating := card.Rating
					ratings := card.Ratings
					year := card.Year
					var externalIDs map[string]string
					if det != nil {
						if overview == "" {
							overview = html.UnescapeString(det.Overview)
						}
						if len(genres) == 0 {
							genres = det.Genres
						}
						if status == "" {
							status = det.Status
						}
						if rating <= 0 {
							rating = det.Rating
						}
						if len(ratings) == 0 {
							ratings = det.Ratings
						}
						if year <= 0 {
							year = det.Year
						}
						externalIDs = det.ExternalIDs
					}

					editorialAttrs := []s.Attr{
						s.Width(s.Fill),
						s.Align(s.Start),
						s.Gap(0),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.MaxWidth(840)
							}
							return s.MaxWidth(540)
						}),
					}
					if animateEditorial {
						editorialAttrs = append(editorialAttrs,
							ui.Animate(studio.BigScreenPageTransition),
							s.Enter(s.Opacity(0), s.Y(6)),
						)
					}
					ui.Column().
						Role(ui.RoleNone).
						Style(editorialAttrs...).Children(func() {
						w.renderSpotlightTitle(viewCtx, card.ID, title, heroLogoKey(title, card.LogoKey, det), colors)

						// 2. Responsive Metadata Row: wraps cleanly at atomic token boundaries on narrow viewports (zero horizontal clipping)
						ui.Row().
							Label("Spotlight Meta Row").
							Style(
								s.Width(s.Fill),
								s.Margin(10, 0, 0, 0),
								s.NoShrink(true),
								s.Wrap(true),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										return s.Of(s.MinHeight(34), s.GapX(14), s.GapY(8))
									}
									return s.Of(s.MinHeight(24), s.GapX(10), s.GapY(6))
								}),
							).Children(func() {
							metaColor := func() s.Attr {
								if colors().Dark {
									return s.TextColor(s.RGBA(255, 255, 255, 0.84))
								}
								return s.TextColor(s.Hex("#374151"))
							}
							metaStyle := s.Dynamic(func() s.Attr {
								fs := float32(14.5)
								if tk := w.layoutTokens(); tk.BigScreen {
									fs = tk.Type.Meta
								}
								return s.Of(s.FontSize(fs), metaColor())
							})
							hasPrev := false
							kindText := ""
							switch card.Kind {
							case MediaMovie:
								kindText = i18n.T("welcome.nav.movies")
							case MediaSeries:
								kindText = i18n.T("welcome.nav.series")
							case MediaVideo:
								kindText = platformDisplayName(card.Platform)
							}
							if kindText != "" {
								ui.Text(kindText).Style(
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									metaStyle,
								)
								hasPrev = true
							}
							if year > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								yrStr := fmt.Sprintf("%d", year)
								if card.Kind == MediaSeries && detailIsOngoingStatus(status) {
									yrStr += "-"
								}
								ui.Text(yrStr).Style(
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.NoShrink(true),
									metaStyle,
								)
								hasPrev = true
							} else if len(genres) > 0 {
								if hasPrev {
									renderHeroDotSeparator(colors)
								}
								ui.Text(genres[0]).Style(
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoShrink(true),
									metaStyle,
								)
								hasPrev = true
							}
							if rating > 0 || len(ratings) > 0 {
								renderCinemaRatingBadgeItems(rating, ratings, externalIDs, true, colors)
							}
						})

						// 3. 2-Line Synopsis Slot (MinHeight + MaxLines(2) without clipping height so CJK line 2 is never sliced)
						ui.Box().
							Role(ui.RoleNone).
							Label("Spotlight Synopsis").
							Style(
								s.Width(s.Fill),
								s.NoShrink(true),
								s.Align(s.Start),
								s.Justify(s.Start),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										if viewportHeight() < tvCompactHeroHeight {
											return s.Of(s.Height(0), s.Overflow(s.Clip))
										}
										return s.Of(s.Margin(14, 0, 0, 0), s.MinHeight(68))
									}
									if isCompactLayout() {
										return s.Of(s.Margin(10, 0, 0, 0), s.MinHeight(48))
									}
									return s.Of(s.Margin(14, 0, 0, 0), s.MinHeight(48))
								}),
							).Children(func() {
							if ov := strings.TrimSpace(overview); ov != "" {
								ui.Text(ov).Style(
									s.Width(s.Fill),
									s.LineHeight(1.56),
									s.MaxLines(2),
									s.Ellipsis("…"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr {
										tk := w.layoutTokens()
										fs := float32(14)
										if tk.BigScreen {
											fs = tk.Type.Body
										}
										if colors().Dark {
											return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.84)))
										}
										return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
									}),
								)
							}
						})

						var openDetail func()
						if card.ID != "" {
							openDetail = func() { w.openHomeCard(card, "") }
						}
						playURL, playLabel := spotlightPlayback(card, det)
						w.renderSpotlightActions(playLabel, playURL, openDetail, colors)
					})
				})
			})

			// B. Expanding Poster Showcase Strip (matching "本周热门电影" in reference layout)
			ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				return s.Gap(w.layoutTokens().Space.ShelfHeaderGap)
			})).Children(func() {
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
					).
					Children(func() {
						ui.Text(i18n.T("welcome.spotlight.featured")).
							Label("Spotlight Showcase Heading").
							Style(
								s.LetterSpacing(-0.3),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									tk := w.layoutTokens()
									weight := s.Semibold
									if tk.BigScreen {
										weight = s.Bold
									}
									return s.Of(s.FontSize(tk.Type.SectionTitle), s.FontWeight(weight), s.TextColor(colors().TextPrimary))
								}),
							)
					})

				// Fixed-height Showcase Strip container (zero vertical CLS across hover transitions)
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							return s.Height(spotlightStripHeight())
						}),
					).
					Children(func() {
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:            "home:spotlight-strip",
							label:          "Home Spotlight Strip",
							gap:            14,
							stepPx:         492,
							arrowTop:       94,
							usePagePadX:    true,
							bleedUnderRail: true,
						}, w.scrollFor(NavHome), colors, func() {
							for i, item := range items {
								w.renderSpotlightExpandCard(viewCtx, i, len(items), item, colors)
							}
						})
					})
			})
		})
	})
}

// renderSpotlightExpandCard renders one interactive card in the Home Hero Expanding Showcase Strip.
// When active (hovered/selected), it springs open to a 16:9 wide backdrop card matching the poster-wall
// cover height (395×222 on desktop); when inactive, it stands as a 2:3 poster (148×222 on desktop).
func (w *WelcomeWindow) renderSpotlightExpandCard(viewCtx context.Context, idx, total int, card MediaCard, colors func() studio.Colors) {
	isActive := func() bool {
		if total <= 0 {
			return false
		}
		raw := w.spotlightIdx.Get()
		cur := ((raw % total) + total) % total
		return cur == idx
	}

	art := w.spotlightHeroArtwork(w.dataRev.Peek(), card)
	posterSig := w.loadCardArtwork(viewCtx, art.poster)
	backdropSig := posterSig
	if art.backdrop != "" && art.backdrop != art.poster {
		backdropSig = w.loadHeroArtwork(viewCtx, art.backdrop, true)
	} else if art.poster == "" {
		if he, ok := w.fallbackPosterHistoryEntry(w.dataRev.Peek(), card); ok {
			backdropSig = w.loadHistoryArtwork(viewCtx, he)
		}
	}

	focused := ui.NewSignal(false)
	scope := "nav:" + NavHome
	focusKey := "spotlight:" + card.ID
	if focusKey == "spotlight:" {
		focusKey = fmt.Sprintf("spotlight:%d", idx)
	}

	loading := func() bool {
		poster, backdrop := posterSig.Get(), backdropSig.Get()
		return !poster.Ready() && !backdrop.Ready() && (poster.Loading() || backdrop.Loading())
	}
	var btn ui.Element
	btn = ui.ButtonBase().
		FocusRing(false).
		Label("Spotlight Card "+card.Title).
		Busy(loading).
		OnHover(func(in bool) {
			if in {
				w.spotlightIdx.Set(idx)
			}
		}).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				if w.restoringSpotlightAction() {
					return
				}
				w.spotlightIdx.Set(idx)
				w.focusCard(btn, w.mediaCardContextTarget(card, scope, focusKey))
			} else {
				w.clearFocusedCard(focusKey)
			}
		}).
		OnClick(func() { w.openHomeCard(card, "") }).
		Style(
			s.Position(s.Relative),
			s.NoShrink(true),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(spotlightExpandTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				tk := w.layoutTokens()
				activeW, inactiveW, cardH := spotlightCardMetrics()
				surfaceBg := sc.TileSurface
				if sc.Dark {
					surfaceBg = s.Hex("#141822")
				}
				if tk.BigScreen && focused.Get() {
					return s.Of(
						s.Width(activeW),
						s.Height(cardH),
						s.Radius(tk.Card.Radius),
						s.BorderWidth(0),
						s.Background(surfaceBg),
						studio.BigScreenFocusCardLiftAttr(tk, true),
						studio.BigScreenFocusShadow(sc, tk),
					)
				}
				if isActive() {
					if tk.BigScreen {
						if sc.Dark {
							return s.Of(
								s.Width(activeW),
								s.Height(cardH),
								s.Radius(tk.Card.Radius),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
								s.Background(s.Hex("#141822")),
								s.Y(0),
								s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.42)}),
							)
						}
						return s.Of(
							s.Width(activeW),
							s.Height(cardH),
							s.Radius(tk.Card.Radius),
							s.BorderWidth(1),
							s.BorderColor(sc.CardBorder),
							s.Background(sc.TileSurface),
							s.Y(0),
							s.Shadow(s.BoxShadow{Y: 8, Blur: 20, Color: s.RGBA(15, 23, 42, 0.14)}),
						)
					}
					if sc.Dark {
						return s.Of(
							s.Width(activeW),
							s.Height(cardH),
							s.Radius(14),
							s.BorderWidth(2),
							s.BorderColor(s.Hex("#FFFFFF")),
							s.Background(s.Hex("#141822")),
							s.Shadow(s.BoxShadow{Y: 14, Blur: 32, Color: s.RGBA(0, 0, 0, 0.56)}),
						)
					}
					return s.Of(
						s.Width(activeW),
						s.Height(cardH),
						s.Radius(14),
						s.BorderWidth(2.5),
						s.BorderColor(s.Hex("#111827")),
						s.Background(sc.TileSurface),
						s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: s.RGBA(15, 23, 42, 0.22)}),
					)
				}
				if sc.Dark {
					return s.Of(
						s.Width(inactiveW),
						s.Height(cardH),
						s.Radius(12),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
						s.Background(s.Hex("#141822")),
						s.Y(0),
						s.Hover(s.BorderColor(s.RGBA(255, 255, 255, 0.42))),
					)
				}
				return s.Of(
					s.Width(inactiveW),
					s.Height(cardH),
					s.Radius(12),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(15, 23, 42, 0.12)),
					s.Background(sc.TileSurface),
					s.Y(0),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(15, 23, 42, 0.08)}),
					s.Hover(s.BorderColor(s.RGBA(15, 23, 42, 0.34))),
				)
			}),
		)
	w.registerTVTarget(gamepadTarget{
		Element: btn, scope: scope, key: focusKey, primary: idx == 0,
		activate: func() { w.openHomeCard(card, "") }, spotlightActive: isActive,
	})
	w.attachMediaCardContextMenu(btn, card, scope, focusKey)

	btn.Children(func() {
		// Artwork Layer: prefers wide backdrop when expanded, crisp vertical poster when collapsed
		activeBmp := func() *ui.Bitmap {
			if isActive() {
				if b := backdropSig.Get().bmp; b != nil {
					return b
				}
			}
			if p := posterSig.Get().bmp; p != nil {
				return p
			}
			return backdropSig.Get().bmp
		}
		activeImg := func() ui.ImageSource {
			if b := activeBmp(); b != nil {
				return b
			}
			return nil
		}
		ui.Show(func() bool { return activeBmp() != nil }, func() {
			ui.Image(activeImg).
				Fit(ui.Cover).
				Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
		}, func() {
			icon := "film"
			if card.Kind == MediaSeries {
				icon = "tv"
			}
			renderCinemaPlaceholderCover(cinemaPlaceholderOpts{
				title:   card.Title,
				icon:    icon,
				loading: loading,
				bottomGap: func() float32 {
					if isActive() {
						return 30
					}
					return 24
				},
				compact: func() bool { return !isActive() },
			}, colors)
		})

		// Smooth 3-stop Oklab bottom scrim for title legibility without hard edges
		ui.Show(func() bool { return activeBmp() != nil || colors().Dark }, func() {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(92),
					s.ZIndex(1),
					ui.GradientFill(ui.LinearGradient{
						Angle: 180,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
							{Color: s.RGBA(0, 0, 0, 0.18), At: 0.46},
							{Color: s.RGBA(0, 0, 0, 0.74), At: 1.0},
						},
					}),
				)
		})

		// Bottom-left crisp white title shown on expanded active card (or fallback when artwork absent)
		ui.Show(isActive, func() {
			ui.Row().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(14),
					s.Right(14),
					s.Bottom(13),
					s.ZIndex(2),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
				).Children(func() {
				ui.Text(card.Title).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						fs := float32(16)
						if tk.BigScreen {
							fs = tk.Type.CardTitle
						}
						if activeBmp() != nil || sc.Dark {
							col := s.Hex("#FFFFFF")
							if tk.BigScreen && sc.Dark && !focused.Get() {
								col = s.RGBA(255, 255, 255, 0.84)
							}
							return s.Of(
								s.FontSize(fs),
								s.TextColor(col),
								ui.TextShadow(0, 1, 10, s.RGBA(0, 0, 0, 0.65)),
							)
						}
						return s.Of(s.FontSize(fs), s.TextColor(sc.TextPrimary))
					}),
				)
				if card.Rating > 0 {
					ui.Row().
						Role(ui.RoleNone).
						Style(
							s.Padding(3, 8),
							s.Radius(6),
							s.Gap(4),
							s.Align(s.Center),
							s.NoShrink(true),
							s.Background(s.RGBA(10, 12, 16, 0.66)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						).Children(func() {
						welcomeFilledStarIcon(11, detailHeroGoldColor)
						ui.Text(fmt.Sprintf("%.1f", card.Rating)).Style(
							s.FontWeight(s.Bold),
							s.FontFeatures("tnum"),
							s.TextColor(s.Hex("#FFFFFF")),
							s.Dynamic(func() s.Attr {
								if tk := w.layoutTokens(); tk.BigScreen {
									return s.FontSize(tk.Type.Badge)
								}
								return s.Of(s.FontSize(11), s.FontWeight(s.Semibold))
							}),
						)
					})
				}
			})
		}, func() {
			// Subtle single-line title on collapsed poster bottom if no poster art is loaded yet
			ui.Show(func() bool { return !posterSig.Get().Ready() }, func() {
				ui.Text(card.Title).
					Role(ui.RoleNone).
					Style(
						s.Position(s.Absolute),
						s.Left(10),
						s.Right(10),
						s.Bottom(10),
						s.ZIndex(2),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							sc := colors()
							tk := w.layoutTokens()
							fs := float32(12)
							if tk.BigScreen {
								fs = tk.Type.Meta
							}
							col := sc.TextPrimary
							if sc.Dark {
								col = s.RGBA(255, 255, 255, 0.92)
							}
							return s.Of(s.FontSize(fs), s.TextColor(col))
						}),
					)
			})
		})

		studio.RenderBigScreenFocusRingOverlay(
			func() bool { return w.isBigScreen() && focused.Get() },
			func() float32 { return w.layoutTokens().Card.Radius },
			colors,
		)
	})
}

func (w *WelcomeWindow) renderQuickOpenCard(colors func() studio.Colors) {
	aboutSoftCard("Quick Open Card", colors, s.Position(s.Relative), func() {
		emptystate.Render(emptystate.Config{
			Illustration: emptystate.MediaIllustration(),
			Title:        i18n.T("welcome.onboarding.title"),
			Description:  i18n.T("welcome.onboarding.subtitle"),
			Compact:      true,
			Colors:       studio.EmptyStatePalette(colors),
			Actions: []emptystate.Action{
				{
					Label:   i18n.T("welcome.quickOpen.openFile"),
					Primary: true,
					OnClick: w.triggerOpenFile,
				},
				{
					Label:   i18n.T("welcome.quickOpen.connectSources"),
					OnClick: w.showSourceChoices,
				},
			},
		})

		ui.ButtonBase().
			FocusRing(false).
			Label(i18n.T("welcome.quickOpen.dismiss")).
			Tooltip(i18n.T("welcome.quickOpen.dismiss")).
			OnClick(func() { w.quickOpenDismissed.Set(true) }).
			Style(
				s.Position(s.Absolute),
				s.Top(12),
				s.Right(12),
				s.Width(26),
				s.Height(26),
				s.Radius(13),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					return s.Hover(s.Background(colors().PressedBg))
				}),
			).Children(func() {
			welcomeLineIcon("x", 14, 1.75, studio.SubtleIconColor)
		})
	})
}

func (w *WelcomeWindow) continueWideCard(viewCtx context.Context, item ContinueItem, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	ratio := item.ProgressRatio()

	posterSourceURL := continuePosterSourceURL(item)
	var thumbSig *ui.Signal[artworkSlot]
	if item.BackdropKey != "" {
		thumbSig = w.loadCardArtwork(viewCtx, item.BackdropKey)
	} else if item.PosterKey != "" {
		thumbSig = w.loadCardArtwork(viewCtx, item.PosterKey)
	} else {
		thumbSig = w.loadHistoryArtwork(viewCtx, model.HistoryEntry{
			URL: posterSourceURL, Name: item.Title, Progress: item.Position, Duration: item.Duration,
			IsNetwork: item.IsNetwork && strings.TrimSpace(item.LocalPath) == "",
		})
	}

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.Width(shelfCardWidth(232, 196, 28))
			}),
		).Children(func() {
		var btn ui.Element
		scope := "nav:" + NavHome
		focusKey := "continue-wide:" + item.ID
		openCard := func() {
			if item.URL != "" {
				w.capturePlayerLaunchOrigin(btn, 12)
				w.playURL(item.URL)
			} else if item.MediaID != "" {
				w.OpenDetail(item.MediaID)
			}
		}
		btn = ui.ButtonBase().
			FocusRing(false).
			Label("Continue "+item.Title).
			Busy(func() bool { return thumbSig.Get().Loading() }).
			OnFocus(func(in bool) {
				focused.Set(in)
				if in {
					w.focusCard(btn, w.continueContextTarget(item, scope, focusKey))
				} else {
					w.clearFocusedCard(focusKey)
				}
			}).
			OnClick(openCard).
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
			)
		w.registerTVTarget(gamepadTarget{Element: btn, scope: scope, key: focusKey, shelf: "home:continue", activate: openCard})
		w.bindAgentCard(btn, item.Title)
		w.attachContinueCardContextMenu(btn, item, item.MediaID != "" && w.deps.Library != nil, scope, focusKey)
		btn.Children(func() {
			// 16:9 Wide Thumbnail Surface
			ui.Box().
				Role(ui.RoleNone).
				Label("Continue Thumb "+item.Title).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(12),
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
								s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Radius(tk.Card.Radius),
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return thumbSig.Get().Ready() }, func() {
					ui.Image(func() ui.ImageSource { return thumbSig.Get().bmp }).
						Fit(ui.Cover).
						Label("Continue Image "+item.Title).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					iconName := "film"
					if isAudioFilename(posterSourceURL) {
						iconName = "music"
					}
					renderCinemaPlaceholderCover(cinemaPlaceholderOpts{
						title:   item.Title,
						icon:    iconName,
						loading: func() bool { return thumbSig.Get().Loading() },
						compact: func() bool { return true },
					}, colors)
				})

				// Bottom dark gradient scrim (only over actual artwork so placeholders stay clean)
				ui.Show(func() bool { return thumbSig.Get().Ready() }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(52),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.68), At: 1.0},
								},
							}),
						)
				})

				// Top-left source & offline badges
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						badgeFS := s.Dynamic(func() s.Attr {
							if tk := w.layoutTokens(); tk.BigScreen {
								return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
							}
							return s.FontSize(10)
						})
						badge := continueSourceBadge(item)
						if badge != "" {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.Background(s.RGBA(10, 12, 16, 0.66)),
							).Children(func() {
								ui.Text(badge).Style(
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
									badgeFS,
								)
							})
						}
						if item.IsOffline {
							renderOfflineMicroBadge(
								"Continue Offline Badge "+item.Title,
								i18n.T("welcome.badge.offline"),
							)
						}
						if item.IsNextUp {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Background(studio.AccentBlue.Alpha(0.90)),
							).Children(func() {
								ui.Text(i18n.T("welcome.badge.nextUp")).Style(
									s.FontWeight(s.Semibold),
									s.TextColor(s.Hex("#FFFFFF")),
									badgeFS,
								)
							})
						}
					})

				// Top-right live playing device badge (fades out when hover quick actions appear)
				if item.IsPlaying {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(8),
							s.Right(8),
							s.ZIndex(2),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Opacity(0)
								}
								return s.Opacity(1)
							}),
						).Children(func() {
						w.renderContinuePlayingPill(item, true, 148)
					})
				}

				// Center Liquid Glass play indicator (only when clicking directly launches the player)
				if item.URL != "" {
					w.renderCardPlayOverlay("Continue Play Overlay "+item.Title, hovered.Get, 42)
				}

				// Bottom-right remaining time pill
				if remStr := formatRemaining(item.Remaining); remStr != "" {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(8),
							s.Bottom(9),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
						).Children(func() {
						ui.Text(remStr).Style(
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

				// Bottom progress hairline
				if ratio > 0 {
					pct := max(ratio*100, float32(3))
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
							s.Width(s.Percent(pct)),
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

			// Title + subtitle
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(item.Title).
					Role(ui.RoleNone).
					Label("Continue Title "+item.Title).
					Style(
						s.FontWeight(s.Semibold),
						s.LineHeight(1.28),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							sc := colors()
							tk := w.layoutTokens()
							fs := float32(13)
							col := sc.TextPrimary
							if tk.BigScreen {
								fs = tk.Type.CardTitle
								if sc.Dark && !focused.Get() {
									col = sc.TextPrimary.Alpha(0.84)
								}
							}
							return s.Of(s.FontSize(fs), s.TextColor(col))
						}),
					)
				var wideDet *MediaDetail
				if item.MediaID != "" && w.deps.Library != nil {
					if d, ok := w.deps.Library.GetDetail(item.MediaID); ok && d != nil {
						wideDet = d
					}
				}
				sub := item.Subtitle
				if epLabel := continueEpisodeLabel(item, wideDet); epLabel != "" {
					sub = continueEpisodeSubtitle(item, wideDet, epLabel)
				}
				if sub != "" {
					ui.Text(sub).Style(
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
				}
			})
		})

		// Top-right hover quick actions: Mark Watched & Remove from Continue Watching
		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Top(7),
				s.Right(7),
				s.ZIndex(3),
				s.Gap(4),
				ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					if hovered.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			).Children(func() {
			if item.MediaID != "" && w.deps.Library != nil {
				ui.ButtonBase().
					FocusRing(false).
					Label(i18n.T("welcome.continue.markWatched")+" "+item.Title).
					Tooltip(i18n.T("welcome.continue.markWatched")).
					OnClick(func() {
						_ = w.deps.Library.MarkWatched(item.MediaID, item.EpisodeID, true)
						w.Refresh()
					}).
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(12),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(0, 0, 0, 0.72)),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						s.Cursor(s.CursorPointer),
					).Children(func() {
					welcomeLineIcon("check", 12, 2.0, whiteIconColor)
				})
			}
			ui.ButtonBase().
				FocusRing(false).
				Label(i18n.T("welcome.continue.remove")+" "+item.Title).
				Tooltip(i18n.T("welcome.continue.remove")).
				OnClick(func() {
					if strings.HasPrefix(item.ID, "hist:") {
						if w.deps.History != nil {
							_ = w.deps.History.Remove(strings.TrimPrefix(item.ID, "hist:"))
						}
					} else if w.deps.Library != nil {
						_ = w.deps.Library.RemoveContinue(item.ID)
					}
					w.Refresh()
				}).
				Style(
					s.Width(24),
					s.Height(24),
					s.Radius(12),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.RGBA(0, 0, 0, 0.72)),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				welcomeLineIcon("x", 12, 2.0, whiteIconColor)
			})
		})
	})
}

func whiteIconColor(bool) s.Color { return s.Hex("#FFFFFF") }

func renderOfflineMicroBadge(label, text string, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Radius(5),
		s.Gap(3),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.RGBA(12, 166, 114, 0.92)),
		s.Dynamic(func() s.Attr {
			if isBigScreenActive() {
				return s.Of(s.Padding(3, 8), s.Radius(7))
			}
			return s.Padding(2, 6)
		}),
	}
	attrs = append(attrs, extra...)
	ui.Row().
		PassThrough(true).
		Label(label).
		Style(attrs...).
		Children(func() {
			welcomeLineIcon("check", 10, 2.2, whiteIconColor)
			ui.Text(text).
				Role(ui.RoleNone).
				Style(
					s.FontWeight(s.Bold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextColor(s.Hex("#FFFFFF")),
					s.Dynamic(func() s.Attr {
						if tk := currentLayoutTokens(); tk.BigScreen {
							return s.FontSize(tk.Type.Badge)
						}
						return s.Of(s.FontSize(9.5), s.FontWeight(s.Semibold))
					}),
				)
		})
}

func renderDownloadingMicroBadge(label, text string, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Radius(5),
		s.Gap(3),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(studio.AccentBlue.Alpha(0.92)),
		s.Dynamic(func() s.Attr {
			if isBigScreenActive() {
				return s.Of(s.Padding(3, 8), s.Radius(7))
			}
			return s.Padding(2, 6)
		}),
	}
	attrs = append(attrs, extra...)
	ui.Row().
		PassThrough(true).
		Label(label).
		Style(attrs...).
		Children(func() {
			welcomeLineIcon("download", 10, 2.0, whiteIconColor)
			ui.Text(text).
				Role(ui.RoleNone).
				Style(
					s.FontWeight(s.Bold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextColor(s.Hex("#FFFFFF")),
					s.Dynamic(func() s.Attr {
						if tk := currentLayoutTokens(); tk.BigScreen {
							return s.FontSize(tk.Type.Badge)
						}
						return s.Of(s.FontSize(9.5), s.FontWeight(s.Semibold))
					}),
				)
		})
}

func (w *WelcomeWindow) renderPluginHomeSection(m pluginui.SlotMutation, colors func() studio.Colors) {
	ui.Column().
		Label("Plugin Home Section "+m.ID).
		Style(s.Width(s.Fill), s.Gap(10)).
		Children(func() {
			if m.Surface.Title != "" {
				var onAction func()
				actionLabel := ""
				if m.Surface.Route != "" {
					actionLabel = i18n.T("welcome.action.viewAll")
					route := m.Surface.Route
					onAction = func() { w.NavigatePluginRoute(route) }
				}
				w.sectionHeader(m.Surface.Title, 0, actionLabel, onAction, colors)
			}
			if m.Surface.Mode == pluginui.SurfaceModeWebView {
				surfID := firstNonEmptyStr(m.Surface.SurfaceID, m.ID)
				if host := w.resolveWebViewHost(m.PluginID, surfID, m.Surface.Entry); host != nil {
					studio.StudioCard("Plugin Home WebView "+m.ID, colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
						w.renderWelcomeWebView(host, "Plugin Home WebView "+m.ID, 240, colors)
					})
					return
				}
			}
			if surf, ok := w.resolveSDUISurface(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, m.ID)); ok {
				pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, m.PluginID, surf.SurfaceID, nil))
			}
		})
}

func (w *WelcomeWindow) posterRowItem(viewCtx context.Context, scope string, card MediaCard, colors func() studio.Colors) {
	w.posterRowItemWithAction(viewCtx, scope, card, colors, nil)
}

func (w *WelcomeWindow) posterRowItemWithAction(viewCtx context.Context, scope string, card MediaCard, colors func() studio.Colors, activate func()) {
	ui.Box().Style(
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			return s.Width(posterRowCardWidthFor(w.layoutTokens()))
		}),
	).Children(func() {
		w.posterCardWithAction(viewCtx, scope, card, colors, activate)
	})
}

func (w *WelcomeWindow) cardEvalCtx(card MediaCard) map[string]any {
	ctx := w.slotEvalCtx()
	ctx["mediaId"] = card.ID
	ctx["mediaKind"] = string(card.Kind)
	ctx["title"] = card.Title
	ctx["year"] = card.Year
	ctx["sourceId"] = card.SourceID
	ctx["favorite"] = card.Favorite
	ctx["isOffline"] = card.IsOffline
	return ctx
}

func (w *WelcomeWindow) welcomeCardBadges(card MediaCard) []pluginui.SlotMutation {
	if !w.hasWelcomeCardBadgeSlots() {
		return nil
	}
	res := w.cardSlots.registry.ResolveSlot(pluginui.SlotWelcomeCardBadges, nil, w.cardEvalCtx(card))
	var badges []pluginui.SlotMutation
	for _, item := range res.Items {
		if item.Mutation != nil {
			badges = append(badges, *item.Mutation)
		}
	}
	return append(badges, res.SlotAugments...)
}

func formatMediaCardEpisodeLabel(card MediaCard) string {
	if card.CurrentEpisode > 0 {
		if card.CurrentSeason > 1 {
			return i18n.Tf("welcome.card.seasonEpisode", map[string]any{
				"season":  card.CurrentSeason,
				"episode": card.CurrentEpisode,
			})
		}
		return i18n.Tf("welcome.card.episodeNum", map[string]any{
			"episode": card.CurrentEpisode,
		})
	}
	return strings.TrimSpace(card.EpisodeCode)
}

func formatMediaCardStatus(card MediaCard) (string, bool) {
	if card.Live {
		parts := make([]string, 0, 3)
		if card.OriginalTitle != "" && card.OriginalTitle != card.Title {
			parts = append(parts, card.OriginalTitle)
		}
		if len(card.Genres) > 0 {
			parts = append(parts, strings.Join(card.Genres, " / "))
		}
		if len(card.Countries) > 0 {
			parts = append(parts, card.Countries[0])
		}
		return strings.Join(parts, " · "), false
	}
	if card.Kind == MediaSeries && card.EpisodeCount > 0 {
		if card.Watched {
			return i18n.T("welcome.card.watched") + " · " + i18n.Tf("welcome.card.totalEpisodes", map[string]any{
				"count": card.EpisodeCount,
			}), false
		}
		if card.Position > 0 {
			epLbl := formatMediaCardEpisodeLabel(card)
			if epRatio := card.EpisodeProgressRatio(); epRatio > 0 {
				pct := max(1, int(math.Round(float64(epRatio*100))))
				if epLbl != "" {
					return fmt.Sprintf("%s · %d%%", epLbl, pct), true
				}
				return i18n.Tf("welcome.card.progressPct", map[string]any{"pct": pct}), true
			}
			if epLbl != "" {
				if card.WatchedCount > 0 {
					return fmt.Sprintf("%s · %d/%d", epLbl, card.WatchedCount, card.EpisodeCount), true
				}
				return epLbl, true
			}
		}
		if card.WatchedCount > 0 {
			epLbl := formatMediaCardEpisodeLabel(card)
			if epLbl != "" {
				return fmt.Sprintf("%s · %d/%d", epLbl, card.WatchedCount, card.EpisodeCount), true
			}
			return i18n.Tf("welcome.card.watchedEps", map[string]any{
				"watched": card.WatchedCount,
				"total":   card.EpisodeCount,
			}), true
		}
		return "", false
	}

	if card.Watched {
		return i18n.T("welcome.card.watched"), false
	}
	if ratio := card.ProgressRatio(); ratio > 0 {
		pct := max(1, int(math.Round(float64(ratio*100))))
		pctStr := i18n.Tf("welcome.card.progressPct", map[string]any{"pct": pct})
		dur := card.ProgressDur
		if dur <= 0 {
			dur = card.Duration
		}
		if remStr := formatRemaining(dur - card.Position); remStr != "" {
			return pctStr + " · " + remStr, true
		}
		return pctStr, true
	}
	return "", false
}

func renderCardProgressBar(label string, ratio float32) {
	if ratio <= 0 {
		return
	}
	pct := max(ratio*100, float32(3))
	barH := s.Dynamic(func() s.Attr {
		if isBigScreenActive() {
			return s.Height(4.5)
		}
		return s.Height(3.5)
	})
	ui.Box().
		Role(ui.RoleNone).
		Label(label).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Right(0),
			s.Bottom(0),
			s.ZIndex(3),
			barH,
			s.Background(s.RGBA(255, 255, 255, 0.22)),
		).Children(func() {
		ui.Box().Style(
			s.Width(s.Percent(pct)),
			barH,
			s.Background(studio.AccentBlue),
		)
	})
}

func renderCardWatchedBadge(label string, top, right float32) {
	renderCardWatchedBadgeAnimated(label, top, right, nil)
}

func renderCardWatchedBadgeAnimated(label string, top, right float32, visible func() bool) {
	attrs := []s.Attr{
		s.Position(s.Absolute),
		s.Top(top),
		s.Right(right),
		s.ZIndex(2),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(studio.LightColors.Positive.Alpha(0.92)),
		s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.35)}),
		s.Dynamic(func() s.Attr {
			if isBigScreenActive() {
				return s.Of(s.Width(26), s.Height(26), s.Radius(13))
			}
			return s.Of(s.Width(18), s.Height(18), s.Radius(9))
		}),
	}
	if visible != nil {
		attrs = append(attrs,
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				if visible() {
					return s.Opacity(1)
				}
				return s.Opacity(0)
			}),
		)
	}
	ui.Box().
		Role(ui.RoleNone).
		Label(label).
		PassThrough(true).
		Style(attrs...).Children(func() {
		ui.Dynamic(func() {
			sz := float32(10)
			if isBigScreenActive() {
				sz = 14
			}
			welcomeLineIcon("check", sz, 2.2, whiteIconColor)
		})
	})
}

func renderCardUnwatchedDot(top, right float32) {
	ui.Box().
		Role(ui.RoleNone).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Top(top),
			s.Right(right),
			s.ZIndex(2),
			s.Width(8),
			s.Height(8),
			s.Radius(4),
			s.Background(studio.AccentBlue),
			s.Shadow(s.BoxShadow{Y: 0, Blur: 6, Color: studio.AccentBlue.Alpha(0.65)}),
		)
}

func (w *WelcomeWindow) renderCardPlayOverlay(label string, hovered func() bool, size float32) {
	if size <= 0 {
		size = 42
	}
	iconSize := float32(14)
	if size <= 38 {
		iconSize = 13
	}
	ui.Show(func() bool { return !w.isBigScreen() }, func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(2),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label(label).
				PassThrough(true).
				MaterialFunc(func() ui.Material {
					if w.isReducedGlass() {
						return nil
					}
					// The shader samples the cover already painted in this window.
					return glass.Glass{
						Interactive: true,
						Style:       glass.Clear,
						Tint:        s.RGBA(14, 16, 22, 0.34),
					}
				}).
				Style(
					s.Width(size),
					s.Height(size),
					s.Radius(size/2),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Padding(0, 0, 0, 1.5),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.28)}),
					ui.Animate(detailCardTransition),
					s.Dynamic(func() s.Attr {
						var base s.Attr = s.Of()
						if w.isReducedGlass() {
							base = s.Of(
								s.Background(s.RGBA(10, 12, 18, 0.68)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.28)),
							)
						}
						if hovered() {
							return s.Of(base, s.Opacity(1), s.Scale(1.0))
						}
						return s.Of(base, s.Opacity(0), s.Scale(0.86))
					}),
				).Children(func() {
				welcomeFilledPlayIcon(iconSize, whiteIconColor)
			})
		})
	})
}

// Keep free-form catalog copy within the native single-line metadata row.
// Technical badges and progress indicators have their own display semantics.
func cardMetadataParts(card MediaCard, parts []string) []string {
	if !catalogMediaID(card.ID) {
		return parts
	}
	if subtitle := strings.TrimSpace(card.Subtitle); subtitle != "" {
		parts = []string{subtitle}
	}
	source := firstNonEmptyStr(card.SourceName, i18n.T("welcome.sources.statusOnline"))
	if card.MultipleSources {
		source = i18n.T("welcome.card.multipleSources")
	}
	if slices.Contains(parts, source) {
		return parts
	}
	return append([]string{source}, parts...)
}

func (w *WelcomeWindow) fallbackDetailHistoryEntry(det *MediaDetail) (model.HistoryEntry, bool) {
	if det == nil || det.Live {
		return model.HistoryEntry{}, false
	}
	playURL := strings.TrimSpace(det.PlayURL)
	if playURL == "" && len(det.Versions) > 0 {
		playURL = strings.TrimSpace(det.Versions[0].PlayURL)
	}
	if playURL == "" {
		for _, season := range det.Seasons {
			for _, ep := range season.Episodes {
				if u := strings.TrimSpace(ep.PlayURL); u != "" {
					playURL = u
					break
				}
			}
			if playURL != "" {
				break
			}
		}
	}
	if playURL == "" {
		return model.HistoryEntry{}, false
	}
	he := model.HistoryEntry{
		URL:       playURL,
		Name:      det.Title,
		Progress:  det.Position,
		Duration:  det.Runtime,
		IsNetwork: isSourceOrNetworkURL(playURL),
	}
	if !w.canLoadHistoryPoster(he) {
		return model.HistoryEntry{}, false
	}
	return he, true
}

func isSourceOrNetworkURL(raw string) bool {
	if strings.HasPrefix(raw, "beeplayer-file:") || strings.HasPrefix(raw, "beeplayer-vfs:") {
		return true
	}
	if u, err := url.Parse(raw); err == nil {
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "rtsp", "rtmp", "smb", "webdav", "s3", "ftp", "sftp", "nfs":
			return true
		}
	}
	return false
}

func (w *WelcomeWindow) fallbackPosterHistoryEntry(rev uint64, card MediaCard) (model.HistoryEntry, bool) {
	if card.PosterKey != "" || card.BackdropKey != "" || card.Live || card.ID == "" || card.platformSource(card.SourceID) || w.deps.Library == nil {
		return model.HistoryEntry{}, false
	}
	det, ok := w.cachedDetail(rev, card.ID)
	if !ok || det == nil {
		return model.HistoryEntry{}, false
	}
	return w.fallbackDetailHistoryEntry(det)
}

func (w *WelcomeWindow) loadCardArtworkOrFrame(viewCtx context.Context, card MediaCard, artKey string, allowNetworkFrame bool) *ui.Signal[artworkSlot] {
	if artKey != "" {
		return w.loadCardArtwork(viewCtx, artKey)
	}
	he, ok := w.fallbackPosterHistoryEntry(w.dataRev.Peek(), card)
	if !ok || (he.IsNetwork && !allowNetworkFrame) {
		return ui.NewSignal(artworkSlot{})
	}
	return w.loadHistoryArtwork(viewCtx, he)
}

func (w *WelcomeWindow) openHomeCard(card MediaCard, matchTag string) {
	// Restore the actual listing, never the search group's presentation.
	if strings.HasPrefix(matchTag, "poster:search:") {
		for _, entry := range w.catalogWall.series[card.ID] {
			if entry.card.ID == card.ID {
				card = entry.card
				break
			}
		}
	}
	// A visible shelf can outlive the app's bounded card cache.
	if catalogMediaID(card.ID) {
		if lib, ok := w.deps.Library.(interface{ RestoreCatalogHeader(MediaCard) }); ok {
			lib.RestoreCatalogHeader(card)
		}
	}
	w.openDetailFrom(card.ID, matchTag)
}

func (w *WelcomeWindow) openHomeCardFromElement(el ui.Element, card MediaCard, matchTag string, thumbAspect float32) {
	if strings.HasPrefix(matchTag, "poster:detail:") || strings.HasPrefix(matchTag, "video:detail:") {
		w.openRecommendation(card)
		return
	}
	var thumbH float32
	if el.Valid() {
		if r := el.Bounds(); r.W > 4 && thumbAspect > 0 {
			thumbH = r.W / thumbAspect
		}
	}
	var subParts []string
	if card.Year > 0 {
		subParts = append(subParts, fmt.Sprintf("%d", card.Year))
	}
	if card.Rating > 0 {
		subParts = append(subParts, fmt.Sprintf("★ %.1f", card.Rating))
	}
	w.captureDetailCardOrigin(el, thumbH, card.Title, strings.Join(subParts, " · "), 14)
	w.openHomeCard(card, matchTag)
}

func (w *WelcomeWindow) posterCard(viewCtx context.Context, scope string, card MediaCard, colors func() studio.Colors) {
	w.posterCardWithAction(viewCtx, scope, card, colors, nil)
}

func (w *WelcomeWindow) posterCardWithAction(viewCtx context.Context, scope string, card MediaCard, colors func() studio.Colors, activate func()) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	highlighted := func() bool { return hovered.Get() || focused.Get() }
	progressRatio := card.ProgressRatio()
	bottomInset := float32(8)
	if progressRatio > 0 {
		bottomInset = 11
	}
	bmpSig := w.loadCardArtworkOrFrame(viewCtx, card, card.PosterKey, strings.HasPrefix(scope, "home:"))

	matchTag := "poster:" + scope + ":" + card.ID
	focusScope := "nav:" + w.CurrentNav()
	if strings.HasPrefix(scope, "home:") {
		focusScope = "nav:" + NavHome
	} else if strings.HasPrefix(scope, "detail:") {
		focusScope = scope
	}
	var btn ui.Element
	if activate == nil {
		activate = func() { w.openHomeCardFromElement(btn, card, matchTag, 2.0/3.0) }
	}
	btn = ui.ButtonBase().
		FocusRing(false).
		Label(card.Title).
		OnHover(hovered.Set).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.focusCard(btn, w.mediaCardContextTarget(card, focusScope, matchTag))
			} else {
				w.clearFocusedCard(matchTag)
			}
		}).
		OnClick(activate).
		Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Gap(8),
			s.Radius(14),
			s.Cursor(s.CursorPointer),
			ui.Animate(cardZoomSourceTransition(matchTag, w.detailMatchSeq)),
			ui.LiveOpacity(func() float32 {
				if w.isCoverMorphHidden(matchTag) {
					return 0
				}
				return 1
			}),
			s.Dynamic(func() s.Attr {
				a := colors().Appearance
				if w.isBigScreen() {
					a = a.ForTV()
				}
				return s.Of(
					a.Frame("poster", 14),
					studio.BigScreenFocusCardLiftAttr(w.layoutTokens(), focused.Get()),
				)
			}),
		)
	w.registerTVTarget(gamepadTarget{
		Element: btn, scope: focusScope, key: matchTag, shelf: scope,
		activate: activate,
	})
	w.bindAgentCard(btn, card.Title)
	w.attachMediaCardContextMenu(btn, card, focusScope, matchTag)

	btn.Children(func() {
		// 2:3 Cinema Poster Surface with elevation hover lift & ambient scrim
		ui.Box().
			Role(ui.RoleNone).
			Label("Poster Thumb "+card.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.AspectRatio(2.0/3.0),
				s.Radius(12),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr { return ui.Animate(colors().Appearance.Transition(detailCardTransition)) }),
				s.Dynamic(func() s.Attr {
					sc := colors()
					tk := w.layoutTokens()
					radius := sc.Appearance.Radius("poster", tk.Card.Radius)
					if tk.BigScreen && focused.Get() {
						return s.Of(
							s.Radius(radius),
							s.BorderWidth(0),
							s.Background(sc.TileSurface),
							studio.BigScreenFocusShadow(sc, tk),
						)
					}
					if highlighted() {
						border := sc.WellHoverBorder
						shadowColor := s.RGBA(0, 0, 0, 0.45)
						if !sc.Dark {
							border = sc.Brand.Alpha(0.45)
							shadowColor = s.RGBA(15, 23, 42, 0.22)
						}
						return s.Of(
							s.Radius(radius),
							s.Background(sc.TileSurface),
							s.BorderColor(border),
							s.Y(-3),
							s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: shadowColor}),
						)
					}
					return s.Of(
						s.Radius(radius),
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			if card.Live {
				renderChannelArt(card, bmpSig, colors)
			} else {
				ui.Show(func() bool { return bmpSig.Get().Ready() }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Insets(0),
							s.Radius(11),
							s.Overflow(s.Clip),
							s.ZIndex(0),
						).Children(func() {
						ui.Image(func() ui.ImageSource { return bmpSig.Get().bmp }).
							Fit(ui.Cover).
							Style(s.Position(s.Absolute), s.Insets(0))
					})
				}, func() {
					placeholderIcon := "film"
					if card.Kind == MediaSeries {
						placeholderIcon = "tv"
					}
					renderCinemaPlaceholderCover(cinemaPlaceholderOpts{
						title:   card.Title,
						icon:    placeholderIcon,
						loading: func() bool { return bmpSig.Get().Loading() },
						compact: func() bool { return true },
					}, colors)
					if card.platformSource(card.SourceID) {
						ui.Show(func() bool { return !bmpSig.Get().Loading() }, func() {
							w.renderIndexCoverTitle(card, colors)
						})
					}
				})

				// Smooth 3-stop Oklab bottom cinema scrim (only when poster art is loaded so placeholders stay crisp)
				ui.Show(func() bool { return bmpSig.Get().Ready() }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(88),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Oklab: true,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.12), At: 0.45},
									{Color: s.RGBA(0, 0, 0, 0.58), At: 1.0},
								},
							}),
						)
				})

			}
			// Top-left frosted quality micro-badges (4K / DV / HDR10+); live tiles render their own LIVE badge
			if !card.Live && len(card.Tags) > 0 {
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, tag := range card.Tags[:min(len(card.Tags), 2)] {
							ui.Box().Style(
								s.Padding(2, 5.5),
								s.Radius(5),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
								s.Background(s.RGBA(10, 12, 16, 0.68)),
							).Children(func() {
								ui.Text(tag).Style(
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.95)),
									s.Dynamic(func() s.Attr {
										if w.isBigScreen() {
											return s.FontSize(w.scaleTokens().MinFontSize)
										}
										return s.FontSize(9.5)
									}),
								)
							})
						}
					})
			}

			// Top-right unwatched / watched indicator (numeric pill for series, checkmark when watched, luminous dot for unwatched movies)
			if card.UnwatchedCount > 0 {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Right(8),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(studio.AccentBlue),
						s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: studio.AccentBlue.Alpha(0.45)}),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.Of(s.MinWidth(28), s.Height(28), s.Padding(0, 8), s.Radius(14))
							}
							return s.Of(s.MinWidth(20), s.Height(20), s.Padding(0, 6), s.Radius(10))
						}),
					).Children(func() {
					ui.Text(fmt.Sprintf("%d", card.UnwatchedCount)).Style(
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.TextColor(s.Hex("#FFFFFF")),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.FontSize(w.scaleTokens().MinFontSize)
							}
							return s.FontSize(10)
						}),
					)
				})
			} else if card.Watched {
				renderCardWatchedBadge("Watched Badge "+card.Title, 8, 8)
			} else if card.Unwatched {
				renderCardUnwatchedDot(9, 9)
			}

			// Bottom-left offline / downloading status micro-badge
			if card.IsOffline {
				badgeText := i18n.T("welcome.badge.offline")
				if card.EpisodeCount > 0 && card.OfflineCount > 0 && card.OfflineCount < card.EpisodeCount {
					badgeText = fmt.Sprintf("%d/%d", card.OfflineCount, card.EpisodeCount)
				}
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					badgeText,
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(8),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(8),
					s.ZIndex(2),
				)
			}

			// Bottom-right gold rating pill + plugin-contributed overlay badges (welcome.card.badges)
			if badgeMuts := w.welcomeCardBadges(card); len(badgeMuts) > 0 || card.Rating > 0 {
				row := ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Bottom(bottomInset), s.Right(8), s.ZIndex(2), s.Gap(4), s.Align(s.Center))
				if len(badgeMuts) > 0 {
					row.Label("Plugin Card Badges " + card.ID)
				}
				row.Children(func() {
					if card.Rating > 0 {
						ui.Row().
							Role(ui.RoleNone).
							Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Gap(3),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.RGBA(10, 12, 16, 0.72)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							).Children(func() {
							welcomeFilledStarIcon(9.5, detailHeroGoldColor)
							ui.Text(fmt.Sprintf("%.1f", card.Rating)).Style(
								s.FontWeight(s.Semibold),
								s.FontFeatures("tnum"),
								s.TextColor(s.Hex("#FFFFFF")),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										return s.FontSize(w.scaleTokens().MinFontSize)
									}
									return s.FontSize(10)
								}),
							)
						})
					}
					for _, mut := range badgeMuts {
						mt := mut
						if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
							if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
								pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
									"mediaId": card.ID,
								}))
								continue
							}
						}
						txt := mutationBadgeText(mt)
						if txt == "" {
							txt = strings.TrimSpace(mt.Surface.Title)
						}
						if txt == "" {
							continue
						}
						bg := s.RGBA(0, 0, 0, 0.74)
						switch mutationBadgeTone(mt) {
						case "brand":
							if mt.Surface.Meta != nil && mt.Surface.Meta["tone"] == "brand" {
								bg = studio.AccentBlue.Alpha(0.90)
							}
						case "positive":
							bg = studio.LightColors.Positive.Alpha(0.90)
						case "warning":
							bg = studio.AccentAmber.Alpha(0.90)
						case "danger":
							bg = studio.LightColors.Danger.Alpha(0.90)
						}
						ui.Box().
							Label("Card Plugin Badge "+card.ID+" "+txt).
							Style(
								s.Padding(2, 5.5),
								s.Radius(5),
								s.Background(bg),
							).Children(func() {
							ui.Text(txt).Style(
								s.FontWeight(s.Semibold),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.Dynamic(func() s.Attr {
									if tk := w.layoutTokens(); tk.BigScreen {
										return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
									}
									return s.FontSize(9.5)
								}),
							)
						})
					}
				})
			}

			// Bottom playback progress hairline
			renderCardProgressBar("Poster Progress "+card.Title, progressRatio)

			studio.RenderBigScreenFocusRingOverlay(
				func() bool { return w.isBigScreen() && focused.Get() },
				func() float32 { return w.layoutTokens().Card.Radius },
				colors,
			)
		})

		// Strictly Left-Aligned Title + Playback Progress / Year & Genre Metadata
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(card.Title).
				Role(ui.RoleNone).
				Label("Poster Title "+card.Title).
				Style(
					s.Width(s.Fill),
					s.LineHeight(1.28),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						fs := float32(13)
						col := sc.TextPrimary
						weight := s.Medium
						if tk.BigScreen {
							fs = tk.Type.CardTitle
							weight = s.Semibold
							if sc.Dark && !focused.Get() {
								col = sc.TextPrimary.Alpha(0.84)
							}
						} else if highlighted() {
							weight = s.Semibold
						}
						return s.Of(s.FontSize(fs), s.FontWeight(weight), s.TextColor(col))
					}),
				)
			if statusText, activeProgress := formatMediaCardStatus(card); statusText != "" {
				weight := s.Regular
				if activeProgress {
					weight = s.Medium
				}
				ui.Text(statusText).
					Role(ui.RoleNone).
					Label("Poster Progress Text "+card.Title).
					Style(
						s.Width(s.Fill),
						s.FontWeight(weight),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							if activeProgress {
								return s.Of(s.FontSize(fs), s.TextColor(colors().Brand))
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
			} else {
				var metaParts []string
				if card.Year > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d", card.Year))
				}
				if len(card.Genres) > 0 {
					metaParts = append(metaParts, card.Genres[0])
				} else if card.Rating > 0 {
					metaParts = append(metaParts, fmt.Sprintf("★ %.1f", card.Rating))
				}
				if card.MultipleSources {
					metaParts = append(metaParts, i18n.T("welcome.card.multipleSources"))
				}
				if card.Kind == MediaSeries && card.EpisodeCount > 0 {
					metaParts = append(metaParts, i18n.Tf("welcome.card.totalEpisodes", map[string]any{
						"count": card.EpisodeCount,
					}))
				}
				metaParts = cardMetadataParts(card, metaParts)
				if len(metaParts) > 0 {
					ui.Text(strings.Join(metaParts, " · ")).Style(
						s.Width(s.Fill),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
				}
			}
		})
	})
}

func (w *WelcomeWindow) videoRowItem(viewCtx context.Context, shelf string, card MediaCard, colors func() studio.Colors) {
	ui.Box().Style(
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			return s.Width(shelfCardWidth(246, 208, 28))
		}),
	).Children(func() {
		w.videoWideCardInScope(viewCtx, card, shelf, colors)
	})
}

func (w *WelcomeWindow) videoWideCard(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	w.videoWideCardInScope(viewCtx, card, "", colors)
}

func (w *WelcomeWindow) videoWideCardInScope(viewCtx context.Context, card MediaCard, scope string, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	highlighted := func() bool { return hovered.Get() || focused.Get() }
	progressRatio := card.ProgressRatio()
	bottomInset := float32(7)
	if progressRatio > 0 {
		bottomInset = 10
	}
	artKey := card.BackdropKey
	if artKey == "" || card.Live {
		artKey = card.PosterKey
	}
	bmpSig := w.loadCardArtworkOrFrame(viewCtx, card, artKey, w.CurrentNav() == NavHome)

	focusScope := "nav:" + w.CurrentNav()
	matchTag := "video:" + w.CurrentNav() + ":" + card.ID
	if scope != "" {
		matchTag = "video:" + scope + ":" + card.ID
		if strings.HasPrefix(scope, "detail:") {
			focusScope = scope
		} else {
			focusScope = homeTVScope
		}
	}
	var btn ui.Element
	btn = ui.ButtonBase().
		FocusRing(false).
		Label(card.Title).
		OnHover(hovered.Set).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.focusCard(btn, w.mediaCardContextTarget(card, focusScope, matchTag))
			} else {
				w.clearFocusedCard(matchTag)
			}
		}).
		OnClick(func() { w.openHomeCardFromElement(btn, card, matchTag, 16.0/9.0) }).
		Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Gap(8),
			s.Radius(14),
			s.Cursor(s.CursorPointer),
			ui.Animate(cardZoomSourceTransition(matchTag, w.detailMatchSeq)),
			ui.LiveOpacity(func() float32 {
				if w.isCoverMorphHidden(matchTag) {
					return 0
				}
				return 1
			}),
			s.Dynamic(func() s.Attr {
				a := colors().Appearance
				if w.isBigScreen() {
					a = a.ForTV()
				}
				return s.Of(
					a.Frame("poster", 14),
					studio.BigScreenFocusCardLiftAttr(w.layoutTokens(), focused.Get()),
				)
			}),
		)
	w.registerTVTarget(gamepadTarget{
		Element: btn, scope: focusScope, key: matchTag, shelf: scope,
		activate: func() { w.openHomeCardFromElement(btn, card, matchTag, 16.0/9.0) },
	})
	w.bindAgentCard(btn, card.Title)
	w.attachMediaCardContextMenu(btn, card, focusScope, matchTag)
	btn.Children(func() {
		// 16:9 Widescreen Video Thumbnail Surface
		ui.Box().
			Role(ui.RoleNone).
			Label("Video Thumb "+card.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.AspectRatio(16.0/9.0),
				s.Radius(12),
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
					if highlighted() {
						return s.Of(
							s.Radius(tk.Card.Radius),
							s.Background(sc.TileSurface),
							s.BorderColor(sc.WellHoverBorder),
							s.Y(-2),
							s.Shadow(s.BoxShadow{Y: 10, Blur: 22, Color: sc.Shadow}),
						)
					}
					return s.Of(
						s.Radius(tk.Card.Radius),
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			if card.Live {
				renderChannelArt(card, bmpSig, colors)
			} else {
				ui.Show(func() bool { return bmpSig.Get().Ready() }, func() {
					ui.Image(func() ui.ImageSource { return bmpSig.Get().bmp }).
						Fit(ui.Cover).
						Label("Video Image "+card.Title).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					renderCinemaPlaceholderCover(cinemaPlaceholderOpts{
						title:   card.Title,
						icon:    "play",
						loading: func() bool { return bmpSig.Get().Loading() },
						compact: func() bool { return true },
					}, colors)
				})

				// Bottom dark scrim (only rendered when video thumbnail art is loaded)
				ui.Show(func() bool { return bmpSig.Get().Ready() }, func() {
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
									{Color: s.RGBA(0, 0, 0, 0.64), At: 1.0},
								},
							}),
						)
				})

			}
			// Live artwork already has its own top-left badge.
			var pills []string
			if plat := platformDisplayName(card.Platform); plat != "" {
				pills = append(pills, plat)
			}
			for _, tag := range card.Tags {
				if len(pills) >= 2 {
					break
				}
				if strings.TrimSpace(tag) != "" {
					pills = append(pills, tag)
				}
			}
			if !card.Live && len(pills) > 0 {
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(7), s.Left(7), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, pill := range pills {
							ui.Box().Style(
								s.Padding(2, 5.5),
								s.Radius(5),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.Background(s.RGBA(10, 12, 16, 0.68)),
							).Children(func() {
								ui.Text(pill).Style(
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
									s.Dynamic(func() s.Attr {
										if w.isBigScreen() {
											return s.FontSize(w.scaleTokens().MinFontSize)
										}
										return s.FontSize(9.5)
									}),
								)
							})
						}
					})
			}

			// A live channel has no end-of-file watched state.
			if !card.Live && card.Watched {
				renderCardWatchedBadge("Watched Badge "+card.Title, 7, 7)
			} else if !card.Live && card.Unwatched {
				renderCardUnwatchedDot(8, 8)
			}

			// Bottom-left offline / downloading status micro-badge
			if card.IsOffline {
				badgeText := i18n.T("welcome.badge.offline")
				if card.EpisodeCount > 0 && card.OfflineCount > 0 && card.OfflineCount < card.EpisodeCount {
					badgeText = fmt.Sprintf("%d/%d", card.OfflineCount, card.EpisodeCount)
				}
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					badgeText,
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(7),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Left(7),
					s.ZIndex(2),
				)
			}

			// Bottom-right duration pill + plugin-contributed overlay badges (welcome.card.badges)
			if badgeMuts := w.welcomeCardBadges(card); len(badgeMuts) > 0 || card.Duration > 0 {
				row := ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Bottom(bottomInset), s.Right(7), s.ZIndex(2), s.Gap(4), s.Align(s.Center))
				if len(badgeMuts) > 0 {
					row.Label("Plugin Card Badges " + card.ID)
				}
				row.Children(func() {
					if card.Duration > 0 {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Padding(2, 5.5),
								s.Radius(4),
								s.Background(s.RGBA(0, 0, 0, 0.70)),
							).Children(func() {
							ui.Text(model.FormatVideoTime(card.Duration.Seconds(), false)).Style(
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.Dynamic(func() s.Attr {
									if w.isBigScreen() {
										return s.FontSize(w.scaleTokens().MinFontSize)
									}
									return s.FontSize(10)
								}),
							)
						})
					}
					for _, mut := range badgeMuts {
						mt := mut
						if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
							if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
								pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
									"mediaId": card.ID,
								}))
								continue
							}
						}
						txt := mutationBadgeText(mt)
						if txt == "" {
							txt = strings.TrimSpace(mt.Surface.Title)
						}
						if txt == "" {
							continue
						}
						bg := s.RGBA(0, 0, 0, 0.70)
						switch mutationBadgeTone(mt) {
						case "brand":
							if mt.Surface.Meta != nil && mt.Surface.Meta["tone"] == "brand" {
								bg = studio.AccentBlue.Alpha(0.90)
							}
						case "positive":
							bg = studio.LightColors.Positive.Alpha(0.90)
						case "warning":
							bg = studio.AccentAmber.Alpha(0.90)
						case "danger":
							bg = studio.LightColors.Danger.Alpha(0.90)
						}
						ui.Box().
							Label("Card Plugin Badge "+card.ID+" "+txt).
							Style(
								s.Padding(1.5, 5.5),
								s.Radius(4),
								s.Background(bg),
							).Children(func() {
							ui.Text(txt).Style(
								s.FontWeight(s.Semibold),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.Dynamic(func() s.Attr {
									if tk := w.layoutTokens(); tk.BigScreen {
										return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
									}
									return s.FontSize(9.5)
								}),
							)
						})
					}
				})
			}

			// Bottom playback progress hairline
			renderCardProgressBar("Video Progress "+card.Title, progressRatio)

			studio.RenderBigScreenFocusRingOverlay(
				func() bool { return w.isBigScreen() && focused.Get() },
				func() float32 { return w.layoutTokens().Card.Radius },
				colors,
			)
		})

		// Title (2-line max) + Playback Progress / Creator · Year metadata
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(card.Title).
				Role(ui.RoleNone).
				Label("Video Title "+card.Title).
				Style(
					s.Width(s.Fill),
					s.FontWeight(s.Semibold),
					s.LineHeight(1.32),
					s.MaxLines(2),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						fs := float32(13)
						col := sc.TextPrimary
						if tk.BigScreen {
							fs = tk.Type.CardTitle
							if sc.Dark && !focused.Get() {
								col = sc.TextPrimary.Alpha(0.84)
							}
						}
						return s.Of(s.FontSize(fs), s.TextColor(col))
					}),
				)
			if statusText, activeProgress := formatMediaCardStatus(card); statusText != "" {
				weight := s.Regular
				if activeProgress {
					weight = s.Medium
				}
				ui.Text(statusText).
					Role(ui.RoleNone).
					Label("Video Progress Text "+card.Title).
					Style(
						s.Width(s.Fill),
						s.FontWeight(weight),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							if activeProgress {
								return s.Of(s.FontSize(fs), s.TextColor(colors().Brand))
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
			} else {
				var metaParts []string
				if creator := strings.TrimSpace(card.Creator); creator != "" {
					metaParts = append(metaParts, creator)
				}
				if card.Year > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d", card.Year))
				}
				if len(metaParts) == 0 {
					if plat := platformDisplayName(card.Platform); plat != "" {
						metaParts = append(metaParts, plat)
					}
				}
				metaParts = cardMetadataParts(card, metaParts)
				if len(metaParts) > 0 {
					ui.Text(strings.Join(metaParts, " · ")).Style(
						s.Width(s.Fill),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
				}
			}
		})
	})
}

// attachMediaCardContextMenu binds native right-click / mobile touch long-press
// context menu actions onto a media card button. On TV / Big Screen mode,
// OnLongPress continues to open the 10-foot inline TV card dialog; on desktop
// and mobile, omitting OnLongPress lets MyGo's touch engine convert long-press
// directly into a haptic + native iOS action sheet / Android popup menu.
func (w *WelcomeWindow) attachMediaCardContextMenu(btn ui.Element, card MediaCard, scope, focusKey string) {
	if w.isBigScreenPeek() {
		btn.OnLongPress(func() {
			w.OpenCardContextMenu(w.mediaCardContextTarget(card, scope, focusKey))
		})
	}
	btn.ContextMenu(w.mediaCardMenu(btn, card))
}

func (w *WelcomeWindow) mediaCardMenu(btn ui.Element, card MediaCard) func(*ui.Menu) {
	var menuMuts []pluginui.SlotMutation
	if slots := w.welcomeCardSlots(); slots.contextMenu {
		menuRes := slots.registry.ResolveSlot(pluginui.SlotWelcomeCardContextMenu, nil, w.cardEvalCtx(card))
		for _, it := range menuRes.Items {
			if it.Mutation != nil {
				menuMuts = append(menuMuts, *it.Mutation)
			}
		}
		menuMuts = append(menuMuts, menuRes.SlotAugments...)
	}

	c := card
	return func(m *ui.Menu) {
		for _, mut := range menuMuts {
			mt := mut
			label := firstNonEmptyStr(mt.Surface.Title, mt.ID)
			action := firstNonEmptyStr(mt.Surface.Action, mt.ID)
			m.Item(label).ID(mt.PluginID + ":" + mt.ID).OnClick(func() {
				payload := map[string]any{
					"mediaId":   c.ID,
					"mediaKind": string(c.Kind),
					"title":     c.Title,
					"sourceId":  c.SourceID,
				}
				for k, v := range mt.Surface.Meta {
					if _, exists := payload[k]; !exists {
						payload[k] = v
					}
				}
				w.emitPluginAction(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, pluginui.SlotWelcomeCardContextMenu), action, payload)
				if mt.Surface.Route != "" && mt.Surface.Action == "" {
					w.NavigatePluginRoute(mt.Surface.Route)
				}
			})
		}

		if len(menuMuts) > 0 {
			m.Separator()
		}

		actions := posterActions{targets: c.ExternalTargets}
		if c.ID != "" && w.deps.Library != nil {
			if det, ok := w.deps.Library.GetDetail(c.ID); ok && det != nil {
				actions.includeDetail(det)
			}
		}
		for _, target := range actions.targets {
			m.Item(externalLabel(target)).OnClick(func() { w.openExternalCatalog(target) })
		}
		if actions.internal != "" {
			m.Item(i18n.T("welcome.spotlight.playNow")).OnClick(func() {
				w.capturePlayerLaunchOrigin(btn, 12)
				w.playURL(actions.internal)
			})
		}
		if c.ID != "" {
			m.Item(i18n.T("welcome.spotlight.details")).OnClick(func() {
				w.OpenDetail(c.ID)
			})
		}
		if c.ID != "" && w.deps.Library != nil {
			watchLabel := i18n.T("welcome.detail.markWatched")
			if c.Watched {
				watchLabel = i18n.T("welcome.detail.markUnwatched")
			}
			m.Item(watchLabel).OnClick(func() {
				_ = w.deps.Library.MarkWatched(c.ID, "", !c.Watched)
				w.Refresh()
			})
			m.Item(i18n.T("welcome.detail.fixMatch")).OnClick(func() {
				w.OpenDetail(c.ID)
				w.openRematchDialog(w.viewCtxOrBackground(), c.ID, c.Title)
			})
		}
	}
}

// attachContinueCardContextMenu binds native right-click / mobile touch long-press
// context menu actions onto a Continue Watching card button.
func (w *WelcomeWindow) attachContinueCardContextMenu(btn ui.Element, item ContinueItem, hasDetail bool, scope, focusKey string) {
	if w.isBigScreenPeek() {
		btn.OnLongPress(func() {
			w.OpenCardContextMenu(w.continueContextTarget(item, scope, focusKey))
		})
	}

	it := item
	btn.ContextMenu(func(m *ui.Menu) {
		if it.URL != "" {
			m.Item(i18n.T("welcome.spotlight.playNow")).OnClick(func() {
				w.capturePlayerLaunchOrigin(btn, 12)
				w.playURL(it.URL)
			})
		}
		if hasDetail && it.MediaID != "" {
			m.Item(i18n.T("welcome.spotlight.details")).OnClick(func() {
				w.OpenDetail(it.MediaID)
			})
		}
		if it.MediaID != "" && w.deps.Library != nil {
			m.Item(i18n.T("welcome.detail.markWatched")).OnClick(func() {
				_ = w.deps.Library.MarkWatched(it.MediaID, it.EpisodeID, true)
				w.Refresh()
			})
		}
		if it.ID != "" && (strings.HasPrefix(it.ID, "hist:") && w.deps.History != nil || !strings.HasPrefix(it.ID, "hist:") && w.deps.Library != nil) {
			m.Separator()
			m.Item(i18n.T("welcome.continue.remove")).OnClick(func() {
				if strings.HasPrefix(it.ID, "hist:") && (it.MediaID == "" || w.deps.Library == nil) {
					if w.deps.History != nil {
						_ = w.deps.History.Remove(strings.TrimPrefix(it.ID, "hist:"))
					}
				} else if w.deps.Library != nil {
					_ = w.deps.Library.RemoveContinue(it.ID)
				}
				w.Refresh()
			})
		}
	})
}
