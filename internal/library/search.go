package library

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func normalizedText(value string, splitHan bool) string {
	if !isASCII(value) {
		value = norm.NFKD.String(value)
	}
	var b strings.Builder
	b.Grow(len(value))
	space := false
	for _, r := range value {
		han := false
		if r < utf8.RuneSelf {
			switch {
			case r >= 'A' && r <= 'Z':
				r += 'a' - 'A'
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			default:
				space = true
				continue
			}
		} else {
			r = unicode.ToLower(r)
			if unicode.IsMark(r) {
				continue
			}
			if simplified, ok := traditional[r]; ok {
				r = simplified
			}
			han = splitHan && unicode.Is(unicode.Han, r)
			if !han && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
				space = true
				continue
			}
		}
		if (space || han) && b.Len() != 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		space = han
	}
	return b.String()
}

func titlePinyin(title string) (string, string, string) {
	text := normalizedText(title, false)
	if isASCII(text) {
		joined := strings.ReplaceAll(text, " ", "")
		return joined, joined, text
	}
	var full, initials, syllables strings.Builder
	full.Grow(len(text))
	initials.Grow(len(text))
	syllables.Grow(len(text) * 2)
	space := false
	for _, r := range text {
		if r == ' ' {
			space = true
			continue
		}
		sound := pinyin[r]
		if (space || sound != "") && syllables.Len() > 0 {
			syllables.WriteByte(' ')
		}
		if sound != "" {
			full.WriteString(sound)
			initials.WriteByte(sound[0])
			syllables.WriteString(sound)
		} else {
			full.WriteRune(r)
			initials.WriteRune(r)
			syllables.WriteRune(r)
		}
		space = sound != ""
	}
	return full.String(), initials.String(), syllables.String()
}

func indexGrams(words []string) []string {
	var count, size int
	for _, word := range words {
		if n := utf8.RuneCountInString(word); n > 1 {
			count += n - 1
			size += 2*len(word) + n - 3
		}
	}
	if count == 0 {
		return nil
	}
	// Each bigram is an immutable substring of a single backing buffer.
	grams := make([]string, 0, count)
	var buf strings.Builder
	buf.Grow(size)
	for _, word := range words {
		var prev rune
		for i, r := range word {
			if i > 0 {
				start := buf.Len()
				buf.WriteByte('g')
				buf.WriteRune(prev)
				buf.WriteRune(r)
				grams = append(grams, buf.String()[start:])
			}
			prev = r
		}
	}
	slices.Sort(grams)
	return slices.Compact(grams)
}

func containsHan(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf && unicode.Is(unicode.Han, r) }) >= 0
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
	normalized = normalizedText(text, false)
	words := strings.Fields(normalized + " " + full + " " + initials)
	if containsHan(normalized) {
		normalized = normalizedText(text, true)
	}
	return strings.TrimSpace(full), strings.TrimSpace(initials), normalized,
		strings.Join(indexGrams(words), " ")
}

func searchableItemText(item MediaItem) string {
	parts := []string{item.Title, item.OriginalTitle, item.Creator, item.Platform}
	if item.ExternalIDsJSON == "" || item.ExternalIDsJSON == "{}" {
		return strings.Join(parts, " ")
	}
	for _, id := range slices.Sorted(maps.Values(decodeExternalIDs(item.ExternalIDsJSON))) {
		parts = append(parts, id)
	}
	return strings.Join(parts, " ")
}

const (
	searchFrom        = " FROM media_fts JOIN media_items i ON i.rowid=media_fts.rowid "
	searchEpisodeJoin = " JOIN episodes e ON e.series_id=i.id AND e.season_num=? AND e.episode_num=? "
	searchRank        = " WHERE media_fts MATCH ? ORDER BY bm25(media_fts,0,10,7,3,3,1,1,9,0.1),i.id LIMIT ?"
)

