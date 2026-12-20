package subtitle

import (
	"testing"
)

func TestParseSRTAndVTTAndASS(t *testing.T) {
	srt := "\xEF\xBB\xBF1\r\n00:00:01,000 --> 00:00:04,500\r\n<i>Hello</i> &amp; welcome!\r\n\r\n2\r\n00:00:05,000 --> 00:00:09,250\r\n{\\an8}Second line here.\r\n"
	cues, err := ParseTranscript([]byte(srt), "movie.srt", "auto")
	if err != nil {
		t.Fatalf("ParseTranscript SRT: %v", err)
	}
	if len(cues) != 2 {
		t.Fatalf("len(cues) = %d, want 2", len(cues))
	}
	if cues[0].StartMs != 1000 || cues[0].EndMs != 4500 || cues[0].Text != "Hello & welcome!" {
		t.Fatalf("cues[0] = %+v", cues[0])
	}
	if cues[1].StartMs != 5000 || cues[1].EndMs != 9250 || cues[1].Text != "Second line here." {
		t.Fatalf("cues[1] = %+v", cues[1])
	}

	vtt := `WEBVTT

NOTE comment block

00:01.000 --> 00:05.500 align:start
<v Maya Chen>Before we talk about features.</v>

00:12.000 --> 00:16.200
<v.highlight Alex Rivera>On Monday I had six recordings open.</v>
`
	vttCues, err := ParseTranscript([]byte(vtt), "interview.vtt", "auto")
	if err != nil {
		t.Fatalf("ParseTranscript VTT: %v", err)
	}
	if len(vttCues) != 2 {
		t.Fatalf("len(vttCues) = %d, want 2", len(vttCues))
	}
	if vttCues[0].Speaker != "Maya Chen" || vttCues[0].Text != "Before we talk about features." {
		t.Fatalf("vttCues[0] = %+v", vttCues[0])
	}
	if vttCues[1].Speaker != "Alex Rivera" || vttCues[1].StartMs != 12000 {
		t.Fatalf("vttCues[1] = %+v", vttCues[1])
	}

	ass := `[Script Info]
Title: Sample

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:02.50,0:00:06.75,Default,Jordan Kim,0,0,0,,{\pos(100,200)}Line one\NLine two
Dialogue: 0,0:00:07.00,0:00:08.00,Default,,0,0,0,,{\p1}m 0 0 l 100 100
`
	assCues, err := ParseTranscript([]byte(ass), "anime.ass", "auto")
	if err != nil {
		t.Fatalf("ParseTranscript ASS: %v", err)
	}
	if len(assCues) != 1 {
		t.Fatalf("len(assCues) = %d, want 1 (drawing event skipped)", len(assCues))
	}
	if assCues[0].Speaker != "Jordan Kim" || assCues[0].StartMs != 2500 || assCues[0].EndMs != 6750 || assCues[0].Text != "Line one\nLine two" {
		t.Fatalf("assCues[0] = %+v", assCues[0])
	}
}

func TestAlignBilingualCues(t *testing.T) {
	primary := []Cue{
		{ID: "cue-0", StartMs: 1000, EndMs: 4000, Text: "Hello"},
		{ID: "cue-1", StartMs: 5000, EndMs: 9000, Text: "World"},
	}
	secondary := []Cue{
		{StartMs: 1200, EndMs: 3900, Text: "你好"},
		{StartMs: 5100, EndMs: 7000, Text: "世界"},
		{StartMs: 7100, EndMs: 8900, Text: "第二句"},
	}
	aligned := AlignBilingualCues(primary, secondary)
	if aligned["cue-0"] != "你好" {
		t.Fatalf("aligned[cue-0] = %q, want 你好", aligned["cue-0"])
	}
	if aligned["cue-1"] != "世界\n第二句" {
		t.Fatalf("aligned[cue-1] = %q, want 世界\\n第二句", aligned["cue-1"])
	}
}

func TestCueIndexAtTimeAndKaraokeWords(t *testing.T) {
	cues := []Cue{
		{ID: "cue-0", StartMs: 1000, EndMs: 4000, Text: "Hello world!"},
		{ID: "cue-1", StartMs: 6000, EndMs: 10000, Text: "你好世界。"},
	}
	if idx := CueIndexAtTime(cues, 0); idx != 0 {
		t.Fatalf("CueIndexAtTime(0) = %d, want 0 (upcoming)", idx)
	}
	if idx := CueIndexAtTime(cues, 2500); idx != 0 {
		t.Fatalf("CueIndexAtTime(2500) = %d, want 0", idx)
	}
	if idx := CueIndexAtTime(cues, 4500); idx != 1 {
		t.Fatalf("CueIndexAtTime(4500) = %d, want 1 (upcoming in gap)", idx)
	}
	if idx := CueIndexAtTime(cues, 15000); idx != -1 {
		t.Fatalf("CueIndexAtTime(15000) = %d, want -1", idx)
	}

	words := WordsForCue(cues[0])
	if len(words) != 2 || words[0].Text != "Hello" || words[1].Text != " world!" {
		t.Fatalf("English WordsForCue = %+v", words)
	}
	if idx := ActiveWordIndex(words, 1100); idx != 0 {
		t.Fatalf("ActiveWordIndex(1100) = %d, want 0", idx)
	}
	if idx := ActiveWordIndex(words, 3500); idx != 1 {
		t.Fatalf("ActiveWordIndex(3500) = %d, want 1", idx)
	}

	cjkWords := WordsForCue(cues[1])
	if len(cjkWords) != 4 || cjkWords[3].Text != "界。" {
		t.Fatalf("CJK WordsForCue = %+v", cjkWords)
	}
}

func TestSearchHighlightAndHelpers(t *testing.T) {
	if !MatchesTranscriptQuery("maya", "Hello", "", "Maya Chen") {
		t.Fatal("expected speaker match")
	}
	if !MatchesTranscriptQuery("你好", "Hello", "你好世界", "") {
		t.Fatal("expected secondary match")
	}
	parts := SplitHighlightedParts("Find the right clip right now", "right")
	if len(parts) != 5 || !parts[1].Match || parts[1].Text != "right" || !parts[3].Match {
		t.Fatalf("SplitHighlightedParts = %+v", parts)
	}
	if got := FormatTranscriptClock(1000); got != "0:01" {
		t.Fatalf("FormatTranscriptClock(1000) = %q, want 0:01", got)
	}
	if got := FormatTranscriptClock(3665000); got != "1:01:05" {
		t.Fatalf("FormatTranscriptClock(3665000) = %q, want 1:01:05", got)
	}
	if got := SpeakerInitials("Maya Chen"); got != "MC" {
		t.Fatalf("SpeakerInitials(Maya Chen) = %q, want MC", got)
	}
	if IsTextSubtitleCodec("hdmv_pgs_subtitle") {
		t.Fatal("expected PGS to be detected as bitmap subtitle")
	}
	if !IsTextSubtitleCodec("subrip") {
		t.Fatal("expected subrip to be text subtitle")
	}
}
