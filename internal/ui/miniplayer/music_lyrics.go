package miniplayer

import (
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

var (
	lrcLineTag = regexp.MustCompile(`^\[([^\]]+)\]`)
	lrcWordTag = regexp.MustCompile(`<(\d+:\d{2}(?:[.:]\d{1,3})?)>`)
	yrcLineTag = regexp.MustCompile(`^\[(\d+),(\d+)\](.*)$`)
	yrcWordTag = regexp.MustCompile(`\((\d+),(\d+),\d+\)`)
)

const (
	storedTranslationMarker = "[neomusic:translation]"
	minInterludeGapMs       = 4000
	translationToleranceMs  = 50
)

func musicTextFromCues(cues, secondary []subtitle.Cue) musicTextDocument {
	var aligned map[string]string
	if len(secondary) > 0 {
		aligned = subtitle.AlignBilingualCues(cues, secondary)
	}
	rows := make([]musicTextRow, 0, len(cues))
	for _, cue := range cues {
		text := strings.TrimSpace(cue.Text)
		if text == "" {
			continue
		}
		var translation string
		if aligned != nil {
			translation = strings.TrimSpace(aligned[cue.ID])
		}
		if translation == "" {
			if primary, secondaryLine, ok := splitBilingualSubtitleCue(text); ok {
				text = primary
				translation = secondaryLine
			}
		}
		rows = append(rows, musicTextRow{
			text:        text,
			translation: translation,
			speaker:     strings.TrimSpace(cue.Speaker),
			start:       cue.StartMs,
			end:         cue.EndMs,
		})
	}
	return musicTextDocument{rows: rows, timed: true, captions: true}
}

// splitBilingualSubtitleCue separates a 2-line subtitle cue into primary + translation
// only when the two lines appear to be in different scripts (e.g. Latin + CJK).
func splitBilingualSubtitleCue(text string) (string, string, bool) {
	lines := strings.Split(text, "\n")
	if len(lines) != 2 {
		return "", "", false
	}
	a, b := strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
	if a == "" || b == "" || a == b {
		return "", "", false
	}
	hasCJK := func(s string) bool {
		for _, r := range s {
			if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
				return true
			}
		}
		return false
	}
	if hasCJK(a) == hasCJK(b) {
		return "", "", false
	}
	return a, b, true
}

func parseEmbeddedMusicText(text string) musicTextDocument {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	if strings.HasPrefix(text, "<") {
		if document, err := parseTTML(text); err == nil && len(document.rows) != 0 {
			return document
		}
	}
	return parseLRC(text)
}

func parseLRC(text string) musicTextDocument {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if idx := strings.Index(text, storedTranslationMarker); idx >= 0 {
		orig := strings.TrimSpace(text[:idx])
		trans := strings.TrimSpace(text[idx+len(storedTranslationMarker):])
		baseDoc := parseLRCSingle(orig)
		transDoc := parseLRCSingle(trans)
		if baseDoc.timed && transDoc.timed && len(transDoc.rows) > 0 {
			baseDoc.rows = attachTranslations(baseDoc.rows, transDoc.rows, 1000)
		}
		return baseDoc
	}
	return parseLRCSingle(text)
}

