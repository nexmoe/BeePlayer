package agent

import (
	"context"
	"embed"
	"io/fs"
	"regexp"
	"strings"
)

//go:embed embedded_skills
var embeddedSkills embed.FS

var videoSkills, _ = fs.Sub(embeddedSkills, "embedded_skills")

const videoStorySkill = "video-story"

var (
	skillInvokeTokenRe       = regexp.MustCompile(`(?i)(?:^|\s)\$([a-z0-9][a-z0-9_-]*)`)
	transcriptMentionTokenRe = regexp.MustCompile(`(?i)(?:^|\s)@transcript(?:$|\s|[,.!?;:，。！？；：])`)
)

// EmbeddedSkillsFS returns the built-in skill directories at the root of the filesystem.
func EmbeddedSkillsFS() fs.FS { return videoSkills }

// DefaultSidebarSkillNames returns the pinned skills in sidebar order.
func DefaultSidebarSkillNames() []string {
	return []string{"overview", "generate-faq", "create-mindmap"}
}

// SkillRequiresTranscript reports whether the named skill depends on video
// subtitle/transcript text to produce meaningful results.
func SkillRequiresTranscript(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "overview",
		videoStorySkill,
		"generate-faq",
		"create-mindmap",
		"bullet-points",
		"extract-statistics",
		"improve-grammar",
		"paraphrase-content",
		"translate",
		"article-rewrite":
		return true
	default:
		return false
	}
}

// PromptRequiresTranscript reports whether a user prompt invokes a
// transcript-dependent skill ($overview, $translate, etc.) or explicitly
// references @transcript.
func PromptRequiresTranscript(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if transcriptMentionTokenRe.MatchString(text) {
		return true
	}
	for _, m := range skillInvokeTokenRe.FindAllStringSubmatch(text, -1) {
		if len(m) >= 2 && SkillRequiresTranscript(m[1]) {
			return true
		}
	}
	return false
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

// Resolve the same enabled skills as the sender, including direct IDs.
func (s *Service) PromptRequiresTranscript(text string) bool {
	if transcriptMentionTokenRe.MatchString(text) {
		return true
	}
	selected, err := s.SelectedSkills(context.Background(), text)
	if err != nil {
		return PromptRequiresTranscript(text)
	}
	for _, sk := range selected {
		if SkillRequiresTranscript(sk.Name) {
			return true
		}
	}
	return false
}
