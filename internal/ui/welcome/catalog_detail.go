package welcome

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func catalogMediaID(id string) bool { return strings.HasPrefix(id, "catalog:") }

// EnrichCatalogTitle replaces only a numbered placeholder. The card
// headline adds the episode number when displaying a descriptive title.
func (ep *Episode) EnrichCatalogTitle(title string) {
	title = strings.TrimSpace(title)
	if title == "" || title == ep.Title {
		return
	}
	if !isGenericEpisodeTitle(ep.Title, ep.EpisodeNum) {
		return
	}
	if !isGenericEpisodeTitle(title, ep.EpisodeNum) {
		ep.Title = title
	}
}

type catalogDetailSession struct {
	id, routeID                 string
	source, anchor, reason      string
	revision                    uint64
	busy, loaded, missingAnchor bool
	partial                     bool
	busySeason                  int
	recovering                  bool
	revalidating                bool
	externalOnly                bool
	skipDiscovery               bool
	refreshGeneration           uint64
	seasonErr                   map[int]error
	err                         error
	cancel                      context.CancelFunc
	sourcesCancel               context.CancelFunc
	prefetchCtx                 context.Context
	prefetchCancel              context.CancelFunc
	sourcesLoadedSeason         map[int]bool
	rev                         *ui.Signal[uint64]
	sourcesLoading              *ui.Signal[bool]
	detail                      *MediaDetail
}

func (w *WelcomeWindow) catalogDetailSession(id string) *catalogDetailSession {
	if !catalogMediaID(id) {
		return nil
	}
	if _, ok := w.deps.Library.(CatalogLibrary); !ok {
		return nil
	}
	d := &catalogDetailSession{
		id:                  id,
		routeID:             id,
		rev:                 ui.NewSignal(uint64(0)),
		sourcesLoading:      ui.NewSignal(false),
		sourcesLoadedSeason: map[int]bool{},
	}
	ui.OnCleanup(func() {
		d.cancelLoad()
		d.cancelPrefetch()
	})
	return d
}

func (d *catalogDetailSession) cancelLoad() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	if d.sourcesCancel != nil {
		d.sourcesCancel()
		d.sourcesCancel = nil
	}
	d.busy, d.partial, d.busySeason, d.recovering, d.revalidating = false, false, 0, false, false
}

func (d *catalogDetailSession) update(w *WelcomeWindow, base *MediaDetail) *MediaDetail {
	if d.source == "" {
		if base == nil {
			for i := range w.catalogWall.items {
				if c := &w.catalogWall.items[i]; c.ID == d.id {
					// Older posters can outlive the app's bounded page cache.
					if p, ok := w.deps.Library.(interface{ RestoreCatalogHeader(MediaCard) }); ok {
						p.RestoreCatalogHeader(*c)
					}
					base = &MediaDetail{MediaCard: *c, Genres: c.Genres, Overview: c.Overview}
					break
				}
			}
		}
		if base == nil {
			return nil
		}
		d.source = base.SourceID
		d.anchor = base.RemotePath
		d.detail = base
	}
	if d.routeID != d.id {
		// A recovered detail can be favorited or rematched independently.
		base, _ = w.cachedDetail(w.dataRev.Peek(), d.routeID)
	}
	for _, src := range w.allCatalogSources() {
		if src.ID != d.source {
			continue
		}
		d.externalOnly = src.ExternalOnly
		if d.seasonErr == nil || src.Revision != d.revision {
			d.cancelLoad()
			d.cancelPrefetch()
			d.revision = src.Revision
			d.seasonErr = map[int]error{}
			d.sourcesLoadedSeason = map[int]bool{}
			d.reason, d.err, d.loaded, d.missingAnchor = "", nil, false, false
			d.skipDiscovery = false
			if d.canRestore(base, w.detailSeason.Peek()) {
				d.detail, d.loaded, d.skipDiscovery = base, true, true
				d.refreshStale(w)
				if !d.busy {
					d.startPrefetch(w)
				}
			} else {
				d.load(w, 0, catalogOpen)
			}
		}
		if base != nil && d.detail != nil && (base.Favorite != d.detail.Favorite || base.ScrapeLocked != d.detail.ScrapeLocked || base.ScrapeState != d.detail.ScrapeState) {
			copy := *d.detail
			copy.Favorite = base.Favorite
			copy.ScrapeLocked = base.ScrapeLocked
			copy.ScrapeState = base.ScrapeState
			d.detail = &copy
		}
		// renderDetailView observes dataRev, including background artwork
		// updates. Reproject the session's own pages without resetting its
		// cursor or adopting a different page loaded by playback.
		detail := d.visibleDetail()
		if detail != nil {
			if lib, ok := w.deps.Library.(interface {
				CatalogDetailWithProgress(*MediaDetail) *MediaDetail
			}); ok {
				detail = lib.CatalogDetailWithProgress(detail)
			}
		}
		return detail
	}
	d.cancelLoad()
	d.cancelPrefetch()
	d.loaded, d.seasonErr, d.err = false, nil, nil
	d.reason = i18n.T("welcome.catalog.enableToPlay")
	preview := d.visibleDetail()
	if preview != nil && len(preview.ExternalTargets) > 0 {
		preview.ExternalTargets = slices.DeleteFunc(slices.Clone(preview.ExternalTargets), func(ref ExternalCatalogRef) bool {
			return ref.SourceID == d.source
		})
	}
	return preview
}

// Only the currently selected season has to be complete. Other seasons can
// still be fetched on demand, including from the persistent cache.
func (d *catalogDetailSession) canRestore(det *MediaDetail, selectedSeason int) bool {
	if det == nil || !det.CatalogCached || det.Live || det.ID != d.routeID ||
		det.SourceID != d.source || det.CatalogRevision != d.revision {
		return false
	}
	if det.Kind != MediaSeries {
		return det.PlayURL != "" || len(det.Versions) > 0
	}
	season, missing := catalogTargetSeason(det, d.anchor, det.CatalogDefaultSeason)
	return !missing && season != nil && season.Number == selectedSeason && !season.CatalogUnloaded && season.NextCursor == "" &&
		season.UnavailableReason == "" && len(season.Episodes) > 0
}

