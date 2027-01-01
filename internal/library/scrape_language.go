package library

import (
	"slices"
	"strings"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/model"
)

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
