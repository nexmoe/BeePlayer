package welcome

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func catalogMediaID(id string) bool { return strings.HasPrefix(id, "catalog:") }

type catalogDetailSession struct {
	id, source, anchor, cursor, reason string
	revision                           uint64
	busy, missingAnchor                bool
	seen                               map[string]bool
	err                                error
	cancel                             context.CancelFunc
	rev                                *ui.Signal[uint64]
	detail                             *MediaDetail
}

func (w *WelcomeWindow) catalogDetailSession(id string) *catalogDetailSession {
	if !catalogMediaID(id) {
		return nil
	}
	if _, ok := w.deps.Library.(CatalogLibrary); !ok {
		return nil
	}
	d := &catalogDetailSession{id: id, rev: ui.NewSignal(uint64(0))}
	ui.OnCleanup(func() {
		if d.cancel != nil {
			d.cancel()
		}
	})
	return d
}

func (d *catalogDetailSession) update(w *WelcomeWindow, base *MediaDetail) *MediaDetail {
	d.rev.Get()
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
	for _, src := range w.catalogSources() {
		if src.ID != d.source {
			continue
		}
		if d.seen == nil || src.Revision != d.revision {
			if d.cancel != nil {
				d.cancel()
			}
			d.revision = src.Revision
			d.seen = map[string]bool{}
			d.cursor, d.reason, d.busy, d.missingAnchor = "", "", false, false
			d.load(w, false)
		}
		if base != nil && d.detail != nil && base.Favorite != d.detail.Favorite {
			copy := *d.detail
			copy.Favorite = base.Favorite
			d.detail = &copy
		}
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
	if d.cancel != nil {
		d.cancel()
	}
	d.busy, d.seen, d.err = false, nil, nil
	d.reason = welcomeText("Enable this source to play", "请启用此片源后播放")
	return d.visibleDetail()
}

// A stale cached episode list must not remain interactive after the source
// has disappeared or the plugin reported that the work is unavailable.
func (d *catalogDetailSession) visibleDetail() *MediaDetail {
	if d.detail == nil || d.seen[""] && d.reason == "" {
		return d.detail
	}
	preview := *d.detail
	preview.PlayURL, preview.Versions, preview.Seasons = "", nil, nil
	return &preview
}

func (d *catalogDetailSession) load(w *WelcomeWindow, refresh bool) {
	if d.busy || w.detailID.Peek() != d.id {
		return
	}
	if d.cancel != nil {
		d.cancel()
	}
	ctx, cancel := w.catalogQueryContext()
	d.cancel = cancel
	d.busy, d.err = true, nil
	id, cursor, anchor := d.id, d.cursor, d.anchor
	if cursor != "" {
		anchor = ""
	}
	lib := w.deps.Library.(CatalogLibrary)
	go func() {
		page, err := lib.CatalogDetail(ctx, id, cursor, anchor, refresh)
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if ctx.Err() != nil || w.detailID.Peek() != id || !slices.ContainsFunc(lib.CatalogSources(), func(s CatalogSource) bool { return s.ID == d.source && s.Revision == d.revision }) {
				return
			}
			if page.NextCursor != "" && (page.NextCursor == cursor || d.seen[page.NextCursor]) {
				err = errors.New("repeated episode cursor")
			}
			d.busy, d.err = false, err
			if err == nil {
				d.seen[cursor] = true
				d.cursor, d.reason = page.NextCursor, page.UnavailableReason
				d.detail = &page.Detail
				if d.anchor != "" && d.detail.RemotePath == "" {
					d.detail.RemotePath = d.anchor
				}
				if d.detail.ID == "" {
					if det, ok := w.deps.Library.GetDetail(id); ok {
						d.detail = det
					}
				}
				if d.detail != nil {
					if cursor == "" {
						w.detailVersion.Set("")
					}
					if len(d.detail.Seasons) > 0 && (cursor == "" || d.missingAnchor) {
						d.position(w)
					}
				}
			}
			d.rev.Set(d.rev.Peek() + 1)
		})
	}()
}

func (d *catalogDetailSession) position(w *WelcomeWindow) {
	det := d.detail
	d.missingAnchor = d.anchor != ""
	if d.anchor != "" {
		for _, season := range det.Seasons {
			for i, ep := range season.Episodes {
				if ep.RemotePath != d.anchor {
					continue
				}
				d.missingAnchor = false
				w.detailSeason.Set(season.Number)
				w.detailEpisodePage.Set(i / episodeRangePageSize)
				return
			}
		}
	}
	num := det.Seasons[0].Number
	if ep, ok := detailSmartTargetEpisode(det); ok && !d.missingAnchor {
		num = ep.SeasonNum
	}
	w.detailSeason.Set(num)
	if s := detailSeasonByNumber(det, num); s != nil {
		w.detailEpisodePage.Set(initialEpisodePageForSeason(s, false))
	}
}

func (d *catalogDetailSession) playable() bool {
	return d == nil || d.reason == "" && !d.missingAnchor && d.seen[""] && d.detail != nil && (d.detail.PlayURL != "" || len(d.detail.Versions) > 0 || len(d.detail.Seasons) > 0)
}

