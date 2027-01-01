package app

import (
	"context"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

type detailScrape struct {
	state welcome.DetailScrapeState
	when  time.Time
}

// Only explicit navigation starts network work. Reading cards and refreshing
// the detail view (including on a scrape notification) are side-effect free.
func (b welcomeLibrary) EnrichOnOpen(detail *welcome.MediaDetail) {
	b.enrichDetail(detail, false)
}

func (b welcomeLibrary) RetryDetailScrape(id string) {
	if detail, ok := b.GetDetail(id); ok {
		b.enrichDetail(detail, true)
	}
}

func (b welcomeLibrary) enrichDetail(detail *welcome.MediaDetail, retry bool) {
	if detail == nil || detail.PluginLibrary == nil || detail.Live || detail.ScrapeLocked ||
		(detail.Kind != welcome.MediaMovie && detail.Kind != welcome.MediaSeries) ||
		!b.app.libraryProviders()[detail.PluginLibrary.Provider].ScrapeOnOpen {
		return
	}
	if !retry && len(detail.ExternalIDs) > 0 {
		found, total := detail.EpisodeArtCount()
		if found == total {
			return
		}
	}

	id := detail.ID
	// Opening a partially illustrated series again should not refetch all
	// seasons. An explicit retry bypasses the cooldown but joins a running job.
	jobs := &b.app.media.detailScrapes
	running := detailScrape{state: welcome.DetailScraping, when: time.Now()}
	if existing, loaded := jobs.LoadOrStore(id, running); loaded {
		last := existing.(detailScrape)
		cooldown := time.Minute
		if last.state == welcome.DetailScraped {
			cooldown = 12 * time.Hour
		}
		if last.state == welcome.DetailScraping || (!retry && time.Since(last.when) < cooldown) || !jobs.CompareAndSwap(id, last, running) {
			return
		}
	}
	if retry {
		b.app.media.changes.notify()
	}
	wasMatched, previousStills := len(detail.ExternalIDs) > 0, len(detail.Stills)
	b.app.mediaBackground(func(parent context.Context) {
		ctx, cancel := context.WithTimeout(parent, 75*time.Second)
		defer cancel()
		state := welcome.DetailScrapeDisabled
		if b.app.HasScrapers() {
			err := b.app.Library.ScrapeQueue.Run(ctx, id)
			if err != nil && ctx.Err() == nil {
				mediaWarning("enrich plugin details", err)
			}
			current, ok := b.GetDetail(id)
			switch {
			case !ok || ctx.Err() != nil || (err != nil && len(current.ExternalIDs) == 0):
				state = welcome.DetailScrapeFailed
			case len(current.ExternalIDs) == 0:
				state = welcome.DetailScrapeNoMatch
			case err != nil && wasMatched && len(current.Stills) <= previousStills:
				state = welcome.DetailScrapeFailed
			default:
				state = welcome.DetailScraped
			}
		}
		// A manual rematch may have replaced the result while the network was busy.
		jobs.CompareAndSwap(id, running, detailScrape{state: state, when: time.Now()})
		b.app.media.changes.notify()
	})
}
