package model

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// WorkIdentity compares works, never files or playable paths. A first-season
// listing can be the entry point to a complete series. Higher seasons and
// language editions remain separate even if the provider repeats a series ID.
type WorkIdentity struct {
	// Only the local work store can assign this ID. Never read it from a provider.
	WorkID                     string
	Kind, Title, OriginalTitle string
	Year                       int
	ExternalIDs                map[string]string
	Edition, Season            string
}

func NormalizeWorkTitle(title string) string {
	// Fast path for pure ASCII strings: avoids NFKC pass and intermediate slice
	// allocations from strings.Fields/strings.Join.
	ascii := true
	for i := 0; i < len(title); i++ {
		if title[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return normalizeASCIIWorkTitle(title)
	}
	return strings.ToLower(strings.Join(strings.Fields(norm.NFKC.String(title)), " "))
}

func normalizeASCIIWorkTitle(s string) string {
	// Quick check if already normalized (single spaces, no leading/trailing space, lowercase).
	n := len(s)
	if n == 0 {
		return ""
	}
	clean := true
	prevSpace := true
	for i := 0; i < n; i++ {
		c := s[i]
		isSpace := c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
		if isSpace {
			if c != ' ' || prevSpace || i == n-1 {
				clean = false
				break
			}
			prevSpace = true
		} else {
			if c >= 'A' && c <= 'Z' {
				clean = false
				break
			}
			prevSpace = false
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(n)
	inSpace := true
	for i := 0; i < n; i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			if !inSpace && b.Len() > 0 {
				inSpace = true
			}
			continue
		}
		if inSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		inSpace = false
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

var canonicalWorkIDs = [...]string{"tmdb", "imdb", "douban", "tvdb", "bangumi"}

func CanonicalWorkID(key string) bool { return slices.Contains(canonicalWorkIDs[:], key) }

var workEditionSuffix = regexp.MustCompile(`(?:\s*\(\s*|\s+|^)(中配|国配|国语版?|普通话版?|日配|日语版?|粤语版?|粤配|台配|英语版?|英配)\s*\)?$`)
var joinedWorkEditionSuffix = regexp.MustCompile(`(中配|国配|国语版|普通话版|日配|日语版|粤语版|粤配|台配|英语版|英配)$`)
var workSeasonSuffix = regexp.MustCompile(`(?:\s*第\s*([0-9零〇一二两兩三四五六七八九十百千]{1,8})\s*季|[ .:_-]+(?:season|series|s)\s*([0-9]{1,4}))$`)

// mayHaveEditionSuffix cheaply rejects titles that cannot match
// workEditionSuffix or joinedWorkEditionSuffix (all keywords end in 配/语/版/话).
func mayHaveEditionSuffix(s string) bool {
	end := len(s)
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	if end > 0 && s[end-1] == ')' {
		end--
		for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
			end--
		}
	}
	if end < 3 || s[end-1] < 0x80 {
		return false
	}
	tail := s[end-3 : end]
	return tail == "配" || tail == "语" || tail == "版" || tail == "话"
}

// mayHaveSeasonSuffix cheaply rejects titles that cannot match workSeasonSuffix
// (which always ends in an ASCII digit or the rune '季').
func mayHaveSeasonSuffix(s string) bool {
	n := len(s)
	if n == 0 {
		return false
	}
	last := s[n-1]
	if last >= '0' && last <= '9' {
		return true
	}
	return n >= 3 && s[n-3:] == "季"
}

func splitEdition(title string) (string, string) {
	if !mayHaveEditionSuffix(title) {
		return title, ""
	}
	m := workEditionSuffix.FindStringSubmatchIndex(title)
	if m == nil {
		m = joinedWorkEditionSuffix.FindStringSubmatchIndex(title)
	}
	if m == nil || m[0] == 0 {
		return title, ""
	}
	edition := title[m[2]:m[3]]
	switch edition {
	case "中配", "国配", "国语", "国语版", "普通话", "普通话版":
		edition = "mandarin"
	case "日配", "日语", "日语版":
		edition = "japanese"
	case "粤语", "粤语版", "粤配":
		edition = "cantonese"
	case "英语", "英语版", "英配":
		edition = "english"
	}
	return title[:m[0]], edition
}

func splitSeason(title string) (string, string) {
	if !mayHaveSeasonSuffix(title) {
		return title, ""
	}
	m := workSeasonSuffix.FindStringSubmatchIndex(title)
	if m == nil || m[0] == 0 {
		return title, ""
	}
	// The Chinese and Latin forms capture the season in different groups.
	start, end := m[2], m[3]
	if start < 0 {
		start, end = m[4], m[5]
	}
	number := strings.TrimLeft(title[start:end], "0")
	if number == "1" || number == "一" {
		number = ""
	} else if number == "" {
		number = "0"
	}
	return title[:m[0]], number
}

func workTitleParts(kind, raw string) (title, edition, season string) {
	if raw == "" {
		return "", "", ""
	}
	title, edition = splitEdition(NormalizeWorkTitle(raw))
	if kind == "series" {
		title, season = splitSeason(title)
		if edition == "" {
			title, edition = splitEdition(title)
		}
	}
	return title, edition, season
}

func NewWorkIdentity(kind, title, original string, year int, ids map[string]string) WorkIdentity {
	w := WorkIdentity{Kind: kind, Year: year}
	w.Title, w.Edition, w.Season = workTitleParts(kind, title)
	alias, edition, season := workTitleParts(kind, original)
	// A localized display title can omit a season or language suffix
	// carried by the original title.
	if w.Edition == "" {
		w.Edition = edition
	}
	if w.Season == "" {
		w.Season = season
	}
	if (edition == "" || edition == w.Edition) && (season == "" || season == w.Season) {
		w.OriginalTitle = alias
	}
	if len(ids) != 0 {
		w.ExternalIDs = make(map[string]string, len(ids))
		for key, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				w.ExternalIDs[strings.ToLower(strings.TrimSpace(key))] = id
			}
		}
	}
	return w
}