func (d *catalogDetailSession) renderStatus(w *WelcomeWindow, colors func() studio.Colors) {
	if d == nil {
		return
	}
	label, action := d.reason, ""
	switch {
	case d.busy:
		label = i18n.T("player.loading")
	case d.err != nil:
		label, action = welcomeText("Could not load details", "详情加载失败"), welcomeText("Retry", "重试")
	case d.reason != "" && d.seen != nil:
		action = welcomeText("Refresh", "刷新")
	default:
		if d.missingAnchor {
			label = welcomeText("Previous episode unavailable. Choose an episode.", "上次观看的分集已不可用，请重新选集")
		}
		if d.cursor != "" {
			action = welcomeText("More episodes", "加载更多分集")
		}
	}
	if label != "" {
		ui.Text(label).Label("Catalog Detail Status").Style(s.FontSize(13), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
	}
	if action != "" {
		ui.ButtonBase().Label(action).Style(studio.SecondaryBtnStyle(colors)).OnClick(func() {
			d.load(w, d.err != nil || d.reason != "")
			d.rev.Set(d.rev.Peek() + 1)
		}).Children(func() { ui.Text(action) })
	}
}

func (w *WelcomeWindow) renderDetailOrigins(id string, colors func() studio.Colors) {
	var options []tvTabOption
	for _, c := range w.catalogOrigins {
		name := firstNonEmptyStr(c.SourceName, c.SourceID)
		if catalogMediaID(c.ID) {
			name += " · " + welcomeText("Online", "在线")
		}
		options = append(options, tvTabOption{id: c.ID, label: name})
	}
	if len(options) < 2 {
		return
	}
	renderTVSelectPopover(welcomeText("Source", "来源"), "", options, w.detailID.Get, func(chosen string) {
		if chosen != id {
			w.OpenDetail(chosen)
		}
	}, nil, 156, colors).Style(detailActionSelectStyle())
}

// The series menu pins a site by name across episodes. Probe only the episode
// the play button would start, and key results by the actual version ID.
func catalogVersionChoices(det *MediaDetail, season *Season) ([]MediaVersion, bool) {
	autoPrefix := "auto:" + strconv.FormatUint(det.CatalogRevision, 10) + ":"
	auto := MediaVersion{ID: autoPrefix + det.ID, SourceID: det.SourceID, SourceKind: det.SourceKind,
		Path: det.RemotePath, PlayURL: det.PlayURL}
	versions := det.Versions
	ep, series := detailSmartTargetEpisodeForSeason(det, season)
	if series {
		auto = MediaVersion{ID: autoPrefix + ep.ID, SourceID: ep.SourceID, SourceKind: ep.SourceKind,
			Path: ep.RemotePath, PlayURL: ep.PlayURL}
		versions = ep.Versions
	}
	auto.Label = streaminfo.Smart()
	return append([]MediaVersion{auto}, versions...), series
}

func catalogChoiceKey(v MediaVersion, series bool) string {
	if series {
		return firstNonEmptyStr(v.Label, v.ID)
	}
	return v.ID
}

func (w *WelcomeWindow) renderCatalogVersions(det *MediaDetail, season *Season, sizes *versionSizes, colors func() studio.Colors) {
	choices, series := catalogVersionChoices(det, season)
	selected := w.detailVersion
	if series {
		selected = w.episodeRoute
	}
	options := []tvTabOption{{id: "", label: choices[0].Label}}
	byKey := map[string]MediaVersion{"": choices[0]}
	for _, v := range choices[1:] {
		key := catalogChoiceKey(v, series)
		if _, exists := byKey[key]; !exists {
			options = append(options, tvTabOption{id: key, label: firstNonEmptyStr(v.Label, v.ID)})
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
					options = append(options, tvTabOption{id: key, label: key})
					byKey[key] = MediaVersion{}
				}
			}
		}
	}
	if len(options) < 2 {
		return
	}
	smart := choices[0]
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
	opts := []studio.SelectOpt{
		studio.WithSelectMenuMinWidth(340),
		studio.WithSelectMenuDetail(func() {
			if !det.Live {
				sizes.loadVersions(w, choices, smart.ID)
				if smartProvider != nil {
					sizes.loadSmartSource(w, smart, smartProvider)
				}
			}
		}, func(key string) string { return metadata(byKey[key]) }),
	}
	if _, supported := w.deps.Library.(versionDetailProvider); supported && !det.Live {
		opts = append(opts, studio.WithSelectMenuRow(func(key, label string) {
			v := byKey[key]
			preview := sizes.smartInfo(smart.ID)
			if key == "" {
				streaminfo.SmartRow(label, func() string {
					if smartProvider == nil {
						return metadata(smart)
					}
					info := preview.Get()
					if info == nil || info.pending {
						return streaminfo.Testing()
					}
					if info.label == "" {
						return i18n.T("playbackSource.noRecommendation")
					}
					return i18n.Tf("playbackSource.recommendation", map[string]any{"source": info.label})
				}, colors)
				return
			}
			streaminfo.SourceRow(label, func() string { return metadata(v) }, func() bool {
				info := preview.Get()
				return info != nil && info.label != "" && info.label == v.Label
			}, colors)
			if v.ID != "" && !v.IsLocalCopy && v.SourceKind == SourcePlugin {
				network := sizes.networkInfo(v.ID)
				streaminfo.SourceNetwork(func() (model.StreamNetworkSample, bool) {
					if info := network.Get(); info != nil {
						return info.sample, info.pending
					}
					return model.StreamNetworkSample{}, true
				}, colors)
			}
		}))
	}
	renderTVSelectPopover(i18n.T("welcome.detail.version"), "", options, selected.Get, selected.Set, nil, 136, colors, opts...).
		Style(detailActionSelectStyle())
}

func (w *WelcomeWindow) playEpisode(ep *Episode) {
	if ep == nil {
		return
	}
	if len(ep.Versions) != 0 {
		route := w.episodeRoute.Peek()
		for _, v := range ep.Versions {
			if (ep.PlayURL == "" && route == "" || route == firstNonEmptyStr(v.Label, v.ID)) && v.PlayURL != "" {
				w.playURL(v.PlayURL)
				return
			}
		}
	}
	if ep.PlayURL != "" {
		w.playURL(ep.PlayURL)
	}
}