func parseLRCSingle(text string) musicTextDocument {
	type parsedToken struct {
		stamps       []int64
		body         string
		words        []subtitle.TimedWord
		metadataOnly bool
		offsetMs     int64
		hasOffset    bool
		isYRC        bool
		yrcEnd       int64
	}

	rawLines := strings.Split(text, "\n")
	tokens := make([]parsedToken, 0, len(rawLines))
	for _, raw := range rawLines {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
		if line == "" {
			tokens = append(tokens, parsedToken{})
			continue
		}
		if structured, ok := parseStructuredCreditJSON(line); ok {
			tokens = append(tokens, parsedToken{body: structured, metadataOnly: structured == ""})
			continue
		}
		// NetEase YRC line: [startMs,durMs](wordStartMs,wordDurMs,0)word... or [startMs,durMs]text
		if yrcMatch := yrcLineTag.FindStringSubmatch(line); yrcMatch != nil {
			startMs, err1 := strconv.ParseInt(yrcMatch[1], 10, 64)
			durMs, err2 := strconv.ParseInt(yrcMatch[2], 10, 64)
			if err1 == nil && err2 == nil && startMs >= 0 && durMs >= 0 {
				if body, words, ok := parseYRCWords(yrcMatch[3], startMs, durMs); ok {
					tokens = append(tokens, parsedToken{
						stamps: []int64{startMs},
						body:   body,
						words:  words,
						isYRC:  true,
						yrcEnd: startMs + durMs,
					})
					continue
				}
				plainYRC := strings.TrimSpace(yrcWordTag.ReplaceAllString(yrcMatch[3], ""))
				if !strings.Contains(yrcMatch[3], "(") {
					tokens = append(tokens, parsedToken{
						stamps: []int64{startMs},
						body:   plainYRC,
						isYRC:  true,
						yrcEnd: startMs + durMs,
					})
					continue
				}
			}
		}

		var tok parsedToken
		for {
			match := lrcLineTag.FindStringSubmatch(line)
			if match == nil {
				break
			}
			if stamp, ok := lrcClock(match[1]); ok {
				tok.stamps = append(tok.stamps, stamp)
			} else if key, value, ok := strings.Cut(match[1], ":"); ok {
				k := strings.ToLower(strings.TrimSpace(key))
				if k == "offset" {
					if ms, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
						tok.offsetMs = ms
						tok.hasOffset = true
					}
					tok.metadataOnly = true
				} else if isLRCMetadataKey(k) {
					tok.metadataOnly = true
				} else {
					break
				}
			} else {
				break
			}
			line = line[len(match[0]):]
		}
		line = strings.TrimSpace(line)
		if structured, ok := parseStructuredCreditJSON(line); ok {
			tok.body = structured
			if structured == "" {
				tok.metadataOnly = true
			}
		} else if len(tok.stamps) > 0 {
			tok.body, tok.words = parseLRCWords(line)
		} else {
			tok.body = line
		}
		tokens = append(tokens, tok)
	}

	// Detect stacked translation block (original LRC followed by translation LRC).
	var splitRow = -1
	var maxEarliest int64 = -1
	for i, tok := range tokens {
		if len(tok.stamps) > 0 {
			earliest := slices.Min(tok.stamps)
			if maxEarliest >= 0 && earliest < maxEarliest-1 {
				splitRow = i
				break
			}
			maxEarliest = max(maxEarliest, earliest)
		}
	}

	buildRange := func(lo, hi int) (musicTextDocument, bool) {
		var rows, plain []musicTextRow
		var offset int64
		for i := lo; i < hi; i++ {
			tok := tokens[i]
			if tok.hasOffset {
				offset = tok.offsetMs
			}
			if len(tok.stamps) == 0 {
				if !tok.metadataOnly && tok.body != "" {
					plain = append(plain, musicTextRow{text: tok.body})
				}
				continue
			}
			for _, stamp := range tok.stamps {
				timedWords := slices.Clone(tok.words)
				if !tok.isYRC {
					for j := range timedWords {
						timedWords[j].StartMs += stamp - tok.stamps[0]
						if timedWords[j].EndMs >= 0 {
							timedWords[j].EndMs += stamp - tok.stamps[0]
						}
					}
				}
				end := int64(-1)
				if tok.isYRC && tok.yrcEnd > stamp {
					end = tok.yrcEnd
				}
				rows = append(rows, musicTextRow{text: tok.body, start: stamp, end: end, words: timedWords})
			}
		}
		if len(rows) == 0 {
			return musicTextDocument{rows: plain}, false
		}
		for i := range rows {
			rows[i].start = max(0, rows[i].start+offset)
			if rows[i].end >= 0 {
				rows[i].end = max(rows[i].start, rows[i].end+offset)
			}
			for j := range rows[i].words {
				w := &rows[i].words[j]
				w.StartMs = max(0, w.StartMs+offset)
				if w.EndMs >= 0 {
					w.EndMs = max(0, w.EndMs+offset)
				}
			}
		}
		slices.SortStableFunc(rows, func(a, b musicTextRow) int { return cmp.Compare(a.start, b.start) })
		result := make([]musicTextRow, 0, len(rows))
		for i := 0; i < len(rows); {
			row := rows[i]
			j := i + 1
			for j < len(rows) && rows[j].start == row.start {
				other := rows[j]
				if row.text == "" {
					row = other
				} else if other.text != "" && other.text != row.text {
					if len(row.words) == 0 && len(other.words) > 0 {
						row, other = other, row
					}
					if row.translation == "" {
						row.translation = other.text
					} else {
						row.translation = strings.TrimSpace(row.translation + "\n" + other.text)
					}
				}
				j++
			}
			if row.end < 0 {
				row.end = math.MaxInt64
				if j < len(rows) {
					row.end = rows[j].start
				}
			}
			for k := range row.words {
				if row.words[k].EndMs < 0 {
					row.words[k].EndMs = min(row.end, row.words[k].StartMs+500)
				}
			}
			if row.text != "" {
				result = append(result, row)
			}
			i = j
		}
		return musicTextDocument{rows: result, timed: true}, true
	}

	if splitRow > 0 {
		baseDoc, okBase := buildRange(0, splitRow)
		transDoc, okTrans := buildRange(splitRow, len(tokens))
		if okBase && okTrans && len(baseDoc.rows) > 0 && len(transDoc.rows) > 0 {
			baseDoc.rows = attachTranslations(baseDoc.rows, transDoc.rows, translationToleranceMs)
			return baseDoc
		}
	}
	doc, _ := buildRange(0, len(tokens))
	return doc
}

