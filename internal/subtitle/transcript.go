package subtitle

import (
	"cmp"
	"errors"
	"fmt"
	"html"
	"math"
	"path/filepath"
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
		strings.Contains(trimmed, "\n[Events]") || strings.Contains(trimmed, "\r[Events]") ||
		strings.HasPrefix(trimmed, "[Events]")
}

// nextSubtitleLine handles LF, CRLF and legacy Mac CR without copying the
// document. Bound the initial LF search so CR-only input stays linear too.
func nextSubtitleLine(s string) (line, rest string) {
	n := strings.IndexByte(s[:min(256, len(s))], '\n')
	if n < 0 {
		n = len(s)
		if n > 256 {
			for i := 0; i < n; i++ {
				if s[i] == '\r' || s[i] == '\n' {
					n = i
					break
				}
			}
		}
	}
	if cr := strings.IndexByte(s[:n], '\r'); cr >= 0 {
		n = cr
	}
	if n == len(s) {
		return s, ""
	}
	end := n + 1
	if s[n] == '\r' && end < len(s) && s[end] == '\n' {
		end++
	}
	return s[:n], s[end:]
}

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
	// Limit the hint for malformed input with many arrows but few actual cues.
	cues := make([]Cue, 0, min(strings.Count(doc, "-->"), len(doc)/16))
	var scratch strings.Builder
	for len(doc) > 0 {
		line, rest := nextSubtitleLine(doc)
		doc = rest
		first := strings.TrimSpace(line)
		if first == "" {
			continue
		}
		skip := isVTT && (strings.HasPrefix(first, "WEBVTT") || strings.HasPrefix(first, "NOTE") || strings.HasPrefix(first, "STYLE") || strings.HasPrefix(first, "REGION"))
		// A block can have identifiers or metadata before its first timing line.
		for !skip && len(doc) > 0 {
			if (len(line) >= 16 && line[13:16] == "-->") || strings.Contains(line, "-->") {
				break
			}
			line, doc = nextSubtitleLine(doc)
			if line == "" || strings.TrimSpace(line) == "" {
				line = ""
				break
			}
		}
		if len(doc) == 0 || line == "" {
			continue
		}
		timing := line
		body := doc
		size := 0
		for len(doc) > 0 {
			line, rest = nextSubtitleLine(doc)
			if line == "" || strings.TrimSpace(line) == "" {
				doc = rest
				break
			}
			size = len(body) - len(doc) + len(line)
			doc = rest
		}
		if skip || size == 0 {
			continue
		}
		start, end, ok := parseTiming(timing)
		if !ok {
			continue
		}
		raw := body[:size]
		var speaker string
		if isVTT {
			speaker = vttSpeaker(raw)
		}
		text := cleanCueText(raw, false, &scratch, len(document))
		if text != "" {
			cues = append(cues, Cue{StartMs: start, EndMs: end, Speaker: speaker, Text: text})
		}
	}
	return cues
}

// Regex \s in the timing and voice grammars denotes ASCII whitespace only.
func subtitleSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func parseTiming(line string) (int64, int64, bool) {
	if len(line) >= 29 && line[12:17] == " --> " && (len(line) == 29 || subtitleSpace(line[29])) {
		start, ok1 := fixedClock(line[:12])
		end, ok2 := fixedClock(line[17:29])
		if ok1 && ok2 {
			return start, end, end >= start
		}
	}
	left, right, ok := strings.Cut(line, "-->")
	if !ok || len(left) == 0 || len(right) == 0 || !subtitleSpace(left[len(left)-1]) || !subtitleSpace(right[0]) {
		return 0, 0, false
	}
	left = strings.Trim(left, " \t\r\n\f")
	if strings.IndexAny(left, " \t\r\n\f") >= 0 {
		return 0, 0, false
	}
	for len(right) > 0 && subtitleSpace(right[0]) {
		right = right[1:]
	}
	n := 0
	for n < len(right) && !subtitleSpace(right[n]) {
		n++
	}
	start, ok1 := parseClockMs(left)
	end, ok2 := parseClockMs(right[:n])
	return start, end, ok1 && ok2 && end >= start
}

// Most ASS columns (layer, margins and effect) have zero or one byte.
func assField(s string) (string, string) {
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}

