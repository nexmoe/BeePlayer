package subtitle

import (
	"cmp"
	"errors"
	"fmt"
	"html"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrBitmapSubtitle indicates a subtitle track uses bitmap images (PGS, VobSub, etc.)
// that cannot be represented as text cues.
var ErrBitmapSubtitle = errors.New("bitmap subtitle track cannot be displayed as text")

// Cue is a single timed transcript/caption entry parsed from a subtitle track.
type Cue struct {
	ID      string
	StartMs int64
	EndMs   int64
	Speaker string
	Text    string
}

// TimedWord is a single tokenized word or CJK glyph with interpolated or native timestamps.
type TimedWord struct {
	StartMs int64
	EndMs   int64
	Text    string
}

// HighlightPart is a plain or matched substring returned by SplitHighlightedParts.
type HighlightPart struct {
	Text  string
	Match bool
}

// IsTextSubtitleCodec reports whether codec is a text-based subtitle format rather than
// an image/bitmap subtitle codec (such as Blu-ray PGS or DVD VobSub).
func IsTextSubtitleCodec(codec string) bool {
	c := strings.ToLower(strings.TrimSpace(codec))
	if c == "" {
		return true
	}
	switch c {
	case "hdmv_pgs_subtitle", "pgssub", "pgs",
		"dvd_subtitle", "dvdsub", "vobsub",
		"dvb_subtitle", "dvbsub",
		"xsub", "dvb_teletext":
		return false
	}
	if strings.Contains(c, "pgs") || strings.Contains(c, "vobsub") || strings.Contains(c, "dvd_sub") {
		return false
	}
	return true
}

// ParseTranscript decodes subtitle bytes (supporting UTF-8, UTF-16, and legacy codepages)
// and parses SRT, WebVTT, or ASS/SSA into normalized, chronologically sorted cues.
func ParseTranscript(data []byte, filenameOrExt, codepage string, preferredLangs ...string) ([]Cue, error) {
	if len(data) == 0 {
		return nil, nil
	}
	decoded := data
	if !utf8.Valid(data) || bytesHasBOMOrNUL(data) || (strings.TrimSpace(codepage) != "" && !strings.EqualFold(strings.TrimSpace(codepage), "auto") && !strings.EqualFold(strings.TrimSpace(codepage), "utf-8") && !strings.EqualFold(strings.TrimSpace(codepage), "utf8")) {
		if d, err := Decode(data, codepage, preferredLangs...); err == nil {
			decoded = d
		}
	}
	text := strings.TrimPrefix(string(decoded), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	ext := strings.ToLower(filepath.Ext(filenameOrExt))
	trimmed := strings.TrimSpace(text)

	var cues []Cue
	switch {
	case ext == ".ass" || ext == ".ssa" || isASSContent(trimmed):
		cues = ParseASS(text)
	case ext == ".vtt" || strings.HasPrefix(trimmed, "WEBVTT"):
		cues = ParseVTT(text)
	default:
		cues = ParseSRT(text)
		if len(cues) == 0 && strings.Contains(text, "Dialogue:") {
			cues = ParseASS(text)
		}
	}

	return normalizeCues(cues), nil
}

func bytesHasBOMOrNUL(data []byte) bool {
	if len(data) >= 3 && data[0] == 0xef && data[1] == 0xbb && data[2] == 0xbf {
		return true
	}
	if len(data) >= 2 && ((data[0] == 0xff && data[1] == 0xfe) || (data[0] == 0xfe && data[1] == 0xff)) {
		return true
	}
	for _, b := range data[:min(len(data), 4096)] {
		if b == 0 {
			return true
		}
	}
	return false
}

func isASSContent(trimmed string) bool {
	return strings.HasPrefix(trimmed, "[Script Info]") ||
		strings.Contains(trimmed, "\n[Events]") ||
		strings.HasPrefix(trimmed, "[Events]")
}

var (
	reArrowTiming   = regexp.MustCompile(`^\s*(\S+)\s+-->\s+(\S+)`)
	reVTTVoiceTag   = regexp.MustCompile(`(?i)<v(?:\.[^>\s]+)*\s+([^>]+)>`)
	reHTMLOrVTTTag  = regexp.MustCompile(`<[^>]+>`)
	reASSOverride   = regexp.MustCompile(`\{[^}]*\}`)
	reASSDrawingTag = regexp.MustCompile(`\{[^}]*\\p[1-9][^}]*\}`)
	reTrailingClock = regexp.MustCompile(`^(?:(\d+):)?(\d{1,2}):(\d{2})[.,](\d{1,3})$`)
)

// ParseSRT parses SubRip (.srt) text into cues.
func ParseSRT(document string) []Cue {
	return parseTimedBlocks(document, false)
}

// ParseVTT parses WebVTT (.vtt) text into cues, preserving <v Speaker> tags.
func ParseVTT(document string) []Cue {
	return parseTimedBlocks(document, true)
}

func parseTimedBlocks(document string, isVTT bool) []Cue {
	doc := strings.TrimPrefix(document, "\uFEFF")
	doc = strings.ReplaceAll(doc, "\r\n", "\n")
	doc = strings.ReplaceAll(doc, "\r", "\n")

	rawLines := strings.Split(doc, "\n")
	var blocks [][]string
	var cur []string
	for _, line := range rawLines {
		if strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		blocks = append(blocks, cur)
	}

	cues := make([]Cue, 0, len(blocks))
	for _, lines := range blocks {
		if len(lines) == 0 {
			continue
		}
		first := strings.TrimSpace(lines[0])
		if isVTT && (strings.HasPrefix(first, "WEBVTT") || strings.HasPrefix(first, "NOTE") || strings.HasPrefix(first, "STYLE") || strings.HasPrefix(first, "REGION")) {
			continue
		}
		arrowIdx := -1
		for i, l := range lines {
			if strings.Contains(l, "-->") {
				arrowIdx = i
				break
			}
		}
		if arrowIdx < 0 || arrowIdx+1 >= len(lines) {
			continue
		}
		m := reArrowTiming.FindStringSubmatch(lines[arrowIdx])
		if len(m) < 3 {
			continue
		}
		startMs, ok1 := parseClockMs(m[1])
		endMs, ok2 := parseClockMs(m[2])
		if !ok1 || !ok2 || endMs < startMs {
			continue
		}
		rawBody := strings.Join(lines[arrowIdx+1:], "\n")
		speaker := ""
		if isVTT {
			if vm := reVTTVoiceTag.FindStringSubmatch(rawBody); len(vm) >= 2 {
				speaker = strings.TrimSpace(html.UnescapeString(vm[1]))
			}
		}
		cleaned := cleanSubtitleBody(rawBody)
		if cleaned == "" {
			continue
		}
		cues = append(cues, Cue{
			StartMs: startMs,
			EndMs:   endMs,
			Speaker: speaker,
			Text:    cleaned,
		})
	}
	return cues
}

// ParseASS parses SubStation Alpha (.ass / .ssa) dialogue events into cues,
// extracting the Actor/Name column as Cue.Speaker when present.
func ParseASS(document string) []Cue {
	doc := strings.TrimPrefix(document, "\uFEFF")
	doc = strings.ReplaceAll(doc, "\r\n", "\n")
	doc = strings.ReplaceAll(doc, "\r", "\n")

	lines := strings.Split(doc, "\n")
	inEvents := false
	startIdx, endIdx, nameIdx, textIdx := 1, 2, 4, 9
	formatLen := 10

	var cues []Cue
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		if strings.HasPrefix(line, "Format:") && inEvents {
			fields := strings.Split(strings.TrimSpace(strings.TrimPrefix(line, "Format:")), ",")
			formatLen = len(fields)
			for i, f := range fields {
				switch strings.ToLower(strings.TrimSpace(f)) {
				case "start":
					startIdx = i
				case "end":
					endIdx = i
				case "name", "actor":
					nameIdx = i
				case "text":
					textIdx = i
				}
			}
			continue
		}
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "Dialogue:"))
		parts := strings.SplitN(payload, ",", max(formatLen, textIdx+1))
		if len(parts) <= textIdx || len(parts) <= startIdx || len(parts) <= endIdx {
			continue
		}
		startMs, ok1 := parseASSClockMs(strings.TrimSpace(parts[startIdx]))
		endMs, ok2 := parseASSClockMs(strings.TrimSpace(parts[endIdx]))
		if !ok1 || !ok2 || endMs < startMs {
			continue
		}
		rawText := parts[textIdx]
		if reASSDrawingTag.MatchString(rawText) {
			continue
		}
		speaker := ""
		if nameIdx >= 0 && nameIdx < len(parts) {
			speaker = strings.TrimSpace(parts[nameIdx])
		}
		cleaned := cleanASSText(rawText)
		if cleaned == "" {
			continue
		}
		cues = append(cues, Cue{
			StartMs: startMs,
			EndMs:   endMs,
			Speaker: speaker,
			Text:    cleaned,
		})
	}
	return cues
}