func attachTranslations(base, trans []musicTextRow, toleranceMs int64) []musicTextRow {
	out := slices.Clone(base)
	usedTrans := make([]bool, len(trans))
	for i := range out {
		bestIdx := -1
		bestDist := toleranceMs + 1
		for j := range trans {
			if usedTrans[j] || trans[j].text == "" || trans[j].text == out[i].text {
				continue
			}
			dist := out[i].start - trans[j].start
			if dist < 0 {
				dist = -dist
			}
			if dist <= toleranceMs && dist < bestDist {
				bestDist = dist
				bestIdx = j
			}
		}
		if bestIdx >= 0 {
			usedTrans[bestIdx] = true
			out[i].translation = trans[bestIdx].text
		}
	}
	return out
}

func isLRCMetadataKey(k string) bool {
	switch k {
	case "ar", "al", "ti", "by", "length", "re", "ve", "au", "id", "tool":
		return true
	}
	return false
}

func parseStructuredCreditJSON(line string) (string, bool) {
	if !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
		return "", false
	}
	var payload struct {
		T any `json:"t"`
		C []struct {
			TX string `json:"tx"`
		} `json:"c"`
	}
	if err := json.Unmarshal([]byte(line), &payload); err != nil || len(payload.C) == 0 {
		return "", false
	}
	if payload.T != nil {
		return "", true
	}
	var sb strings.Builder
	for _, item := range payload.C {
		sb.WriteString(item.TX)
	}
	return strings.TrimSpace(sb.String()), true
}

func parseYRCWords(body string, lineStart, lineDur int64) (string, []subtitle.TimedWord, bool) {
	matches := yrcWordTag.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return "", nil, false
	}
	if strings.TrimSpace(body[:matches[0][0]]) != "" {
		return "", nil, false
	}
	words := make([]subtitle.TimedWord, 0, len(matches))
	var full strings.Builder
	for i, m := range matches {
		start, err1 := strconv.ParseInt(body[m[2]:m[3]], 10, 64)
		dur, err2 := strconv.ParseInt(body[m[4]:m[5]], 10, 64)
		if err1 != nil || err2 != nil || start < 0 || dur < 0 {
			return "", nil, false
		}
		textEnd := len(body)
		if i+1 < len(matches) {
			textEnd = matches[i+1][0]
		}
		chunk := body[m[1]:textEnd]
		if chunk == "" {
			continue
		}
		end := start + dur
		if end <= start {
			if len(words) > 0 && isJoinableGlue(chunk) {
				words[len(words)-1].Text += chunk
				full.WriteString(chunk)
				continue
			}
			if i+1 < len(matches) {
				if nextStart, err := strconv.ParseInt(body[matches[i+1][2]:matches[i+1][3]], 10, 64); err == nil && nextStart > start {
					end = nextStart
				}
			}
			if end <= start {
				if lineStart+lineDur > start {
					end = lineStart + lineDur
				} else {
					end = start + 250
				}
			}
		}
		if len(words) > 0 && start < words[len(words)-1].StartMs {
			if start < words[len(words)-1].StartMs-50 {
				return "", nil, false
			}
			start = words[len(words)-1].StartMs
		}
		if len(words) > 0 && words[len(words)-1].EndMs > start {
			if start > words[len(words)-1].StartMs {
				words[len(words)-1].EndMs = start
			}
		}
		words = append(words, subtitle.TimedWord{Text: chunk, StartMs: start, EndMs: end})
		full.WriteString(chunk)
	}
	text := strings.TrimSpace(full.String())
	if text == "" || len(words) == 0 {
		return "", nil, false
	}
	return text, words, true
}

