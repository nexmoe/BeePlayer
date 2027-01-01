package welcome

import (
	"context"
	"maps"
	"slices"
	"strings"
)

type catalogSeasonPrefetchLibrary interface {
	PrefetchCatalogSeasons(ctx context.Context, id string, active int, related []MediaCard, publish func(MediaDetail))
}

func (d *catalogDetailSession) cancelPrefetch() {
	if d == nil {
		return
	}
	if d.prefetchCancel != nil {
		d.prefetchCancel()
		d.prefetchCancel = nil
	}
	d.prefetchCtx = nil
}

func cloneMediaCard(card MediaCard) MediaCard {
	card.ExternalIDs = maps.Clone(card.ExternalIDs)
	card.Genres = slices.Clone(card.Genres)
	card.Countries = slices.Clone(card.Countries)
	card.Ratings = slices.Clone(card.Ratings)
	card.Tags = slices.Clone(card.Tags)
	if card.PluginLibrary != nil {
		pl := *card.PluginLibrary
		pl.Categories = slices.Clone(pl.Categories)
		if len(pl.Filters) > 0 {
			pl.Filters = slices.Clone(pl.Filters)
			for i := range pl.Filters {
				pl.Filters[i].Values = slices.Clone(pl.Filters[i].Values)
			}
		}
		card.PluginLibrary = &pl
	}
	return card
}

func (w *WelcomeWindow) catalogRelatedSeriesCards(routeID string) []MediaCard {
	if w == nil || routeID == "" || !strings.HasPrefix(w.detailCoverTag.Peek(), "poster:search:") {
		return nil
	}
	entries := w.catalogWall.series[routeID]
	if len(entries) == 0 {
		return nil
	}
	related := make([]MediaCard, len(entries))
	for i, e := range entries {
		related[i] = cloneMediaCard(e.card)
	}
	return related
}

func (d *catalogDetailSession) startPrefetch(w *WelcomeWindow) {
	if d == nil || w == nil || w.deps.Library == nil {
		return
	}
	if w.detailID.Peek() != d.id || d.busy || d.partial || !d.loaded || d.detail == nil {
		return
	}
	if d.detail.Kind != MediaSeries || d.detail.Live || d.err != nil || d.reason != "" || d.missingAnchor {
		return
	}
	if d.routeID == "" || d.source == "" {
		return
	}
	active := w.detailSeason.Peek()
	activeSeason := detailSeasonByNumber(d.detail, active)
	if activeSeason == nil || activeSeason.Number != active ||
		activeSeason.CatalogUnloaded || activeSeason.NextCursor != "" ||
		activeSeason.UnavailableReason != "" || len(activeSeason.Episodes) == 0 ||
		d.seasonErr[active] != nil {
		return
	}
	prefetcher, ok := w.deps.Library.(catalogSeasonPrefetchLibrary)
	if !ok {
		return
	}
	lib, ok := w.deps.Library.(CatalogLibrary)
	if !ok {
		return
	}

	d.cancelPrefetch()
	ctx, cancel := w.catalogQueryContext()
	d.prefetchCtx, d.prefetchCancel = ctx, cancel

	id, routeID := d.id, d.routeID
	source, revision := d.source, d.revision
	related := w.catalogRelatedSeriesCards(routeID)

	publish := func(det MediaDetail) {
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			d.applyPrefetch(w, lib, ctx, id, routeID, source, revision, det)
		})
	}

	go prefetcher.PrefetchCatalogSeasons(ctx, routeID, active, related, publish)
}

