// Adapted from Alma server-go/internal/compaction/activework_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package compaction

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type awVectors struct {
	Ensure []struct {
		Name    string `json:"name"`
		Summary string `json:"summary"`
		Src     struct {
			Previous  *string          `json:"previous"`
			Persisted *string          `json:"persisted"`
			Formatted string           `json:"formatted"`
			Todos     []ActiveWorkTodo `json:"todos"`
		} `json:"src"`
		Out string `json:"out"`
	} `json:"ensure"`
	Words []struct {
		Text string `json:"text"`
		Out  string `json:"out"`
	} `json:"words"`
	Facts []struct {
		Text string     `json:"text"`
		Out  []HardFact `json:"out"`
	} `json:"facts"`
	Blocks []struct {
		Text string `json:"text"`
		Out  string `json:"out"`
	} `json:"blocks"`
	Hints []struct {
		Block     string `json:"block"`
		Objective string `json:"objective"`
		Out       string `json:"out"`
	} `json:"hints"`
	Persisted []struct {
		Persisted string           `json:"persisted"`
		Todos     []ActiveWorkTodo `json:"todos"`
		Out       string           `json:"out"`
	} `json:"persisted"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// TestActiveWorkVectors pins activework.go to electron/active-work.ts
// (electron/active-work.vectors.test.ts writes the file).
func TestActiveWorkVectors(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "active_work_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v awVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Ensure) == 0 || len(v.Facts) == 0 || len(v.Words) == 0 {
		t.Fatal("empty vectors")
	}
	for _, c := range v.Ensure {
		got := EnsureActiveWork(c.Summary, ActiveWorkSources{Previous: deref(c.Src.Previous), Persisted: deref(c.Src.Persisted), Formatted: c.Src.Formatted, Todos: c.Src.Todos})
		if got != c.Out {
			t.Errorf("ensure %q:\n--- got\n%s\n--- want\n%s", c.Name, got, c.Out)
		}
	}
	for i, c := range v.Words {
		if got := UserWords(c.Text); got != c.Out {
			t.Errorf("words %d:\n got %q\nwant %q", i, got, c.Out)
		}
	}
	for i, c := range v.Facts {
		got := ExtractHardFacts(c.Text)
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(c.Out)
		if len(got) == 0 && len(c.Out) == 0 {
			continue
		}
		if string(gj) != string(wj) {
			t.Errorf("facts %d:\n got %s\nwant %s", i, gj, wj)
		}
	}
	for i, c := range v.Blocks {
		if got := ActiveWorkBlockOf(c.Text); got != c.Out {
			t.Errorf("block %d:\n got %q\nwant %q", i, got, c.Out)
		}
	}
	for i, c := range v.Hints {
		if got := ResumeHint(c.Block, c.Objective); got != c.Out {
			t.Errorf("hint %d:\n got %q\nwant %q", i, got, c.Out)
		}
	}
	for i, c := range v.Persisted {
		if got := PersistedActiveWorkPrompt(c.Persisted, c.Todos); got != c.Out {
			t.Errorf("persisted %d:\n got %q\nwant %q", i, got, c.Out)
		}
	}
}