func isJoinableGlue(text string) bool {
	for _, r := range text {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			return false
		}
	}
	return text != ""
}

func parseLRCWords(text string) (string, []subtitle.TimedWord) {
	tags := lrcWordTag.FindAllStringSubmatchIndex(text, -1)
	var words []subtitle.TimedWord
	for i, tag := range tags {
		start, ok := lrcClock(text[tag[2]:tag[3]])
		if !ok {
			continue
		}
		end, next := int64(-1), len(text)
		if i+1 < len(tags) {
			following := tags[i+1]
			next = following[0]
			if stamp, ok := lrcClock(text[following[2]:following[3]]); ok {
				end = stamp
			}
		}
		if next > tag[1] {
			words = append(words, subtitle.TimedWord{Text: text[tag[1]:next], StartMs: start, EndMs: end})
		}
	}
	if len(words) != 0 && tags[0][0] != 0 {
		words[0].Text = text[:tags[0][0]] + words[0].Text
	}
	return strings.TrimSpace(lrcWordTag.ReplaceAllString(text, "")), words
}

func lrcClock(clock string) (int64, bool) {
	if strings.Count(clock, ":") == 2 {
		i := strings.LastIndexByte(clock, ':')
		clock = clock[:i] + "." + clock[i+1:]
	}
	if !strings.Contains(clock, ":") {
		return 0, false
	}
	return musicClock(clock)
}