func assTimeField(s string) (int64, string, bool) {
	// An ASS field cannot contain a comma, including its decimal separator.
	if len(s) >= 12 && s[11] == ',' && s[8] == '.' {
		if ms, ok := fixedClock(s[:11]); ok {
			return ms, s[12:], true
		}
	}
	if len(s) >= 11 && s[10] == ',' && s[7] == '.' {
		if ms, ok := fixedClock(s[:10]); ok {
			return ms, s[11:], true
		}
	}
	field, rest := assField(s)
	ms, ok := parseASSClockMs(strings.TrimSpace(field))
	return ms, rest, ok
}

// ParseASS parses SubStation Alpha (.ass / .ssa) dialogue events into cues,
// extracting the Actor/Name column as Cue.Speaker when present.
func ParseASS(document string) []Cue {
	doc := strings.TrimPrefix(document, "\uFEFF")
	inEvents := false
	startIdx, endIdx, nameIdx, textIdx := 1, 2, 4, 9
	formatLen := 10
	var cues []Cue
	var scratch strings.Builder
	for len(doc) > 0 {
		raw, rest := nextSubtitleLine(doc)
		doc = rest
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == ';' {
			continue
		}
		if line[0] == '[' && strings.HasSuffix(line, "]") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		if inEvents && strings.HasPrefix(line, "Format:") {
			formatLen = 0
			for field := range strings.SplitSeq(line[len("Format:"):], ",") {
				field = strings.TrimSpace(field)
				switch {
				case strings.EqualFold(field, "Start"):
					startIdx = formatLen
				case strings.EqualFold(field, "End"):
					endIdx = formatLen
				case strings.EqualFold(field, "Name"), strings.EqualFold(field, "Actor"):
					nameIdx = formatLen
				case strings.EqualFold(field, "Text"):
					textIdx = formatLen
				}
				formatLen++
			}
			continue
		}
		payload, ok := strings.CutPrefix(line, "Dialogue:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		// Only the final column may contain commas. Extract four fields
		// without allocating a slice for each event.
		var name, text string
		var startMs, endMs int64
		var ok1, ok2 bool
		last := max(formatLen-1, textIdx)
		if last == 9 && startIdx == 1 && endIdx == 2 && nameIdx == 4 && textIdx == 9 {
			_, payload = assField(payload)
			startMs, payload, ok1 = assTimeField(payload)
			endMs, payload, ok2 = assTimeField(payload)
			_, payload = assField(payload)
			name, payload = assField(payload)
			for range 4 {
				_, payload = assField(payload)
			}
			text = payload
		} else {
			for i := 0; i <= last && payload != ""; i++ {
				field := payload
				if i < last {
					field, payload = assField(payload)
				}
				if i == startIdx {
					startMs, ok1 = parseASSClockMs(strings.TrimSpace(field))
				}
				if i == endIdx {
					endMs, ok2 = parseASSClockMs(strings.TrimSpace(field))
				}
				if i == nameIdx {
					name = field
				}
				if i == textIdx {
					text = field
				}
			}
		}
		if !ok1 || !ok2 || endMs < startMs {
			continue
		}
		cleaned := cleanCueText(text, true, &scratch, len(document))
		if cleaned == "" {
			continue
		}
		if cues == nil {
			cues = make([]Cue, 0, min(strings.Count(document, "\n")+1, len(document)/16+1))
		}
		cues = append(cues, Cue{StartMs: startMs, EndMs: endMs, Speaker: strings.TrimSpace(name), Text: cleaned})
	}
	return cues
}

// fixedClock parses H[H]:MM:SS.xx[x]. The timing line and field parsers
// select permitted lengths and separators for each subtitle format.
func fixedClock(s string) (int64, bool) {
	var hours byte
	switch len(s) {
	case 10:
		if s[0]-'0' > 9 || s[1] != ':' {
			return 0, false
		}
		hours = s[0] - '0'
		s = s[2:]
	case 11, 12:
		if s[0]-'0' > 9 || s[1]-'0' > 9 || s[2] != ':' {
			return 0, false
		}
		hours = (s[0]-'0')*10 + s[1] - '0'
		s = s[3:]
	default:
		return 0, false
	}
	if s[2] != ':' || (s[5] != '.' && s[5] != ',') {
		return 0, false
	}
	m0, m1 := s[0]-'0', s[1]-'0'
	s0, s1 := s[3]-'0', s[4]-'0'
	f0, f1 := s[6]-'0', s[7]-'0'
	if m0 > 5 || m1 > 9 || s0 > 5 || s1 > 9 || f0 > 9 || f1 > 9 {
		return 0, false
	}
	ms := ((int64(hours)*60+int64(m0*10+m1))*60+int64(s0*10+s1))*1000 + int64(f0*10+f1)*10
	if len(s) == 9 {
		if s[8]-'0' > 9 {
			return 0, false
		}
		ms += int64(s[8] - '0')
	}
	return ms, true
}

func clockDigits(s string) (int64, bool) {
	if len(s) == 0 {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		d := s[i] - '0'
		if d > 9 || n > (math.MaxInt64-int64(d))/10 {
			return 0, false
		}
		n = n*10 + int64(d)
	}
	return n, true
}

func parseClockMs(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	first, rest, ok := strings.Cut(value, ":")
	if !ok {
		return 0, false
	}
	var hours int64
	if minutes, tail, found := strings.Cut(rest, ":"); found {
		hours, ok = clockDigits(first)
		if !ok {
			return 0, false
		}
		first, rest = minutes, tail
	}
	if len(first) > 2 || len(rest) < 4 || len(rest) > 6 || (rest[2] != '.' && rest[2] != ',') {
		return 0, false
	}
	mins, ok1 := clockDigits(first)
	secs, ok2 := clockDigits(rest[:2])
	millis, ok3 := clockDigits(rest[3:])
	if !ok1 || !ok2 || !ok3 || mins > 59 || secs > 59 {
		return 0, false
	}
	switch len(rest) {
	case 4:
		millis *= 100
	case 5:
		millis *= 10
	}
	return ((hours*60+mins)*60+secs)*1000 + millis, true
}

func parseASSClockMs(value string) (int64, bool) {
	// H:MM:SS.cc. Also accept the signed/variable-length fields and
	// truncated millisecond fractions used by legacy SSA tracks.
	if ms, ok := fixedClock(value); ok {
		return ms, true
	}
	h, rest, _ := strings.Cut(value, ":")
	m, rest, _ := strings.Cut(rest, ":")
	if strings.IndexByte(rest, ':') >= 0 {
		return 0, false
	}
	sec, frac, dot := strings.Cut(rest, ".")
	if !dot {
		sec, frac, _ = strings.Cut(rest, ",")
	}
	hours, err1 := strconv.ParseInt(h, 10, 64)
	mins, err2 := strconv.ParseInt(m, 10, 64)
	secs, err3 := strconv.ParseInt(sec, 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || mins > 59 || secs > 59 {
		return 0, false
	}
	var millis int64
	if frac != "" {
		digits := [3]byte{'0', '0', '0'}
		copy(digits[:], frac)
		var err error
		millis, err = strconv.ParseInt(string(digits[:]), 10, 64)
		if err != nil {
			return 0, false
		}
	}
	return ((hours*60+mins)*60+secs)*1000 + millis, true
}

// vttSpeaker finds the first voice tag, including class-qualified tags.
// Inspect the raw body before removing any formatting.
func vttSpeaker(raw string) string {
	for {
		i := strings.IndexByte(raw, '<')
		if i < 0 {
			return ""
		}
		raw = raw[i+1:]
		if len(raw) < 3 || (raw[0] != 'v' && raw[0] != 'V') {
			continue
		}
		n := 1
		if raw[n] == '.' {
			n++
			for n < len(raw) && !subtitleSpace(raw[n]) && raw[n] != '>' {
				n++
			}
			if n == len(raw) {
				return ""
			}
			if raw[n] == '>' {
				raw = raw[n+1:]
				continue
			}
			if n == 2 {
				continue
			}
		}
		if n >= len(raw) || !subtitleSpace(raw[n]) {
			continue
		}
		end := strings.IndexByte(raw[n:], '>')
		if end < 0 {
			return ""
		}
		if end > 1 && raw[n:n+end] != "\r\n" {
			speaker := raw[n+1 : n+end]
			if strings.IndexByte(speaker, '\r') >= 0 {
				speaker = normalizeLineBreaks(speaker, false, &strings.Builder{})
			}
			return strings.TrimSpace(html.UnescapeString(speaker))
		}
	}
}

// A builder is shared by all transformed spans in a document. Strings already
// returned by Builder.String remain immutable as later cues are appended.
func stripCueTags(raw string, i int, open, close byte, drawing bool, buf *strings.Builder) string {
	start, from := buf.Len(), 0
	for i >= 0 {
		end := strings.IndexByte(raw[i+1:], close)
		if end < 0 {
			break
		}
		end += i + 1
		if drawing {
			for k := i + 1; k+2 < end; k++ {
				if raw[k] == '\\' && raw[k+1] == 'p' && raw[k+2] >= '1' && raw[k+2] <= '9' {
					return ""
				}
			}
		}
		// An empty <> is literal text. Empty ASS overrides are removed.
		if open != '<' || end > i+1 {
			if from < i {
				buf.WriteString(raw[from:i])
			}
			from = end + 1
		}
		i = strings.IndexByte(raw[end+1:], open)
		if i >= 0 {
			i += end + 1
		}
	}
	if from == 0 {
		return raw
	}
	if from < len(raw) {
		buf.WriteString(raw[from:])
	}
	return buf.String()[start:]
}

func normalizeLineBreaks(raw string, ass bool, buf *strings.Builder) string {
	marker := byte('\r')
	if ass {
		marker = '\\'
	}
	start := buf.Len()
	from := 0
	for i := 0; i < len(raw); {
		n := strings.IndexByte(raw[i:], marker)
		if n < 0 {
			break
		}
		i += n + 1
		replacement := byte('\n')
		if ass {
			if i == len(raw) {
				break
			}
			switch raw[i] {
			case 'N', 'n':
			case 'h':
				replacement = ' '
			default:
				continue
			}
		}
		buf.WriteString(raw[from : i-1])
		buf.WriteByte(replacement)
		if ass || (i < len(raw) && raw[i] == '\n') {
			i++
		}
		from = i
	}
	if from == 0 {
		return raw
	}
	buf.WriteString(raw[from:])
	return buf.String()[start:]
}

func cleanCueText(raw string, ass bool, buf *strings.Builder, docSize int) string {
	br := byte('\r')
	if ass {
		br = '\\'
	}
	override := strings.IndexByte(raw, '{')
	tag := strings.IndexByte(raw, '<')
	hasBreak := strings.IndexByte(raw, br) >= 0
	if override >= 0 || tag >= 0 || hasBreak {
		// Start a fresh chunk instead of copying the preceding cues on growth.
		if buf.Cap()-buf.Len() < len(raw)*2 {
			buf.Reset()
			buf.Grow(min(docSize/2, 1<<20))
		}
		if !ass && hasBreak {
			raw = normalizeLineBreaks(raw, false, buf)
			if override >= 0 {
				override = strings.IndexByte(raw, '{')
			}
		}
		if override >= 0 {
			raw = stripCueTags(raw, override, '{', '}', ass, buf)
		}
		if ass && hasBreak {
			raw = normalizeLineBreaks(raw, true, buf)
		}
		if tag >= 0 {
			if override >= 0 || hasBreak {
				tag = strings.IndexByte(raw, '<')
			}
			raw = stripCueTags(raw, tag, '<', '>', false, buf)
		}
	}
	if strings.IndexByte(raw, '&') >= 0 {
		raw = html.UnescapeString(raw)
	}
	raw = strings.TrimSpace(raw)
	if strings.IndexByte(raw, '\n') < 0 {
		return raw
	}
	return trimCueLines(raw, buf)
}

// Defer copying until a line actually needs trimming or removal.
func trimCueLines(raw string, buf *strings.Builder) string {
	start, from, pos := buf.Len(), 0, 0
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) != len(line) || line == "" {
			buf.WriteString(raw[from:pos])
			buf.WriteString(trimmed)
			from = pos + len(line)
			if trimmed == "" {
				from++
			}
		}
		pos += len(line) + 1
	}
	if from == 0 {
		return raw
	}
	buf.WriteString(raw[from:])
	return buf.String()[start:]
}

