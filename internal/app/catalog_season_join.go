package app

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var (
	catalogNumberLabel = regexp.MustCompile(`(?i)^((?:第|#|episodes?|ep\.?|e|s\d+\s*e)\s*)?(\d{1,7}|零|〇)(\.5)?(\s*[集话話期回화])?($|[\s:：·—-].*)$`)
	catalogExtraLabel  = regexp.MustCompile(`(?i)^(?:第?(?:ova|oad|sp|specials?)|番外|特别篇|特別篇|特別編|特别编)(?:\s*#?(\d{1,6})\.5\b|$|[^a-z])`)
	catalogAirDate     = regexp.MustCompile(`(?:^|[^0-9])([12]\d{3})[-./年](\d{1,2})[-./月](\d{1,2})(?:$|[^0-9])`)
)

type catalogEpisodeLabel struct {
	number                                 int
	special, prologue, fractional, generic bool
	start, end                             int
}

// A missing numeric field is common for ordinary named episodes. Only a label
// explicitly denoting episode zero or an extra can turn such a row into a special.
func parseCatalogEpisodeLabel(name string) catalogEpisodeLabel {
	name = strings.TrimSpace(name)
	if extra := catalogExtraLabel.FindStringSubmatch(name); extra != nil {
		n, _ := strconv.Atoi(extra[1])
		return catalogEpisodeLabel{special: true, number: n, fractional: extra[1] != ""}
	}
	m := catalogNumberLabel.FindStringSubmatchIndex(name)
	if m == nil || m[2] < 0 && m[8] < 0 && m[10] < len(name) {
		// A leading number alone in a title or date isn't an episode marker.
		return catalogEpisodeLabel{}
	}
	n, _ := strconv.Atoi(name[m[4]:m[5]]) // 零 and 〇 denote zero.
	fractional := m[6] >= 0
	return catalogEpisodeLabel{
		number: n, special: n == 0 || fractional, prologue: n == 0 && !fractional,
		fractional: fractional, generic: n > 0 && !fractional && m[10] == len(name),
		start: m[4], end: m[5],
	}
}

func (label catalogEpisodeLabel) apply(ep *vfs.CatalogEpisode) {
	if ep.Special || label.special {
		ep.Episode, ep.Special = 0, true
	}
	if ep.AirDate == "" {
		if m := catalogAirDate.FindStringSubmatch(ep.Name); m != nil {
			if date, err := time.Parse("2006-1-2", strings.Join(m[1:], "-")); err == nil {
				ep.AirDate = date.Format(time.DateOnly)
			}
		}
	}
}

// Individual pages may be incomplete. Never change regular numbering here.
func normalizeCatalogSpecials(episodes []vfs.CatalogEpisode) []vfs.CatalogEpisode {
	out := slices.Clone(episodes)
	for i := range out {
		parseCatalogEpisodeLabel(out[i].Name).apply(&out[i])
	}
	return out
}

type catalogPartRow struct {
	ep    vfs.CatalogEpisode
	label catalogEpisodeLabel
	order int
}

func (row *catalogPartRow) number() int {
	return cmp.Or(row.ep.Episode, row.label.number)
}

// A provider can send a part-local episode field with a season-wide title,
// or the reverse. Each sequence must be independently consecutive. Never
// close holes by counting. A missing field leaves the other sequence intact.
func catalogRunBase(regular []catalogPartRow, number func(catalogPartRow) int) (int, bool) {
	base := -1
	for i, row := range regular {
		n := number(row)
		if n == 0 {
			continue
		}
		if base < 0 {
			base = n - (i + 1)
		}
		if base < 0 || n != base+i+1 {
			return 0, false
		}
	}
	return max(0, base), true
}

func numberCatalogPart(rows []catalogPartRow, offset int, standaloneLater bool) (count int, continued bool, ok bool) {
	var regular []catalogPartRow
	allNumbered, playlistPositions := true, true
	for i := range rows {
		if !rows[i].ep.Special {
			allNumbered = allNumbered && rows[i].number() > 0
			playlistPositions = playlistPositions && rows[i].ep.Episode == i+1 && rows[i].label.number > 0
			regular = append(regular, rows[i])
		}
	}
	if len(regular) == 0 {
		return 0, false, false
	}
	// Some plugins count every row, including specials. Ignore that field
	// only if every regular row has a separate, verifiable episode label.
	if playlistPositions && len(regular) < len(rows) {
		for i := range regular {
			regular[i].ep.Episode = 0
		}
	}
	if allNumbered {
		slices.SortStableFunc(regular, func(a, b catalogPartRow) int { return cmp.Compare(a.number(), b.number()) })
	}
	field, fieldsOK := catalogRunBase(regular, func(row catalogPartRow) int { return row.ep.Episode })
	label, labelsOK := catalogRunBase(regular, func(row catalogPartRow) int { return row.label.number })
	if standaloneLater {
		// A standalone Part 2 can already be numbered from 13. Its actual
		// offset is checked against Part 1 on the subsequent full join.
		offset = max(field, label)
	}
	if !fieldsOK || !labelsOK || field != 0 && field != offset || label != 0 && label != offset || offset+len(regular) > 1_000_000 {
		return 0, false, false
	}
	continued = field > 0 || label > 0
	for i := range rows {
		row := &rows[i]
		if row.ep.Special {
			// Keep an unpositioned SP in its source slot when air dates are
			// missing. An explicit fractional label is stronger evidence.
			after := count
			if row.label.prologue {
				after = 0
			} else if row.label.fractional {
				after = row.label.number
				if after >= offset && (after > len(regular) || continued) {
					after -= offset
				}
			}
			row.order = 2*after + 1
			continue
		}
		*row = regular[count]
		count++
		row.order = 2 * count
		row.ep.Episode = offset + count
		if label := row.label; label.number > 0 && label.number != row.ep.Episode {
			name := strings.TrimSpace(row.ep.Name)
			row.ep.Name = name[:label.start] + fmt.Sprintf("%0*d", label.end-label.start, row.ep.Episode) + name[label.end:]
		}
	}
	slices.SortStableFunc(rows, func(a, b catalogPartRow) int { return cmp.Compare(a.order, b.order) })
	return count, continued, true
}

