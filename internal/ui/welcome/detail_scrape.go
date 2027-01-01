package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type DetailScrapeState uint8

const (
	DetailScraping DetailScrapeState = iota + 1
	DetailScraped
	DetailScrapeNoMatch
	DetailScrapeFailed
	DetailScrapeDisabled
)

// Count only episode-specific artwork. A temporary series poster is not a match.
func (d *MediaDetail) EpisodeArtCount() (found, total int) {
	return episodeArtCount(d.Seasons)
}

func episodeArtCount(seasons []Season) (found, total int) {
	for _, season := range seasons {
		for _, ep := range season.Episodes {
			total++
			if ep.StillKey != "" {
				found++
			}
		}
	}
	return
}

// Entry points without season support can still enrich on the initial open.
func (w *WelcomeWindow) enrichDetailSeason(det *MediaDetail, season int, initial bool) {
	if det == nil || det.Live || det.ScrapeLocked {
		return
	}
	if det.Kind != MediaSeries {
		season = 0
	}
	if lib, ok := w.deps.Library.(interface{ EnrichDetailOnOpen(*MediaDetail, int) }); initial && ok {
		lib.EnrichDetailOnOpen(det, season)
	} else if lib, ok := w.deps.Library.(interface{ EnrichDetailSeason(*MediaDetail, int) }); ok {
		lib.EnrichDetailSeason(det, season)
	} else if lib, ok := w.deps.Library.(interface{ EnrichOnOpen(*MediaDetail) }); initial && ok {
		lib.EnrichOnOpen(det)
	}
}

func (w *WelcomeWindow) renderDetailScrapeStatus(det *MediaDetail, active *Season, colors func() studio.Colors) {
	var text string
	retry := false
	season := 0
	if active != nil {
		season = active.Number
	}
	state := det.ScrapeState
	if lib, ok := w.deps.Library.(interface {
		DetailScrapeState(*MediaDetail, int) DetailScrapeState
	}); ok {
		state = lib.DetailScrapeState(det, season)
	}
	switch state {
	case DetailScraping:
		text = i18n.T("welcome.detail.scraping")
	case DetailScraped:
		seasons := det.Seasons
		if active != nil {
			seasons = []Season{*active}
		}
		found, total := episodeArtCount(seasons)
		if total == 0 || found >= total {
			return
		}
		text = i18n.Tf("welcome.detail.episodeArtwork", map[string]any{"found": found, "total": total})
		retry = true
	case DetailScrapeNoMatch:
		text = i18n.T("welcome.detail.scrapeNoMatch")
		retry = true
	case DetailScrapeFailed:
		text = i18n.T("welcome.detail.scrapeFailed")
		retry = true
	case DetailScrapeDisabled:
		text = i18n.T("welcome.detail.scrapeDisabled")
		retry = true
	default:
		return
	}
	ui.Row().Role(ui.RoleNone).Label("Detail Metadata Status").
		Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Align(s.Center), s.Gap(7), s.Wrap(true)).Children(func() {
		if state == DetailScraping {
			ui.Spinner().Label(text).Style(s.Width(14), s.Height(14))
		}
		ui.Text(text).Style(s.MaxWidth(s.Percent(100)), s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
			if state == DetailScrapeFailed {
				return s.TextColor(colors().Warning)
			}
			return s.TextColor(colors().TextSecondary)
		}))
		if !retry || det.ScrapeLocked {
			return
		}
		var run func()
		if r, ok := w.deps.Library.(interface{ RetryDetailSeason(string, int) }); ok {
			run = func() { r.RetryDetailSeason(det.ID, season) }
		} else if r, ok := w.deps.Library.(interface{ RetryCatalogDetailScrape(string, int) }); ok && catalogMediaID(det.ID) {
			run = func() { r.RetryCatalogDetailScrape(det.ID, season) }
		} else if r, ok := w.deps.Library.(interface{ RetryDetailScrape(string) }); ok {
			run = func() { r.RetryDetailScrape(det.ID) }
		} else {
			return
		}
		label := i18n.T("welcome.detail.scrapeRetry")
		requested := false
		ui.ButtonBase().Label(label).OnClick(func() {
			if requested {
				return
			}
			requested = true
			run()
			w.Refresh()
		}).Style(s.MinHeight(44), s.Padding(0, 8), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) })).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium))
		})
	})
}