// A stale cached episode list must not remain interactive after the source
// has disappeared or the plugin reported that the work is unavailable.
func (d *catalogDetailSession) visibleDetail() *MediaDetail {
	if d.detail == nil || d.loaded && (d.reason == "" || len(d.detail.Seasons) > 1) {
		return d.detail
	}
	preview := *d.detail
	preview.Versions = indexedVersionChoices(preview.Versions)
	preview.Seasons, preview.ResumeEpisode = nil, nil
	preview.PlayURL = ""
	if len(preview.Versions) > 0 {
		preview.PlayURL = preview.Versions[0].PlayURL
	}
	for _, season := range d.detail.Seasons {
		season.Episodes = slices.Clone(season.Episodes)
		season.Episodes = slices.DeleteFunc(season.Episodes, func(ep Episode) bool {
			return !hasIndexedVersion(ep.Versions)
		})
		if len(season.Episodes) == 0 {
			continue
		}
		for i := range season.Episodes {
			ep := &season.Episodes[i]
			ep.Versions = indexedVersionChoices(ep.Versions)
			ep.PlayURL = ep.Versions[0].PlayURL
		}
		preview.Seasons = append(preview.Seasons, season)
	}
	return &preview
}

func (d *catalogDetailSession) ensureSeason(w *WelcomeWindow, seasonNum int) {
	if d == nil || seasonNum <= 0 || d.detail == nil || !d.loaded {
		return
	}
	s := detailSeasonByNumber(d.detail, seasonNum)
	if s == nil || s.Number != seasonNum || !s.CatalogUnloaded && s.NextCursor == "" {
		return
	}
	if d.busy && d.busySeason == seasonNum {
		return
	}
	d.load(w, seasonNum, catalogOpen)
	d.rev.Set(d.rev.Peek() + 1)
}

func catalogAnchorSeason(detail *MediaDetail, anchor string) *Season {
	if anchor == "" {
		return nil
	}
	for i := range detail.Seasons {
		season := &detail.Seasons[i]
		if slices.ContainsFunc(season.Episodes, func(ep Episode) bool { return ep.RemotePath == anchor }) {
			return season
		}
	}
	return nil
}

func catalogAnchorEpisode(detail *MediaDetail, anchor string) *Episode {
	if detail == nil || anchor == "" {
		return nil
	}
	for i := range detail.Seasons {
		for j := range detail.Seasons[i].Episodes {
			if detail.Seasons[i].Episodes[j].RemotePath == anchor {
				ep := detail.Seasons[i].Episodes[j]
				return &ep
			}
		}
	}
	return nil
}

func withPreservedAnchorResume(page CatalogDetailPage, anchorEp *Episode) CatalogDetailPage {
	if anchorEp == nil || page.Detail.ResumeEpisode != nil {
		return page
	}
	if catalogAnchorSeason(&page.Detail, anchorEp.RemotePath) != nil {
		return page
	}
	cp := *anchorEp
	page.Detail.ResumeEpisode = &cp
	return page
}

var errRepeatedEpisodeCursor = errors.New("repeated episode cursor")

func loadCatalogDetailPages(
	ctx context.Context,
	lib CatalogLibrary,
	id string,
	seasonNum int,
	anchor string,
	refresh bool,
	onBatch func(CatalogDetailPage),
) (CatalogDetailPage, error) {
	if err := ctx.Err(); err != nil {
		return CatalogDetailPage{}, err
	}
	if cached, ok := lib.(interface {
		CachedCatalogDetail(context.Context, string, int, string) (CatalogDetailPage, bool)
	}); ok && !refresh {
		if page, hit := cached.CachedCatalogDetail(ctx, id, seasonNum, anchor); hit {
			return page, nil
		}
	}
	seasonLib, hasSeasons := lib.(CatalogSeasonLibrary)
	fetch := func(cursor, anchor string) (CatalogDetailPage, error) {
		if err := ctx.Err(); err != nil {
			return CatalogDetailPage{}, err
		}
		if hasSeasons {
			return seasonLib.CatalogDetailSeason(ctx, id, seasonNum, cursor, anchor, refresh)
		}
		return lib.CatalogDetail(ctx, id, cursor, anchor, refresh)
	}
	page, err := fetch("", anchor)
	if err != nil {
		return CatalogDetailPage{}, err
	}
	var anchorEp *Episode
	if anchor != "" && page.Detail.Kind == MediaSeries {
		// An anchor can land on the last page. Start at the first page of
		// the resolved season so earlier episodes are included as well.
		if season := catalogAnchorSeason(&page.Detail, anchor); season != nil {
			anchorEp = catalogAnchorEpisode(&page.Detail, anchor)
			if hasSeasons && len(page.Detail.Seasons) > 1 {
				seasonNum = season.Number
			}
			// Deliver the resolved anchor batch immediately so Hero metadata,
			// season tabs, and Resume Play CTA appear without waiting for all pages.
			if onBatch != nil && page.UnavailableReason == "" {
				onBatch(withPreservedAnchorResume(page, anchorEp))
			}
		}
		first, err := fetch("", "")
		if err != nil {
			return page, err
		}
		if first.DefaultSeason == 0 {
			first.DefaultSeason = page.DefaultSeason
		}
		page = first
	}
	seen := make(map[string]bool)
	for page.NextCursor != "" {
		cursor := page.NextCursor
		if seen[cursor] {
			return page, errRepeatedEpisodeCursor
		}
		seen[cursor] = true
		// Stream each completed batch to the UI immediately so users can browse
		// and play Batch 1 while Batch 2..N continue loading in the background.
		if onBatch != nil && page.UnavailableReason == "" {
			onBatch(withPreservedAnchorResume(page, anchorEp))
		}
		next, err := fetch(cursor, "")
		if err != nil {
			return page, err
		}
		if next.DefaultSeason == 0 {
			next.DefaultSeason = page.DefaultSeason
		}
		page = next
	}
	return page, nil
}

type catalogLoadMode uint8

const (
	catalogOpen catalogLoadMode = iota
	catalogRefresh
	catalogRevalidate
)

