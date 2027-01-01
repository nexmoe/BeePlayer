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
	for _, season := range d.Seasons {
		for _, ep := range season.Episodes {
			total++
			if ep.StillKey != "" {
				found++
			}
		}
	}
	return
}

func (w *WelcomeWindow) renderDetailScrapeStatus(det *MediaDetail, colors func() studio.Colors) {
	var text string
	retry := false
	switch det.ScrapeState {
	case DetailScraping:
		text = i18n.T("welcome.detail.scraping")
	case DetailScraped:
		text = i18n.T("welcome.detail.scrapeDone")
		if found, total := det.EpisodeArtCount(); total > 0 {
			text = i18n.Tf("welcome.detail.episodeArtwork", map[string]any{"found": found, "total": total})
			retry = found < total
		}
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
	ui.Row().Style(s.Align(s.Center), s.Gap(7), s.Wrap(true)).Children(func() {
		if det.ScrapeState == DetailScraping {
			ui.Spinner().Style(s.Width(14), s.Height(14))
		}
		ui.Text(text).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
		if r, ok := w.deps.Library.(interface{ RetryDetailScrape(string) }); retry && ok {
			label := i18n.T("welcome.detail.scrapeRetry")
			ui.ButtonBase().Label(label).OnClick(func() { r.RetryDetailScrape(det.ID) }).Style(s.Padding(6, 4), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) })).Children(func() {
				ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
			})
		}
	})
}
