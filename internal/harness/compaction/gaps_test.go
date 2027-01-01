// Adapted from Alma server-go/internal/compaction/gaps_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package compaction

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// TestGapCases runs the cases electron/compaction-gaps.test.ts runs.
func TestGapCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/gap_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Transcript, Note, Previous, Marked, Answer string
		Items                                            []GapItem
		OK                                               bool
		Facts, Rules                                     []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		if got := MarkIdentifiers(c.Note, c.Transcript, c.Previous); got != c.Marked {
			t.Errorf("%s: marked\n%s\nwant\n%s", c.Name, got, c.Marked)
		}
		items := GapCandidates(c.Transcript, c.Note, c.Previous)
		if len(items) != len(c.Items) || (len(items) > 0 && !reflect.DeepEqual(items, c.Items)) {
			t.Errorf("%s: items\n%+v\nwant\n%+v", c.Name, items, c.Items)
			continue
		}
		facts, rules, ok := GapVerdict(items, c.Answer, c.Note, c.Previous+"\n"+c.Transcript)
		if ok != c.OK {
			t.Errorf("%s: ok %v", c.Name, ok)
			continue
		}
		if ok && (!reflect.DeepEqual(facts, c.Facts) || !reflect.DeepEqual(rules, c.Rules)) {
			t.Errorf("%s: facts %q rules %q, want %q %q", c.Name, facts, rules, c.Facts, c.Rules)
		}
	}
}

func TestGapRequest(t *testing.T) {
	got := GapRequest("## Active work\nNone", []GapItem{{Kind: "id", Value: "23017", Line: "port `23017`"}, {Kind: "rule", Value: "用中文", Line: "用中文"}})
	want := "<note>\n## Active work\nNone\n</note>\n\n<items>\n[1] identifier `23017` — port `23017`\n[2] user line: 用中文\n</items>"
	if got != want {
		t.Fatalf("%q", got)
	}
}

func TestGapRulesLatest(t *testing.T) {
	lines := []string{"USER:"}
	for i := range MaxGapRules + 5 {
		lines = append(lines, "rule number "+strconv.Itoa(i))
	}
	items := GapCandidates(strings.Join(lines, "\n"), "", "")
	if len(items) != MaxGapRules || items[0].Value != "rule number 5" {
		t.Fatalf("%d items, first %q", len(items), items[0].Value)
	}
}

// TestGapBackstop: a failed gap call keeps the facts found by pattern, not
// every identifier (the TS test of the same name).
func TestGapBackstop(t *testing.T) {
	transcript := "ASSISTANT:\nUploaded build 202611291530 to TestFlight.\nSee `docs/compaction-notes.md` for the format."
	items := GapCandidates(transcript, "## Active work\nNone", "")
	if len(items) != 2 || items[0].Value != "docs/compaction-notes.md" || items[1].Value != "202611291530" {
		t.Fatalf("items %+v", items)
	}
	got := GapBackstop(items, transcript, "")
	if len(got) != 1 || got[0] != "`202611291530` — Uploaded build 202611291530 to TestFlight." {
		t.Fatalf("backstop %q", got)
	}
}

func TestGapBackstopSkipsFinishedAndPreviousDone(t *testing.T) {
	previous := strings.Join([]string{
		"## Active work",
		"- **Done:**",
		"  - Merged branch `feat/old-done` (commit `deadbeef1`)",
		"- **In progress:** testing `feat/open-live`",
		"- **Hard facts (verbatim):**",
		"  - Branch: `feat/open-live`",
	}, "\n")
	transcript := strings.Join([]string{
		"ASSISTANT:",
		"Branch `feat/merged-now` merged into main and closed.",
		"Uploaded build 202611291530 to TestFlight for verification.",
	}, "\n")
	items := GapCandidates(transcript, "## Active work\n- **In progress:** verifying build", previous)
	for _, it := range items {
		if it.Value == "feat/old-done" || it.Value == "deadbeef1" {
			t.Fatalf("Done handle leaked into candidates: %+v", items)
		}
	}
	got := GapBackstop(items, transcript, previous)
	if len(got) != 1 || got[0] != "`202611291530` — Uploaded build 202611291530 to TestFlight for verification." {
		t.Fatalf("backstop %q", got)
	}
}