// Only called when the session adopts a snapshot, never on a data or artwork
// notification. Refreshing an already resolved season needs no anchor lookup.
func (d *catalogDetailSession) refreshStale(w *WelcomeWindow) {
	if d.busy || !d.loaded || d.detail == nil || !d.detail.CatalogCached || !d.detail.CatalogStale ||
		d.detail.Live || d.missingAnchor {
		return
	}
	season := 0
	if len(d.detail.Seasons) > 1 {
		season = w.detailSeason.Peek()
	}
	if d.hasContent(season) {
		d.load(w, season, catalogRevalidate)
	}
}

// SQLite omits private site lists. A default URL, an indexed file or a
// different episode's routes cannot stand in for the play button's target.
func catalogDetailNeedsSourceLoad(det *MediaDetail, season *Season) bool {
	if det == nil || !catalogMediaID(det.ID) || !det.CatalogCached || det.Live {
		return false
	}
	path, versions := det.RemotePath, det.Versions
	if det.Kind == MediaSeries {
		if season == nil || len(season.Episodes) == 0 {
			return false
		}
		ep, ok := detailSmartTargetEpisodeForSeason(det, season)
		if !ok || ep.SourceID != "" && ep.SourceID != det.SourceID {
			return false
		}
		path, versions = ep.RemotePath, ep.Versions
	}
	for _, v := range versions {
		if v.SourceID != det.SourceID || !strings.HasPrefix(v.PlayURL, "beeplayer-vfs:") {
			continue
		}
		u, err := url.Parse(v.PlayURL)
		if err != nil {
			continue
		}
		q := u.Query()
		if q.Get("route") != "" && q.Get("source") == det.SourceID && q.Get("catalog") == det.ID && (path == "" || q.Get("path") == path) {
			return false
		}
	}
	return true
}

func (d *catalogDetailSession) hydrateSources(w *WelcomeWindow, seasonNum int) {
	if d == nil || d.busy || d.sourcesCancel != nil || !d.loaded || d.detail == nil || d.detail.Live {
		return
	}
	if w.detailID.Peek() != d.id || d.sourcesLoadedSeason[seasonNum] {
		return
	}
	lib, ok := w.deps.Library.(CatalogLibrary)
	if !ok {
		return
	}
	ctx, cancel := w.catalogQueryContext()
	d.sourcesCancel = cancel
	id, routeID := d.id, d.routeID
	source, revision := d.source, d.revision
	w.poster.postIfBound(func() {
		if ctx.Err() == nil && d.sourcesCancel != nil && w.detailID.Peek() == id {
			d.sourcesLoading.Set(true)
		}
	})
	go func() {
		page, err := loadCatalogDetailPages(WithCatalogRevalidation(ctx), lib, routeID, seasonNum, "", true, nil)
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if ctx.Err() != nil || w.detailID.Peek() != id {
				return
			}
			d.sourcesCancel = nil
			d.sourcesLoading.Set(false)
			if !slices.ContainsFunc(lib.CatalogSources(), func(s CatalogSource) bool { return s.ID == source && s.Revision == revision }) {
				return
			}
			if err == nil && d.validateRefresh(w, &page) == nil {
				d.sourcesLoadedSeason[seasonNum] = true
				detailCopy := page.Detail
				if d.anchor != "" && detailCopy.RemotePath == "" {
					detailCopy.RemotePath = d.anchor
				}
				d.detail = &detailCopy
				d.rev.Set(d.rev.Peek() + 1)
			}
		})
	}()
}

