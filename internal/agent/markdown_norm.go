// The response media selection rules are adapted from VidBee (MIT). See LICENSE-VidBee.

package agent

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
)

var (
	clockToken   = regexp.MustCompile(`\[?[0-9]{1,2}:[0-9]{2}(?::[0-9]{2})?\]?`)
	seekSeconds  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
	artifactURI  = regexp.MustCompile(`(?i)artifact://[a-z0-9_~-]+(?:\.[a-z0-9_~-]+)*`)
	artifactHex  = regexp.MustCompile(`(?i)^[0-9a-f]{8,}$`)
	imageCueSpan = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*[–—-]\s*(\d+(?:\.\d+)?)\s*(?:秒|seconds?\b|s\b)`)
)

func parseClock(clock string) (int, bool) {
	fields := strings.Split(clock, ":")
	if len(fields) < 2 || len(fields) > 3 {
		return 0, false
	}
	total := 0
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 || (i > 0 && n > 59) {
			return 0, false
		}
		total = total*60 + n
	}
	return total, true
}

func clockWordByte(b byte) bool {
	return digitByte(b) || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b == '_'
}

func digitByte(b byte) bool { return b >= '0' && b <= '9' }

func clockMatches(md string, start, end int, yield func(start, end, sec int, clock string)) {
	for _, match := range clockToken.FindAllStringIndex(md[start:end], -1) {
		lo, hi := start+match[0], start+match[1]
		bracketed := md[lo] == '[' && md[hi-1] == ']'
		if !bracketed {
			if md[lo] == '[' {
				lo++
			}
			if md[hi-1] == ']' {
				hi--
			}
			if lo > start && clockWordByte(md[lo-1]) || hi < end && clockWordByte(md[hi]) ||
				lo > start+1 && md[lo-1] == ':' && digitByte(md[lo-2]) ||
				hi+1 < end && md[hi] == ':' && digitByte(md[hi+1]) {
				continue
			}
		}
		clock := md[lo:hi]
		if bracketed {
			clock = clock[1 : len(clock)-1]
			// Keep escaped literals, image labels, and explicit reference labels intact.
			if markdownEscaped(md, lo) || lo > 0 && (md[lo-1] == '!' || md[lo-1] == ']') ||
				hi < len(md) && md[hi] == '[' {
				continue
			}
		}
		if sec, ok := parseClock(clock); ok {
			yield(lo, hi, sec, clock)
		}
	}
}

func markdownEscaped(md string, pos int) bool {
	start := pos
	for pos > 0 && md[pos-1] == '\\' {
		pos--
	}
	return (start-pos)%2 != 0
}

func walkVisibleInlines(in []parser.Inline, visit func(i int, n parser.Inline)) {
	for i := 0; i < len(in); {
		n := in[i]
		switch n.Kind {
		case parser.Text, parser.Link, parser.Image:
			visit(i, n)
		case parser.Emphasis, parser.Strong, parser.Strikethrough:
			i++
			continue
		}
		i = n.Next
	}
}

func parseResponseMarkdown(md string) *parser.Document {
	doc := parser.New(parser.GFM | parser.ExtAlerts | parser.ExtFootnotes)
	doc.Set(md)
	return doc
}

func hasReferenceLink(md string, in []parser.Inline) bool {
	for _, n := range in {
		if (n.Kind == parser.Link || n.Kind == parser.Image) && !n.Auto && n.End > n.Start && md[n.End-1] == ']' {
			return true
		}
	}
	return false
}

// NormalizeMarkdownWithSeekLinks converts visible clocks while preserving the original
// Markdown bytes everywhere else. A trailing open block can still change as syntax closes.
// Reference definitions only affect clocks in blocks that have seen the definition by
// their end, so a later definition cannot retract a link in an earlier streamed block.
func NormalizeMarkdownWithSeekLinks(md string) string {
	if !strings.ContainsRune(md, ':') {
		return md
	}

	doc := parseResponseMarkdown(md)
	lastPossibleDefinition := strings.LastIndex(md, "]:")
	var out strings.Builder
	pos := 0
	for i := 1; i < doc.Len(); i++ {
		in := doc.Inlines(i)
		if len(in) == 0 {
			continue
		}
		block := doc.Block(i)
		raw := md[block.Start:block.End]
		blockEnd := block.End
		if block.Kind == parser.TableCell {
			blockEnd = doc.Block(doc.Block(block.Parent).Parent).End
		}
		if lastPossibleDefinition >= blockEnd && hasReferenceLink(md, in) && clockToken.MatchString(raw) {
			// The parser resolves forward references across the whole document.
			// Read this block as it stood before subsequent definitions arrived.
			prefix := parseResponseMarkdown(md[:blockEnd])
			for j := prefix.Len() - 1; j > 0 && prefix.Block(j).Start >= block.Start; j-- {
				if candidate := prefix.Block(j); candidate.Start == block.Start && candidate.End == block.End && candidate.Kind == block.Kind {
					in = prefix.Inlines(j)
					break
				}
			}
		}
		walkVisibleInlines(in, func(_ int, n parser.Inline) {
			if n.Kind != parser.Text {
				return
			}
			clockMatches(md, n.Start, n.End, func(lo, hi, sec int, clock string) {
				out.WriteString(md[pos:lo])
				fmt.Fprintf(&out, "[%s](beeplayer://seek?t=%d)", clock, sec)
				pos = hi
			})
		})
	}
	if pos == 0 {
		return md
	}
	out.WriteString(md[pos:])
	return out.String()
}

// ParseSeekURL parses a BeePlayer sidebar seek link.
func ParseSeekURL(raw string) (float64, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "beeplayer" || u.Host != "seek" || u.User != nil ||
		u.Path != "" || strings.Contains(raw, "#") {
		return 0, false
	}
	query, err := url.ParseQuery(u.RawQuery)
	times := query["t"]
	if err != nil || len(query) != 1 || len(times) != 1 || !seekSeconds.MatchString(times[0]) {
		return 0, false
	}
	sec, err := strconv.ParseFloat(times[0], 64)
	if err != nil || !finiteNonnegative(sec) {
		return 0, false
	}
	return sec, true
}

// SplitResponseMedia emits Markdown and inline media in source order. If no media
// was selected, includeStandalone adds the artifacts created by this run.
func SplitResponseMedia(text string, artifacts []ArtifactRef, ownRunID string, includeStandalone bool) []ResponsePart {
	var parts []ResponsePart
	used := make(map[int]bool)
	pos := 0
	appendText := func(end int) {
		if end > pos {
			parts = append(parts, ResponsePart{Key: "text-" + strconv.Itoa(pos), Text: text[pos:end]})
		}
	}
	appendMedia := func(start, end, index int, caption string) {
		appendText(start)
		if index >= 0 {
			artifact := artifacts[index]
			used[index] = true
			parts = append(parts, ResponsePart{Key: artifact.ID + "-" + strconv.Itoa(start), Artifact: &artifact, Caption: caption})
		} else if caption = strings.TrimSpace(caption); caption != "" {
			parts = append(parts, ResponsePart{Key: "media-" + strconv.Itoa(start), Text: caption})
		}
		pos = end
	}

	doc := parseResponseMarkdown(text)
	for i := 1; i < doc.Len(); i++ {
		in := doc.Inlines(i)
		walkVisibleInlines(in, func(i int, n parser.Inline) {
			switch n.Kind {
			case parser.Text:
				for _, match := range artifactURI.FindAllStringIndex(text[n.Start:n.End], -1) {
					start, end := n.Start+match[0], n.Start+match[1]
					if markdownEscaped(text, start) || start > 0 && clockWordByte(text[start-1]) {
						continue
					}
					if index, _ := findArtifact(artifacts, text[start:end]); index >= 0 {
						appendMedia(start, end, index, "")
					}
				}
			case parser.Image, parser.Link:
				caption := parser.PlainText(in[i+1 : n.Next])
				index, explicit := findArtifact(artifacts, n.Dest)
				if index < 0 && n.Kind == parser.Image && !explicit {
					index = closestArtifact(artifacts, used, imageClock(caption, n.Dest), ownRunID)
				}
				if index >= 0 || n.Kind == parser.Image || explicit {
					if explicit && index < 0 && strings.TrimSpace(caption) == "" {
						caption = n.Dest
					}
					appendMedia(n.Start, n.End, index, caption)
				}
			}
		})
	}
	appendText(len(text))
	if includeStandalone && len(used) == 0 {
		for _, artifact := range artifacts {
			if artifact.RunID == ownRunID {
				parts = append(parts, ResponsePart{Key: artifact.ID, Artifact: &artifact})
			}
		}
	}
	return parts
}

func findArtifact(artifacts []ArtifactRef, dest string) (index int, explicit bool) {
	id := strings.TrimSpace(strings.ToLower(dest))
	if explicit = strings.HasPrefix(id, "artifact:"); explicit {
		id = strings.TrimPrefix(strings.TrimPrefix(id, "artifact:"), "//")
	}
	compact := strings.ReplaceAll(id, "-", "")
	isHex := artifactHex.MatchString(compact)
	prefix := -1
	for i, artifact := range artifacts {
		key := strings.ToLower(artifact.ID)
		if id == key && (explicit || isHex) {
			return i, explicit
		}
		if isHex && strings.HasPrefix(strings.ReplaceAll(key, "-", ""), compact) {
			if prefix == -1 {
				prefix = i
			} else {
				prefix = -2
			}
		}
	}
	return max(-1, prefix), explicit
}

func imageClock(alt, dest string) float64 {
	source := alt + " " + dest
	sec := -1.0
	clockMatches(source, 0, len(source), func(_, _, s int, _ string) { sec = float64(s) })
	if sec < 0 {
		if span := imageCueSpan.FindStringSubmatch(alt); span != nil {
			start, startErr := strconv.ParseFloat(span[1], 64)
			end, endErr := strconv.ParseFloat(span[2], 64)
			if startErr == nil && endErr == nil && end >= start {
				sec = start + (end-start)/2
			}
		}
	}
	return sec
}

func closestArtifact(artifacts []ArtifactRef, used map[int]bool, sec float64, runID string) int {
	if sec < 0 {
		return -1
	}
	nearest, distance := -1, 5.0
	for i, a := range artifacts {
		if a.Kind != "image" || used[i] || (runID != "" && a.RunID != runID) || !finiteNonnegative(a.StartSec) {
			continue
		}
		if delta := math.Abs(a.StartSec - sec); delta < distance || (nearest < 0 && delta == distance) {
			nearest, distance = i, delta
		}
	}
	return nearest
}
