package library

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type SearchResult struct {
	Item    MediaItem
	Episode *Episode
}

var (
	searchSeasonEpisode = regexp.MustCompile(`(?i)\bs(\d{1,3})[ ._-]*e(\d{1,4})\b`)
	searchYear          = regexp.MustCompile(`^(18|19|20|21)\d{2}$`)
)

func normalizedText(value string, splitHan bool) string {
	var b strings.Builder
	for _, r := range strings.ToLower(norm.NFKD.String(value)) {
		if unicode.IsMark(r) {
			continue
		}
		if simplified, ok := traditional[r]; ok {
			r = simplified
		}
		switch {
		case splitHan && unicode.Is(unicode.Han, r):
			b.WriteByte(' ')
			b.WriteRune(r)
			b.WriteByte(' ')
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func titlePinyin(title string) (string, string, string) {
	var full, initials, syllables strings.Builder
	for _, r := range normalizedText(title, false) {
		if sound := pinyin[r]; sound != "" {
			full.WriteString(sound)
			initials.WriteByte(sound[0])
			syllables.WriteByte(' ')
			syllables.WriteString(sound)
			syllables.WriteByte(' ')
		} else {
			full.WriteRune(r)
			initials.WriteRune(r)
			syllables.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(full.String()), ""), strings.Join(strings.Fields(initials.String()), ""),
		strings.Join(strings.Fields(syllables.String()), " ")
}

func indexGrams(words []string) []string {
	var grams []string
	for _, word := range words {
		runes := []rune(word)
		for i := 0; i+1 < len(runes); i++ {
			grams = append(grams, "g"+string(runes[i:i+2]))
		}
	}
	slices.Sort(grams)
	return slices.Compact(grams)
}

func itemIndex(item MediaItem) (full, initials, normalized, grams string) {
	full, initials = item.PinyinFull, item.PinyinInitials
	for _, title := range []string{item.Title, item.OriginalTitle, item.Creator} {
		converted, short, syllables := titlePinyin(title)
		if converted != "" {
			full += " " + converted + " " + syllables
			initials += " " + short
		}
	}
	text := searchableItemText(item)
	words := strings.Fields(normalizedText(text, false) + " " + full + " " + initials)
	return strings.TrimSpace(full), strings.TrimSpace(initials), normalizedText(text, true),
		strings.Join(indexGrams(words), " ")
}

func searchableItemText(item MediaItem) string {
	parts := []string{item.Title, item.OriginalTitle, item.Creator, item.Platform}
	for _, id := range slices.Sorted(maps.Values(decodeExternalIDs(item.ExternalIDsJSON))) {
		parts = append(parts, id)
	}
	return strings.Join(parts, " ")
}

func (d *DB) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	runes := []rune(query)
	query = string(runes[:min(len(runes), 256)])
	query = norm.NFKC.String(query)
	var episodeFilter string
	var episodeArgs []any
	if parts := searchSeasonEpisode.FindStringSubmatch(query); parts != nil {
		season, _ := strconv.Atoi(parts[1])
		number, _ := strconv.Atoi(parts[2])
		query = searchSeasonEpisode.ReplaceAllString(query, " ")
		episodeFilter = " JOIN episodes e ON e.series_id=i.id AND e.season_num=? AND e.episode_num=? "
		episodeArgs = []any{season, number}
	}
	var words, filters []string
	for _, word := range strings.Fields(normalizedText(query, true)) {
		if searchYear.MatchString(word) {
			filters = append(filters, "{year title original_title normalized}:"+word)
		} else {
			words = append(words, word)
		}
	}
	search := func(match string, n int) ([]SearchResult, error) {
		itemColumns := "i." + strings.Join(items.columns, ",i.")
		columns := itemColumns
		if episodeFilter != "" {
			columns += ",e." + strings.Join(episodes.columns, ",e.")
		}
		args := append([]any(nil), episodeArgs...)
		stmt := "SELECT " + columns + " FROM media_items i " + episodeFilter
		if match != "" {
			stmt = "SELECT " + columns + " FROM media_fts JOIN media_items i ON i.rowid=media_fts.rowid " +
				episodeFilter + " WHERE media_fts MATCH ? ORDER BY bm25(media_fts,0,10,7,3,3,1,1,9,0.1),i.id"
			args = append(args, match)
		} else {
			stmt += " ORDER BY i.sort_title,i.id"
		}
		rows, err := d.db.Query(ctx, stmt+" LIMIT ?", append(args, n)...)
		if err != nil {
			return nil, err
		}
		results := make([]SearchResult, 0, len(rows.Values))
		for _, row := range rows.Values {
			result := SearchResult{Item: items.decode(row)}
			if episodeFilter != "" {
				episode := episodes.decode(row[len(items.columns):])
				result.Episode = &episode
			}
			results = append(results, result)
		}
		return results, nil
	}
	if len(words)+len(filters) == 0 && episodeFilter == "" {
		return nil, nil
	}
	var terms []string
	for _, word := range words {
		terms = append(terms, fmt.Sprintf("{title original_title pinyin_full pinyin_initials file_stem normalized}:\"%s\"*", word))
	}
	exact, err := search(strings.Join(append(terms, filters...), " AND "), limit)
	if err != nil || len(exact) > 0 || len(words) == 0 {
		return exact, err
	}
	// Retrieve a bounded FTS shortlist before checking for single-edit typos.
	grams := indexGrams(words)
	if len(grams) == 0 {
		return exact, nil
	}
	terms = append([]string{"grams:(" + strings.Join(grams, " OR ") + ")"}, filters...)
	candidates, err := search(strings.Join(terms, " AND "), 120)
	if err != nil {
		return nil, err
	}
	for _, candidate := range candidates {
		full, initials, _, _ := itemIndex(candidate.Item)
		indexed := strings.Fields(normalizedText(searchableItemText(candidate.Item), false) + " " + full + " " + initials)
		if allWordsMatch(words, indexed) {
			exact = append(exact, candidate)
			if len(exact) == limit {
				break
			}
		}
	}
	return exact, nil
}

func allWordsMatch(query, indexed []string) bool {
	for _, word := range query {
		if !slices.ContainsFunc(indexed, func(other string) bool {
			return strings.HasPrefix(other, word) || oneEdit(word, other)
		}) {
			return false
		}
	}
	return true
}

func oneEdit(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) < 3 || len(x)-len(y) > 1 || len(y)-len(x) > 1 {
		return false
	}
	if len(x) > len(y) {
		x, y = y, x
	}
	for i, r := range x {
		if r == y[i] {
			continue
		}
		if len(x) != len(y) {
			return string(x[i:]) == string(y[i+1:])
		}
		return string(x[i+1:]) == string(y[i+1:]) ||
			i+1 < len(x) && x[i+1] == y[i] && r == y[i+1] && string(x[i+2:]) == string(y[i+2:])
	}
	return true
}