func normalizeCues(in []Cue) []Cue {
	if len(in) == 0 {
		return nil
	}
	// The parsers transfer ownership of the cue slice to normalization.
	compare := func(a, b Cue) int {
		if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
			return c
		}
		return cmp.Compare(a.EndMs, b.EndMs)
	}
	if !slices.IsSortedFunc(in, compare) {
		slices.SortStableFunc(in, compare)
	}

	// Deduplicate rolling YouTube-style cues where identical text repeats consecutively with overlapping times.
	out := in[:0]
	for _, cue := range in {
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
	clear(in[len(out):])
	var ids strings.Builder
	ids.Grow(len(out) * 8)
	var digits [20]byte
	for i := range out {
		start := ids.Len()
		ids.WriteString("cue-")
		ids.Write(strconv.AppendInt(digits[:0], int64(i), 10))
		out[i].ID = ids.String()[start:]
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
	// When lowercasing changes UTF-8 widths, match using Unicode simple
	// folding and advance through the original by rune count, not byte count.
	remap := len(lowerText) != len(text)
	if remap {
		if !utf8.ValidString(needle) {
			return []HighlightPart{{Text: text}}
		}
		lowerText = strings.Map(foldRune, text)
		lowerNeedle = strings.Map(foldRune, needle)
	}
	matches := strings.Count(lowerText, lowerNeedle)
	if matches == 0 {
		return []HighlightPart{{Text: text}}
	}
	parts := make([]HighlightPart, 0, 2*matches+1)
	for range matches {
		i := strings.Index(lowerText, lowerNeedle)
		start, end := i, i+len(lowerNeedle)
		if remap {
			start = originalWidth(text, lowerText[:i])
			end = start + originalWidth(text[start:], lowerNeedle)
		}
		if start > 0 {
			parts = append(parts, HighlightPart{Text: text[:start]})
		}
		parts = append(parts, HighlightPart{Text: text[start:end], Match: true})
		text, lowerText = text[end:], lowerText[i+len(lowerNeedle):]
	}
	if text != "" {
		parts = append(parts, HighlightPart{Text: text})
	}
	return parts
}

// SimpleFold cycles through a rune's equivalence class in ascending order.
func foldRune(r rune) rune {
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return next
		}
		r = next
	}
}