// musicClock reads minute- or hour-based clocks and TTML's seconds/milliseconds offsets.
func musicClock(clock string) (int64, bool) {
	clock = strings.TrimSpace(clock)
	parts := strings.Split(clock, ":")
	if len(parts) > 3 {
		return 0, false
	}
	var seconds float64
	if len(parts) == 1 {
		if number, ok := strings.CutSuffix(parts[0], "ms"); ok {
			value, err := strconv.ParseFloat(number, 64)
			if err != nil {
				return 0, false
			}
			seconds = value / 1000
		} else if number, ok := strings.CutSuffix(parts[0], "s"); ok {
			value, err := strconv.ParseFloat(number, 64)
			if err != nil {
				return 0, false
			}
			seconds = value
		} else {
			return 0, false
		}
	} else {
		for i, part := range parts {
			var value float64
			if i == len(parts)-1 {
				n, err := strconv.ParseFloat(part, 64)
				if err != nil || n < 0 || n >= 60 {
					return 0, false
				}
				value = n
			} else {
				n, err := strconv.ParseUint(part, 10, 32)
				if err != nil || i > 0 && n >= 60 {
					return 0, false
				}
				value = float64(n)
			}
			seconds = seconds*60 + value
		}
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > 86400*365 {
		return 0, false
	}
	return int64(math.Round(seconds * 1000)), true
}

func parseTTML(text string) (musicTextDocument, error) {
	decoder := xml.NewDecoder(strings.NewReader(text))
	type headTrans struct {
		lang string
		text string
	}
	headTranslations := make(map[string][]headTrans)
	headLang := ""
	activeHeadKey := ""
	activeHeadLang := ""
	var activeHeadText strings.Builder
	inHeadText := false

	type ttmlRow struct {
		musicTextRow
		key          string
		translations []headTrans
	}
	var rows []ttmlRow
	var row *ttmlRow
	var words []subtitle.TimedWord
	type span struct {
		word        int
		translation bool
		transLang   string
		ignored     bool
	}
	var spans []span
	ignoredDepth := 0

	pickTranslation := func(cands []headTrans) string {
		if len(cands) == 0 {
			return ""
		}
		for _, c := range cands {
			l := strings.ToLower(c.lang)
			if l == "zh-cn" || l == "zh-hans" || l == "zh" {
				return c.text
			}
		}
		for _, c := range cands {
			if strings.HasPrefix(strings.ToLower(c.lang), "zh") {
				return c.text
			}
		}
		return cands[0].text
	}

	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return musicTextDocument{}, err
		}
		switch token := token.(type) {
		case xml.StartElement:
			if ignoredDepth > 0 {
				ignoredDepth++
				continue
			}
			var begin, end int64 = -1, -1
			var role, ruby, lang, key, forKey string
			for _, attr := range token.Attr {
				switch strings.ToLower(attr.Name.Local) {
				case "begin":
					if n, ok := musicClock(attr.Value); ok {
						begin = n
					}
				case "end":
					if n, ok := musicClock(attr.Value); ok {
						end = n
					}
				case "role":
					role = strings.ToLower(attr.Value)
				case "ruby":
					ruby = strings.ToLower(attr.Value)
				case "lang":
					lang = attr.Value
				case "key":
					key = attr.Value
				case "for":
					forKey = attr.Value
				}
			}
			switch strings.ToLower(token.Name.Local) {
			case "translation":
				if lang != "" {
					headLang = lang
				}
			case "text":
				if row == nil && forKey != "" {
					inHeadText = true
					activeHeadKey = forKey
					activeHeadLang = lang
					if activeHeadLang == "" {
						activeHeadLang = headLang
					}
					activeHeadText.Reset()
				}
			case "p":
				if role == "x-bg" || role == "x-roman" {
					ignoredDepth = 1
					continue
				}
				if begin >= 0 {
					row = &ttmlRow{musicTextRow: musicTextRow{start: begin, end: end}, key: key}
					words, spans = nil, nil
				}
			case "span":
				if row != nil {
					if role == "x-bg" || role == "x-roman" || ruby == "text" || ruby == "textcontainer" {
						ignoredDepth = 1
						continue
					}
					current := span{
						word:        -1,
						translation: role == "x-translation" || role == "translation",
						transLang:   lang,
					}
					if len(spans) > 0 {
						parent := spans[len(spans)-1]
						current.word = parent.word
						current.translation = current.translation || parent.translation
					}
					if begin >= 0 && !current.translation {
						current.word = len(words)
						words = append(words, subtitle.TimedWord{StartMs: begin, EndMs: max(begin, end)})
					}
					spans = append(spans, current)
				}
			case "br":
				if row != nil {
					row.text += "\n"
				}
			}
		case xml.CharData:
			if ignoredDepth > 0 {
				continue
			}
			if inHeadText {
				activeHeadText.Write(token)
				continue
			}
			if row == nil {
				continue
			}
			current := span{word: -1}
			if len(spans) > 0 {
				current = spans[len(spans)-1]
			}
			if current.translation {
				row.translation += string(token)
			} else {
				row.text += string(token)
				if current.word >= 0 {
					words[current.word].Text += string(token)
				} else if len(words) > 0 {
					words[len(words)-1].Text += string(token)
				}
			}
		case xml.EndElement:
			if ignoredDepth > 0 {
				ignoredDepth--
				continue
			}
			switch strings.ToLower(token.Name.Local) {
			case "text":
				if inHeadText {
					txt := strings.TrimSpace(activeHeadText.String())
					if txt != "" {
						headTranslations[activeHeadKey] = append(headTranslations[activeHeadKey], headTrans{
							lang: activeHeadLang, text: txt,
						})
					}
					inHeadText = false
				}
			case "span":
				if len(spans) > 0 {
					spans = spans[:len(spans)-1]
				}
			case "p":
				if row != nil {
					row.text, row.translation = strings.TrimSpace(row.text), strings.TrimSpace(row.translation)
					if row.translation != "" {
						row.translations = append(row.translations, headTrans{lang: "", text: row.translation})
					}
					if row.key != "" {
						row.translations = append(row.translations, headTranslations[row.key]...)
					}
					row.translation = pickTranslation(row.translations)
					if row.text != "" {
						var joined strings.Builder
						for _, word := range words {
							joined.WriteString(word.Text)
						}
						if strings.TrimSpace(joined.String()) == row.text {
							row.words = words
						}
						rows = append(rows, *row)
					}
					row = nil
				}
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b ttmlRow) int { return cmp.Compare(a.start, b.start) })
	out := make([]musicTextRow, len(rows))
	for i := range rows {
		out[i] = rows[i].musicTextRow
		if out[i].end <= out[i].start {
			out[i].end = math.MaxInt64
			if i+1 < len(out) {
				out[i].end = rows[i+1].start
			}
		}
	}
	return musicTextDocument{rows: out, timed: true}, nil
}