func (d *catalogDetailSession) load(w *WelcomeWindow, seasonNum int, mode catalogLoadMode) {
	if w.detailID.Peek() != d.id {
		return
	}
	if d.busy && d.busySeason == seasonNum {
		return
	}
	d.cancelLoad()
	d.cancelPrefetch()
	ctx, cancel := w.catalogQueryContext()
	refresh := mode != catalogOpen
	d.revalidating = mode == catalogRevalidate
	if d.revalidating {
		ctx = WithCatalogRevalidation(ctx)
	}
	d.cancel = cancel
	d.busy, d.busySeason, d.recovering = true, seasonNum, false
	if seasonNum > 0 {
		delete(d.seasonErr, seasonNum)
	} else {
		d.err = nil
	}
	id, routeID, anchor := d.id, d.routeID, d.anchor
	source, revision := d.source, d.revision
	pinned := w.detailVersion.Peek() != "" || w.episodeRoute.Peek() != ""
	hasContent := d.hasContent(seasonNum)
	externalOnly := d.externalOnly
	allowRecovery := !externalOnly && !pinned && !hasContent && !d.revalidating
	if seasonNum > 0 || refresh && hasContent {
		anchor = ""
	}
	lib := w.deps.Library.(CatalogLibrary)
	var onBatch func(CatalogDetailPage)
	positioned := false
	if !hasContent && mode != catalogRevalidate {
		onBatch = func(batch CatalogDetailPage) {
			if ctx.Err() != nil || batch.Detail.ID == "" {
				return
			}
			w.poster.postIfBound(func() {
				if ctx.Err() != nil || w.detailID.Peek() != id || !d.busy {
					return
				}
				batchSource, batchRevision := source, revision
				if batch.Detail.SourceID != "" {
					batchSource = batch.Detail.SourceID
				}
				if batch.Detail.CatalogRevision != 0 {
					batchRevision = batch.Detail.CatalogRevision
				}
				if !slices.ContainsFunc(lib.CatalogSources(), func(s CatalogSource) bool {
					return s.ID == batchSource && s.Revision == batchRevision
				}) {
					return
				}
				if d.detail != nil && seasonNum > 0 && len(batch.Detail.Seasons) == 0 {
					return
				}
				detailCopy := batch.Detail
				if d.anchor != "" && detailCopy.RemotePath == "" {
					detailCopy.RemotePath = d.anchor
				}
				d.detail = &detailCopy
				d.loaded = true
				d.partial = true
				if seasonNum == 0 {
					d.reason = batch.UnavailableReason
					if !positioned && len(d.detail.Seasons) > 0 {
						positioned = true
						if s, _ := catalogTargetSeason(d.detail, d.anchor, batch.DefaultSeason); s != nil {
							w.detailSeason.Set(s.Number)
						} else {
							w.detailSeason.Set(d.detail.Seasons[0].Number)
						}
					}
				}
				d.rev.Set(d.rev.Peek() + 1)
			})
		}
	}
	go func() {
		var page CatalogDetailPage
		var err error
		recovered := false
		if recovery, ok := lib.(interface {
			CachedCatalogRecovery(context.Context, string, int, string) (CatalogDetailPage, string)
		}); ok && !externalOnly && !refresh && !pinned && seasonNum == 0 && routeID == id {
			if cached, path := recovery.CachedCatalogRecovery(ctx, id, seasonNum, anchor); cached.Detail.ID != "" {
				page, anchor, recovered = cached, path, true
			}
		}
		if !recovered {
			page, err = loadCatalogDetailPages(ctx, lib, routeID, seasonNum, anchor, refresh, onBatch)
		}
		anchorMissing := anchor != "" && page.Detail.Kind == MediaSeries && catalogAnchorSeason(&page.Detail, anchor) == nil
		if recovery, ok := lib.(catalogRecoveryLibrary); ok && allowRecovery && !recovered && ctx.Err() == nil && (err != nil || page.UnavailableReason != "" || anchorMissing) {
			w.poster.postIfBound(func() {
				if ctx.Err() == nil && w.detailID.Peek() == id {
					d.recovering = true
					d.rev.Set(d.rev.Peek() + 1)
				}
			})
			replacement, path := recovery.RecoverCatalogDetail(ctx, routeID, seasonNum, anchor, func(ctx context.Context, target string, season int) (CatalogDetailPage, error) {
				return loadCatalogDetailPages(ctx, lib, target, season, "", refresh, nil)
			})
			if replacement.Detail.ID != "" {
				page, err, recovered, anchor = replacement, nil, true, path
			}
		}
		if recovered {
			routeID = page.Detail.ID
			source, revision = page.Detail.SourceID, page.Detail.CatalogRevision
		}
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if ctx.Err() != nil || w.detailID.Peek() != id {
				return
			}
			d.cancelLoad()
			if !slices.ContainsFunc(lib.CatalogSources(), func(s CatalogSource) bool { return s.ID == source && s.Revision == revision }) {
				// The alternative can disappear while the original source is
				// still active. Finish loading without exposing its old routes.
				page, err, recovered = CatalogDetailPage{}, fs.ErrClosed, false
			}
			if recovered && (w.detailVersion.Peek() != "" || w.episodeRoute.Peek() != "") {
				d.rev.Set(d.rev.Peek() + 1)
				return
			}
			if recovered {
				d.routeID, d.source, d.revision, d.anchor = routeID, source, revision, anchor
				d.loaded, d.missingAnchor, d.reason = true, false, ""
				d.err, d.seasonErr = nil, map[int]error{}
			}
			if mode == catalogRevalidate && err == nil {
				err = d.validateRefresh(w, &page)
			} else if mode == catalogRefresh && err == nil && page.UnavailableReason != "" && hasContent {
				err = fs.ErrNotExist
			}
			if err != nil {
				if seasonNum > 0 {
					d.seasonErr[seasonNum] = err
				} else {
					d.err = err
				}
			}
			// A refresh may fail halfway through pagination. Keep the complete
			// season in that case, but show partial results on a first load.
			if err == nil || page.Detail.ID != "" && !hasContent {
				if mode == catalogRefresh && err == nil {
					d.skipDiscovery = false
					d.refreshGeneration++
				}
				if seasonNum == 0 && mode != catalogRevalidate {
					d.skipDiscovery = !refresh && page.Detail.CatalogCached
					d.loaded, d.reason = true, page.UnavailableReason
				}
				d.detail = &page.Detail
				if d.anchor != "" && d.detail.RemotePath == "" {
					d.detail.RemotePath = d.anchor
				}
				if d.detail.ID == "" {
					if det, ok := w.deps.Library.GetDetail(routeID); ok {
						d.detail = det
					}
				}
				if d.detail != nil && seasonNum == 0 && mode != catalogRevalidate && len(d.detail.Seasons) > 0 {
					d.position(w, page.DefaultSeason)
				}
				if mode == catalogOpen && err == nil {
					d.refreshStale(w)
				}
				if err == nil && !d.busy {
					d.startPrefetch(w)
				}
			}
			d.rev.Set(d.rev.Peek() + 1)
		})
	}()
}

// A silent update must never discard the current playable list for an empty
// reply, a different season, or a response missing the resume target.
func (d *catalogDetailSession) validateRefresh(w *WelcomeWindow, page *CatalogDetailPage) error {
	det := &page.Detail
	if page.UnavailableReason != "" {
		return fs.ErrNotExist
	}
	if det.ID != d.routeID || det.SourceID != d.source || det.CatalogRevision != d.revision ||
		det.Kind != d.detail.Kind || det.Live {
		return fs.ErrInvalid
	}
	if det.Kind == MediaSeries {
		active := w.detailSeason.Peek()
		season := detailSeasonByNumber(det, active)
		if season == nil || season.Number != active || season.CatalogUnloaded || season.NextCursor != "" ||
			season.UnavailableReason != "" || len(season.Episodes) == 0 {
			return fs.ErrInvalid
		}
		if prev := catalogAnchorSeason(d.detail, d.anchor); prev != nil && prev.Number == active {
			if next := catalogAnchorSeason(det, d.anchor); next == nil || next.Number != active {
				return fs.ErrNotExist
			}
		}
		if route := w.episodeRoute.Peek(); route != "" && !slices.ContainsFunc(season.Episodes, func(ep Episode) bool {
			_, ok := episodeRouteVersion(&ep, route)
			return ok
		}) {
			return fs.ErrNotExist
		}
	} else if det.PlayURL == "" && len(det.Versions) == 0 {
		return fs.ErrInvalid
	} else if version := w.detailVersion.Peek(); version != "" && !slices.ContainsFunc(det.Versions, func(v MediaVersion) bool {
		return v.ID == version && v.PlayURL != ""
	}) {
		return fs.ErrNotExist
	}
	return nil
}

