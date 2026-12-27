package subtitle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	seasonEpisode   = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])s([0-9]{1,3})[ ._\-]*e([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9])`)
	crossEpisode    = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])([0-9]{1,3})x([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9a-z])`)
	explicitEpisode = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])(?:ep(?:isode)?|e|ch(?:apter)?)[ ._\-]*([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9a-z])`)
	chineseEpisode  = regexp.MustCompile(`第([0-9零〇一二两兩三四五六七八九十百千]+)[集話话]`)
	bareEpisode            = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])([0-9]{1,4})(?:v[0-9]+)?(?:$|[^0-9a-z])`)
	releaseTag             = regexp.MustCompile(`\[[^\]]*\]`)
	downloaderFormatSuffix = regexp.MustCompile(`(?i)\.f[0-9]{2,}$`)
)

// StripDownloaderFormatSuffix removes yt-dlp's trailing format-id stem suffix
// (for example ".f100027") when a non-empty base stem remains.
func StripDownloaderFormatSuffix(stem string) string {
	if stripped := downloaderFormatSuffix.ReplaceAllString(stem, ""); stripped != "" {
		return stripped
	}
	return stem
}

const mediaExtensions = "|mkv|mp4|avi|m4v|mov|3gp|ts|mts|m2ts|wmv|flv|f4v|asf|webm|rm|rmvb|qt|dv|mpg|mpeg|mxf|vob|gif|ogv|ogm|mp3|aac|mka|dts|flac|ogg|oga|mogg|m4a|ac3|opus|wav|wv|aiff|aif|ape|tta|tak|"
const subtitleExtensions = "|utf|utf8|utf-8|idx|sub|srt|smi|rt|ssa|aqt|jss|js|ass|mks|vtt|sup|scc|lrc|"

type EpisodeFile struct {
	Path    string
	Prefix  string
	Season  int
	Episode int
	// Numbered distinguishes an episode numbered zero from an unnumbered file.
	Numbered  bool
	HasSeason bool
}

// FileGroup contains files with a normalized series prefix in natural order.
type FileGroup struct {
	Prefix string
	Files  []EpisodeFile
}

func GroupFiles(paths []string) []FileGroup {
	groups := make(map[string][]EpisodeFile)
	for _, p := range paths {
		file := parseEpisode(p)
		groups[file.Prefix] = append(groups[file.Prefix], file.EpisodeFile)
	}
	result := make([]FileGroup, 0, len(groups))
	for prefix, files := range groups {
		sort.SliceStable(files, func(i, j int) bool { return lessEpisode(files[i], files[j]) })
		result = append(result, FileGroup{Prefix: prefix, Files: files})
	}
	sort.Slice(result, func(i, j int) bool { return naturalCompare(result[i].Prefix, result[j].Prefix) < 0 })
	return result
}

type MatchResult struct {
	// Queue includes the current file at its natural position.
	Queue []string
	// Subtitles are ranked from most to least preferred for each queued file.
	Subtitles map[string][]string
}

type AutoFileMatcher struct {
	// SearchPaths are relative to the media folder or absolute. A trailing
	// wildcard searches the immediate subfolders. Nil uses IINA's "./*".
	SearchPaths        []string
	PreferredLanguages []string
	PriorityStrings    []string
}

// SiblingMedia returns supported regular media files in natural order.
func SiblingMedia(mediaPath string) ([]string, error) {
	mediaPath = localMediaPath(mediaPath)
	if mediaPath == "" || !hasExtension(mediaPath, mediaExtensions) {
		return nil, nil
	}
	files, err := scanDirectory(filepath.Dir(mediaPath))
	if err != nil {
		return nil, err
	}
	media := make([]string, 0, len(files))
	for _, file := range files {
		if hasExtension(file, mediaExtensions) {
			media = append(media, file)
		}
	}
	sort.Slice(media, func(i, j int) bool { return naturalCompare(media[i], media[j]) < 0 })
	return media, nil
}

