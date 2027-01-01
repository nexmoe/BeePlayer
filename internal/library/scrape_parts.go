package library

import (
	"cmp"
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/series"
)

// A catalog may use a series-wide header even when a season is an independently
// numbered part. The active season takes priority over the header we opened.
func (c *CatalogScrape) splitPart(season int) (part, year int) {
	if c == nil || c.Season.Number != season || c.Season.CombinedParts {
		return 0, 0
	}
	for _, title := range []string{c.Season.DisplayTitle, c.Season.OriginalTitle} {
		if _, n, p, explicit := series.ParseTitle(title); p > 0 && (!explicit || n == season) {
			return p, c.Season.Year
		}
	}
	if c.Primary {
		for _, title := range []string{c.Item.Title, c.Item.OriginalTitle} {
			if _, n, p, explicit := series.ParseTitle(title); p > 0 && (!explicit || n == season) {
				return p, cmp.Or(c.Season.Year, c.Item.Year)
			}
		}
	}
	return 0, 0
}

// partEpisodes maps season-wide metadata onto the source's own episode numbers.
// Never renumber paths, watch history, or a cached provider response. A year
// change alone is not evidence of a split (weekly shows can span New Year).
func partEpisodes(rows []ScrapeEpisode, indexed []Episode, season, part, year int) []ScrapeEpisode {
	if part <= 1 {
		return rows
	}
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b ScrapeEpisode) int { return cmp.Compare(a.Episode, b.Episode) })
	var previous time.Time
	var first, last, block, prevNumber int
	for _, row := range sorted {
		if row.Episode <= 0 {
			continue
		}
		date, err := time.Parse(time.DateOnly, row.AirDate)
		if err != nil || row.Episode == prevNumber || date.Before(previous) {
			return nil
		}
		if previous.IsZero() {
			if row.Episode != 1 {
				return nil
			}
			block = 1
		} else if row.Episode == prevNumber+1 && date.Sub(previous) >= 42*24*time.Hour {
			// A break of six weeks between consecutive episodes suggests a new
			// cour. A gap in the provider's episode list is not evidence.
			block++
		}
		if block > part {
			break
		}
		if block == part {
			if first == 0 {
				if year > 0 && year != date.Year() {
					return nil
				}
				first = row.Episode
			}
			last = row.Episode
		}
		previous, prevNumber = date, row.Episode
	}
	if first == 0 {
		return nil
	}
	// Some providers retain the season's original numbering on a part listing.
	// Only a local sequence starting at one warrants an offset.
	localFirst, localLast := 0, 0
	for _, ep := range indexed {
		if ep.SeasonNum == season && ep.EpisodeNum > 0 {
			if localFirst == 0 || ep.EpisodeNum < localFirst {
				localFirst = ep.EpisodeNum
			}
			localLast = max(localLast, ep.EpisodeNum)
		}
	}
	offset := 0
	if localFirst == 1 {
		offset = first - 1
	} else if localFirst < first {
		return nil
	}
	if localLast+offset > last {
		return nil
	}
	out := sorted[:0]
	for _, row := range sorted {
		if row.Episode >= first && row.Episode <= last {
			row.Episode -= offset
			out = append(out, row)
		}
	}
	return out
}