func (d *catalogDetailSession) hasContent(seasonNum int) bool {
	if !d.loaded || d.detail == nil {
		return false
	}
	if seasonNum == 0 {
		if d.detail.Kind == MediaSeries {
			return slices.ContainsFunc(d.detail.Seasons, func(s Season) bool { return len(s.Episodes) > 0 })
		}
		return d.playable()
	}
	s := detailSeasonByNumber(d.detail, seasonNum)
	return s != nil && s.Number == seasonNum && len(s.Episodes) > 0
}

func catalogTargetSeason(det *MediaDetail, anchor string, defaultSeason int) (*Season, bool) {
	if anchor != "" {
		s := catalogAnchorSeason(det, anchor)
		if s != nil {
			return s, false
		}
	}
	num := defaultSeason
	if det.ResumeEpisode != nil {
		num = det.ResumeEpisode.SeasonNum
	} else if num <= 0 && anchor == "" {
		if ep, ok := detailSmartTargetEpisode(det); ok {
			num = ep.SeasonNum
		}
	}
	s := detailSeasonByNumber(det, num)
	if num > 0 && s != nil && s.Number != num {
		return nil, anchor != ""
	}
	return s, anchor != ""
}

func (d *catalogDetailSession) position(w *WelcomeWindow, defaultSeason int) {
	season, missing := catalogTargetSeason(d.detail, d.anchor, defaultSeason)
	d.missingAnchor = missing
	if season == nil && len(d.detail.Seasons) != 0 {
		season = &d.detail.Seasons[0]
	}
	if season == nil {
		return
	}
	w.detailSeason.Set(season.Number)
	if d.err == nil {
		d.ensureSeason(w, season.Number)
	}
}

func (d *catalogDetailSession) playable() bool {
	return d.playableForSeason(nil)
}

func isIndexedVersion(v MediaVersion) bool {
	return strings.HasPrefix(v.PlayURL, "beeplayer-file:")
}

func indexedVersionChoices(versions []MediaVersion) []MediaVersion {
	var indexed []MediaVersion
	for _, v := range versions {
		if isIndexedVersion(v) {
			indexed = append(indexed, v)
		}
	}
	return indexed
}

func hasIndexedVersion(versions []MediaVersion) bool {
	return slices.ContainsFunc(versions, isIndexedVersion)
}

func seasonHasIndexedVersion(season *Season) bool {
	return season != nil && slices.ContainsFunc(season.Episodes, func(ep Episode) bool {
		return hasIndexedVersion(ep.Versions)
	})
}

func (d *catalogDetailSession) playableForSeason(activeSeason *Season) bool {
	if d == nil {
		return activeSeason == nil || len(activeSeason.Episodes) > 0
	}
	return d.playableForDetail(d.detail, activeSeason)
}

func (d *catalogDetailSession) playableForDetail(det *MediaDetail, activeSeason *Season) bool {
	if det != nil && (len(det.ExternalTargets) > 0 || d != nil && d.externalOnly) {
		// A platform detail can gain real episodes from another source.
		// Consider the projected detail, never a platform ref or empty season.
		if det.Kind == MediaSeries {
			ep, ok := detailSmartTargetEpisodeForSeason(det, activeSeason)
			return ok && (ep.PlayURL != "" || slices.ContainsFunc(ep.Versions, playableVersion))
		}
		return det.PlayURL != "" || slices.ContainsFunc(det.Versions, playableVersion)
	}
	if d == nil {
		return activeSeason == nil || len(activeSeason.Episodes) > 0
	}
	if det == nil {
		det = d.detail
	}
	if det != nil && (seasonHasIndexedVersion(activeSeason) ||
		det.Kind == MediaMovie && hasIndexedVersion(det.Versions)) {
		return true
	}
	if !d.loaded || d.detail == nil || d.missingAnchor {
		return false
	}
	if activeSeason != nil && len(d.detail.Seasons) > 0 {
		// Another provider can already have episodes while this season is
		// still unloaded or unavailable on the original card.
		return len(activeSeason.Episodes) > 0
	}
	return d.reason == "" && (d.detail.PlayURL != "" || len(d.detail.Versions) > 0 || len(d.detail.Seasons) > 0)
}

func (d *catalogDetailSession) isInitialLoading() bool {
	return d != nil && d.busy && !d.loaded
}

func (d *catalogDetailSession) isSeasonLoading(activeSeason *Season) bool {
	if d == nil || activeSeason == nil || !d.loaded || d.seasonErr[activeSeason.Number] != nil {
		return false
	}
	return len(activeSeason.Episodes) == 0 && (activeSeason.CatalogUnloaded ||
		d.busy && d.busySeason == activeSeason.Number)
}

func (d *catalogDetailSession) isLoading(activeSeason *Season) bool {
	return d != nil && (d.isInitialLoading() || d.isSeasonLoading(activeSeason))
}

func (d *catalogDetailSession) isPaginatingSeason(activeSeason *Season) bool {
	if d == nil || !d.busy || !d.partial {
		return false
	}
	if d.busySeason == 0 {
		return true
	}
	return activeSeason != nil && d.busySeason == activeSeason.Number
}

type catalogDetailStatus struct {
	label, action string
	season        int
	failed        bool
}

func catalogDetailFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return i18n.T("welcome.detail.timeout")
	case errors.Is(err, vfs.ErrCatalogNetwork):
		return i18n.T("welcome.detail.connection")
	case errors.Is(err, fs.ErrInvalid), errors.Is(err, errRepeatedEpisodeCursor):
		return i18n.T("welcome.detail.invalid")
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrClosed):
		return i18n.T("welcome.detail.unavailable")
	default:
		return i18n.T("welcome.detail.failed")
	}
}

