// Adapted from Alma server-go/internal/compaction/compaction_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package compaction

import (
	"strings"
	"testing"
)

func TestSummarizationRequest(t *testing.T) {
	first, ok := SummarizationRequest("USER: hi $1 \x00FORMATTED\x00", "")
	if !ok || first.Instructions != Text().System ||
		first.Prompt != "Here is the full conversation to compact. Produce the <analysis>, then the structured summary exactly as instructed. The conversation continues after your summary — do not conclude it.\n\n<conversation>\nUSER: hi $1 \x00FORMATTED\x00\n</conversation>" {
		t.Fatalf("%+v", first)
	}
	merge, ok := SummarizationRequest("F", "P")
	if !ok || merge.Instructions != Text().Update || !strings.Contains(merge.Prompt, "<previous-summary>\nP\n</previous-summary>\n\n<new-conversation>\nF\n</new-conversation>") ||
		!strings.HasPrefix(merge.Prompt, "Merge the previous summary") {
		t.Fatalf("%+v", merge)
	}
	// generateSummaryText's retry, as context-compactor.test.ts checks it.
	retry := RetryRequest(first)
	if !strings.Contains(retry.Instructions, "Skip the <analysis> block") || !strings.HasPrefix(retry.Instructions, Text().System+"\n\nIMPORTANT:") ||
		!strings.Contains(retry.Prompt, "Skip the <analysis> block and produce only the structured summary") || strings.Contains(retry.Prompt, "Produce the <analysis>") {
		t.Fatalf("%+v", retry)
	}
	if r := RetryRequest(merge); !strings.Contains(r.Prompt, "Skip the <analysis> block and produce only the merged structured summary") {
		t.Fatalf("%q", r.Prompt)
	}
	// A long previous summary is clipped as clipForSummary does.
	long := strings.Repeat("é", MaxSummaryInputTextLength+5)
	r, ok := SummarizationRequest("F", long)
	if !ok || !strings.Contains(r.Prompt, strings.Repeat("é", MaxSummaryInputTextLength)+"\n...[clipped 5 chars]\n</previous-summary>") {
		t.Fatal("not clipped")
	}
}

func TestClipForSummary(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
		ok   bool
	}{
		{"abc", 3, "abc", true},
		{"abcd", 3, "abc\n...[clipped 1 chars]", true},
		{"a😀b", 3, "a😀\n...[clipped 1 chars]", true},
		{"a😀b", 2, "", false}, // JS would cut the pair in half
		{"😀😀", 2, "😀\n...[clipped 2 chars]", true},
	} {
		if got, ok := ClipForSummary(c.in, c.max); got != c.want || ok != c.ok {
			t.Errorf("%q %d: %q %v", c.in, c.max, got, ok)
		}
	}
}

// context-compactor.test.ts describe('extractSummaryBody').
func TestExtractSummaryBody(t *testing.T) {
	s, trunc := ExtractSummaryBody("<analysis>\nthinking...\n</analysis>\n\n## Conversation Summary\n\n### 1. Primary Request and Intent\nX")
	if !strings.HasPrefix(s, "## Conversation Summary") || strings.Contains(s, "thinking...") || trunc {
		t.Fatalf("%q %v", s, trunc)
	}
	if s, trunc := ExtractSummaryBody("  ## Conversation Summary\nX "); s != "## Conversation Summary\nX" || trunc {
		t.Fatalf("%q", s)
	}
	if s, _ := ExtractSummaryBody("<analysis>\nlong\n## Conversation Summary\nY"); s != "## Conversation Summary\nY" {
		t.Fatalf("%q", s)
	}
	if s, trunc := ExtractSummaryBody("<analysis>\n1. walking the messages... 2. more..."); s != "" || !trunc {
		t.Fatalf("%q %v", s, trunc)
	}
	// The JS regex details: /i folds ASCII only, ^ with /m follows \r and
	// U+2028, trim takes U+FEFF but not U+0085.
	if s, _ := ExtractSummaryBody("<ANALYSIS>x</Analysis>\ufeff body \u3000"); s != "body" {
		t.Fatalf("%q", s)
	}
	if s, _ := ExtractSummaryBody("<analysis>x\u2028## A"); s != "## A" {
		t.Fatalf("%q", s)
	}
	if s, _ := ExtractSummaryBody("<analysis>x\r## B"); s != "## B" {
		t.Fatalf("%q", s)
	}
	if s, trunc := ExtractSummaryBody("<analysis>x</analy\u017fis>y"); s != "" || !trunc {
		t.Fatalf("%q", s)
	}
	if s, _ := ExtractSummaryBody("\u0085x\u0085"); s != "\u0085x\u0085" {
		t.Fatalf("%q", s)
	}
}
