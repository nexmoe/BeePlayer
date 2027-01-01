package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestStoreSnapshotMatchesJSON(t *testing.T) {
	var zero Store
	for _, s := range []*Store{nil, &zero} {
		for key := range preferenceDefaults {
			if s.HasOverride(key) || s.Bool(key) != readValue[bool](s, key) ||
				s.Int(key) != readValue[int](s, key) || s.Float(key) != readValue[float64](s, key) ||
				s.String(key) != readValue[string](s, key) {
				t.Fatalf("incorrect default for %q", key)
			}
		}
	}
	for _, raw := range []string{"true", "null", "42", "12.5", "1e3", "1e400", "9223372036854775808", `"quoted\"text"`, `["a","b"]`} {
		if err := zero.Set(KeyMaxVolume, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
		if !zero.HasOverride(KeyMaxVolume) || zero.Bool(KeyMaxVolume) != readValue[bool](&zero, KeyMaxVolume) ||
			zero.Int(KeyMaxVolume) != readValue[int](&zero, KeyMaxVolume) ||
			zero.Float(KeyMaxVolume) != readValue[float64](&zero, KeyMaxVolume) ||
			zero.String(KeyMaxVolume) != readValue[string](&zero, KeyMaxVolume) {
			t.Fatalf("unexpected typed value for %s", raw)
		}
	}
	zero.Strings(KeyMaxVolume)[0] = "changed"
	if zero.Strings(KeyMaxVolume)[0] != "a" {
		t.Fatal("Strings shared mutable state")
	}
	if err := zero.Set(KeyMaxVolume, nil); err != nil || zero.HasOverride(KeyMaxVolume) || zero.Int(KeyMaxVolume) != 100 {
		t.Fatal("clearing override did not restore default", err)
	}
}

func TestStoreSnapshotConcurrentReaders(t *testing.T) {
	var s Store
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 1000 {
				if v := s.Int(KeyMaxVolume); v != 100 && v != 125 {
					t.Errorf("unexpected volume %d", v)
					return
				}
				s.HasOverride(KeyMaxVolume)
				s.Get(KeyMaxVolume)
			}
		})
	}
	for range 50 {
		if err := s.Set(KeyMaxVolume, 125); err != nil {
			t.Fatal(err)
		}
		if err := s.ResetDefaults(); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

func TestHistoryCheckpointRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	h, err := OpenHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	entry := model.HistoryEntry{Name: "Épisode", URL: "https://EXAMPLE.org:443/Movie", Date: time.Now()}
	if err := h.Add(entry); err != nil {
		t.Fatal(err)
	}
	entry.Progress, entry.Duration = time.Second, time.Minute
	if err := h.UpdateProgress(entry); err != nil {
		t.Fatal(err)
	}
	h, err = OpenHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.Search("movie ÉPISODE"); len(got) != 1 || got[0].Progress != time.Second {
		t.Fatalf("reloaded checkpoint %v", got)
	}
	// Fail the final rename after serialization and sync have succeeded.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	stop := h.Subscribe(func(bool) { t.Error("notified on a failed checkpoint") })
	defer stop()
	entry.Progress, entry.Duration = 5*time.Second, 2*time.Minute
	if err := h.UpdateProgress(entry); err == nil {
		t.Fatal("expected a failed save")
	}
	if got := h.Entries()[0]; got.Progress != time.Second || got.Duration != time.Minute {
		t.Fatalf("failed checkpoint was visible: %+v", got)
	}
}

func benchmarkPreferences(b *testing.B) *Store {
	b.Helper()
	s, err := OpenStore("")
	if err != nil {
		b.Fatal(err)
	}
	if err := s.Set(KeyMaxVolume, 125); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	return s
}

func BenchmarkStoreBool(b *testing.B) {
	s := benchmarkPreferences(b)
	for b.Loop() {
		s.Bool(KeyRecordPlaybackHistory)
	}
}

func BenchmarkStoreInt(b *testing.B) {
	s := benchmarkPreferences(b)
	for b.Loop() {
		s.Int(KeyMaxVolume)
	}
}

func BenchmarkStoreString(b *testing.B) {
	s := benchmarkPreferences(b)
	for b.Loop() {
		s.String(KeyScreenshotTemplate)
	}
}

func BenchmarkStoreReadParallel(b *testing.B) {
	s := benchmarkPreferences(b)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			s.Bool(KeyRecordPlaybackHistory)
			s.Int(KeyMaxVolume)
			s.Float(KeyControlBarPositionHorizontal)
			s.String(KeyScreenshotTemplate)
			s.HasOverride(KeyMaxVolume)
		}
	})
}

func BenchmarkHistorySearch(b *testing.B) {
	entries := make([]model.HistoryEntry, 1000)
	for i := range entries {
		entries[i] = model.HistoryEntry{
			Name: fmt.Sprintf("Episode %03d", i),
			URL:  fmt.Sprintf("https://media.example/Season-%02d/Ep%03d.mkv", i/20, i),
		}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(b.TempDir(), "history.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.Fatal(err)
	}
	h, err := OpenHistoryStore(path)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if got := len(h.Search("episode Season-12")); got != 20 {
			b.Fatalf("got %d matches, want 20", got)
		}
	}
}