func (m AutoFileMatcher) Match(mediaPath string) (MatchResult, error) {
	local := localMediaPath(mediaPath)
	if local == "" {
		return MatchResult{}, errors.New("subtitle matching requires a local media file")
	}
	local = filepath.Clean(local)
	dir := filepath.Dir(local)
	files, err := scanDirectory(dir)
	if err != nil {
		return MatchResult{}, err
	}
	current := parseMediaEpisode(local)
	queue := []episode{current}
	videos := []episode{current}
	var subtitles []episode
	seen := make(map[string]bool)
	for _, file := range files {
		switch {
		case hasExtension(file, mediaExtensions) && file != local:
			sibling := parseMediaEpisode(file)
			videos = append(videos, sibling)
			if current.Numbered && current.Prefix != "" && sibling.Numbered && sibling.Prefix == current.Prefix {
				queue = append(queue, sibling)
			}
		case hasExtension(file, subtitleExtensions):
			subtitles = append(subtitles, parseEpisode(file))
			seen[file] = true
		}
	}
	paths := m.SearchPaths
	if paths == nil {
		paths = []string{"./*"}
	}
	for _, folder := range searchFolders(dir, paths) {
		files, err := scanDirectory(folder)
		if err != nil {
			// Configured search folders can be absent, for example on a disk
			// that has been unmounted.
			continue
		}
		for _, file := range files {
			if !seen[file] && hasExtension(file, subtitleExtensions) {
				subtitles = append(subtitles, parseEpisode(file))
				seen[file] = true
			}
		}
	}
	sort.SliceStable(queue, func(i, j int) bool { return lessEpisode(queue[i].EpisodeFile, queue[j].EpisodeFile) })
	result := MatchResult{Subtitles: make(map[string][]string)}
	seasons := make(map[int]map[int]bool)
	for _, video := range queue {
		if video.HasSeason {
			if seasons[video.Episode] == nil {
				seasons[video.Episode] = make(map[int]bool)
			}
			seasons[video.Episode][video.Season] = true
		}
	}
	fuzzy := closestSeries(videos, subtitles)
	for _, video := range queue {
		result.Queue = append(result.Queue, video.Path)
		if ranked := m.rank(video, subtitles, len(seasons[video.Episode]), fuzzy); len(ranked) > 0 {
			result.Subtitles[video.Path] = ranked
		}
	}
	return result, nil
}

func scanDirectory(dir string) ([]string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(files))
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".") {
			continue
		}
		full := filepath.Join(dir, file.Name())
		if file.Type().IsRegular() {
			result = append(result, full)
		} else if file.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
				result = append(result, full)
			}
		}
	}
	return result, nil
}

func searchFolders(base string, paths []string) []string {
	seen := map[string]bool{base: true}
	var result []string
	add := func(folder string) {
		if !seen[folder] {
			seen[folder] = true
			result = append(result, folder)
		}
	}
	for _, spec := range paths {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		spec = filepath.FromSlash(spec)
		wildcard := filepath.Base(spec) == "*"
		if wildcard {
			spec = filepath.Dir(spec)
		}
		if homeRelative, ok := strings.CutPrefix(spec, "~"+string(filepath.Separator)); ok {
			if home, err := os.UserHomeDir(); err == nil {
				spec = filepath.Join(home, homeRelative)
			}
		}
		if !filepath.IsAbs(spec) {
			spec = filepath.Join(base, spec)
		}
		folder := filepath.Clean(spec)
		if !wildcard {
			add(folder)
			continue
		}
		children, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, child := range children {
			if child.IsDir() && !strings.HasPrefix(child.Name(), ".") {
				add(filepath.Join(folder, child.Name()))
			}
		}
	}
	return result
}

func hasExtension(file, choices string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(file), "."))
	return ext != "" && !strings.Contains(ext, "|") && strings.Contains(choices, "|"+ext+"|")
}

type episode struct {
	EpisodeFile
	title string
	tail  string
}

// ExplicitEpisode parses a season/episode or a labeled episode from a filename.
func ExplicitEpisode(p string) (EpisodeFile, bool) {
	e := parseEpisodeName(p, false).EpisodeFile
	return e, e.Numbered
}

func parseEpisode(p string) episode { return parseEpisodeName(p, true) }

func parseMediaEpisode(p string) episode {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(filepath.Base(p), ext)
	stripped := StripDownloaderFormatSuffix(base)
	if stripped == base {
		return parseEpisodeName(p, true)
	}
	found := parseEpisodeName(filepath.Join(filepath.Dir(p), stripped+ext), true)
	found.Path = p
	return found
}