func (d *catalogDetailSession) statusForSeason(active *Season) (status catalogDetailStatus) {
	if d == nil {
		return
	}
	if d.busy {
		if d.busySeason == 0 || active != nil && active.Number == d.busySeason {
			if d.recovering {
				status.label = i18n.T("welcome.detail.tryingAlternatives")
			} else if d.isLoading(active) {
				status.label = i18n.T("player.loading")
			}
			return
		}
	}
	err, reason := d.err, d.reason
	if active != nil && d.loaded && err == nil &&
		(len(d.detail.Seasons) > 1 || d.seasonErr[active.Number] != nil) {
		status.season = active.Number
		err, reason = d.seasonErr[active.Number], active.UnavailableReason
	}
	switch {
	case err != nil:
		status.failed, status.action = true, i18n.T("common.retry")
		status.label = catalogDetailFailure(err)
		if d.detail != nil && d.detail.SourceName != "" {
			status.label = d.detail.SourceName + " · " + status.label
		}
		if d.hasContent(status.season) {
			status.label += " " + i18n.T("welcome.detail.loadedAvailable")
		}
	case reason != "":
		status.label = reason
		if d.seasonErr != nil {
			status.action = i18n.T("common.refresh")
		}
	case d.missingAnchor:
		status.label = i18n.T("welcome.catalog.chooseEpisode")
	case d.routeID != d.id && d.detail != nil && d.detail.SourceName != "":
		status.label = i18n.Tf("welcome.detail.usingBackup", map[string]any{"source": d.detail.SourceName})
	}
	return
}

func (d *catalogDetailSession) renderStatusActions(w *WelcomeWindow, status catalogDetailStatus, colors func() studio.Colors) {
	if status.action == "" {
		return
	}
	btn := ui.ButtonBase().Label(status.action).
		Style(studio.SecondaryBtnStyle(colors), s.MinHeight(44), s.Radius(999)).
		OnClick(func() {
			d.load(w, status.season, catalogRefresh)
			d.rev.Set(d.rev.Peek() + 1)
		}).Children(func() { ui.Text(status.action) })
	w.applyHeroActionGlass(btn, colors, heroActionSecondary)
}

func (d *catalogDetailSession) canRefresh(active *Season, status catalogDetailStatus) bool {
	return d != nil && d.loaded && !d.partial && status.action == "" && !d.isLoading(active)
}

func (d *catalogDetailSession) isRefreshing(active *Season) bool {
	return d != nil && d.busy && !d.partial && (d.busySeason == 0 || active != nil && active.Number == d.busySeason)
}

func (d *catalogDetailSession) triggerRefresh(w *WelcomeWindow, status catalogDetailStatus) {
	if d == nil {
		return
	}
	d.load(w, status.season, catalogRefresh)
	d.rev.Set(d.rev.Peek() + 1)
}

// On a platform detail, the movie's automatic route belongs to another
// provider. Its unpinned URL can differ from every named site in Versions.
func automaticMovieVersion(det *MediaDetail) MediaVersion {
	auto := MediaVersion{SourceID: det.SourceID, SourceName: det.SourceName, SourceKind: det.SourceKind,
		Path: det.RemotePath, PlayURL: det.PlayURL, Resolution: det.Resolution, Size: det.FileSize}
	for _, v := range det.Versions {
		if v.PlayURL != "" && (auto.PlayURL == "" || auto.PlayURL == v.PlayURL) {
			return v
		}
	}
	if len(det.ExternalTargets) > 0 {
		if u, err := url.Parse(auto.PlayURL); err == nil && u.Scheme == "beeplayer-vfs" {
			source := u.Query().Get("source")
			for _, v := range det.Versions {
				if source != "" && v.SourceID == source && v.Path == auto.Path && v.PlayURL != "" {
					auto.SourceID, auto.SourceName, auto.SourceKind = v.SourceID, v.SourceName, v.SourceKind
					break
				}
			}
		}
	}
	return auto
}

// Probe the episode that the play button would start and key the results by
// the actual file or online route ID.
func catalogVersionChoices(det *MediaDetail, season *Season) ([]MediaVersion, bool) {
	autoPrefix := "auto:" + strconv.FormatUint(det.CatalogRevision, 10) + ":"
	id := det.ID
	var auto MediaVersion
	versions := det.Versions
	ep, series := detailSmartTargetEpisodeForSeason(det, season)
	if series {
		id = ep.ID
		auto = MediaVersion{SourceID: ep.SourceID, SourceName: ep.SourceName, SourceKind: ep.SourceKind,
			Path: ep.RemotePath, PlayURL: ep.PlayURL, Size: ep.FileSize}
		versions = ep.Versions
		for _, v := range versions {
			if (auto.PlayURL == "" || auto.PlayURL == v.PlayURL) && v.PlayURL != "" {
				auto = v
				break
			}
		}
	} else {
		auto = automaticMovieVersion(det)
	}
	auto.ID, auto.Label, auto.Automatic = autoPrefix+id, streaminfo.Smart(), true
	return append([]MediaVersion{auto}, versions...), series
}

func catalogChoiceKey(v MediaVersion, series bool) string {
	if !series {
		return v.ID
	}
	return v.SourceID + "\x00" + firstNonEmptyStr(v.Label, v.ID)
}

func versionMenuLabel(v MediaVersion) string {
	label := firstNonEmptyStr(v.Label, v.SourceName, v.ID)
	if v.IsLocalCopy {
		label += " (" + i18n.T("welcome.badge.offline") + ")"
	}
	return label
}

type catalogVersionMenuState struct {
	choices []MediaVersion
	vals    []string
	lbls    map[string]string
	byKey   map[string]MediaVersion
	series  bool
}

func buildCatalogVersionMenuState(det *MediaDetail, season *Season) catalogVersionMenuState {
	choices, series := catalogVersionChoices(det, season)
	vals := []string{""}
	lbls := map[string]string{"": choices[0].Label}
	byKey := map[string]MediaVersion{"": choices[0]}
	for _, v := range choices[1:] {
		key := catalogChoiceKey(v, series)
		if _, exists := byKey[key]; !exists {
			vals = append(vals, key)
			lbls[key] = versionMenuLabel(v)
			byKey[key] = v
		}
	}
	// Keep other episodes' sites selectable as before. A missing route has no
	// measurement for this episode, even if a later episode uses the same site.
	if series && season != nil {
		for _, ep := range season.Episodes {
			for _, v := range ep.Versions {
				key := catalogChoiceKey(v, true)
				if _, exists := byKey[key]; !exists {
					vals = append(vals, key)
					lbls[key] = versionMenuLabel(v)
					if isIndexedVersion(v) {
						byKey[key] = v
					} else {
						byKey[key] = MediaVersion{}
					}
				}
			}
		}
	}
	return catalogVersionMenuState{
		choices: choices,
		vals:    vals,
		lbls:    lbls,
		byKey:   byKey,
		series:  series,
	}
}

