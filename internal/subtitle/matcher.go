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
	seasonEpisode          = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])s([0-9]{1,3})[ ._\-]*e([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9])`)
	crossEpisode           = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])([0-9]{1,3})x([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9a-z])`)
	explicitEpisode        = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])(?:ep(?:isode)?|e|ch(?:apter)?)[ ._\-]*([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9a-z])`)
	chineseEpisode         = regexp.MustCompile(`第([0-9零〇一二两兩三四五六七八九十百千]+)[集話话]`)
	bareEpisode            = regexp.MustCompile(`(?i)(?:^|[ ._\-\[\(])([0-9]{1,4})(?:v[0-9]+)?(?:$|[^0-9a-z])`)
	releaseTag             = regexp.MustCompile(`\[[^\]]*\]`)
	downloaderFormatSuffix = regexp.MustCompile(`(?i)\.f[0-9]{2,}$`)
)

// StripDownloaderFormatSuffix removes yt-dlp's trailing format-id stem suffix
// (for example ".f100027") when a non-empty base stem remains.
func StripDownloaderFormatSuffix(stem string) string {
	n := len(stem)
	if n < 5 {
		return stem
	}
	i := n - 1
	for i >= 0 && isDigit(stem[i]) {
		i--
	}
	// Need at least 2 trailing digits preceded by ".f" or ".F" with non-empty prefix.
	if n-1-i >= 2 && i >= 2 && (stem[i] == 'f' || stem[i] == 'F') && stem[i-1] == '.' {
		return stem[:i-1]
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
	dir := filepath.Dir(mediaPath)
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	media := make([]string, 0, len(files))
	for _, file := range files {
		if hasExtension(file.Name(), mediaExtensions) {
			if full := regularPath(dir, file); full != "" {
				media = append(media, full)
			}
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
	files, err := os.ReadDir(dir)
	if err != nil {
		return MatchResult{}, err
	}
	current := parseMediaEpisode(local)
	queue := []episode{current}
	videos := []episode{current}
	var subtitles []episode
	for _, entry := range files {
		entryName := entry.Name()
		media := isMediaFile(entryName)
		if !media && !isSubtitleFile(entryName) {
			continue
		}
		file := regularPath(dir, entry)
		if file == "" || file == local && media {
			continue
		}
		if media {
			sibling := parseMediaEpisode(file)
			videos = append(videos, sibling)
			if current.Numbered && current.Prefix != "" && sibling.Numbered && sibling.Prefix == current.Prefix {
				queue = append(queue, sibling)
			}
		} else {
			subtitles = append(subtitles, parseEpisode(file))
		}
	}
	paths := m.SearchPaths
	if paths == nil {
		paths = []string{"./*"}
	}
	for _, folder := range searchFolders(dir, paths, files) {
		files, err := os.ReadDir(folder)
		if err != nil {
			// Configured search folders can be absent, for example on a disk
			// that has been unmounted.
			continue
		}
		for _, entry := range files {
			if isSubtitleFile(entry.Name()) {
				if file := regularPath(folder, entry); file != "" {
					subtitles = append(subtitles, parseEpisode(file))
				}
			}
		}
	}
	sort.SliceStable(queue, func(i, j int) bool { return lessEpisode(queue[i].EpisodeFile, queue[j].EpisodeFile) })
	result := MatchResult{Queue: make([]string, 0, len(queue)), Subtitles: make(map[string][]string, len(queue))}
	// Only the distinction between one and multiple seasons affects ranking.
	seasons := make(map[int]int, len(queue))
	for _, video := range queue {
		if video.HasSeason {
			if prev, ok := seasons[video.Episode]; ok && prev != video.Season {
				seasons[video.Episode] = -1
			} else {
				seasons[video.Episode] = video.Season
			}
		}
	}
	fuzzy := closestSeries(videos, subtitles)
	prefs := preparePreferredLanguages(m.PreferredLanguages)
	priorities := preparePriorityStrings(m.PriorityStrings)
	// Multi-file queues contain only numbered episodes. Unnumbered
	// subtitles must still participate in full-title matching for each one.
	var byEpisode map[int][]episode
	var unnumbered []episode
	if len(queue) > 1 {
		byEpisode = make(map[int][]episode, len(queue))
		for _, sub := range subtitles {
			if sub.Numbered {
				byEpisode[sub.Episode] = append(byEpisode[sub.Episode], sub)
			} else {
				unnumbered = append(unnumbered, sub)
			}
		}
	}
	for _, video := range queue {
		result.Queue = append(result.Queue, video.Path)
		candidates := subtitles
		if byEpisode != nil {
			candidates = byEpisode[video.Episode]
		}
		if ranked := rankPrepared(video, candidates, unnumbered, seasons[video.Episode] < 0, fuzzy, prefs, priorities); len(ranked) > 0 {
			result.Subtitles[video.Path] = ranked
		}
	}
	return result, nil
}

func regularPath(dir string, file os.DirEntry) string {
	name := file.Name()
	if len(name) == 0 || name[0] == '.' {
		return ""
	}
	if file.Type().IsRegular() {
		if len(dir) > 0 && dir[len(dir)-1] == filepath.Separator {
			return dir + name
		}
		return dir + string(filepath.Separator) + name
	}
	if file.Type()&fs.ModeSymlink != 0 {
		full := filepath.Join(dir, name)
		if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
			return full
		}
	}
	return ""
}

func searchFolders(base string, paths []string, baseEntries []os.DirEntry) []string {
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
		children := baseEntries
		if folder != base {
			var err error
			children, err = os.ReadDir(folder)
			if err != nil {
				continue
			}
		}
		for _, child := range children {
			if child.IsDir() && !strings.HasPrefix(child.Name(), ".") {
				add(filepath.Join(folder, child.Name()))
			}
		}
	}
	return result
}

func lowerExtNoDot(file string) ([8]byte, int) {
	var buf [8]byte
	dot := -1
	for i := len(file) - 1; i >= 0; i-- {
		c := file[i]
		if c == '.' {
			dot = i
			break
		}
		if c == '/' || c == '\\' {
			return buf, 0
		}
	}
	if dot < 0 {
		return buf, 0
	}
	ext := file[dot+1:]
	if len(ext) == 0 || len(ext) > len(buf) {
		return buf, 0
	}
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return buf, len(ext)
}

func isMediaFile(file string) bool {
	buf, n := lowerExtNoDot(file)
	if n == 0 {
		return false
	}
	switch string(buf[:n]) {
	case "mkv", "mp4", "avi", "m4v", "mov", "3gp", "ts", "mts", "m2ts", "wmv", "flv", "f4v", "asf", "webm", "rm", "rmvb", "qt", "dv", "mpg", "mpeg", "mxf", "vob", "gif", "ogv", "ogm", "mp3", "aac", "mka", "dts", "flac", "ogg", "oga", "mogg", "m4a", "ac3", "opus", "wav", "wv", "aiff", "aif", "ape", "tta", "tak":
		return true
	}
	return false
}

func isSubtitleFile(file string) bool {
	buf, n := lowerExtNoDot(file)
	if n == 0 {
		return false
	}
	switch string(buf[:n]) {
	case "utf", "utf8", "utf-8", "idx", "sub", "srt", "smi", "rt", "ssa", "aqt", "jss", "js", "ass", "mks", "vtt", "sup", "scc", "lrc":
		return true
	}
	return false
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

func isEpSep(c byte) bool {
	return c == ' ' || c == '.' || c == '_' || c == '-' || c == '[' || c == '('
}

func isEpTrailSep(c byte) bool {
	return c == ' ' || c == '.' || c == '_' || c == '-'
}

func isASCIILetterOrDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// matchSeasonEpisodeFast matches (?i)(?:^|[ ._\-\[\(])s([0-9]{1,3})[ ._\-]*e([0-9]{1,4})(?:[vV][0-9]+)?(?:$|[^0-9])
func matchSeasonEpisodeFast(name string) (matchStart, season, ep, epEnd int, ok bool) {
	n := len(name)
	for i := 0; i < n; i++ {
		if i > 0 && !isEpSep(name[i-1]) {
			continue
		}
		c := name[i]
		if c != 's' && c != 'S' {
			continue
		}
		j := i + 1
		if j >= n || !isDigit(name[j]) {
			continue
		}
		sVal := 0
		sDigits := 0
		for j < n && isDigit(name[j]) && sDigits < 3 {
			sVal = sVal*10 + int(name[j]-'0')
			j++
			sDigits++
		}
		for j < n && isEpTrailSep(name[j]) {
			j++
		}
		if j >= n || (name[j] != 'e' && name[j] != 'E') {
			continue
		}
		j++
		if j >= n || !isDigit(name[j]) {
			continue
		}
		eVal := 0
		eDigits := 0
		for j < n && isDigit(name[j]) && eDigits < 4 {
			eVal = eVal*10 + int(name[j]-'0')
			j++
			eDigits++
		}
		eEnd := j
		k := j
		if k+1 < n && (name[k] == 'v' || name[k] == 'V') && isDigit(name[k+1]) {
			k += 2
			for k < n && isDigit(name[k]) {
				k++
			}
		}
		if k < n && isDigit(name[k]) {
			continue
		}
		ms := i
		if i > 0 {
			ms = i - 1
		}
		return ms, sVal, eVal, eEnd, true
	}
	return 0, 0, 0, 0, false
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func parseEpisodeName(p string, allowBare bool) episode {
	base := filepath.Base(p)
	ext := filepath.Ext(base)
	name := base[:len(base)-len(ext)]
	title := cleanTitle(name)
	found := episode{EpisodeFile: EpisodeFile{Path: p, Prefix: title}, title: title}
	if ms, sVal, eVal, eEnd, ok := matchSeasonEpisodeFast(name); ok {
		found.Season, found.HasSeason = sVal, true
		found.Prefix, found.Numbered = cleanTitle(name[:ms]), true
		found.Episode, found.tail = eVal, name[eEnd:]
		return found
	}
	for _, re := range []*regexp.Regexp{crossEpisode, explicitEpisode, chineseEpisode} {
		if re == chineseEpisode && !hasNonASCII(name) {
			continue
		}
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
	if strings.IndexByte(title, '[') >= 0 {
		title = releaseTag.ReplaceAllString(title, " ")
	}
	if !hasNonASCII(title) {
		var out strings.Builder
		out.Grow(len(title))
		space := false
		for i := 0; i < len(title); i++ {
			c := title[i]
			switch {
			case c >= 'A' && c <= 'Z':
				c += 'a' - 'A'
			case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			default:
				space = out.Len() != 0
				continue
			}
			if space {
				out.WriteByte(' ')
				space = false
			}
			out.WriteByte(c)
		}
		return out.String()
	}
	var out strings.Builder
	out.Grow(len(title))
	space := false
	for _, r := range title {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			space = out.Len() != 0
			continue
		}
		if space {
			out.WriteByte(' ')
			space = false
		}
		out.WriteRune(unicode.ToLower(r))
	}
	return out.String()
}

type preparedLang struct {
	want    string
	base    string
	hasDash bool
}

func preparePreferredLanguages(preferred []string) []preparedLang {
	if len(preferred) == 0 {
		return nil
	}
	out := make([]preparedLang, len(preferred))
	for i, p := range preferred {
		w := strings.ToLower(strings.TrimSpace(p))
		out[i] = preparedLang{
			want:    w,
			base:    LanguageCode(w),
			hasDash: strings.IndexByte(w, '-') >= 0,
		}
	}
	return out
}

func preparePriorityStrings(priority []string) []string {
	if len(priority) == 0 {
		return nil
	}
	out := make([]string, 0, len(priority))
	for _, p := range priority {
		if w := strings.ToLower(strings.TrimSpace(p)); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func rankPrepared(video episode, subs, unnumbered []episode, multipleSeasons bool, fuzzy map[string]string, prefs []preparedLang, priorities []string) []string {
	type match struct {
		path                        string
		quality, language, priority int
	}
	var resultBuf [8]match
	result := resultBuf[:0]
	for _, group := range [2][]episode{subs, unnumbered} {
		for _, sub := range group {
			quality := similarity(video, sub, multipleSeasons, fuzzy)
			if quality == 0 {
				continue
			}
			tail := sub.tail
			if tail == "" {
				tail = strings.TrimPrefix(sub.title, video.title)
			}
			lang := languageRankPrepared(tail, prefs)
			priority := 0
			if len(priorities) > 0 {
				name := strings.ToLower(filepath.Base(sub.Path))
				for _, word := range priorities {
					priority += strings.Count(name, word)
				}
			}
			result = append(result, match{sub.Path, quality, lang, priority})
		}
	}
	if len(result) == 0 {
		return nil
	}
	tier := 0
	for _, s := range result {
		// Exact titles and exact series matches may both be useful. Fuzzy
		// matches are only used when no direct match exists.
		tier = max(tier, min(s.quality, 2))
	}
	if len(result) > 1 {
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
	}
	paths := make([]string, 0, len(result))
	for _, match := range result {
		if match.quality >= tier {
			paths = append(paths, match.path)
		}
	}
	return paths
}

func languageRankPrepared(tail string, preferred []preparedLang) int {
	if len(preferred) == 0 || tail == "" {
		return 0
	}
	if !hasNonASCII(tail) {
		type span struct{ start, end int }
		var spanBuf [16]span
		spans := spanBuf[:0]
		var lowerBuf [64]byte
		lb := lowerBuf[:0]
		start := -1
		for i := 0; i <= len(tail); i++ {
			isAlnum := false
			var c byte
			if i < len(tail) {
				c = tail[i]
				if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
					isAlnum = true
				} else if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
					isAlnum = true
				}
			}
			if isAlnum {
				if start < 0 {
					start = len(lb)
				}
				lb = append(lb, c)
			} else if start >= 0 {
				spans = append(spans, span{start, len(lb)})
				start = -1
			}
		}
		if len(spans) == 0 {
			return 0
		}
		for index, pref := range preferred {
			for i, sp := range spans {
				w := lb[sp.start:sp.end]
				if string(w) == pref.want {
					return 2 * (len(preferred) - index)
				}
				if pref.hasDash && i+1 < len(spans) {
					w2 := lb[spans[i+1].start:spans[i+1].end]
					if len(w)+1+len(w2) == len(pref.want) && pref.want[len(w)] == '-' &&
						string(w) == pref.want[:len(w)] && string(w2) == pref.want[len(w)+1:] {
						return 2 * (len(preferred) - index)
					}
				}
				if pref.base != "" && !pref.hasDash {
					code := isoCodes[string(w)]
					if code == "" && len(w) > 0 {
						code = LanguageCode(string(w))
					}
					if code == pref.base {
						return 2*(len(preferred)-index) - 1
					}
				}
			}
		}
		return 0
	}
	words := titleWords(tail)
	if len(words) == 0 {
		return 0
	}
	for index, pref := range preferred {
		for i, word := range words {
			if word == pref.want || (pref.hasDash && i+1 < len(words) && len(word)+1+len(words[i+1]) == len(pref.want) && strings.HasPrefix(pref.want, word) && pref.want[len(word)] == '-' && strings.HasSuffix(pref.want, words[i+1])) {
				return 2 * (len(preferred) - index)
			}
			if pref.base != "" && !pref.hasDash && LanguageCode(word) == pref.base {
				return 2*(len(preferred)-index) - 1
			}
		}
	}
	return 0
}

func titleWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

func (m AutoFileMatcher) rank(video episode, subs, unnumbered []episode, multipleSeasons bool, fuzzy map[string]string) []string {
	return rankPrepared(video, subs, unnumbered, multipleSeasons, fuzzy, preparePreferredLanguages(m.PreferredLanguages), preparePriorityStrings(m.PriorityStrings))
}

func similarity(video, sub episode, multipleSeasons bool, fuzzy map[string]string) int {
	if video.Numbered && sub.Numbered {
		if video.Episode != sub.Episode ||
			(video.HasSeason && sub.HasSeason && video.Season != sub.Season) ||
			(video.HasSeason && !sub.HasSeason && multipleSeasons) {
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
	if len(preferred) == 0 {
		return 0
	}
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
	for len(a) > 0 && len(b) > 0 {
		ca, cb := a[0], b[0]
		if isDigit(ca) && isDigit(cb) {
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
		if ca < utf8.RuneSelf && cb < utf8.RuneSelf {
			if ca != cb {
				la, lb := ca, cb
				if la >= 'A' && la <= 'Z' {
					la += 'a' - 'A'
				}
				if lb >= 'A' && lb <= 'Z' {
					lb += 'a' - 'A'
				}
				if la != lb {
					return int(la) - int(lb)
				}
			}
			a, b = a[1:], b[1:]
			continue
		}
		ar, as := utf8.DecodeRuneInString(a)
		br, bs := utf8.DecodeRuneInString(b)
		if ar != br {
			if diff := unicode.ToLower(ar) - unicode.ToLower(br); diff != 0 {
				return int(diff)
			}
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
