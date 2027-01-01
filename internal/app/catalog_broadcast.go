package app

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Run on a completed season or on each individual part before joining. An
// already combined season cannot safely use a single part's Bangumi subject.
func (b welcomeLibrary) supplementCatalogBroadcast(ctx context.Context, d vfs.CatalogDetail, season int) vfs.CatalogDetail {
	if b.app == nil || b.app.Library == nil || b.app.Library.ScrapeQueue == nil || d.NextCursor != "" || d.Card.Live || d.Card.MediaKind != "series" || season < 1 {
		return d
	}
	at := slices.IndexFunc(d.Seasons, func(s vfs.CatalogSeason) bool { return s.Number == season })
	card := d.Card
	s := vfs.CatalogSeason{Number: season, Loaded: true, PluginMetadata: card.PluginMetadata, ExternalIDs: card.ExternalIDs}
	if at >= 0 {
		s = d.Seasons[at]
	} else if len(d.Seasons) > 0 {
		return d
	}
	if len(d.Seasons) > 1 {
		// A work-level ID may belong to the first season, even when the
		// selected season is the default one.
		card.ExternalIDs = nil
	}
	first, missing := 0, false
	for _, ep := range d.Episodes {
		if ep.Season != season {
			continue
		}
		label := parseCatalogEpisodeLabel(ep.Name)
		missing = missing || ep.AirDate == "" || label.generic
		if !ep.Special {
			n := cmp.Or(ep.Episode, label.number)
			if n == 0 {
				return d
			}
			first = min(cmp.Or(first, n), n)
		}
	}
	if first == 0 || !missing {
		return d
	}
	refs := b.app.Library.ScrapeQueue.CatalogBroadcast(ctx, card, s)
	var regular, extras []library.CatalogBroadcast
	for _, ref := range refs {
		if ref.Special {
			extras = append(extras, ref)
		} else {
			regular = append(regular, ref)
		}
	}
	if len(regular) == 0 {
		return d
	}
	// The index may use season-wide numbers while the plugin restarts at 1.
	// Never shift by a prologue or by a missing page.
	start := int(regular[0].Sort)
	if first != start && first != 1 {
		return d
	}
	offset := start - first
	episodes := slices.Clone(d.Episodes)
	count := 0
	seen := make([]bool, len(regular))
	unidentified := false
	for i := range episodes {
		ep := &episodes[i]
		if ep.Season != season {
			continue
		}
		count++
		label := parseCatalogEpisodeLabel(ep.Name)
		n := cmp.Or(ep.Episode, label.number)
		var ref library.CatalogBroadcast
		if !ep.Special && n-first < len(regular) {
			if seen[n-first] {
				return d
			}
			seen[n-first] = true
			ref = regular[n-first]
			ep.Episode = n
		} else {
			index := catalogExtraIndex(extras, *ep, label, n, offset)
			if index < 0 {
				if !ep.Special {
					return d
				}
				// An unidentified playable special could be any of the
				// remaining extras. Don't also report it as unavailable.
				unidentified = unidentified || !label.prologue
				continue
			}
			ref = extras[index]
			extras = slices.Delete(extras, index, index+1)
			ep.Special, ep.Episode = true, 0
			if label.generic {
				ep.Name = "SP"
			}
			switch strings.ToUpper(ep.Name) {
			case "SP", "OVA", "OAD", "第0集", "E0", "EP 0", "特别篇", "特別篇":
				if ref.Title != "" {
					ep.Name += " · " + ref.Title
				}
			}
		}
		if broadcastDatesConflict(ep.AirDate, ref.AirDate) {
			return d
		}
		ep.AirDate = cmp.Or(ep.AirDate, ref.AirDate)
		if !ep.Special && label.generic && ref.Title != "" {
			ep.Name = ref.Title
		}
	}
	today := time.Now().UTC().Format(time.DateOnly)
	for i, ref := range regular {
		// Do not collapse an incomplete part into the next one. Scheduled
		// future broadcasts aren't playable and must not inflate the count.
		if !seen[i] && ref.AirDate <= today {
			return d
		}
	}
	s.EpisodeCount = count
	s.UnavailableSpecials = slices.Clone(s.UnavailableSpecials)
	for _, ref := range extras {
		if unidentified && !ref.Prologue || ref.AirDate > today || len(s.UnavailableSpecials) >= 100 {
			continue
		}
		if slices.ContainsFunc(s.UnavailableSpecials, func(sp vfs.CatalogSpecial) bool { return sp.AirDate == ref.AirDate }) {
			continue
		}
		name := "SP"
		if ref.Prologue {
			name = "E0"
		}
		if ref.Title != "" {
			name += " · " + ref.Title
		}
		s.UnavailableSpecials = append(s.UnavailableSpecials, vfs.CatalogSpecial{Name: name, AirDate: ref.AirDate})
	}
	d.Episodes = episodes
	d.Seasons = slices.Clone(d.Seasons)
	if at < 0 {
		d.Seasons = append(d.Seasons, s)
	} else {
		d.Seasons[at] = s
	}
	return d
}

// Multiple extras can share a number. Match only a unique candidate, and
// never consume the prologue for an unspecified special.
func catalogExtraIndex(refs []library.CatalogBroadcast, ep vfs.CatalogEpisode, label catalogEpisodeLabel, n, offset int) int {
	match := -1
	for i, ref := range refs {
		if label.prologue != ref.Prologue || broadcastDatesConflict(ep.AirDate, ref.AirDate) {
			continue
		}
		if !ep.Special && ref.Sort != float64(n+offset) || label.fractional && ref.Sort != float64(n+offset)+0.5 {
			continue
		}
		if match >= 0 {
			return -1
		}
		match = i
	}
	return match
}