func (w *WelcomeWindow) renderCatalogVersions(catalog *catalogDetailSession, det *MediaDetail, season *Season, sizes *versionSizes, menuOpen *ui.Signal[bool], heroMode bool, colors func() studio.Colors) {
	initial := buildCatalogVersionMenuState(det, season)
	series := initial.series
	selected := w.detailVersion
	if series {
		selected = w.episodeRoute
	}
	// A rescan can remove a movie route entirely. Reset the selection after
	// render, even when the remaining list no longer needs a selector. An
	// episode pin is different: a missing site can return in a later episode.
	if pinned := selected.Peek(); !series && pinned != "" {
		if _, exists := initial.byKey[pinned]; !exists {
			disposed := false
			ui.OnCleanup(func() { disposed = true })
			w.poster.postIfBound(func() {
				if !disposed && selected.Peek() == pinned {
					selected.Set("")
				}
			})
		}
	}
	needsHydration := catalog != nil && !catalog.externalOnly && catalogDetailNeedsSourceLoad(det, season)
	if !needsHydration && (len(initial.vals) < 2 || !catalogMediaID(det.ID) && len(initial.vals) < 3) {
		return
	}
	resolveCurrent := func() (*MediaDetail, *Season) {
		if catalog == nil {
			if latest, ok := w.cachedDetail(w.dataRev.Peek(), det.ID); ok && latest != nil {
				return effectiveDetailForSeason(latest, w.detailSeason.Peek())
			}
			return det, season
		}
		if catalog.detail == nil {
			return det, season
		}
		curDet := catalog.visibleDetail()
		if curDet == nil {
			return det, season
		}
		if lib, ok := w.deps.Library.(interface {
			CatalogDetailWithProgress(*MediaDetail) *MediaDetail
		}); ok {
			curDet = lib.CatalogDetailWithProgress(curDet)
		}
		curSeason := season
		if season != nil {
			if found := detailSeasonByNumber(curDet, season.Number); found != nil {
				curSeason = found
			}
		}
		return curDet, curSeason
	}
	// The detail holds its presentation while a menu is open. Discoveries
	// still update the keyed list in the mounted popup, without replacing it.
	state := ui.NewMemo(func() *catalogVersionMenuState {
		if !menuOpen.Get() {
			return &initial
		}
		_ = w.detailRevision(catalog)
		curDet, curSeason := resolveCurrent()
		next := buildCatalogVersionMenuState(curDet, curSeason)
		return &next
	})
	smartProvider, _ := w.deps.Library.(smartSourceProvider)
	metadata := func(v MediaVersion) string {
		if v.ID == "" || det.Live {
			return "—"
		}
		if v.Size > 0 {
			return streaminfo.Size(model.StreamSize{Resolution: v.Resolution, Bytes: v.Size})
		}
		return firstNonEmptyStr(sizes.label(v.ID).Get(), v.Resolution, "—")
	}
	probeState := func(st catalogVersionMenuState) {
		if det.Live || len(st.choices) == 0 {
			return
		}
		smart := st.choices[0]
		sizes.loadVersions(w, st.choices, smart.ID)
		if smartProvider != nil && smart.CanProbeStream() && !slices.ContainsFunc(st.choices[1:], MediaVersion.CanProbeStream) {
			sizes.loadSmartSource(w, smart, smartProvider)
		}
	}
	loadSources := func() {
		curDet, curSeason := resolveCurrent()
		if curDet.Live {
			return
		}
		if catalog != nil && catalogDetailNeedsSourceLoad(curDet, curSeason) {
			targetSeason := 0
			if curDet.Kind == MediaSeries && curSeason != nil {
				targetSeason = curSeason.Number
			}
			catalog.hydrateSources(w, targetSeason)
			if catalog.sourcesCancel != nil {
				return
			}
		}
		probeState(*state.Peek())
	}
	// Opening runs loadSources. While open only newly discovered choices
	// need to join the existing comparison, never a change to a row's speed.
	ui.Watch(state.Get, func(next, prev *catalogVersionMenuState) {
		if prev != nil && prev != &initial && next != &initial && !slices.Equal(next.choices, prev.choices) {
			probeState(*next)
		}
	})
	// Start with the play button's target, even if the menu stays closed.
	// A cached catalog first needs its transient list of sites restored.
	if _, ok := w.deps.Library.(versionDetailProvider); ok && !det.Live && (needsHydration || slices.ContainsFunc(initial.choices[1:], MediaVersion.CanProbeStream)) {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.poster.postIfBound(func() {
			if !disposed && sizes.ctx.Err() == nil {
				loadSources()
			}
		})
	}
	opts := []studio.SelectOpt{
		studio.WithSelectMenuMinWidth(340),
		studio.WithSelectOpen(menuOpen),
		studio.WithSelectTV(studio.TVControls{Popup: w.bindTVMenu}),
		studio.WithSelectMenuDetail(loadSources, func(key string) string { return metadata(state.Get().byKey[key]) }),
	}
	var valsFn func() []string
	if _, supported := w.deps.Library.(versionDetailProvider); supported && !det.Live {
		rankedKeys := func(st catalogVersionMenuState, automatic bool) []string {
			keys := st.vals
			if automatic {
				// Manual editions must not set the speed threshold for Smart.
				keys = slices.DeleteFunc(slices.Clone(keys), func(key string) bool {
					v := st.byKey[key]
					if key == "" || v.ID == "" || !v.CanProbeStream() {
						return true
					}
					info := sizes.networkInfo(v.ID).Get()
					return info != nil && info.sample.ManualOnly
				})
			}
			return streaminfo.SortBySmartScore(keys, func(key string) bool { return key == "" }, func(key string) streaminfo.SourceRankInput {
				v := st.byKey[key]
				in := streaminfo.SourceRankInput{Resolution: firstNonEmptyStr(metadata(v), v.Resolution)}
				if v.IsLocalCopy {
					in.Sample = model.StreamNetworkSample{TTFBMillis: 1, BytesPerSecond: 50 << 20}
				} else if v.ID != "" && v.CanProbeStream() {
					info := sizes.networkInfo(v.ID).Get()
					in.Pending = info == nil || info.pending
					if info != nil {
						in.Sample, in.Size = info.sample, info.size
					}
				}
				return in
			})
		}
		order := ui.NewMemoFunc(func() []string { return rankedKeys(*state.Get(), false) }, slices.Equal[[]string])
		valsFn = order.Get
		// Identify the exact menu row, including the edition. Labels can repeat.
		type recommendation struct {
			key, label string
			pending    bool
		}
		recommended := ui.NewMemo(func() recommendation {
			if catalog != nil && catalog.sourcesLoading.Get() {
				return recommendation{pending: true}
			}
			st := state.Get()
			online := false
			best := ""
			for _, key := range rankedKeys(*st, true) {
				v := st.byKey[key]
				if key == "" || v.ID == "" || !v.CanProbeStream() {
					continue
				}
				online = true
				info := sizes.networkInfo(v.ID).Get()
				if info == nil || info.pending {
					return recommendation{pending: true}
				}
				if best == "" && info.sample.BytesPerSecond > 0 && !info.sample.ManualOnly {
					best = key
				}
			}
			if online {
				if best == "" {
					return recommendation{}
				}
				return recommendation{key: best, label: st.lbls[best]}
			}
			smart := st.choices[0]
			if smartProvider != nil && smart.CanProbeStream() {
				info := sizes.smartInfo(smart.ID).Get()
				if info == nil || info.pending {
					return recommendation{pending: true}
				}
				return recommendation{label: info.label}
			}
			return recommendation{}
		})
		opts = append(opts, studio.WithSelectMenuRow(func(key, label string) {
			if key == "" {
				streaminfo.SmartRow(label, func() string {
					// Measured peers supply the same recommendation as their
					// badge. Preview support is only needed without peers.
					current := state.Get()
					smart := current.choices[0]
					if !smart.CanProbeStream() || (smartProvider == nil && !slices.ContainsFunc(current.choices[1:], MediaVersion.CanProbeStream)) {
						return metadata(smart)
					}
					rec := recommended.Get()
					if rec.pending {
						return streaminfo.Testing()
					}
					if rec.label == "" {
						return i18n.T("playbackSource.noRecommendation")
					}
					return i18n.Tf("playbackSource.recommendation", map[string]any{"source": rec.label})
				}, colors)
				return
			}
			streaminfo.SourceRow(label, func() string { return metadata(state.Get().byKey[key]) }, func() bool {
				return recommended.Get().key == key
			}, colors)
			ui.Show(func() bool {
				v := state.Get().byKey[key]
				return v.ID != "" && v.CanProbeStream()
			}, func() {
				streaminfo.SourceNetwork(func() (model.StreamNetworkSample, bool) {
					if info := sizes.networkInfo(state.Get().byKey[key].ID).Get(); info != nil {
						return info.sample, info.pending && info.sample.BytesPerSecond == 0
					}
					return model.StreamNetworkSample{}, true
				}, colors)
			})
		}))
	} else {
		valsFn = func() []string {
			return state.Get().vals
		}
	}
	labelOf := func(v string) string {
		if l, ok := state.Peek().lbls[v]; ok {
			return l
		}
		if series {
			return i18n.T("welcome.catalog.sourceUnavailable")
		}
		return state.Peek().lbls[""]
	}
	sel := studio.SelectNamed(selected, valsFn, labelOf, colors, detailActionSelectOpts(heroMode, opts...)...)
	w.registerFocusElement("detail:"+det.ID, "version", sel.Element(), false, func() { menuOpen.Set(true) })
	w.styleDetailActionSelect(
		sel.Label(i18n.T("welcome.detail.version")),
		colors,
	)
}

