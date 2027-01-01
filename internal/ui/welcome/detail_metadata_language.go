package welcome

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/series"
)

func detailSeasonHeading(title string, season *Season) string {
	name := season.DisplayTitle
	if i18n.Locale() == i18n.LangEnglish && containsCJK(name) && !isGenericSeasonDisplayLabel(name, season.Number) {
		_, number, part, explicit := series.ParseTitle(name)
		if original := season.OriginalTitle; !isGenericSeasonDisplayLabel(original, season.Number) {
			if localized := library.LocalizedText("en", name, original); localized != name {
				name = titleWithSeasonAndPart(localized, number, part, explicit)
			}
		}
		if title != "" && !containsCJK(title) && containsCJK(name) {
			if !explicit {
				number = season.Number
			}
			return titleWithSeasonAndPart(title, number, part, number > 0)
		}
		if containsCJK(title) && !containsCJK(name) {
			return name
		}
	}
	return ResolveSeasonTitle(title, name, season.Number)
}

func titleWithSeasonAndPart(title string, season, part int, explicit bool) string {
	_, _, translatedPart, translatedSeason := series.ParseTitle(title)
	if explicit && !translatedSeason {
		title += " · " + i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": season})
	}
	if part > 0 && translatedPart == 0 {
		title += " · " + i18n.Tf("welcome.detail.partNum", map[string]any{"num": part})
	}
	return title
}

// Catalogs and scrapers use different names for the same genre. Resolve to
// a common key for recommendations and translate only when displaying it.
var detailGenreKeys = sync.OnceValue(func() map[string]string {
	groups := map[string][]string{
		"action":          {"动作片", "動作"},
		"adventure":       {"冒險"},
		"animation":       {"动漫", "動漫", "動畫", "动画片", "Anime"},
		"comedy":          {"喜剧片", "喜劇"},
		"crime":           {"犯罪片"},
		"documentary":     {"紀錄片", "记录片", "紀錄"},
		"drama":           {"剧情片", "劇情"},
		"family":          {"家庭片"},
		"fantasy":         {"奇幻片", "魔幻"},
		"history":         {"歷史", "历史片"},
		"horror":          {"恐怖片"},
		"music":           {"音樂", "音乐片"},
		"musical":         {"歌舞片"},
		"mystery":         {"懸疑", "推理", "悬疑片"},
		"romance":         {"愛情", "爱情片"},
		"scienceFiction":  {"Science Fiction", "Sci Fi", "Scifi", "科幻片"},
		"thriller":        {"驚悚", "惊悚片"},
		"war":             {"戰爭", "战争片"},
		"western":         {"西部片"},
		"actionAdventure": {"Action & Adventure"},
		"scienceFantasy":  {"Sci-Fi & Fantasy", "Science Fiction & Fantasy"},
	}
	keys := make(map[string]string)
	for id, aliases := range groups {
		key := "welcome.genre." + id
		for _, alias := range aliases {
			keys[strings.ToLower(alias)] = key
		}
		for _, locale := range i18n.SupportedLanguages {
			keys[strings.ToLower(i18n.In(locale, key))] = key
		}
	}
	return keys
})

func detailGenreKey(raw string) string {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if key := detailGenreKeys()[normalized]; key != "" {
		return key
	}
	return normalized
}

func detailGenreLabel(raw string) string {
	raw = strings.TrimSpace(raw)
	if key := detailGenreKeys()[strings.ToLower(raw)]; key != "" {
		return i18n.T(key)
	}
	return raw
}

var catalogEpisodeStatus = regexp.MustCompile(`^(全|共|更新至|连载至|連載至)\s*第?\s*([0-9]+)\s*[集话話]$|^([0-9]+)\s*[集话話]全$`)

func localizeCatalogEpisodeStatus(status string) string {
	m := catalogEpisodeStatus.FindStringSubmatch(status)
	if m == nil {
		return status
	}
	number := firstNonEmptyStr(m[2], m[3])
	count, err := strconv.Atoi(number)
	if err != nil || count <= 0 {
		return status
	}
	if m[1] == "更新至" || m[1] == "连载至" || m[1] == "連載至" {
		return i18n.Tf("welcome.detail.episodesThrough", map[string]any{"count": count})
	}
	return i18n.Tf("welcome.detail.episodeCount", map[string]any{"count": count})
}

func containsCJK(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	})
}