var (
	searchItemColumns    = "i." + strings.Join(items.columns, ",i.")
	searchEpisodeColumns = searchItemColumns + ",e." + strings.Join(episodes.columns, ",e.")
	searchItemsSQL       = "SELECT " + searchItemColumns + searchFrom + searchRank
	searchEpisodesSQL    = "SELECT " + searchEpisodeColumns + searchFrom + searchEpisodeJoin + searchRank
	searchEpisodeOnlySQL = "SELECT " + searchEpisodeColumns + " FROM media_items i " + searchEpisodeJoin + " ORDER BY i.sort_title,i.id LIMIT ?"
)

func (d *DB) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	if isASCII(query) {
		query = query[:min(len(query), 256)]
	} else {
		runes := []rune(query)
		query = norm.NFKC.String(string(runes[:min(len(runes), 256)]))
	}
	var episodeArgs []any
	if parts := searchSeasonEpisode.FindStringSubmatch(query); parts != nil {
		season, _ := strconv.Atoi(parts[1])
		number, _ := strconv.Atoi(parts[2])
		query = searchSeasonEpisode.ReplaceAllString(query, " ")
		episodeArgs = []any{season, number}
	}
	var words, filters []string
	for word := range strings.FieldsSeq(normalizedText(query, true)) {
		if searchYear.MatchString(word) {
			filters = append(filters, "{year title original_title normalized}:"+word)
		} else {
			words = append(words, word)
		}
	}
	if len(words)+len(filters) == 0 && len(episodeArgs) == 0 {
		return nil, nil
	}
	search := func(match string, typo bool) ([]SearchResult, error) {
		stmt := searchItemsSQL
		args := episodeArgs
		if match == "" {
			stmt = searchEpisodeOnlySQL
		} else {
			if len(episodeArgs) != 0 {
				stmt = searchEpisodesSQL
			}
			args = append(args, match)
		}
		n := limit
		if typo {
			n = 120
		}
		rows, err := d.db.Query(ctx, stmt, append(args, n)...)
		if err != nil {
			return nil, err
		}
		results := make([]SearchResult, 0, min(limit, len(rows.Values)))
		for _, row := range rows.Values {
			result := SearchResult{Item: items.decode(row)}
			if typo {
				// These are normalized, derived_pinyin and derived_initials
				// from the items projection. Only Han needs its original
				// word boundaries restored for the single-edit comparison.
				text := readText(row[16])
				if containsHan(text) {
					text = normalizedText(searchableItemText(result.Item), false)
				}
				indexed := strings.Fields(text + " " + readText(row[18]) + " " + readText(row[19]))
				if !allWordsMatch(words, indexed) {
					continue
				}
			}
			if len(episodeArgs) != 0 {
				episode := episodes.decode(row[len(items.columns):])
				result.Episode = &episode
			}
			results = append(results, result)
			if len(results) == limit {
				break
			}
		}
		return results, nil
	}
	terms := make([]string, 0, len(words)+len(filters))
	for _, word := range words {
		terms = append(terms, "{title original_title pinyin_full pinyin_initials file_stem normalized}:\""+word+"\"*")
	}
	exact, err := search(strings.Join(append(terms, filters...), " AND "), false)
	if err != nil || len(exact) > 0 || len(words) == 0 {
		return exact, err
	}
	// Retrieve a bounded FTS shortlist before checking for single-edit typos.
	grams := indexGrams(words)
	if len(grams) == 0 {
		return exact, nil
	}
	terms = append([]string{"grams:(" + strings.Join(grams, " OR ") + ")"}, filters...)
	return search(strings.Join(terms, " AND "), true)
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
			return slices.Equal(x[i:], y[i+1:])
		}
		return slices.Equal(x[i+1:], y[i+1:]) ||
			i+1 < len(x) && x[i+1] == y[i] && r == y[i+1] && slices.Equal(x[i+2:], y[i+2:])
	}
	return true
}
