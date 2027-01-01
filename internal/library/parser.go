package library

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type ParsedFilename struct {
	Title, TMDBID   string
	Year            int
	Season, Episode int
	IsEpisode       bool
}

var (
	tmdbTag         = regexp.MustCompile(`(?i)\{tmdb-(\d+)\}|\[tmdbid=(\d+)\]`)
	yearTag         = regexp.MustCompile(`(?:^|[ ._\[(\-])((?:18|19|20|21)\d{2})(?:$|[ ._\])\-])`)
	episodeMarker   = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(?:s\d+[ ._-]*e\d+|\d+x\d+|(?:ep(?:isode)?|e|ch(?:apter)?)[ ._-]*\d+)|第[0-9零〇一二两兩三四五六七八九十百千]+[集話话]`)
	seasonFolder    = regexp.MustCompile(`(?i)^(?:season[ ._-]*|s)(\d{1,3})$|^第([0-9零〇一二两兩三四五六七八九十百千]+)[季部]$`)
	seasonPackTag   = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(?:s(\d{1,3})(?:[ ._-]*-[ ._-]*s?\d{1,3})?|season[ ._-]*(\d{1,3})(?:[ ._-]*-[ ._-]*\d{1,3})?|complete)(?:$|[ ._\])\-])|第([0-9零〇一二两兩三四五六七八九十百千]+)[季部]`)
	numberedStem    = regexp.MustCompile(`(?i)^\s*(\d{1,3})(?:v\d+)?(?:$|[ ._\-])`)
	releaseSuffix   = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(?:\d{3,4}[pi]|4k|uhd|hdr10\+?|dolby[ ._-]*vision|web[ ._-]*dl|bluray|blu[ ._-]*ray|x26[45]|hevc|remux)(?:$|[ ._\])\-])`)
	releaseBrackets = regexp.MustCompile(`\[[^\]]*\]`)
	resolutionTag   = regexp.MustCompile(`(?i)(?:^|[ ._\[(,\-])(\d{3,4}p|4k|uhd)(?:$|[ ._\]),\-])`)
)

func seriesTitleFromFolder(name string) (string, int, int, bool) {
	season, hasSeason := 0, false
	if loc := seasonPackTag.FindStringSubmatchIndex(name); loc != nil && loc[0] > 0 {
		for _, pair := range [][2]int{{loc[2], loc[3]}, {loc[4], loc[5]}, {loc[6], loc[7]}} {
			if pair[0] >= 0 && pair[1] > pair[0] {
				season = subtitle.ChineseNumber(name[pair[0]:pair[1]])
				hasSeason = true
				break
			}
		}
		name = name[:loc[0]]
	}
	title, year := titleFromStem(name)
	return title, year, season, hasSeason
}

func titleFromStem(name string) (string, int) {
	if strings.IndexByte(name, '{') >= 0 || strings.IndexByte(name, '[') >= 0 {
		name = tmdbTag.ReplaceAllString(name, "")
	}
	if p := releaseSuffix.FindStringIndex(name); p != nil && p[0] > 0 {
		name = name[:p[0]]
	}
	year := 0
	if p := yearTag.FindAllStringSubmatchIndex(name, -1); len(p) > 0 {
		last := p[len(p)-1]
		if last[0] > 0 {
			year, _ = strconv.Atoi(name[last[2]:last[3]])
			name = name[:last[0]]
		}
	}
	if strings.IndexByte(name, '[') >= 0 {
		name = releaseBrackets.ReplaceAllString(name, " ")
	}
	var b strings.Builder
	b.Grow(len(name))
	space := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '.' || c == '_' || c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteByte(c)
	}
	return strings.Trim(b.String(), "-–— "), year
}

func filenameResolution(name string) string {
	match := resolutionTag.FindStringSubmatch(mediaStem(name))
	if match == nil {
		return ""
	}
	tag := strings.ToLower(match[1])
	if tag == "4k" || tag == "uhd" {
		return "4K"
	}
	height, _ := strconv.Atoi(strings.TrimSuffix(tag, "p"))
	return resolutionLabel(0, height)
}

func ParseFilename(filename string) ParsedFilename {
	if strings.IndexByte(filename, '\\') >= 0 {
		filename = strings.ReplaceAll(filename, "\\", "/")
	}
	base := path.Base(filename)
	ext := path.Ext(base)
	if videoExtension(ext) {
		base = strings.TrimSuffix(base, ext)
	}
	parsed := ParsedFilename{}
	hasTagChar := strings.IndexByte(filename, '{') >= 0 || strings.IndexByte(filename, '[') >= 0
	if hasTagChar {
		for component := range strings.SplitSeq(filename, "/") {
			if id := tmdbTag.FindStringSubmatch(component); id != nil {
				parsed.TMDBID = id[1] + id[2]
			}
		}
	}
	stem := base
	if hasTagChar {
		stem = tmdbTag.ReplaceAllString(base, "")
	}
	dir := path.Dir(filename)
	season, inSeason := 0, false
	if dir != "." && dir != "/" {
		season, inSeason = seasonNumber(path.Base(dir))
		if inSeason {
			dir = path.Dir(dir)
		} else {
			if _, _, packSeason, hasPack := seriesTitleFromFolder(path.Base(dir)); hasPack {
				season, inSeason = packSeason, true
			}
		}
	}
	if tagged, ok := subtitle.ExplicitEpisode(stem + ".mkv"); ok {
		parsed.IsEpisode, parsed.Episode = true, tagged.Episode
		if tagged.HasSeason {
			season, inSeason = tagged.Season, true
		}
		if marker := episodeMarker.FindStringIndex(stem); marker != nil {
			stem = stem[:marker[0]]
		}
	} else if inSeason {
		if match := numberedStem.FindStringSubmatch(stem); match != nil {
			parsed.IsEpisode = true
			parsed.Episode, _ = strconv.Atoi(match[1])
			stem = ""
		}
	}
	parsed.Title, parsed.Year = titleFromStem(stem)
	if parsed.IsEpisode {
		if !inSeason {
			season = 1
		}
		parsed.Season = season
		if dir != "." && dir != "/" {
			if title, year, _, _ := seriesTitleFromFolder(path.Base(dir)); title != "" {
				parsed.Title, parsed.Year = title, year
			}
		}
	}
	if parsed.Title == "" {
		parsed.Title, _ = titleFromStem(base)
	}
	return parsed
}

func seasonNumber(name string) (int, bool) {
	if name == "" {
		return 0, false
	}
	c := name[0]
	if c != 's' && c != 'S' && c < 0x80 {
		return 0, false
	}
	match := seasonFolder.FindStringSubmatch(name)
	if match == nil {
		return 0, false
	}
	return subtitle.ChineseNumber(match[1] + match[2]), true
}

func videoExtension(ext string) bool {
	if len(ext) < 3 || len(ext) > 5 || ext[0] != '.' {
		return false
	}
	var buf [5]byte
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	switch string(buf[:len(ext)]) {
	case ".mkv", ".mp4", ".avi", ".m4v", ".mov", ".3gp", ".ts", ".mts", ".m2ts", ".wmv", ".flv", ".f4v", ".asf", ".webm", ".rm", ".rmvb", ".qt", ".dv", ".mpg", ".mpeg", ".mxf", ".vob", ".ogv", ".ogm", ".iso":
		return true
	}
	return false
}
