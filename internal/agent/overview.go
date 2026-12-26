// Adapted from VidBee (MIT). See LICENSE-VidBee.

package agent

import (
	"cmp"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

type OverviewChapter struct {
	Clock   string
	Seconds float64
	Summary string
	Title   string
}

type OverviewQuote struct {
	Clock   string
	Seconds float64
	Quote   string
}

type ParsedOverview struct {
	Chapters []OverviewChapter
	Quotes   []OverviewQuote
	Takeaway string
}

type OverviewPlayhead struct {
	Index    int     // -1 before the first chapter
	Progress float64 // fraction of the active chapter, between 0 and 1
}

const (
	overviewClock = `\d{1,2}:\d{2}(?::\d{2})?`
	overviewList  = `^(?:[-*]|\d+[.)])\s+`
)

var (
	overviewListItem = regexp.MustCompile(overviewList)
	overviewItem     = regexp.MustCompile(overviewList + `(?:\*\*)?(?:\[(` + overviewClock + `)\](?:\(beeplayer://seek\?t=[0-9]+(?:\.[0-9]+)?\))?` +
		`|(` + overviewClock + `))(?:\*\*)?\s+(.*)$`)
	overviewHeading  = regexp.MustCompile(`^(#{1,3})\s+(.+?)\s*$`)
	overviewFence    = regexp.MustCompile("(?s)^\x60\x60\x60(?:markdown|md)?[ \t]*\r?\n(.*)\r?\n\x60\x60\x60$")
	quoteHeading     = regexp.MustCompile(`(?i)quotes?|金句|引言|引用|名言|(?:精彩)?(?:原话|原話)|摘录|摘錄|語録|발췌|명대사|zitat|citation|cita`)
	chapterHeading   = regexp.MustCompile(`(?i)chapter|章节|章節|チャプター|챕터|chapitre|kapitel|capítulo|capitolo`)
	chapterSeparator = regexp.MustCompile(`\s+[—–]\s+`)
	openQuote        = regexp.MustCompile(`^(?:["“«「『]|'')`)
	closeQuote       = regexp.MustCompile(`(?:["”»」』]|'')$`)
)

type overviewSection int

const (
	overviewLead overviewSection = iota
	overviewChapters
	overviewQuotes
)

func overviewHeadingSection(title string) overviewSection {
	switch {
	case quoteHeading.MatchString(title):
		return overviewQuotes
	case chapterHeading.MatchString(title):
		return overviewChapters
	default:
		return overviewLead
	}
}

// ParseOverviewMarkdown extracts the fields used by the structured Overview.
func ParseOverviewMarkdown(md string) ParsedOverview {
	source := strings.TrimSpace(md)
	if fence := overviewFence.FindStringSubmatch(source); fence != nil {
		source = fence[1]
	}
	var parsed ParsedOverview
	section := overviewLead
	var leadLines []string
	leading := true
	for raw := range strings.SplitSeq(source, "\n") {
		line := strings.TrimSpace(raw)
		if heading := overviewHeading.FindStringSubmatch(line); heading != nil {
			leading = false
			title := strings.TrimSpace(heading[2])
			if kind := overviewHeadingSection(title); kind != overviewLead {
				section = kind
			} else if heading[1] == "#" && parsed.Takeaway == "" {
				parsed.Takeaway = title
			}
			continue
		}
		if label := strings.TrimRight(line, ":："); label != "" && quoteHeading.FindString(label) == label {
			section = overviewQuotes
			leading = false
			continue
		}
		if leading {
			switch {
			case overviewListItem.MatchString(line), strings.HasPrefix(line, ">"):
				leading = false
			case line == "":
				leading = len(leadLines) == 0
			default:
				leadLines = append(leadLines, line)
			}
		}
		item := overviewItem.FindStringSubmatch(line)
		if item == nil {
			continue
		}
		clock, rest := cmp.Or(item[1], item[2]), strings.TrimSpace(item[3])
		seconds, ok := parseClock(clock)
		if !ok || rest == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(rest)
		if section == overviewQuotes || (section == overviewLead && strings.ContainsRune("\"“«「『", first)) {
			quote := strings.TrimSpace(closeQuote.ReplaceAllString(openQuote.ReplaceAllString(rest, ""), ""))
			parsed.Quotes = append(parsed.Quotes, OverviewQuote{Clock: clock, Seconds: float64(seconds), Quote: quote})
			continue
		}
		parts := chapterSeparator.Split(rest, -1)
		title := strings.TrimSpace(parts[0])
		if len(title) >= 4 && strings.HasPrefix(title, "**") && strings.HasSuffix(title, "**") {
			title = strings.TrimSpace(title[2 : len(title)-2])
		}
		if title != "" {
			parsed.Chapters = append(parsed.Chapters, OverviewChapter{
				Clock: clock, Seconds: float64(seconds), Title: title,
				Summary: strings.TrimSpace(strings.Join(parts[1:], " — ")),
			})
			section = overviewChapters
		}
	}
	if parsed.Takeaway == "" {
		parsed.Takeaway = strings.Join(leadLines, " ")
	}
	return parsed
}

// HasOverviewStructure reports whether a structured view has chapters or quotes to show.
func HasOverviewStructure(p ParsedOverview) bool {
	return len(p.Chapters) != 0 || len(p.Quotes) != 0
}

// ComputeOverviewPlayhead locates playback in chapters supplied in timeline order.
func ComputeOverviewPlayhead(chapters []OverviewChapter, currentSec, durationSec float64) OverviewPlayhead {
	p := OverviewPlayhead{Index: -1}
	if !finiteNonnegative(currentSec) {
		return p
	}
	for i, chapter := range chapters {
		if !(currentSec >= chapter.Seconds) {
			break
		}
		p.Index = i
	}
	if p.Index == -1 {
		return p
	}
	start := chapters[p.Index].Seconds
	end := durationSec
	if p.Index+1 < len(chapters) {
		end = chapters[p.Index+1].Seconds
	} else if durationSec <= start {
		return p
	}
	if !finiteNonnegative(end) {
		return p
	}
	if end <= start {
		p.Progress = 1
	} else {
		p.Progress = min(1, max(0, (currentSec-start)/(end-start)))
	}
	return p
}

func finiteNonnegative(sec float64) bool {
	return sec >= 0 && !math.IsInf(sec, 0)
}