func originalWidth(text, folded string) int {
	n := 0
	for range folded {
		_, width := utf8.DecodeRuneInString(text[n:])
		n += width
	}
	return n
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
	if r < 128 {
		return false
	}
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isWordRune(r rune) bool {
	if r < 128 {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Mn, r)
}

// WordsForCue interpolates word- or CJK-character-level karaoke timings across a cue's
// time span, matching VidBee's transcript-karaoke.ts tokenization rules.
func WordsForCue(cue Cue) []TimedWord {
	if strings.TrimSpace(cue.Text) == "" {
		return nil
	}
	text := cue.Text
	if !utf8.ValidString(text) {
		text = string([]rune(text))
	}
	// Keep token text as slices of the original, and store cumulative rune
	// weights in EndMs until the total is known for interpolation.
	words := make([]TimedWord, 0, strings.Count(text, " ")+1)
	spanStart := 0
	var weight int64
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		i += size
		if unicode.IsSpace(r) {
			if r == '\n' {
				words = append(words, TimedWord{Text: text[spanStart:i], EndMs: weight})
				spanStart = i
			}
			continue
		}
		weight++
		if !isCJKScript(r) && isWordRune(r) {
			for i < len(text) {
				cur, w := utf8.DecodeRuneInString(text[i:])
				if isCJKScript(cur) {
					break
				}
				if !isWordRune(cur) {
					if cur != '\'' && cur != '’' && cur != '-' {
						break
					}
					next, _ := utf8.DecodeRuneInString(text[i+w:])
					if !isWordRune(next) || isCJKScript(next) {
						break
					}
				}
				i += w
				weight++
			}
		}
		// Attach punctuation to the preceding word or CJK glyph.
		for i < len(text) {
			cur, w := utf8.DecodeRuneInString(text[i:])
			if unicode.IsSpace(cur) || isWordRune(cur) || isCJKScript(cur) {
				break
			}
			i += w
			weight++
		}
		words = append(words, TimedWord{Text: text[spanStart:i], EndMs: weight})
		spanStart = i
	}
	if weight == 0 {
		return nil
	}
	duration := max(int64(1), cue.EndMs-cue.StartMs)
	start, previous := cue.StartMs, int64(0)
	for i := range words {
		total := words[i].EndMs
		end := cue.StartMs + int64(math.Round(float64(total)/float64(weight)*float64(duration)))
		words[i].StartMs, words[i].EndMs = start, end
		if total > previous && end <= start {
			words[i].EndMs = start + 1
		}
		start, previous = end, total
	}
	return words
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

// CaptionLanguageFamily normalizes a language tag (e.g. "zh-CN", "auto-en_US", "asr-zh") to its base family ("zh", "en").
func CaptionLanguageFamily(lang string) string {
	s := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(lang, "_", "-")))
	for _, prefix := range []string{"ai-", "asr-", "auto-", "automatic-"} {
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
