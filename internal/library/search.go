package library

import (
	"cmp"
	"context"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/sqlite"
	"golang.org/x/text/unicode/norm"
)

type SearchResult struct {
	Item    MediaItem
	Episode *Episode
}

var searchSeasonEpisode = regexp.MustCompile(`(?i)\bs(\d{1,3})[ ._-]*e(\d{1,4})\b`)

func isSearchYear(word string) bool {
	if len(word) != 4 {
		return false
	}
	c0, c1, c2, c3 := word[0], word[1], word[2], word[3]
	if c2 < '0' || c2 > '9' || c3 < '0' || c3 > '9' {
		return false
	}
	return (c0 == '1' && (c1 == '8' || c1 == '9')) || (c0 == '2' && (c1 == '0' || c1 == '1'))
}

func mayHaveSeasonEpisode(s string) bool {
	for i := 0; i+3 < len(s); i++ {
		if (s[i] == 's' || s[i] == 'S') && s[i+1] >= '0' && s[i+1] <= '9' {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func normalizedText(value string, splitHan bool) string {
	if isASCII(value) {
		var b strings.Builder
		b.Grow(len(value))
		space := false
		for i := 0; i < len(value); i++ {
			c := value[i]
			switch {
			case c >= 'A' && c <= 'Z':
				c += 'a' - 'A'
			case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			default:
				space = true
				continue
			}
			if space && b.Len() != 0 {
				b.WriteByte(' ')
			}
			b.WriteByte(c)
			space = false
		}
		return b.String()
	}
	value = norm.NFKD.String(value)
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
	if title == "" {
		return "", "", ""
	}
	text := normalizedText(title, false)
	if text == "" {
		return "", "", ""
	}
	if isASCII(text) {
		if strings.IndexByte(text, ' ') < 0 {
			return text, text, text
		}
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
	if isASCII(s) {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf && unicode.Is(unicode.Han, r) }) >= 0
}

func itemIndex(item MediaItem) (full, initials, normalized, grams string) {
	// Fast path for the common case: ASCII movie/video with only Title populated.
	if item.OriginalTitle == "" && item.Creator == "" && item.Platform == "" &&
		item.PinyinFull == "" && item.PinyinInitials == "" &&
		(item.ExternalIDsJSON == "" || item.ExternalIDsJSON == "{}") &&
		isASCII(item.Title) {
		normalized = normalizedText(item.Title, false)
		if normalized == "" {
			return "", "", "", ""
		}
		joined := normalized
		if strings.IndexByte(normalized, ' ') >= 0 {
			joined = strings.ReplaceAll(normalized, " ", "")
			full = joined + " " + normalized
		} else {
			full = joined + " " + joined
		}
		initials = joined
		var words [16]string
		w := words[:0]
		for f := range strings.FieldsSeq(normalized) {
			w = append(w, f)
		}
		if joined != normalized {
			w = append(w, joined)
		}
		return full, initials, normalized, strings.Join(indexGrams(w), " ")
	}

	full, initials = item.PinyinFull, item.PinyinInitials
	for _, title := range [3]string{item.Title, item.OriginalTitle, item.Creator} {
		if title == "" {
			continue
		}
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
	if item.OriginalTitle == "" && item.Creator == "" && item.Platform == "" &&
		(item.ExternalIDsJSON == "" || item.ExternalIDsJSON == "{}") {
		return item.Title
	}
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
	searchSubquery    = " FROM (SELECT rowid, bm25(media_fts,0,10,7,3,3,1,1,9,0.1) AS r, item_id FROM media_fts WHERE media_fts MATCH ? ORDER BY r, item_id LIMIT ?) m JOIN media_items i ON i.rowid=m.rowid ORDER BY m.r, i.id"
	maxMemSearchItems = 50000
)

var (
	searchItemColumns     = "i." + strings.Join(items.selectCols, ",i.")
	searchTypoItemCols    = searchItemColumns + ",i.normalized,i.derived_pinyin,i.derived_initials"
	searchEpisodeColumns  = searchItemColumns + ",e." + strings.Join(episodes.selectCols, ",e.")
	searchTypoEpisodeCols = searchTypoItemCols + ",e." + strings.Join(episodes.selectCols, ",e.")
	searchItemsSQL        = "SELECT " + searchItemColumns + searchSubquery
	searchTypoItemsSQL    = "SELECT " + searchTypoItemCols + searchSubquery
	searchEpisodesSQL     = "SELECT " + searchEpisodeColumns + searchFrom + searchEpisodeJoin + searchRank
	searchTypoEpisodesSQL = "SELECT " + searchTypoEpisodeCols + searchFrom + searchEpisodeJoin + searchRank
	searchEpisodeOnlySQL  = "SELECT " + searchEpisodeColumns + " FROM media_items i " + searchEpisodeJoin + " ORDER BY i.sort_title,i.id LIMIT ?"
	memSearchItemsSQL     = "SELECT " + strings.Join(items.selectCols, ",") + ",normalized,derived_pinyin,derived_initials FROM media_items ORDER BY id"
)

type searchPosting struct {
	docID  uint32
	exactW float32 // >0 when token appears in exact searchable columns
	yearW  float32 // >0 when token appears in {year, title, original_title, normalized}
	tf     float32 // total token frequency across indexed columns
}

type searchEpEntry struct {
	docID   uint32
	episode Episode
}

type memSearchIndex struct {
	version      [2]int64
	items        []MediaItem
	sortRank     []uint32
	docNorm      []float32 // k1 * (1 - b + b * dl / avgdl)
	tokens       []string
	postings     [][]searchPosting
	idfs         []float32
	episodesBySE map[uint64][]searchEpEntry
	gramPostings map[uint64][]uint32
	typoWords    [][]string

	prefixMu    sync.RWMutex
	prefixCache map[string]termMatcher
}

func forEachFTSToken(s string, fn func(tok string)) {
	if s == "" {
		return
	}
	if isASCII(s) {
		var buf [64]byte
		start := -1
		needLower := false
		for i := 0; i <= len(s); i++ {
			var c byte
			isAlnum := false
			if i < len(s) {
				c = s[i]
				if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
					isAlnum = true
				} else if c >= 'A' && c <= 'Z' {
					isAlnum = true
					needLower = true
				}
			}
			if isAlnum {
				if start < 0 {
					start = i
				}
			} else if start >= 0 {
				tok := s[start:i]
				if needLower {
					if len(tok) <= len(buf) {
						for j := 0; j < len(tok); j++ {
							ch := tok[j]
							if ch >= 'A' && ch <= 'Z' {
								ch += 'a' - 'A'
							}
							buf[j] = ch
						}
						fn(string(buf[:len(tok)]))
					} else {
						fn(strings.ToLower(tok))
					}
					needLower = false
				} else {
					fn(tok)
				}
				start = -1
			}
		}
		return
	}
	normed := norm.NFKD.String(s)
	var b strings.Builder
	for _, r := range normed {
		if r < utf8.RuneSelf {
			switch {
			case r >= 'A' && r <= 'Z':
				b.WriteByte(byte(r + ('a' - 'A')))
				continue
			case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
				b.WriteByte(byte(r))
				continue
			}
		} else {
			if unicode.IsMark(r) {
				continue
			}
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				b.WriteRune(unicode.ToLower(r))
				continue
			}
		}
		if b.Len() > 0 {
			fn(b.String())
			b.Reset()
		}
	}
	if b.Len() > 0 {
		fn(b.String())
	}
}

func (d *DB) getSearchIndex(ctx context.Context) (*memSearchIndex, bool, error) {
	version, err := d.SnapshotVersion(ctx)
	if err != nil {
		return nil, false, err
	}
	d.searchMu.RLock()
	cached := d.searchIdx
	d.searchMu.RUnlock()
	if cached != nil && cached.version == version {
		return cached, true, nil
	}
	idx, ok, err := d.buildSearchIndex(ctx, version)
	if err != nil || !ok {
		return nil, false, err
	}
	d.searchMu.Lock()
	d.searchIdx = idx
	d.searchMu.Unlock()
	return idx, true, nil
}

func (d *DB) buildSearchIndex(ctx context.Context, version [2]int64) (*memSearchIndex, bool, error) {
	var itemRows, stemRows, epRows sqlite.Rows
	tooLarge := false
	err := d.reader().TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		cntRows, err := tx.Query("SELECT COUNT(*) FROM media_items")
		if err != nil {
			return err
		}
		if len(cntRows.Values) > 0 && cntRows.Values[0][0].(int64) > maxMemSearchItems {
			tooLarge = true
			return nil
		}
		if itemRows, err = tx.Query(memSearchItemsSQL); err != nil {
			return err
		}
		if stemRows, err = tx.Query("SELECT COALESCE(f.item_id, e.series_id), f.file_stem FROM media_files f LEFT JOIN episodes e ON e.id=f.episode_id WHERE f.file_stem <> ''"); err != nil {
			return err
		}
		epRows, err = tx.Query(episodes.selectSQL(""))
		return err
	})
	if err != nil || tooLarge {
		return nil, false, err
	}

	n := len(itemRows.Values)
	idx := &memSearchIndex{
		version:      version,
		items:        make([]MediaItem, n),
		sortRank:     make([]uint32, n),
		docNorm:      make([]float32, n),
		episodesBySE: make(map[uint64][]searchEpEntry),
		gramPostings: make(map[uint64][]uint32, n*4),
		typoWords:    make([][]string, n),
	}
	if n == 0 {
		return idx, true, nil
	}

	itemByID := make(map[string]uint32, n)
	normCol := len(items.selectCols)
	derivedPinyinCol := normCol + 1
	derivedInitialsCol := normCol + 2

	stemsByDoc := make([][]string, n)
	for i, row := range itemRows.Values {
		item := items.decode(row)
		idx.items[i] = item
		itemByID[item.ID] = uint32(i)
	}
	for _, row := range stemRows.Values {
		id := readText(row[0])
		if docID, ok := itemByID[id]; ok {
			stemsByDoc[docID] = append(stemsByDoc[docID], readText(row[1]))
		}
	}

	// Precompute sort_title, id ordering for episode-only searches.
	order := make([]uint32, n)
	for i := range order {
		order[i] = uint32(i)
	}
	slices.SortFunc(order, func(a, b uint32) int {
		if c := cmp.Compare(idx.items[a].SortTitle, idx.items[b].SortTitle); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	for rank, docID := range order {
		idx.sortRank[docID] = uint32(rank)
	}

	for _, row := range epRows.Values {
		ep := episodes.decode(row)
		if docID, ok := itemByID[ep.SeriesID]; ok {
			key := (uint64(uint32(ep.SeasonNum)) << 32) | uint64(uint32(ep.EpisodeNum))
			idx.episodesBySE[key] = append(idx.episodesBySE[key], searchEpEntry{docID: docID, episode: ep})
		}
	}
	for key, list := range idx.episodesBySE {
		slices.SortFunc(list, func(a, b searchEpEntry) int {
			if c := cmp.Compare(a.docID, b.docID); c != 0 {
				return c
			}
			return cmp.Compare(a.episode.ID, b.episode.ID)
		})
		idx.episodesBySE[key] = list
	}

	type docAcc struct {
		exactW float32
		yearW  float32
		tf     float32
	}
	tokenMap := make(map[string][]searchPosting, n*2)
	docLengths := make([]float32, n)
	var totalDocLen float64
	docTokens := make(map[string]docAcc, 32)
	docGrams := make(map[uint64]struct{}, 32)
	var allTypoWords []string
	var yearBuf [12]byte

	addField := func(s string, weight float32, exactCol, yearCol bool, dl *float32) {
		forEachFTSToken(s, func(tok string) {
			*dl++
			acc := docTokens[tok]
			if exactCol {
				acc.exactW += weight
			}
			if yearCol {
				acc.yearW += weight
			}
			acc.tf++
			docTokens[tok] = acc
		})
	}

	for i, row := range itemRows.Values {
		docID := uint32(i)
		item := &idx.items[i]
		normStr := readText(row[normCol])
		pinyinStr := readText(row[derivedPinyinCol])
		initialsStr := readText(row[derivedInitialsCol])

		clear(docTokens)
		var dl float32
		addField(item.Title, 10, true, true, &dl)
		addField(item.OriginalTitle, 7, true, true, &dl)
		addField(pinyinStr, 3, true, false, &dl)
		addField(initialsStr, 3, true, false, &dl)
		if item.Year >= 1800 && item.Year <= 2199 {
			addField(string(strconv.AppendInt(yearBuf[:0], int64(item.Year), 10)), 1, false, true, &dl)
		}
		for _, stem := range stemsByDoc[i] {
			addField(stem, 1, true, false, &dl)
		}
		addField(normStr, 9, true, true, &dl)

		docLengths[i] = dl
		totalDocLen += float64(dl)
		for tok, acc := range docTokens {
			tokenMap[tok] = append(tokenMap[tok], searchPosting{
				docID:  docID,
				exactW: acc.exactW,
				yearW:  acc.yearW,
				tf:     acc.tf,
			})
		}

		// Build typo words & bigram postings (matching SQLite typo check).
		typoNorm := normStr
		if containsHan(typoNorm) {
			typoNorm = normalizedText(searchableItemText(*item), false)
		}
		wordStart := len(allTypoWords)
		clear(docGrams)
		for _, field := range [3]string{typoNorm, pinyinStr, initialsStr} {
			for w := range strings.FieldsSeq(field) {
				allTypoWords = append(allTypoWords, w)
				var prev rune
				for pos, r := range w {
					if pos > 0 {
						g := (uint64(uint32(prev)) << 32) | uint64(uint32(r))
						if _, seen := docGrams[g]; !seen {
							docGrams[g] = struct{}{}
							idx.gramPostings[g] = append(idx.gramPostings[g], docID)
						}
					}
					prev = r
				}
			}
		}
		idx.typoWords[i] = allTypoWords[wordStart:len(allTypoWords):len(allTypoWords)]
	}

	const (
		k1 = 1.2
		b  = 0.75
	)
	avgdl := totalDocLen / float64(n)
	if avgdl <= 0 {
		avgdl = 1
	}
	for i, dl := range docLengths {
		idx.docNorm[i] = float32(k1 * (1 - b + b*float64(dl)/avgdl))
	}

	idx.tokens = make([]string, 0, len(tokenMap))
	for tok := range tokenMap {
		idx.tokens = append(idx.tokens, tok)
	}
	slices.Sort(idx.tokens)
	idx.postings = make([][]searchPosting, len(idx.tokens))
	idx.idfs = make([]float32, len(idx.tokens))
	nf := float64(n)
	for i, tok := range idx.tokens {
		pl := tokenMap[tok]
		idx.postings[i] = pl
		df := float64(len(pl))
		idx.idfs[i] = float32(math.Log((nf-df+0.5)/(df+0.5) + 1))
	}

	return idx, true, nil
}

type scoredDoc struct {
	docID uint32
	score float32
	ep    *Episode
}

func (idx *memSearchIndex) search(words, years []string, hasEpisode bool, season, episode, limit int) []SearchResult {
	var epList []searchEpEntry
	if hasEpisode {
		key := (uint64(uint32(season)) << 32) | uint64(uint32(episode))
		epList = idx.episodesBySE[key]
		if len(epList) == 0 {
			return nil
		}
		if len(words) == 0 && len(years) == 0 {
			ordered := make([]searchEpEntry, len(epList))
			copy(ordered, epList)
			slices.SortFunc(ordered, func(a, b searchEpEntry) int {
				return cmp.Compare(idx.sortRank[a.docID], idx.sortRank[b.docID])
			})
			if len(ordered) > limit {
				ordered = ordered[:limit]
			}
			out := make([]SearchResult, len(ordered))
			for i := range ordered {
				ep := ordered[i].episode
				out[i] = SearchResult{Item: idx.items[ordered[i].docID], Episode: &ep}
			}
			return out
		}
	}

	if res := idx.searchExact(words, years, epList, hasEpisode, limit); len(res) > 0 || len(words) == 0 {
		return res
	}
	return idx.searchTypo(words, years, epList, hasEpisode, limit)
}

type termMatcher struct {
	lo, hi   int
	isYear   bool
	estCount int
	merged   []searchPosting // populated only when hi-lo > 1
	idf      float32
}

func (idx *memSearchIndex) resolveTerm(word string, isYear bool) (termMatcher, bool) {
	lo := sort.SearchStrings(idx.tokens, word)
	if isYear {
		if lo >= len(idx.tokens) || idx.tokens[lo] != word {
			return termMatcher{}, false
		}
		return termMatcher{lo: lo, hi: lo + 1, isYear: true, estCount: len(idx.postings[lo]), idf: idx.idfs[lo]}, true
	}
	hi := lo
	est := 0
	for hi < len(idx.tokens) && strings.HasPrefix(idx.tokens[hi], word) {
		est += len(idx.postings[hi])
		hi++
	}
	if hi == lo {
		return termMatcher{}, false
	}
	if hi-lo == 1 {
		return termMatcher{lo: lo, hi: hi, estCount: est, idf: idx.idfs[lo]}, true
	}
	idx.prefixMu.RLock()
	if cached, ok := idx.prefixCache[word]; ok {
		idx.prefixMu.RUnlock()
		return cached, cached.estCount > 0
	}
	idx.prefixMu.RUnlock()

	// Merge prefix-matched tokens into one posting list sorted by docID.
	byDoc := make(map[uint32]searchPosting, min(est, len(idx.items)))
	for ti := lo; ti < hi; ti++ {
		for _, p := range idx.postings[ti] {
			if p.exactW == 0 {
				continue
			}
			cur := byDoc[p.docID]
			cur.docID = p.docID
			cur.exactW += p.exactW
			cur.tf += p.tf
			byDoc[p.docID] = cur
		}
	}
	if len(byDoc) == 0 {
		return termMatcher{}, false
	}
	merged := make([]searchPosting, 0, len(byDoc))
	for _, p := range byDoc {
		merged = append(merged, p)
	}
	slices.SortFunc(merged, func(a, b searchPosting) int { return cmp.Compare(a.docID, b.docID) })
	df := float64(len(merged))
	nf := float64(len(idx.items))
	idf := float32(math.Log((nf-df+0.5)/(df+0.5) + 1))
	tm := termMatcher{lo: lo, hi: hi, estCount: len(merged), merged: merged, idf: idf}
	if hi-lo > 4 {
		idx.prefixMu.Lock()
		if idx.prefixCache == nil {
			idx.prefixCache = make(map[string]termMatcher, 16)
		}
		if len(idx.prefixCache) < 256 {
			idx.prefixCache[word] = tm
		}
		idx.prefixMu.Unlock()
	}
	return tm, true
}

func (tm *termMatcher) slice(idx *memSearchIndex) []searchPosting {
	if tm.merged != nil {
		return tm.merged
	}
	return idx.postings[tm.lo]
}

func (tm *termMatcher) lookup(idx *memSearchIndex, docID uint32) (float32, bool) {
	pl := tm.slice(idx)
	lo, hi := 0, len(pl)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if pl[mid].docID < docID {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(pl) && pl[lo].docID == docID {
		p := pl[lo]
		w := p.exactW
		if tm.isYear {
			w = p.yearW
		}
		if w > 0 {
			return tm.idf * w * 2.2 / (p.tf + idx.docNorm[docID]), true
		}
	}
	return 0, false
}

func (idx *memSearchIndex) searchExact(words, years []string, epList []searchEpEntry, hasEpisode bool, limit int) []SearchResult {
	var termBuf [8]termMatcher
	terms := termBuf[:0]
	for _, w := range words {
		tm, ok := idx.resolveTerm(w, false)
		if !ok {
			return nil
		}
		terms = append(terms, tm)
	}
	for _, y := range years {
		tm, ok := idx.resolveTerm(y, true)
		if !ok {
			return nil
		}
		terms = append(terms, tm)
	}
	if len(terms) == 0 {
		return nil
	}
	if len(terms) > 1 {
		slices.SortFunc(terms, func(a, b termMatcher) int { return cmp.Compare(a.estCount, b.estCount) })
	}

	var topBuf [16]scoredDoc
	top := topBuf[:0]
	if limit > len(topBuf) {
		top = make([]scoredDoc, 0, limit)
	}
	insertTop := func(cand scoredDoc) {
		if len(top) < limit {
			top = append(top, cand)
			// Insertion into small sorted slice (score desc, docID asc).
			i := len(top) - 1
			for i > 0 && (top[i].score > top[i-1].score || (top[i].score == top[i-1].score && top[i].docID < top[i-1].docID)) {
				top[i], top[i-1] = top[i-1], top[i]
				i--
			}
			return
		}
		last := top[limit-1]
		if cand.score < last.score || (cand.score == last.score && cand.docID >= last.docID) {
			return
		}
		i := limit - 1
		for i > 0 && (cand.score > top[i-1].score || (cand.score == top[i-1].score && cand.docID < top[i-1].docID)) {
			top[i] = top[i-1]
			i--
		}
		top[i] = cand
	}

	if hasEpisode {
		for i := range epList {
			docID := epList[i].docID
			var score float32
			matched := true
			for t := range terms {
				s, ok := terms[t].lookup(idx, docID)
				if !ok {
					matched = false
					break
				}
				score += s
			}
			if matched {
				ep := epList[i].episode
				insertTop(scoredDoc{docID: docID, score: score, ep: &ep})
			}
		}
	} else if len(terms) == 1 {
		tm := &terms[0]
		pl := tm.slice(idx)
		idf := tm.idf * 2.2
		norm := idx.docNorm
		if tm.isYear {
			for i := range pl {
				p := pl[i]
				if p.yearW == 0 {
					continue
				}
				insertTop(scoredDoc{docID: p.docID, score: idf * p.yearW / (p.tf + norm[p.docID])})
			}
		} else {
			for i := range pl {
				p := pl[i]
				if p.exactW == 0 {
					continue
				}
				insertTop(scoredDoc{docID: p.docID, score: idf * p.exactW / (p.tf + norm[p.docID])})
			}
		}
	} else if len(terms) == 2 && !terms[0].isYear && !terms[1].isYear {
		// Common 2-term fast path (e.g. "archive film"): two-pointer linear merge.
		p0, p1 := terms[0].slice(idx), terms[1].slice(idx)
		idf0, idf1 := terms[0].idf*2.2, terms[1].idf*2.2
		norm := idx.docNorm
		i, j := 0, 0
		for i < len(p0) && j < len(p1) {
			d0, d1 := p0[i].docID, p1[j].docID
			if d0 == d1 {
				a, b := p0[i], p1[j]
				if a.exactW > 0 && b.exactW > 0 {
					dn := norm[d0]
					score := idf0*a.exactW/(a.tf+dn) + idf1*b.exactW/(b.tf+dn)
					insertTop(scoredDoc{docID: d0, score: score})
				}
				i++
				j++
			} else if d0 < d1 {
				i++
			} else {
				j++
			}
		}
	} else {
		base := terms[0].slice(idx)
		baseIsYear := terms[0].isYear
		baseIDF := terms[0].idf * 2.2
		norm := idx.docNorm
		rest := terms[1:]
		for i := range base {
			p := base[i]
			w := p.exactW
			if baseIsYear {
				w = p.yearW
			}
			if w == 0 {
				continue
			}
			score := baseIDF * w / (p.tf + norm[p.docID])
			matched := true
			for t := range rest {
				s, ok := rest[t].lookup(idx, p.docID)
				if !ok {
					matched = false
					break
				}
				score += s
			}
			if matched {
				insertTop(scoredDoc{docID: p.docID, score: score})
			}
		}
	}

	if len(top) == 0 {
		return nil
	}
	out := make([]SearchResult, len(top))
	for i, hit := range top {
		out[i] = SearchResult{Item: idx.items[hit.docID], Episode: hit.ep}
	}
	return out
}

func (idx *memSearchIndex) searchTypo(words, years []string, epList []searchEpEntry, hasEpisode bool, limit int) []SearchResult {
	var yearTerms [4]termMatcher
	yts := yearTerms[:0]
	for _, y := range years {
		tm, ok := idx.resolveTerm(y, true)
		if !ok {
			return nil
		}
		yts = append(yts, tm)
	}

	var gramBuf [32]uint64
	grams := gramBuf[:0]
	for _, w := range words {
		var prev rune
		for pos, r := range w {
			if pos > 0 {
				g := (uint64(uint32(prev)) << 32) | uint64(uint32(r))
				if !slices.Contains(grams, g) {
					grams = append(grams, g)
				}
			}
			prev = r
		}
	}
	if len(grams) == 0 {
		return nil
	}

	matchesYears := func(docID uint32) bool {
		for i := range yts {
			if _, ok := yts[i].lookup(idx, docID); !ok {
				return false
			}
		}
		return true
	}

	if hasEpisode {
		out := make([]SearchResult, 0, min(limit, len(epList)))
		for i := range epList {
			docID := epList[i].docID
			if !matchesYears(docID) {
				continue
			}
			if allWordsMatch(words, idx.typoWords[docID]) {
				ep := epList[i].episode
				out = append(out, SearchResult{Item: idx.items[docID], Episode: &ep})
				if len(out) == limit {
					break
				}
			}
		}
		return out
	}

	type gramCand struct {
		docID uint32
		score float32
	}
	counts := make(map[uint32]float32, 64)
	nf := float64(len(idx.items))
	for _, g := range grams {
		pl := idx.gramPostings[g]
		if len(pl) == 0 {
			continue
		}
		idf := float32(math.Log((nf-float64(len(pl))+0.5)/(float64(len(pl))+0.5) + 1))
		for _, docID := range pl {
			counts[docID] += idf
		}
	}
	if len(counts) == 0 {
		return nil
	}
	cands := make([]gramCand, 0, len(counts))
	for docID, sc := range counts {
		if len(yts) > 0 && !matchesYears(docID) {
			continue
		}
		cands = append(cands, gramCand{docID: docID, score: sc})
	}
	slices.SortFunc(cands, func(a, b gramCand) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.docID, b.docID)
	})
	if len(cands) > 120 {
		cands = cands[:120]
	}
	out := make([]SearchResult, 0, min(limit, len(cands)))
	for _, c := range cands {
		if allWordsMatch(words, idx.typoWords[c.docID]) {
			out = append(out, SearchResult{Item: idx.items[c.docID]})
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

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
	var hasEpisode bool
	var season, number int
	if mayHaveSeasonEpisode(query) {
		if parts := searchSeasonEpisode.FindStringSubmatch(query); parts != nil {
			season, _ = strconv.Atoi(parts[1])
			number, _ = strconv.Atoi(parts[2])
			query = searchSeasonEpisode.ReplaceAllString(query, " ")
			hasEpisode = true
		}
	}
	var wordsBuf [8]string
	var yearsBuf [4]string
	words := wordsBuf[:0]
	years := yearsBuf[:0]
	for word := range strings.FieldsSeq(normalizedText(query, true)) {
		if isSearchYear(word) {
			years = append(years, word)
		} else {
			words = append(words, word)
		}
	}
	if len(words)+len(years) == 0 && !hasEpisode {
		return nil, nil
	}

	if idx, ok, err := d.getSearchIndex(ctx); err != nil {
		return nil, err
	} else if ok {
		return idx.search(words, years, hasEpisode, season, number, limit), nil
	}

	// Fallback to SQLite FTS5 for very large libraries (>50k items).
	var episodeArgs []any
	if hasEpisode {
		episodeArgs = []any{season, number}
	}
	filters := make([]string, len(years))
	for i, y := range years {
		filters[i] = "{year title original_title normalized}:" + y
	}
	search := func(match string, typo bool) ([]SearchResult, error) {
		var stmt string
		var args []any
		if match == "" {
			stmt = searchEpisodeOnlySQL
			args = append(args, episodeArgs...)
		} else if len(episodeArgs) != 0 {
			if typo {
				stmt = searchTypoEpisodesSQL
			} else {
				stmt = searchEpisodesSQL
			}
			args = append(args, episodeArgs...)
			args = append(args, match)
		} else {
			if typo {
				stmt = searchTypoItemsSQL
			} else {
				stmt = searchItemsSQL
			}
			args = append(args, match)
		}
		n := limit
		if typo {
			n = 120
		}
		rows, err := d.reader().Query(ctx, stmt, append(args, n)...)
		if err != nil {
			return nil, err
		}
		normIdx := len(items.selectCols)
		epOffset := len(items.selectCols)
		if typo {
			epOffset += 3
		}
		results := make([]SearchResult, 0, min(limit, len(rows.Values)))
		for _, row := range rows.Values {
			result := SearchResult{Item: items.decode(row)}
			if typo {
				text := readText(row[normIdx])
				if containsHan(text) {
					text = normalizedText(searchableItemText(result.Item), false)
				}
				indexed := strings.Fields(text + " " + readText(row[normIdx+1]) + " " + readText(row[normIdx+2]))
				if !allWordsMatch(words, indexed) {
					continue
				}
			}
			if len(episodeArgs) != 0 {
				episode := episodes.decode(row[epOffset:])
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
	grams := indexGrams(words)
	if len(grams) == 0 {
		return exact, nil
	}
	terms = append([]string{"grams:(" + strings.Join(grams, " OR ") + ")"}, filters...)
	return search(strings.Join(terms, " AND "), true)
}

func allWordsMatch(query, indexed []string) bool {
	for _, word := range query {
		matched := false
		for _, other := range indexed {
			if strings.HasPrefix(other, word) || oneEdit(word, other) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func oneEdit(a, b string) bool {
	if isASCII(a) && isASCII(b) {
		if len(a) < 3 || len(a)-len(b) > 1 || len(b)-len(a) > 1 {
			return false
		}
		if len(a) > len(b) {
			a, b = b, a
		}
		for i := 0; i < len(a); i++ {
			if a[i] == b[i] {
				continue
			}
			if len(a) != len(b) {
				return a[i:] == b[i+1:]
			}
			return a[i+1:] == b[i+1:] ||
				(i+1 < len(a) && a[i+1] == b[i] && a[i] == b[i+1] && a[i+2:] == b[i+2:])
		}
		return true
	}
	var xb, yb [64]rune
	x := xb[:0]
	for _, r := range a {
		x = append(x, r)
	}
	y := yb[:0]
	for _, r := range b {
		y = append(y, r)
	}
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