func detailSelectedEpisode(det *MediaDetail, season *Season, route string) (*Episode, bool) {
	ep, ok := detailSmartTargetEpisodeForSeason(det, season)
	if !ok || route == "" || season == nil {
		return ep, ok
	}
	if _, available := episodeRouteVersion(ep, route); available {
		return ep, true
	}
	// An indexed source can start later in the selected season. Keep the
	// play label and the URL on the same episode when that source is pinned.
	for i := range season.Episodes {
		candidate := &season.Episodes[i]
		if v, available := episodeRouteVersion(candidate, route); available && isIndexedVersion(v) {
			return candidate, true
		}
	}
	return ep, true
}

func episodeRouteVersion(ep *Episode, route string) (MediaVersion, bool) {
	for _, v := range ep.Versions {
		if v.PlayURL != "" && catalogChoiceKey(v, true) == route {
			return v, true
		}
	}
	return MediaVersion{}, false
}

func (w *WelcomeWindow) playEpisode(ep *Episode) {
	if ep == nil {
		return
	}
	if route := w.episodeRoute.Peek(); route != "" {
		if v, ok := episodeRouteVersion(ep, route); ok {
			w.playURL(model.PinPlaybackSource(v.PlayURL))
		} else {
			w.showSelectedSourceUnavailable()
		}
		return
	}
	if ep.PlayURL != "" {
		w.playURL(ep.PlayURL)
		return
	}
	for _, v := range ep.Versions {
		if v.PlayURL != "" {
			w.playURL(v.PlayURL)
			return
		}
	}
}

func (w *WelcomeWindow) showSelectedSourceUnavailable() {
	studio.ShowToast(currentUIContextSafe(), studio.ToastOptions{
		Tone: studio.ToastError, Title: i18n.T("player.failure.title"),
		Description: i18n.T("player.failure.sourceUnavailable"),
	})
}
