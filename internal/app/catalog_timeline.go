package app

import (
	"cmp"
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// The catalog's broadcast order is also the player's next-episode order.
// With incomplete dates, keep the order provided by the source. Never rank
// every special before (or after) all numbered episodes by its zero number.
func sortBroadcasts[T any](rows []T, fields func(*T) (bool, string)) bool {
	var special, missing bool
	for i := range rows {
		sp, date := fields(&rows[i])
		special = special || sp
		missing = missing || date == ""
	}
	if special && !missing {
		slices.SortStableFunc(rows, func(a, b T) int {
			_, left := fields(&a)
			_, right := fields(&b)
			return cmp.Compare(left, right)
		})
	}
	return special
}

func catalogBroadcast(ep *vfs.CatalogEpisode) (bool, string) { return ep.Special, ep.AirDate }
func detailBroadcast(ep *welcome.Episode) (bool, string)     { return ep.Special, ep.AirDate }

// Air dates can differ by a day across time zones. A larger gap is evidence
// of different episode numbering, such as an old part-local scrape.
func broadcastDatesConflict(a, b string) bool {
	if a == "" || b == "" || a == b {
		return false
	}
	left, errA := time.Parse(time.DateOnly, a)
	right, errB := time.Parse(time.DateOnly, b)
	return errA == nil && errB == nil && left.Sub(right).Abs() > 24*time.Hour
}

// An older listing can number every video, including a special, as a regular
// episode. Only suppress the ambiguous tail when the same provider supplies
// the same number of videos and the joined season has a complete regular run.
// Named or dated new episodes and genuine gaps are still eligible for merging.
func (v catalogView) duplicateSpecialRoutes(other catalogView) map[string]bool {
	if v.source != other.source || !v.opened {
		return nil
	}
	var duplicate map[string]bool
	for _, season := range v.seasons {
		n := season.Number
		if !season.CombinedParts || !v.covers(n, "") {
			continue
		}
		regular, specials := 0, 0
		continuous := true
		for _, ep := range v.episodes {
			if ep.Season != n {
				continue
			}
			if ep.Special {
				specials++
			} else {
				regular++
				continuous = continuous && ep.Episode == regular
			}
		}
		if specials == 0 || regular == 0 || !continuous {
			continue
		}
		numbered := 0
		for _, ep := range other.episodes {
			if ep.Season == n {
				numbered++
				continuous = continuous && !ep.Special && ep.Episode == numbered
			}
		}
		if !continuous || numbered != regular+specials {
			continue
		}
		for _, ep := range other.episodes {
			if ep.Season == n && ep.Episode > regular && ep.AirDate == "" && parseCatalogEpisodeLabel(ep.Name).generic {
				if duplicate == nil {
					duplicate = make(map[string]bool)
				}
				duplicate[ep.Path] = true
			}
		}
	}
	return duplicate
}
