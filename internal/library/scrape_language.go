package library

import (
	"slices"
	"strings"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// ScraperOrder is shared by the settings summary and the queue. Saved
// priorities keep their original TMDB-first semantics, including partial
// lists. An empty preference follows the language of each request.
func ScraperOrder(locale string, priority []string) []string {
	var order []string
	for _, id := range priority {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if len(order) == 0 {
			order = append(order, TMDBID)
		}
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	if len(order) == 0 {
		return localizedProviderOrder(locale)
	}
	for _, id := range localizedProviderOrder("") {
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	return order
}

// Provider rank only breaks ties in match confidence.
func localizedProviderOrder(locale string) []string {
	lang, _, _ := strings.Cut(strings.ToLower(locale), "-")
	switch lang {
	case "zh":
		return []string{DoubanID, TMDBID, BangumiID, OMDbID, TVmazeID, ITunesID}
	case "ja":
		return []string{BangumiID, TMDBID, ITunesID, TVmazeID, OMDbID, DoubanID}
	case "ko":
		return []string{TMDBID, ITunesID, TVmazeID, OMDbID, BangumiID, DoubanID}
	case "en":
		return []string{TMDBID, OMDbID, TVmazeID, ITunesID, DoubanID, BangumiID}
	default:
		return []string{TMDBID, DoubanID, OMDbID, BangumiID, TVmazeID, ITunesID}
	}
}

// Providers can ignore the requested language or return the original text
// when a translation is missing. Only break provider priority when another
// match actually supplies text in the requested script.
func localizedScript(locale, text string) bool {
	lang, _, _ := strings.Cut(strings.ToLower(locale), "-")
	switch lang {
	case "zh":
		return strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) && !strings.ContainsFunc(text, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) })
	case "ja":
		return strings.ContainsFunc(text, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana) })
	case "ko":
		return strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Hangul, r) })
	case "en":
		return !hasCJK(text) && strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Latin, r) })
	}
	return false
}

func LocalizedText(locale, current, incoming string) string {
	if current == "" {
		return incoming
	}
	if incoming != "" && current != incoming && localizedScript(locale, incoming) && !localizedScript(locale, current) {
		return incoming
	}
	return current
}

// LocalizedTitle may improve a provider's title, but must not drop a
// separately catalogued season or dubbed edition.
func LocalizedTitle(locale, kind, current, incoming string) string {
	title := LocalizedText(locale, current, incoming)
	if title == current || current == "" {
		return title
	}
	before := model.NewWorkIdentity(kind, current, "", 0, nil)
	after := model.NewWorkIdentity(kind, title, "", 0, nil)
	if before.Edition != after.Edition || before.Season != after.Season {
		return current
	}
	return title
}

func LocalizedLabels(locale string, current, incoming []string) []string {
	if len(incoming) == 0 {
		return current
	}
	matches := func(v string) bool { return localizedScript(locale, v) }
	if len(current) == 0 || !slices.ContainsFunc(current, matches) && slices.ContainsFunc(incoming, matches) {
		return slices.Clone(incoming)
	}
	return current
}

// PreferLocalizedCredits compares the language of two credit lists without
// discarding individual names that are conventionally written in a different script.
func PreferLocalizedCredits[T any](locale string, current, incoming []T, name func(T) string) bool {
	if locale == "" || len(current) == 0 || len(incoming) == 0 {
		return false
	}
	count := func(credits []T) int {
		n := 0
		for _, credit := range credits {
			if localizedScript(locale, name(credit)) {
				n++
			}
		}
		return n
	}
	next := count(incoming)
	if next == 0 {
		return false
	}
	prev := count(current)
	return prev == 0 || prev <= len(current)/2 && next > len(incoming)/2
}

func LocalizedCreditNames(locale string, current, incoming []string) []string {
	if len(current) == 0 || PreferLocalizedCredits(locale, current, incoming, func(name string) string { return name }) {
		return slices.Clone(incoming)
	}
	return current
}

// NeedsLocalizedCredits upgrades previously cached mixed-language credits once.
// A new attempt may still legitimately have only original names available.
func NeedsLocalizedCredits(language string, localized bool, directors, cast []string, members []CastMember) bool {
	if localized || (language != "en" && !strings.HasPrefix(language, "en-")) {
		return false
	}
	return slices.ContainsFunc(directors, hasCJK) || slices.ContainsFunc(cast, hasCJK) ||
		slices.ContainsFunc(members, func(c CastMember) bool { return hasCJK(c.Name) || hasCJK(c.Character) })
}

// Older work rows recorded the requested locale even when English won the
// merge. Re-evaluate those rows once, without polling an English-only source
// on every open. A user lock is checked separately by the caller.
func (m MediaMetadata) NeedsLocalization(language, overview string) bool {
	if language == "" {
		return false
	}
	if m.ScrapeLanguage != "" && m.ScrapeLanguage != language {
		return true
	}
	return !m.LocalizedMerge && strings.HasPrefix(language, "zh") && localizedScript("en", overview)
}