func parseEpisodeName(p string, allowBare bool) episode {
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	title := cleanTitle(name)
	found := episode{EpisodeFile: EpisodeFile{Path: p, Prefix: title}, title: title}
	for _, re := range []*regexp.Regexp{seasonEpisode, crossEpisode, explicitEpisode, chineseEpisode} {
		match := re.FindStringSubmatchIndex(name)
		if match == nil {
			continue
		}
		part := name[match[2]:match[3]]
		number, err := strconv.Atoi(part)
		if re == chineseEpisode && err != nil {
			number = ChineseNumber(part)
		}
		end := match[3]
		if len(match) == 6 {
			found.Season, found.HasSeason = number, true
			number, _ = strconv.Atoi(name[match[4]:match[5]])
			end = match[5]
		}
		found.Prefix, found.Numbered = cleanTitle(name[:match[0]]), true
		found.Episode, found.tail = number, name[end:]
		return found
	}
	if !allowBare {
		return found
	}
	// Use the last standalone number after a title. Earlier numbers can be
	// part of the series name, as in "86 - 02". Keep the full original tail
	// for language and priority matching.
	for offset := 0; offset < len(name); {
		match := bareEpisode.FindStringSubmatchIndex(name[offset:])
		if match == nil {
			break
		}
		start, end := offset+match[0], offset+match[3]
		number, _ := strconv.Atoi(name[offset+match[2] : end])
		offset = end
		if number >= 1900 || number == 720 || number == 480 || number == 576 || number == 1080 {
			continue
		}
		prefix := cleanTitle(name[:start])
		if prefix == "" && found.Numbered {
			continue
		}
		found.Prefix, found.Numbered = prefix, true
		found.Episode, found.tail = number, name[end:]
	}
	return found
}

// ChineseNumber converts a sequence of Chinese or decimal numerals.
func ChineseNumber(raw string) int {
	digits := []rune("零一二三四五六七八九")
	total, pending := 0, 0
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			pending = pending*10 + int(r-'0')
		case r == '〇':
			pending *= 10
		case r == '两' || r == '兩':
			pending = pending*10 + 2
		case r == '十' || r == '百' || r == '千':
			unit := 10
			if r == '百' {
				unit = 100
			}
			if r == '千' {
				unit = 1000
			}
			total += max(1, pending) * unit
			pending = 0
		default:
			for n, digit := range digits {
				if r == digit {
					pending = pending*10 + n
					break
				}
			}
		}
	}
	return total + pending
}

func cleanTitle(title string) string {
	title = strings.TrimSpace(title)
	for strings.HasPrefix(title, "[") {
		end := strings.IndexByte(title, ']')
		if end < 0 {
			break
		}
		tail := strings.TrimSpace(title[end+1:])
		if tail == "" {
			break
		}
		title = tail
	}
	title = releaseTag.ReplaceAllString(title, " ")
	return strings.Join(titleWords(title), " ")
}

func titleWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

func (m AutoFileMatcher) rank(video episode, subs []episode, seasons int, fuzzy map[string]string) []string {
	type match struct {
		path                        string
		quality, language, priority int
	}
	var result []match
	for _, sub := range subs {
		quality := similarity(video, sub, seasons, fuzzy)
		if quality == 0 {
			continue
		}
		tail := sub.tail
		if tail == "" {
			tail = strings.TrimPrefix(sub.title, video.title)
		}
		lang := languageRank(tail, m.PreferredLanguages)
		priority := 0
		name := strings.ToLower(filepath.Base(sub.Path))
		for _, part := range m.PriorityStrings {
			if word := strings.ToLower(strings.TrimSpace(part)); word != "" {
				priority += strings.Count(name, word)
			}
		}
		result = append(result, match{sub.Path, quality, lang, priority})
	}
	tier := 0
	for _, s := range result {
		// Exact titles and exact series matches may both be useful. Fuzzy
		// matches are only used when no direct match exists.
		tier = max(tier, min(s.quality, 2))
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := result[i], result[j]
		switch {
		case a.priority != b.priority:
			return a.priority > b.priority
		case a.language != b.language:
			return a.language > b.language
		case a.quality != b.quality:
			return a.quality > b.quality
		default:
			return naturalCompare(a.path, b.path) < 0
		}
	})
	var paths []string
	for _, match := range result {
		if match.quality >= tier {
			paths = append(paths, match.path)
		}
	}
	return paths
}