// applyMusicDisplayLayout filters production credits / boilerplate from timed lyrics
// and inserts breathing interlude rows for long (>4s) instrumental openings or breaks.
func applyMusicDisplayLayout(doc musicTextDocument, filterCredits bool) musicTextDocument {
	if len(doc.rows) == 0 || doc.captions || !doc.timed {
		return doc
	}
	rows := doc.rows
	if filterCredits {
		credits := creditLineIndices(rows)
		if len(credits) > 0 {
			filtered := make([]musicTextRow, 0, len(rows)-len(credits))
			for i, r := range rows {
				if !credits[i] {
					filtered = append(filtered, r)
				}
			}
			rows = filtered
		}
	}
	if len(rows) == 0 {
		return musicTextDocument{rows: nil, timed: doc.timed, captions: doc.captions}
	}
	out := make([]musicTextRow, 0, len(rows)+4)
	if rows[0].start > minInterludeGapMs {
		out = append(out, musicTextRow{
			start:     0,
			end:       rows[0].start,
			interlude: true,
		})
	}
	for i, r := range rows {
		out = append(out, r)
		if i+1 < len(rows) {
			sungEnd := r.start
			if len(r.words) > 0 {
				sungEnd = max(sungEnd, r.words[len(r.words)-1].EndMs)
			} else if r.end > r.start && r.end < rows[i+1].start {
				sungEnd = r.end
			}
			gap := rows[i+1].start - sungEnd
			if gap > minInterludeGapMs && sungEnd > 0 {
				out = append(out, musicTextRow{
					start:     sungEnd,
					end:       rows[i+1].start,
					interlude: true,
				})
			}
		}
	}
	return musicTextDocument{rows: out, timed: doc.timed, captions: doc.captions}
}

func creditLineIndices(rows []musicTextRow) map[int]bool {
	credits := make(map[int]bool)
	for i, r := range rows {
		if strings.TrimSpace(r.text) == "" {
			continue
		}
		if isCreditText(r.text, false) {
			credits[i] = true
		} else {
			break
		}
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if strings.TrimSpace(rows[i].text) == "" {
			continue
		}
		if isCreditText(rows[i].text, false) {
			credits[i] = true
		} else {
			break
		}
	}
	for i, r := range rows {
		if !credits[i] && strings.TrimSpace(r.text) != "" && isCreditText(r.text, true) {
			credits[i] = true
		}
	}
	return credits
}

func isCreditText(raw string, strictOnly bool) bool {
	text := strings.TrimSpace(raw)
	if text == "" {
		return false
	}
	if strings.HasPrefix(text, "{") && strings.HasSuffix(text, "}") {
		return true
	}
	lower := strings.ToLower(text)
	for _, marker := range creditCopyrightMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	role, val, ok := splitCreditRole(text)
	if !ok || val == "" {
		return false
	}
	roleLower := strings.ToLower(strings.TrimSpace(role))
	if creditStrictRoles[roleLower] || (!strictOnly && creditEdgeRoles[roleLower]) {
		return true
	}
	parts := strings.FieldsFunc(roleLower, func(r rune) bool {
		return r == '/' || r == '／' || r == '、' || r == '&' || r == '+' || r == '·' || r == ',' || r == '，'
	})
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || (!creditStrictRoles[p] && !(!strictOnly && creditEdgeRoles[p])) {
			return false
		}
	}
	return true
}