// The caller supplies complete single-season details in verified part order.
// A failed join leaves each provider detail intact for independent playback.
func joinCatalogSeason(number int, parts []vfs.CatalogDetail) (vfs.CatalogDetail, bool) {
	if number < 1 || number > 9999 || len(parts) == 0 {
		return vfs.CatalogDetail{}, false
	}
	first := parts[0]
	season := vfs.CatalogSeason{PluginMetadata: first.Card.PluginMetadata, ExternalIDs: first.Card.ExternalIDs}
	if len(first.Seasons) == 1 {
		season = first.Seasons[0]
	}
	season.Number, season.Loaded = number, true
	season.ExternalIDs = maps.Clone(season.ExternalIDs)
	season.UnavailableSpecials = nil
	season.DisplayTitle = cmp.Or(season.DisplayTitle, first.Card.Title)
	_, _, p, _ := series.ParseTitle(first.Card.Title)
	_, _, originalPart, _ := series.ParseTitle(first.Card.OriginalTitle)
	_, _, displayPart, _ := series.ParseTitle(season.DisplayTitle)
	firstPart := cmp.Or(p, originalPart, displayPart)
	if len(parts) > 1 {
		season.CombinedParts = true
		season.DisplayTitle = series.StripPart(season.DisplayTitle)
		season.Title = series.StripPart(season.Title)
		season.PluginMetadata.Title = series.StripPart(season.PluginMetadata.Title)
		season.OriginalTitle = series.StripPart(season.OriginalTitle)
	}
	out := vfs.CatalogDetail{Card: first.Card, DefaultSeason: number}
	paths := make(map[string]bool)
	titles := make(map[string]int)
	var edition, lastDate string
	offset := 0
	for i, part := range parts {
		if len(part.Seasons) > 1 || part.NextCursor != "" || part.UnavailableReason != "" || len(part.Episodes) == 0 {
			return vfs.CatalogDetail{}, false
		}
		base, _, _, _ := series.ParseTitle(part.Card.Title)
		orig, _, _, _ := series.ParseTitle(part.Card.OriginalTitle)
		id := model.NewWorkIdentity("series", base, orig, 0, nil)
		if i > 0 && edition != id.Edition {
			return vfs.CatalogDetail{}, false
		}
		edition = id.Edition
		var header vfs.CatalogSeason
		if len(part.Seasons) == 1 {
			header = part.Seasons[0]
			if len(parts) > 1 && header.CombinedParts || header.EpisodeCount > len(part.Episodes) {
				return vfs.CatalogDetail{}, false
			}
			for _, sp := range header.UnavailableSpecials {
				if !slices.Contains(season.UnavailableSpecials, sp) {
					season.UnavailableSpecials = append(season.UnavailableSpecials, sp)
				}
			}
		}
		rows := make([]catalogPartRow, len(part.Episodes))
		localSeason := header.Number
		for j, ep := range part.Episodes {
			if ep.Path == "" || paths[ep.Path] {
				return vfs.CatalogDetail{}, false
			}
			paths[ep.Path] = true
			label := parseCatalogEpisodeLabel(ep.Name)
			label.apply(&ep)
			if !ep.Special && ep.Season != 0 {
				if localSeason != 0 && ep.Season != localSeason {
					return vfs.CatalogDetail{}, false
				}
				localSeason = ep.Season
			}
			if !ep.Special && !label.generic {
				title := model.NormalizeWorkTitle(ep.Name)
				if seen, ok := titles[title]; ok && seen != i {
					return vfs.CatalogDetail{}, false
				}
				titles[title] = i
			}
			ep.Season, ep.Sources = number, slices.Clone(ep.Sources)
			rows[j] = catalogPartRow{ep: ep, label: label}
		}
		count, continued, ok := numberCatalogPart(rows, offset, len(parts) == 1 && firstPart > 1)
		if !ok || header.EpisodeCount > 0 && count > header.EpisodeCount {
			return vfs.CatalogDetail{}, false
		}
		var earliest, latest string
		for _, row := range rows {
			ep := row.ep
			if !ep.Special && ep.AirDate != "" {
				earliest = min(cmp.Or(earliest, ep.AirDate), ep.AirDate)
				latest = max(latest, ep.AirDate)
			}
			out.Episodes = append(out.Episodes, ep)
		}
		if earliest != "" && earliest < lastDate {
			return vfs.CatalogDetail{}, false
		}
		if i == 1 && firstPart == 0 && !continued && offset >= 2*count && (lastDate == "" || earliest <= lastDate) {
			// An unqualified listing can already contain the entire run.
			// A much shorter, restarted Part 2 could duplicate its second
			// half. Require explicit Part 1 or independent date evidence.
			return vfs.CatalogDetail{}, false
		}
		lastDate = max(lastDate, latest)
		offset += count
	}
	if len(season.UnavailableSpecials) > 100 || len(out.Episodes) > 1_000_000 {
		return vfs.CatalogDetail{}, false
	}
	sortBroadcasts(out.Episodes, catalogBroadcast)
	season.EpisodeCount = len(out.Episodes)
	out.Seasons = []vfs.CatalogSeason{season}
	return out, true
}
