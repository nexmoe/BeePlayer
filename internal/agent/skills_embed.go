package agent

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed embedded_skills
var embeddedSkills embed.FS

var videoSkills, _ = fs.Sub(embeddedSkills, "embedded_skills")

// EmbeddedSkillsFS returns the built-in skill directories at the root of the filesystem.
func EmbeddedSkillsFS() fs.FS { return videoSkills }

// DefaultSidebarSkillNames returns the pinned skills in sidebar order.
func DefaultSidebarSkillNames() []string {
	return []string{"overview", "generate-faq", "create-mindmap"}
}

// UILanguageName returns the native language name for a UI locale.
func UILanguageName(locale string) string {
	locale = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(locale)), "_", "-")
	base, _, _ := strings.Cut(locale, "-")
	if locale == "zh-tw" || locale == "zh-hant" || strings.HasPrefix(locale, "zh-hant-") {
		return "繁體中文"
	}
	switch base {
	case "es":
		return "Español"
	case "ar":
		return "العربية"
	case "id":
		return "Bahasa Indonesia"
	case "pt":
		return "Português"
	case "fr":
		return "Français"
	case "it":
		return "Italiano"
	case "zh":
		return "中文"
	case "ko":
		return "한국어"
	case "ja":
		return "日本語"
	case "ru":
		return "Русский"
	case "tr":
		return "Türkçe"
	case "de":
		return "Deutsch"
	default:
		return "English"
	}
}

// ResolvePromptUILanguage substitutes the current UI language in a skill prompt.
func ResolvePromptUILanguage(content, locale string) string {
	language := UILanguageName(locale)
	return strings.NewReplacer("{{uiLanguage}}", language, "{UI_LANGUAGE}", language).Replace(content)
}
