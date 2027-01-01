package welcome

import (
	"slices"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Some catalogs send English names, others ISO alpha-2/3 codes. Resolve
// names before formatting, so switching language also updates saved cards.
var countryCodes = sync.OnceValue(func() map[string]string {
	names := map[string]string{
		"UNITED STATES OF AMERICA": "US", "UK": "GB", "GREAT BRITAIN": "GB",
		"KOREA, REPUBLIC OF": "KR", "REPUBLIC OF KOREA": "KR", "RUSSIAN FEDERATION": "RU",
		"CHINA MAINLAND": "CN", "中国大陆": "CN", "中国台湾": "TW", "中国香港": "HK",
	}
	for _, locale := range i18n.SupportedLanguages {
		dict := display.Regions(language.Make(locale))
		for _, r := range language.Supported.Regions() {
			if !r.IsCountry() {
				continue
			}
			code := r.String()
			names[code] = code
			if alpha := r.ISO3(); alpha != "" {
				names[alpha] = code
			}
			if name := dict.Name(r); name != "" {
				names[strings.ToUpper(name)] = code
			}
		}
	}
	return names
})

func normalizeLibraryRegionKey(raw string) string {
	name := trimSpaceFast(raw)
	if code := countryCodes()[strings.ToUpper(name)]; code != "" {
		return code
	}
	return name
}

func localizeLibraryRegion(raw string) string {
	name := trimSpaceFast(raw)
	code := countryCodes()[strings.ToUpper(name)]
	if code == "" {
		return name
	}
	tag := language.Make(i18n.Locale())
	if strings.HasPrefix(tag.String(), "zh") {
		switch code {
		case "CN":
			return "中国大陆"
		case "HK":
			return "中国香港"
		case "TW":
			return "中国台湾"
		}
	}
	if translated := display.Regions(tag).Name(language.MustParseRegion(code)); translated != "" {
		return translated
	}
	return name
}

func detailLocalizeCountries(countries []string) string {
	out := make([]string, 0, 2)
	for _, raw := range countries {
		name := localizeLibraryRegion(raw)
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
		if len(out) == 2 {
			break
		}
	}
	return strings.Join(out, " / ")
}