// Compatible checks whether a trusted persisted alias can still refer to
// this work. It does not establish a match between unrelated entries.
func (a WorkIdentity) Compatible(b WorkIdentity) bool {
	compatible, _ := a.compatibility(b)
	return compatible
}

func (a WorkIdentity) compatibility(b WorkIdentity) (compatible, sharedID bool) {
	if a.Kind != b.Kind || a.Kind != "movie" && a.Kind != "series" || a.Edition != b.Edition || a.Season != b.Season {
		return false, false
	}
	for key, id := range a.ExternalIDs {
		if other := b.ExternalIDs[key]; other != "" {
			if id != other {
				return false, false
			}
			sharedID = sharedID || CanonicalWorkID(key)
		}
	}
	return sharedID || a.Year <= 0 || b.Year <= 0 || a.Year == b.Year, sharedID
}

// Match accepts a trusted shared ID or a same-year name. A conflicting ID
// takes precedence over either form of evidence.
func (a WorkIdentity) Match(b WorkIdentity) (matched, sharedID bool) {
	compatible, sharedID := a.compatibility(b)
	if a.WorkID != "" && b.WorkID != "" {
		same := compatible && a.WorkID == b.WorkID
		return same, same
	}
	if !compatible || sharedID {
		return compatible, sharedID
	}
	return a.Year > 0 && a.Year == b.Year &&
		(a.Title != "" && (a.Title == b.Title || a.Title == b.OriginalTitle) ||
			a.OriginalTitle != "" && (a.OriginalTitle == b.Title || a.OriginalTitle == b.OriginalTitle)), false
}

// WorkKey narrows a lookup. Always call Match before combining candidates,
// since one matching key cannot rule out conflicting IDs from other providers.
type WorkKey struct {
	kind, edition, season, field, value string
	year                                int
}

func (k WorkKey) IsExternalID() bool { return k.field != "" }

// Keys yields the strongest evidence first, then title and original title.
func (w WorkIdentity) Keys(yield func(WorkKey) bool) {
	if w.Kind != "movie" && w.Kind != "series" {
		return
	}
	if w.WorkID != "" && !yield(WorkKey{w.Kind, w.Edition, w.Season, "work", w.WorkID, 0}) {
		return
	}
	for _, field := range canonicalWorkIDs {
		if value := w.ExternalIDs[field]; value != "" && !yield(WorkKey{w.Kind, w.Edition, w.Season, field, value, 0}) {
			return
		}
	}
	if w.Year <= 0 {
		return
	}
	if w.Title != "" && !yield(WorkKey{w.Kind, w.Edition, w.Season, "", w.Title, w.Year}) {
		return
	}
	if w.OriginalTitle != "" && w.OriginalTitle != w.Title {
		yield(WorkKey{w.Kind, w.Edition, w.Season, "", w.OriginalTitle, w.Year})
	}
}
