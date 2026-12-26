package model

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

type SegmentKind string

const (
	SegmentIntro      SegmentKind = "intro"
	SegmentOutro      SegmentKind = "outro"
	SegmentRecap      SegmentKind = "recap"
	SegmentPreview    SegmentKind = "preview"
	SegmentCommercial SegmentKind = "commercial"
)

type MediaSegment struct {
	Kind       SegmentKind
	Start, End float64
	Label      string
}

// ParseChapterSegments infers skippable sections from explicitly named chapters.
func ParseChapterSegments(chapters []Chapter, duration float64) []MediaSegment {
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		return nil
	}
	chapters = slices.Clone(chapters)
	slices.SortStableFunc(chapters, func(a, b Chapter) int { return cmp.Compare(a.Time, b.Time) })
	var segments []MediaSegment
	for i, chapter := range chapters {
		var kind SegmentKind
		label := strings.TrimSpace(chapter.Title)
		switch strings.ToLower(label) {
		case "intro", "opening", "op", "片头":
			kind = SegmentIntro
		case "credits", "ending", "ed", "outro", "片尾":
			kind = SegmentOutro
		case "recap", "前情提要":
			kind = SegmentRecap
		case "preview", "下集预告":
			kind = SegmentPreview
		default:
			continue
		}
		end := duration
		if i+1 < len(chapters) {
			end = math.Min(end, chapters[i+1].Time)
		}
		length := end - chapter.Time
		if !(chapter.Time >= 0 && length > 0 && length <= duration/2) || kind == SegmentIntro && length > 600 {
			continue
		}
		segments = append(segments, MediaSegment{Kind: kind, Start: chapter.Time, End: end, Label: label})
	}
	return segments
}