func (d *catalogDetailSession) applyPrefetch(
	w *WelcomeWindow,
	lib CatalogLibrary,
	ctx context.Context,
	id, routeID, source string,
	revision uint64,
	det MediaDetail,
) {
	if ctx.Err() != nil || d.prefetchCtx != ctx {
		return
	}
	if w.detailID.Peek() != id || d.routeID != routeID || d.source != source || d.revision != revision {
		return
	}
	if d.busy || !d.loaded || d.detail == nil {
		return
	}
	if !slices.ContainsFunc(lib.CatalogSources(), func(s CatalogSource) bool {
		return s.ID == source && s.Revision == revision
	}) {
		return
	}
	if det.ID != routeID || det.Kind != MediaSeries || det.Live || len(det.Seasons) == 0 {
		return
	}
	if det.SourceID != "" && det.SourceID != source {
		return
	}
	if det.CatalogRevision != 0 && det.CatalogRevision != revision {
		return
	}

	cur := d.detail
	active := w.detailSeason.Peek()
	curSeason := detailSeasonByNumber(cur, active)
	nextSeason, remapActive, ok := resolvePrefetchActiveSeason(cur, &det, active)
	if !ok || nextSeason == nil || nextSeason.CatalogUnloaded || nextSeason.NextCursor != "" ||
		nextSeason.UnavailableReason != "" || len(nextSeason.Episodes) == 0 {
		return
	}
	if d.anchor != "" {
		if prev := catalogAnchorSeason(cur, d.anchor); prev != nil && prev.Number == active {
			if next := catalogAnchorSeason(&det, d.anchor); next == nil || next.Number != nextSeason.Number {
				return
			}
		}
	}
	if route := w.episodeRoute.Peek(); route != "" && seasonHasEpisodeRoute(curSeason, route) && !seasonHasEpisodeRoute(nextSeason, route) {
		return
	}

	detailCopy := det
	if detailCopy.SourceID == "" {
		detailCopy.SourceID = cur.SourceID
	}
	if detailCopy.CatalogRevision == 0 {
		detailCopy.CatalogRevision = cur.CatalogRevision
	}
	if d.anchor != "" && detailCopy.RemotePath == "" {
		detailCopy.RemotePath = d.anchor
	}
	detailCopy.Favorite = cur.Favorite
	detailCopy.ScrapeLocked = cur.ScrapeLocked
	// The published scrape status belongs to the background season.
	detailCopy.ScrapeState = cur.ScrapeState
	// Real libraries reproject latest progress in update() via CatalogDetailWithProgress;
	// only retain an existing resume pointer as a fallback when that hook is absent.
	if _, hasProgress := w.deps.Library.(interface {
		CatalogDetailWithProgress(*MediaDetail) *MediaDetail
	}); !hasProgress && detailCopy.ResumeEpisode == nil && cur.ResumeEpisode != nil {
		cp := *cur.ResumeEpisode
		if ep := catalogAnchorEpisode(&detailCopy, cp.RemotePath); ep != nil {
			cp.SeasonNum = ep.SeasonNum
		} else if cp.SeasonNum == active && nextSeason.Number != active {
			cp.SeasonNum = nextSeason.Number
		}
		detailCopy.ResumeEpisode = &cp
	}

	for _, s := range detailCopy.Seasons {
		if !s.CatalogUnloaded && s.NextCursor == "" && s.UnavailableReason == "" && len(s.Episodes) > 0 {
			delete(d.seasonErr, s.Number)
		}
	}

	d.detail = &detailCopy
	if remapActive && w.detailSeason.Peek() != nextSeason.Number {
		w.detailSeason.Set(nextSeason.Number)
	}
	if d.sourcePopupOpen {
		d.pendingRevSync = true
	} else {
		d.pendingRevSync = false
		d.rev.Set(d.rev.Peek() + 1)
	}
}

func resolvePrefetchActiveSeason(cur, next *MediaDetail, active int) (*Season, bool, bool) {
	if cur == nil || next == nil || len(next.Seasons) == 0 {
		return nil, false, false
	}
	curSeason := detailSeasonByNumber(cur, active)
	if curSeason == nil || curSeason.Number != active || len(curSeason.Episodes) == 0 {
		return nil, false, false
	}
	firstPath := curSeason.Episodes[0].RemotePath
	onlyLocalFirst := len(cur.Seasons) == 1 && (cur.Seasons[0].Number == 0 || cur.Seasons[0].Number == 1) && active == cur.Seasons[0].Number
	if onlyLocalFirst && firstPath != "" {
		matched := catalogAnchorSeason(next, firstPath)
		if matched == nil {
			return nil, false, false
		}
		return matched, matched.Number != active, true
	}
	matched := detailSeasonByNumber(next, active)
	if matched == nil || matched.Number != active {
		return nil, false, false
	}
	if firstPath != "" && !slices.ContainsFunc(matched.Episodes, func(ep Episode) bool {
		return ep.RemotePath == firstPath
	}) {
		return nil, false, false
	}
	return matched, false, true
}

func seasonHasEpisodeRoute(season *Season, route string) bool {
	if season == nil || route == "" {
		return false
	}
	return slices.ContainsFunc(season.Episodes, func(ep Episode) bool {
		_, ok := episodeRouteVersion(&ep, route)
		return ok
	})
}
