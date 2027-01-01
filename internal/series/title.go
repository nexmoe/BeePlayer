// Package series interprets season and part markers shared by catalog search and metadata scrapers.
package series

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

var (
	seriesPartSuffix   = regexp.MustCompile(`(?i)[\s·:：\-–—(（\[]*(?:\b(?:part|cour)\.?\s*0*([1-9]\d?|[一二两兩三四]|I{1,3}|IV)|第\s*([1-9]\d?|[一二两兩三四])\s*(?:部分|クール))[\s)）\]]*$`)
	seriesSuffix       = regexp.MustCompile(`(?i)(?:[\s·:：\-–—(（\[]*第\s*([0-9零〇一二两兩三四五六七八九十百千]{1,8})\s*[季期部]|[\s·:：\-–—(（\[]+(?:season|series|s)\s*0*(\d{1,4})|[\s·:：\-–—(（\[]*(?:シーズン|시즌)\s*0*(\d{1,4})|[\s·:：\-–—(（\[]*([ⅠⅡⅢⅣⅤⅥⅦⅧⅨⅩⅰⅱⅲⅳⅴⅵⅶⅷⅸⅹ]))[\s)）\]]*$`)
	seriesASCIIRoman   = regexp.MustCompile(`[\s·:：\-–—(（\[]+(II|III|IV|VI|VII|VIII|IX)[\s)）\]]*$`)
	seriesInfixRoman   = regexp.MustCompile(`^(.*?\S)\s*([ⅠⅡⅢⅣⅤⅥⅦⅧⅨⅩⅰⅱⅲⅳⅴⅵⅶⅷⅸⅹ])([\s·:：\-–—～~]+.+)$`)
	seriesInfixASCII   = regexp.MustCompile(`^(.*?\S)\s+(II|III|IV|VI|VII|VIII|IX)([\s·:：\-–—～~]+.+)$`)
	seriesInfixChinese = regexp.MustCompile(`^(.*?\S)[\s·:：\-–—(（\[]*第\s*([0-9零〇一二两兩三四五六七八九十百千]{1,8})\s*季[)）\]]*([\s·:：\-–—～~]+.+)$`)
)

func parseRomanNumber(raw string) int {
	switch strings.TrimSpace(raw) {
	case "Ⅰ", "ⅰ", "I":
		return 1
	case "Ⅱ", "ⅱ", "II":
		return 2
	case "Ⅲ", "ⅲ", "III":
		return 3
	case "Ⅳ", "ⅳ", "IV":
		return 4
	case "Ⅴ", "ⅴ", "V":
		return 5
	case "Ⅵ", "ⅵ", "VI":
		return 6
	case "Ⅶ", "ⅶ", "VII":
		return 7
	case "Ⅷ", "ⅷ", "VIII":
		return 8
	case "Ⅸ", "ⅸ", "IX":
		return 9
	case "Ⅹ", "ⅹ", "X":
		return 10
	default:
		return 0
	}
}

func cleanSeriesBase(raw string) string {
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(raw), " ·:：-–—～~(（["))
}

func cleanSeriesSubtitle(raw string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), " ·:：-–—"))
}

func regexGroup(s string, loc []int, group int) string {
	start, end := loc[group*2], loc[group*2+1]
	if start < 0 || end < 0 {
		return ""
	}
	return s[start:end]
}

// StripPart keeps the original language and season formatting of a title
// when presenting a single season assembled from multiple cours.
func StripPart(title string) string {
	text, _ := splitPart(title)
	return text
}

func splitPart(title string) (string, int) {
	text := strings.TrimSpace(title)
	if loc := seriesPartSuffix.FindStringSubmatchIndex(text); loc != nil {
		stripped := cleanSeriesBase(text[:loc[0]])
		token := cmp.Or(regexGroup(text, loc, 1), regexGroup(text, loc, 2))
		n := parseRomanNumber(strings.ToUpper(token))
		if n == 0 {
			n = subtitle.ChineseNumber(token)
		}
		if stripped != "" && n > 0 && n <= 20 {
			return stripped, n
		}
	}
	return text, 0
}

// ParseTitle separates explicit season and cour markers from a display title.
// Unmarked titles are first-season candidates, never proof of a series by themselves.
func ParseTitle(title string) (base string, season, part int, hasSeason bool) {
	text, part := splitPart(title)
	if text == "" {
		return "", 1, 0, false
	}
	if loc := seriesSuffix.FindStringSubmatchIndex(text); loc != nil {
		stripped := cleanSeriesBase(text[:loc[0]])
		var n int
		switch {
		case regexGroup(text, loc, 1) != "":
			n = subtitle.ChineseNumber(regexGroup(text, loc, 1))
		case regexGroup(text, loc, 2) != "":
			n, _ = strconv.Atoi(regexGroup(text, loc, 2))
		case regexGroup(text, loc, 3) != "":
			n, _ = strconv.Atoi(regexGroup(text, loc, 3))
		case regexGroup(text, loc, 4) != "":
			n = parseRomanNumber(regexGroup(text, loc, 4))
		}
		if stripped != "" && n > 0 {
			return stripped, n, part, true
		}
	}
	if loc := seriesASCIIRoman.FindStringSubmatchIndex(text); loc != nil {
		stripped := cleanSeriesBase(text[:loc[0]])
		if n := parseRomanNumber(regexGroup(text, loc, 1)); stripped != "" && n > 0 {
			return stripped, n, part, true
		}
	}
	for _, spec := range []struct {
		re    *regexp.Regexp
		parse func(string) int
	}{
		{seriesInfixRoman, parseRomanNumber},
		{seriesInfixASCII, parseRomanNumber},
		{seriesInfixChinese, subtitle.ChineseNumber},
	} {
		if m := spec.re.FindStringSubmatch(text); m != nil {
			left := cleanSeriesBase(m[1])
			right := cleanSeriesSubtitle(m[3])
			if n := spec.parse(m[2]); left != "" && right != "" && n > 0 {
				return left + " " + right, n, part, true
			}
		}
	}
	return text, 1, part, false
}