func splitCreditRole(text string) (string, string, bool) {
	if idx := strings.IndexAny(text, "：:"); idx >= 0 {
		role := strings.TrimSpace(text[:idx])
		val := strings.TrimSpace(text[idx+1:])
		if role != "" && len([]rune(role)) <= 28 {
			return role, val, true
		}
	}
	if idx := strings.Index(strings.ToLower(text), " by "); idx > 0 {
		role := strings.TrimSpace(text[:idx])
		val := strings.TrimSpace(text[idx+4:])
		if role != "" && len([]rune(role)) <= 28 {
			return role, val, true
		}
	}
	return "", "", false
}

var creditCopyrightMarkers = []string{
	"未经著作权人许可", "未经许可", "未经授权", "不得翻唱", "不得以任何方式",
	"本歌曲来自", "版权所有", "版权归", "纯音乐，请欣赏", "此歌曲为没有填词的纯音乐",
	"all rights reserved",
}

var creditStrictRoles = map[string]bool{
	"作词": true, "作曲": true, "编曲": true, "词曲": true, "作词人": true, "作曲人": true, "编曲人": true,
	"制作人": true, "制作": true, "联合制作人": true, "执行制作人": true, "配唱制作人": true, "音乐制作": true, "音乐制作人": true,
	"监制": true, "执行监制": true, "总监制": true, "音乐总监": true, "艺术总监": true, "制作统筹": true, "艺人统筹": true, "项目统筹": true, "统筹": true,
	"出品": true, "出品人": true, "出品方": true, "发行": true, "发行方": true, "企划": true, "总策划": true, "策划": true, "文案": true, "宣发": true, "宣传": true, "营销": true, "推广": true,
	"录音": true, "录音师": true, "录音室": true, "录音棚": true, "人声录音": true, "人声录音师": true, "人声录音室": true,
	"混音": true, "混音师": true, "混音室": true, "混音棚": true, "混音工程": true, "混音工程师": true,
	"母带": true, "母带师": true, "母带处理": true, "母带工程": true, "母带工程师": true, "母带后期": true, "母带后期处理": true,
	"和声": true, "和声编写": true, "和声演唱": true, "和声设计": true, "合声": true, "合声编写": true, "伴唱": true, "配唱": true,
	"人声编辑": true, "音频编辑": true, "修音": true, "声乐指导": true,
	"弦乐": true, "弦乐编写": true, "弦乐监制": true, "弦乐团": true, "管弦乐": true, "管乐": true, "铜管": true,
	"吉他": true, "电吉他": true, "木吉他": true, "箱琴": true, "贝斯": true, "电贝斯": true, "鼓": true, "架子鼓": true, "打击乐": true,
	"钢琴": true, "键盘": true, "合成器": true, "大提琴": true, "小提琴": true, "中提琴": true, "低音提琴": true,
	"采样": true, "程序编写": true, "编程": true, "视觉": true, "视觉设计": true, "封面": true, "封面设计": true,
	"版权": true, "词曲版权": true, "版权运营": true, "鸣谢": true, "特别鸣谢": true,
	"翻译": true, "歌词翻译": true, "歌词制作": true, "滚动歌词": true, "lrc": true, "lrc制作": true, "op": true, "sp": true, "op/sp": true,
	"lyrics": true, "lyric": true, "lyricist": true, "words": true,
	"composer": true, "composed": true, "composition": true, "music": true,
	"arranger": true, "arranged": true, "arrangement": true,
	"producer": true, "produced": true, "executive producer": true, "co-producer": true, "vocal producer": true,
	"mix": true, "mixed": true, "mixing": true, "mixing engineer": true,
	"master": true, "mastered": true, "mastering": true, "mastering engineer": true,
	"recording": true, "recorded": true, "recording engineer": true, "recording studio": true, "studio": true,
	"vocals": true, "vocal": true, "backing vocals": true, "background vocals": true, "chorus": true,
	"written": true, "writer": true, "songwriter": true,
	"artwork": true, "cover": true, "cover design": true, "credit": true, "credits": true,
	"copyright": true, "publisher": true, "publishing": true, "label": true, "distributor": true,
}

var creditEdgeRoles = map[string]bool{
	"词": true, "曲": true, "编": true, "唱": true, "演唱": true, "原唱": true, "翻唱": true, "歌手": true, "艺人": true,
	"歌名": true, "歌曲": true, "专辑": true, "合音": true, "主唱": true,
	"singer": true, "artist": true, "song": true, "album": true, "title": true, "by": true,
}