func similarity(video, sub episode, seasons int, fuzzy map[string]string) int {
	if video.Numbered && sub.Numbered {
		if video.Episode != sub.Episode ||
			(video.HasSeason && sub.HasSeason && video.Season != sub.Season) ||
			(video.HasSeason && !sub.HasSeason && seasons > 1) {
			return 0
		}
		if video.title == sub.title || strings.HasPrefix(sub.title, video.title+" ") {
			return 3
		}
		if video.Prefix == sub.Prefix && video.Prefix != "" {
			return 2
		}
		if video.Prefix != "" && fuzzy[sub.Prefix] == video.Prefix {
			return 1
		}
		return 0
	}
	if video.title != "" && (sub.title == video.title || strings.HasPrefix(sub.title, video.title+" ")) {
		return 3
	}
	return 0
}

// closestSeries identifies the unique nearest series for each subtitle prefix.
// An exact prefix belonging to another show prevents fallback to a fuzzy one.
func closestSeries(videos, subtitles []episode) map[string]string {
	videoPrefixes := seriesPrefixes(videos)
	subPrefixes := seriesPrefixes(subtitles)
	result := make(map[string]string)
	if int64(len(videoPrefixes))*int64(len(subPrefixes)) > 10_000 {
		return result
	}
	for sub := range subPrefixes {
		if videoPrefixes[sub] {
			continue
		}
		closest, best := "", 0
		for video := range videoPrefixes {
			if distance, ok := prefixDistance(video, sub); ok {
				if best == 0 || distance < best {
					closest, best = video, distance
				} else if distance == best {
					closest = ""
				}
			}
		}
		if closest != "" {
			result[sub] = closest
		}
	}
	return result
}

func seriesPrefixes(files []episode) map[string]bool {
	prefixes := make(map[string]bool)
	for _, file := range files {
		if file.Numbered && file.Prefix != "" {
			prefixes[file.Prefix] = true
		}
	}
	return prefixes
}

func prefixDistance(a, b string) (int, bool) {
	x, y := []rune(a), []rune(b)
	limit := min(len(x), len(y)) / 4
	if limit == 0 || len(x)-len(y) > limit || len(y)-len(x) > limit {
		return 0, false
	}
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i, r := range x {
		prev := row[0]
		row[0] = i + 1
		for j, s := range y {
			cost := 0
			if r != s {
				cost = 1
			}
			row[j+1], prev = min(row[j+1]+1, row[j]+1, prev+cost), row[j+1]
		}
	}
	return row[len(y)], row[len(y)] <= limit
}

func languageRank(tail string, preferred []string) int {
	words := titleWords(tail)
	for index, want := range preferred {
		want = strings.ToLower(strings.TrimSpace(want))
		base := LanguageCode(want)
		for i, word := range words {
			if word == want || (i+1 < len(words) && word+"-"+words[i+1] == want) {
				return 2 * (len(preferred) - index)
			}
			if base != "" && LanguageCode(word) == base {
				// A specific locale only matches when its suffix or script
				// appears explicitly. A later generic preference can still match.
				if !strings.Contains(want, "-") {
					return 2*(len(preferred)-index) - 1
				}
			}
		}
	}
	return 0
}

func lessEpisode(a, b EpisodeFile) bool {
	if a.Numbered && b.Numbered && (a.Season != b.Season || a.Episode != b.Episode) {
		if a.Season != b.Season {
			return a.Season < b.Season
		}
		return a.Episode < b.Episode
	}
	return naturalCompare(a.Path, b.Path) < 0
}

func naturalCompare(a, b string) int {
	originalA, originalB := a, b
	a, b = strings.ToLower(a), strings.ToLower(b)
	for len(a) > 0 && len(b) > 0 {
		if isDigit(a[0]) && isDigit(b[0]) {
			x, y := digitCount(a), digitCount(b)
			an, bn := strings.TrimLeft(a[:x], "0"), strings.TrimLeft(b[:y], "0")
			if len(an) != len(bn) {
				return len(an) - len(bn)
			}
			if order := strings.Compare(an, bn); order != 0 {
				return order
			}
			a, b = a[x:], b[y:]
			continue
		}
		ar, as := utf8.DecodeRuneInString(a)
		br, bs := utf8.DecodeRuneInString(b)
		if ar != br {
			return int(ar - br)
		}
		a, b = a[as:], b[bs:]
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(originalA, originalB)
}

func isDigit(v byte) bool { return v >= '0' && v <= '9' }
func digitCount(s string) int {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}