func parseClockMs(value string) (int64, bool) {
	m := reTrailingClock.FindStringSubmatch(strings.TrimSpace(value))
	if len(m) < 5 {
		return 0, false
	}
	var hours int64
	if m[1] != "" {
		h, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, false
		}
		hours = h
	}
	mins, err1 := strconv.ParseInt(m[2], 10, 64)
	secs, err2 := strconv.ParseInt(m[3], 10, 64)
	fracStr := m[4]
	for len(fracStr) < 3 {
		fracStr += "0"
	}
	millis, err3 := strconv.ParseInt(fracStr[:3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || mins > 59 || secs > 59 {
		return 0, false
	}
	return ((hours*60+mins)*60+secs)*1000 + millis, true
}

func parseASSClockMs(value string) (int64, bool) {
	// H:MM:SS.cc (centiseconds)
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return 0, false
	}
	hours, err1 := strconv.ParseInt(parts[0], 10, 64)
	mins, err2 := strconv.ParseInt(parts[1], 10, 64)
	secPart, fracPart, hasDot := strings.Cut(parts[2], ".")
	if !hasDot {
		secPart, fracPart, _ = strings.Cut(parts[2], ",")
	}
	secs, err3 := strconv.ParseInt(secPart, 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || mins > 59 || secs > 59 {
		return 0, false
	}
	var millis int64
	if fracPart != "" {
		for len(fracPart) < 3 {
			fracPart += "0"
		}
		m, err := strconv.ParseInt(fracPart[:3], 10, 64)
		if err != nil {
			return 0, false
		}
		millis = m
	}
	return ((hours*60+mins)*60+secs)*1000 + millis, true
}

func cleanSubtitleBody(raw string) string {
	s := reASSOverride.ReplaceAllString(raw, "")
	s = reHTMLOrVTTTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return cleanLines(s)
}

func cleanASSText(raw string) string {
	s := reASSOverride.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, `\N`, "\n")
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\h`, " ")
	s = reHTMLOrVTTTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return cleanLines(s)
}

func cleanLines(raw string) string {
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func normalizeCues(in []Cue) []Cue {
	if len(in) == 0 {
		return nil
	}
	sorted := slices.Clone(in)
	slices.SortStableFunc(sorted, func(a, b Cue) int {
		if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
			return c
		}
		return cmp.Compare(a.EndMs, b.EndMs)
	})

	// Deduplicate rolling YouTube-style cues where identical text repeats consecutively with overlapping times.
	out := make([]Cue, 0, len(sorted))
	for _, cue := range sorted {
		if cue.Text == "" {
			continue
		}
		if cue.EndMs < cue.StartMs {
			cue.EndMs = cue.StartMs
		}
		if n := len(out); n > 0 {
			prev := &out[n-1]
			if prev.Text == cue.Text && prev.Speaker == cue.Speaker && cue.StartMs <= prev.EndMs+50 {
				if cue.EndMs > prev.EndMs {
					prev.EndMs = cue.EndMs
				}
				continue
			}
		}
		out = append(out, cue)
	}
	for i := range out {
		out[i].ID = fmt.Sprintf("cue-%d", i)
	}
	return out
}

// AlignBilingualCues maps each primary cue ID to the secondary subtitle text
// with the strongest time overlap, matching VidBee's alignSubtitleCues algorithm.
func AlignBilingualCues(primary, secondary []Cue) map[string]string {
	if len(primary) == 0 || len(secondary) == 0 {
		return nil
	}
	type indexedCue struct {
		cue   Cue
		index int
	}
	rows := make([]indexedCue, len(primary))
	for i, c := range primary {
		rows[i] = indexedCue{cue: c, index: i}
	}
	slices.SortStableFunc(rows, func(a, b indexedCue) int {
		return cmp.Compare(a.cue.StartMs, b.cue.StartMs)
	})

	secSorted := slices.Clone(secondary)
	slices.SortStableFunc(secSorted, func(a, b Cue) int {
		return cmp.Compare(a.StartMs, b.StartMs)
	})

	buckets := make([][]string, len(primary))
	first := 0
	for _, sc := range secSorted {
		trimmed := strings.TrimSpace(sc.Text)
		if trimmed == "" {
			continue
		}
		for first < len(rows) && rows[first].cue.EndMs <= sc.StartMs {
			first++
		}
		best := -1
		var overlap int64
		for i := first; i < len(rows); i++ {
			row := rows[i]
			if row.cue.StartMs >= sc.EndMs {
				break
			}
			shared := min(row.cue.EndMs, sc.EndMs) - max(row.cue.StartMs, sc.StartMs)
			if shared > overlap {
				best = row.index
				overlap = shared
			}
		}
		if best >= 0 {
			b := buckets[best]
			if len(b) == 0 || b[len(b)-1] != trimmed {
				buckets[best] = append(b, trimmed)
			}
		}
	}

	out := make(map[string]string, len(primary))
	for i, lines := range buckets {
		if len(lines) > 0 {
			out[primary[i].ID] = strings.Join(lines, "\n")
		}
	}
	return out
}

// CueIndexAtTime returns the index of the cue active at timeMs, or the next upcoming
// cue if timeMs falls in a gap, matching VidBee's segmentIndexAtTime behavior.
func CueIndexAtTime(cues []Cue, timeMs int64) int {
	if len(cues) == 0 || timeMs < 0 {
		return -1
	}
	low, high := 0, len(cues)-1
	lastStarted := -1
	for low <= high {
		mid := (low + high) / 2
		if cues[mid].StartMs <= timeMs {
			lastStarted = mid
			low = mid + 1
		} else {
			high = mid - 1
		}
	}
	if lastStarted >= 0 && timeMs < cues[lastStarted].EndMs {
		return lastStarted
	}
	if upcoming := lastStarted + 1; upcoming < len(cues) {
		return upcoming
	}
	return -1
}

// MatchesTranscriptQuery reports whether query matches cue text, secondary text, or speaker.
func MatchesTranscriptQuery(query, text, secondaryText, speaker string) bool {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return true
	}
	if strings.Contains(strings.ToLower(text), needle) {
		return true
	}
	if secondaryText != "" && strings.Contains(strings.ToLower(secondaryText), needle) {
		return true
	}
	if speaker != "" && strings.Contains(strings.ToLower(speaker), needle) {
		return true
	}
	return false
}

// SplitHighlightedParts splits text into plain and case-insensitive matched runs for query.
func SplitHighlightedParts(text, query string) []HighlightPart {
	needle := strings.TrimSpace(query)
	if needle == "" || text == "" {
		return []HighlightPart{{Text: text, Match: false}}
	}
	lowerText := strings.ToLower(text)
	lowerNeedle := strings.ToLower(needle)
	// Fast path when byte lengths match (true for ASCII and almost all UTF-8).
	if len(lowerText) == len(text) {
		var parts []HighlightPart
		pos := 0
		for {
			idx := strings.Index(lowerText[pos:], lowerNeedle)
			if idx < 0 {
				if pos < len(text) {
					parts = append(parts, HighlightPart{Text: text[pos:], Match: false})
				}
				break
			}
			if idx > 0 {
				parts = append(parts, HighlightPart{Text: text[pos : pos+idx], Match: false})
			}
			end := pos + idx + len(lowerNeedle)
			parts = append(parts, HighlightPart{Text: text[pos+idx : end], Match: true})
			pos = end
		}
		if len(parts) == 0 {
			return []HighlightPart{{Text: text, Match: false}}
		}
		return parts
	}
	// Rune-safe fallback for rare Unicode case-fold byte length changes (e.g. İ / ß).
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(needle))
	if err != nil {
		return []HighlightPart{{Text: text, Match: false}}
	}
	locs := re.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return []HighlightPart{{Text: text, Match: false}}
	}
	parts := make([]HighlightPart, 0, len(locs)*2+1)
	pos := 0
	for _, loc := range locs {
		if loc[0] > pos {
			parts = append(parts, HighlightPart{Text: text[pos:loc[0]], Match: false})
		}
		parts = append(parts, HighlightPart{Text: text[loc[0]:loc[1]], Match: true})
		pos = loc[1]
	}
	if pos < len(text) {
		parts = append(parts, HighlightPart{Text: text[pos:], Match: false})
	}
	return parts
}

// FormatTranscriptClock formats milliseconds as M:SS (or H:MM:SS when >= 1 hour),
// matching VidBee's formatClock readout.
func FormatTranscriptClock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSec := ms / 1000
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// SpeakerInitials builds a 1-2 character uppercase avatar monogram from a speaker display name,
// matching VidBee's speakerInitials.
func SpeakerInitials(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "?"
	}
	fields := strings.Fields(trimmed)
	if len(fields) >= 2 {
		r1, _ := utf8.DecodeRuneInString(fields[0])
		r2, _ := utf8.DecodeRuneInString(fields[1])
		return strings.ToUpper(string([]rune{r1, r2}))
	}
	runes := []rune(trimmed)
	if len(runes) > 2 {
		runes = runes[:2]
	}
	return strings.ToUpper(string(runes))
}

func isCJKScript(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Mn, r)
}

// WordsForCue interpolates word- or CJK-character-level karaoke timings across a cue's
// time span, matching VidBee's transcript-karaoke.ts tokenization rules.
func WordsForCue(cue Cue) []TimedWord {
	if strings.TrimSpace(cue.Text) == "" {
		return nil
	}
	type rawToken struct {
		text   string
		weight int
	}
	runes := []rune(cue.Text)
	var tokens []rawToken
	var pendingGap bool

	for i := 0; i < len(runes); {
		r := runes[i]
		if unicode.IsSpace(r) {
			if r == '\n' {
				tokens = append(tokens, rawToken{text: "\n", weight: 0})
				pendingGap = false
			} else {
				pendingGap = true
			}
			i++
			continue
		}
		start := i
		if isCJKScript(r) {
			i++
			// Attach immediately following punctuation to the CJK character.
			for i < len(runes) && !unicode.IsSpace(runes[i]) && !isWordRune(runes[i]) && !isCJKScript(runes[i]) {
				i++
			}
		} else if isWordRune(r) {
			i++
			for i < len(runes) {
				cur := runes[i]
				if isCJKScript(cur) {
					break
				}
				if isWordRune(cur) {
					i++
					continue
				}
				if (cur == '\'' || cur == '’' || cur == '-') && i+1 < len(runes) && isWordRune(runes[i+1]) && !isCJKScript(runes[i+1]) {
					i++
					continue
				}
				break
			}
			// Attach trailing punctuation (e.g. "word," or "end.").
			for i < len(runes) && !unicode.IsSpace(runes[i]) && !isWordRune(runes[i]) && !isCJKScript(runes[i]) {
				i++
			}
		} else {
			i++
			for i < len(runes) && !unicode.IsSpace(runes[i]) && !isWordRune(runes[i]) && !isCJKScript(runes[i]) {
				i++
			}
		}
		val := string(runes[start:i])
		if pendingGap && len(tokens) > 0 && tokens[len(tokens)-1].text != "\n" {
			val = " " + val
		}
		pendingGap = false
		tokens = append(tokens, rawToken{text: val, weight: i - start})
	}

	totalWeight := 0
	for _, t := range tokens {
		totalWeight += t.weight
	}
	if totalWeight == 0 {
		return nil
	}
	duration := max(int64(1), cue.EndMs-cue.StartMs)
	seen := 0
	out := make([]TimedWord, 0, len(tokens))
	for _, t := range tokens {
		if t.weight == 0 {
			// Preserve explicit line break with zero duration at current offset.
			curMs := cue.StartMs + int64(math.Round(float64(seen)/float64(totalWeight)*float64(duration)))
			out = append(out, TimedWord{StartMs: curMs, EndMs: curMs, Text: t.text})
			continue
		}
		sMs := cue.StartMs + int64(math.Round(float64(seen)/float64(totalWeight)*float64(duration)))
		seen += t.weight
		eMs := cue.StartMs + int64(math.Round(float64(seen)/float64(totalWeight)*float64(duration)))
		if eMs <= sMs {
			eMs = sMs + 1
		}
		out = append(out, TimedWord{StartMs: sMs, EndMs: eMs, Text: t.text})
	}
	return out
}

// ActiveWordIndex returns the index of the most recently started spoken word at currentMs.
func ActiveWordIndex(words []TimedWord, currentMs int64) int {
	last := -1
	for i, w := range words {
		if w.Text == "\n" {
			continue
		}
		if w.StartMs <= currentMs {
			last = i
		}
	}
	return last
}

// SeekSecondsForWord returns the seek timestamp in seconds slightly inside the word
// so rounding does not land on the previous token.
func SeekSecondsForWord(w TimedWord) float64 {
	inner := w.StartMs
	if w.EndMs > w.StartMs+1 {
		inner = w.StartMs + 1
	}
	return float64(inner) / 1000.0
}

// CaptionLanguageFamily normalizes a language tag (e.g. "zh-CN", "auto-en_US") to its base family ("zh", "en").
func CaptionLanguageFamily(lang string) string {
	s := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(lang, "_", "-")))
	for _, prefix := range []string{"ai-", "auto-", "automatic-"} {
		s = strings.TrimPrefix(s, prefix)
	}
	if family, _, ok := strings.Cut(s, "-"); ok {
		s = family
	}
	if code := LanguageCode(s); code != "" {
		return code
	}
	return s
}
