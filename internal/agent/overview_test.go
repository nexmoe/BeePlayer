package agent

import (
	"math"
	"reflect"
	"testing"
)

func TestParseOverviewMarkdown(t *testing.T) {
	t.Run("standard and fenced output", func(t *testing.T) {
		md := "# Good cuts follow the topic\r\n\r\n## Chapters\r\n- **0:00** Opening — Context – First example\r\n2. 1:02:03 Later chapter\r\n## Key quotes\r\n* 4:59 “Follow the topic.”\r\n"
		want := ParsedOverview{
			Takeaway: "Good cuts follow the topic",
			Chapters: []OverviewChapter{
				{Clock: "0:00", Seconds: 0, Title: "Opening", Summary: "Context — First example"},
				{Clock: "1:02:03", Seconds: 3723, Title: "Later chapter"},
			},
			Quotes: []OverviewQuote{{Clock: "4:59", Seconds: 299, Quote: "Follow the topic."}},
		}
		for _, input := range []string{md, "```markdown\r\n" + md + "```"} {
			got := ParseOverviewMarkdown(input)
			if !reflect.DeepEqual(got, want) || !HasOverviewStructure(got) {
				t.Errorf("parsed %#v, want %#v", got, want)
			}
		}
	})
	t.Run("missing and localized sections", func(t *testing.T) {
		got := ParseOverviewMarkdown("- 1:02 「先看这一段」\n- 2:20 Second section\n## 章節\n- 4:03 Third section\n## 引用\n- 9:03 ''Exact words''")
		if got.Takeaway != "" || len(got.Chapters) != 2 || len(got.Quotes) != 2 ||
			got.Quotes[0].Quote != "先看这一段" || got.Quotes[1].Quote != "Exact words" || !HasOverviewStructure(got) {
			t.Fatalf("parsed %#v", got)
		}
		if p := ParseOverviewMarkdown("## Key quotes\n- 0:09 Only a quote"); !HasOverviewStructure(p) || len(p.Chapters) != 0 {
			t.Fatalf("quote-only overview %#v", p)
		}
	})
	t.Run("takeaway and bad clocks fall back to prose", func(t *testing.T) {
		p := ParseOverviewMarkdown("# Takeaway\n## Chapters\n- 0:60 Invalid seconds\n- 1:60:00 Invalid minutes\n- 1:2 Wrong shape\n- 1:02:03:04 Extra field\n- 2:03\n## Key quotes\n- yesterday No clock")
		if p.Takeaway != "Takeaway" || HasOverviewStructure(p) {
			t.Fatalf("parsed %#v", p)
		}
		if p := ParseOverviewMarkdown("- 75:30 Valid minutes"); len(p.Chapters) != 1 || p.Chapters[0].Seconds != 4530 {
			t.Fatalf("two-field clock %#v", p)
		}
	})
}

func TestComputeOverviewPlayhead(t *testing.T) {
	chapters := []OverviewChapter{{Seconds: 0}, {Seconds: 10}, {Seconds: 30}}
	for _, tc := range []struct {
		name              string
		chapters          []OverviewChapter
		current, duration float64
		want              OverviewPlayhead
	}{
		{"empty", nil, 0, 40, OverviewPlayhead{-1, 0}},
		{"zero", chapters, 0, 40, OverviewPlayhead{0, 0}},
		{"before first", chapters[1:], 0, 40, OverviewPlayhead{-1, 0}},
		{"between chapters", chapters, 5, 40, OverviewPlayhead{0, 0.5}},
		{"exact transition", chapters, 10, 40, OverviewPlayhead{1, 0}},
		{"inside second", chapters, 25, 40, OverviewPlayhead{1, 0.75}},
		{"last chapter", chapters, 35, 40, OverviewPlayhead{2, 0.5}},
		{"at end", chapters, 40, 40, OverviewPlayhead{2, 1}},
		{"past end", chapters, 50, 40, OverviewPlayhead{2, 1}},
		{"unknown duration", chapters, 35, 0, OverviewPlayhead{2, 0}},
		{"last chapter at duration", chapters, 35, 30, OverviewPlayhead{2, 0}},
		{"negative duration", chapters, 35, -10, OverviewPlayhead{2, 0}},
		{"NaN duration", chapters, 35, math.NaN(), OverviewPlayhead{2, 0}},
		{"negative position", chapters, -1, 40, OverviewPlayhead{-1, 0}},
		{"NaN position", chapters, math.NaN(), 40, OverviewPlayhead{-1, 0}},
		{"infinite position", chapters, math.Inf(1), 40, OverviewPlayhead{-1, 0}},
		{"duplicate chapter starts", []OverviewChapter{{Seconds: 10}, {Seconds: 10}}, 10, 20, OverviewPlayhead{1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeOverviewPlayhead(tc.chapters, tc.current, tc.duration); got != tc.want {
				t.Errorf("playhead %+v, want %+v", got, tc.want)
			}
		})
	}
}
