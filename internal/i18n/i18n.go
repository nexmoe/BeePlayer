// Package i18n provides BeePlayer's internationalization catalog and locale helpers,
// built on top of MyGo's native reactive i18n system (github.com/egoist/mygo/i18n).
//
// Supported languages:
//   - en (English, source language)
//   - zh-Hans (Simplified Chinese / 简体中文)
//   - ja (Japanese / 日本語)
//   - ko (Korean / 한국어)
package i18n

import (
	"embed"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	mygoi18n "github.com/egoist/mygo/i18n"

	// Link MyGo's official built-in translations for controls, dialogs, and menus.
	// Korean ("mygo.*") overrides live directly in locales/ko.json.
	_ "github.com/egoist/mygo/locales/ja"
	_ "github.com/egoist/mygo/locales/zh-Hans"
)

const (
	// LangSystem follows the operating system's preferred languages.
	LangSystem = ""
	// LangEnglish is the source language (English).
	LangEnglish = "en"
	// LangChineseSimplified is Simplified Chinese (简体中文).
	LangChineseSimplified = "zh-Hans"
	// LangJapanese is Japanese (日本語).
	LangJapanese = "ja"
	// LangKorean is Korean (한국어).
	LangKorean = "ko"
)

// SupportedLanguages lists all languages shipped by BeePlayer, source language first.
var SupportedLanguages = []string{
	LangEnglish,
	LangChineseSimplified,
	LangJapanese,
	LangKorean,
}

//go:embed locales/*.json
var localeFiles embed.FS

// Catalog holds BeePlayer's embedded translation catalogs and is registered with
// github.com/egoist/mygo/i18n at package initialization time.
var Catalog *mygoi18n.Catalog

func init() {
	sub, err := fs.Sub(localeFiles, "locales")
	if err != nil {
		panic("i18n: open embedded locales: " + err.Error())
	}
	cat, err := mygoi18n.NewCatalog(sub, LangEnglish)
	if err != nil {
		panic("i18n: load catalog: " + err.Error())
	}
	Catalog = cat
	mygoi18n.Register(Catalog)
}

// T formats a catalog message without arguments in the app's active locale.
// When called inside a MyGo native UI view, the rendered text automatically
// updates in place whenever the application locale changes.
func T(key string) string {
	return Catalog.Say(key, nil)
}

// Tf formats an ICU MessageFormat catalog message with named arguments in the
// app's active locale and reports it to MyGo UI for live locale reactivity.
func Tf(key string, args map[string]any) string {
	return Catalog.Say(key, args)
}

// In formats a catalog message in an explicit BCP 47 locale tag (or the source
// language when locale is empty).
func In(locale, key string, args ...map[string]any) string {
	var a map[string]any
	if len(args) > 0 {
		a = args[0]
	}
	return Catalog.Format(locale, key, a)
}

// Locale returns the active BCP 47 locale tag currently shown by the app,
// falling back to LangEnglish before initialization.
func Locale() string {
	if loc := mygoi18n.Locale(); loc != "" {
		return loc
	}
	return LangEnglish
}

// Match returns the supported BeePlayer language tag that best matches preferred,
// falling back to LangEnglish when none matches.
func Match(preferred ...string) string {
	if m := mygoi18n.Match(preferred, SupportedLanguages); m != "" {
		return m
	}
	return LangEnglish
}

// NormalizeChoice canonicalizes a persisted language preference value:
// empty or "system" returns LangSystem (""); any supported language tag (such as
// "zh", "zh-CN", "zh-Hans", "ja-JP", "ko-KR", "en-US") resolves to its canonical
// SupportedLanguages tag; unrecognized tags fall back to LangSystem.
func NormalizeChoice(tag string) string {
	trimmed := strings.TrimSpace(tag)
	if trimmed == "" || strings.EqualFold(trimmed, "system") || strings.EqualFold(trimmed, "auto") {
		return LangSystem
	}
	norm := mygoi18n.Normalize(trimmed)
	if norm == "" {
		return LangSystem
	}
	if mygoi18n.IsPseudo(norm) {
		return norm
	}
	if slices.Contains(SupportedLanguages, norm) {
		return norm
	}
	if m := mygoi18n.Match([]string{norm}, SupportedLanguages); m != "" {
		return m
	}
	return LangSystem
}

// Autonym returns the native endonym of a supported language for language menus
// (e.g. "English", "简体中文", "日本語", "한국어").
func Autonym(tag string) string {
	switch NormalizeChoice(tag) {
	case LangEnglish:
		return "English"
	case LangChineseSimplified:
		return "简体中文"
	case LangJapanese:
		return "日本語"
	case LangKorean:
		return "한국어"
	default:
		if a := mygoi18n.Autonym(tag); a != "" {
			return a
		}
		return tag
	}
}

// ApplyLocale applies a language preference choice to MyGo's application locale.
// Passing "" (LangSystem) returns to following the operating system's language.
func ApplyLocale(choice string) {
	norm := NormalizeChoice(choice)
	mygo.App.SetLocale(norm)
}

// TerminalLocale selects the language requested by the shell for command-line
// messages. The CLI can use it without creating a MyGo application or window.
func TerminalLocale() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(name); value != "" {
			if value == "C" || value == "POSIX" {
				return LangEnglish
			}
			if preference := os.Getenv("LANGUAGE"); preference != "" {
				return Match(append(strings.Split(preference, ":"), value)...)
			}
			return Match(value)
		}
	}
	return Match(strings.Split(os.Getenv("LANGUAGE"), ":")...)
}
