package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestReviewStoreConnectionSettings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "review.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for setting, want := range map[string]int64{
		"synchronous": 1, "temp_store": 2, "cache_size": -32000, "busy_timeout": 5000,
	} {
		rows, err := s.db.Query(t.Context(), "PRAGMA "+setting)
		if err != nil {
			t.Fatal(err)
		}
		if got := rows.Values[0][0]; got != want {
			t.Errorf("PRAGMA %s = %v, want %d", setting, got, want)
		}
	}
}

func benchmarkReviewStore(b *testing.B) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "review.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := s.Close(); err != nil {
			b.Error(err)
		}
	})
	b.ReportAllocs()
	return s
}

func BenchmarkReviewStoreUpsertClips100(b *testing.B) {
	s := benchmarkReviewStore(b)
	ctx := b.Context()
	var clips [100]Clip
	for i := range clips {
		id := fmt.Sprintf("clip-%03d", i)
		clips[i] = Clip{ID: id, SourceID: "camera", Path: id + ".mov", FPSNum: 24, FPSDen: 1}
	}
	for b.Loop() {
		for _, clip := range clips {
			if err := s.UpsertClip(ctx, clip); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkReviewStoreAddMarkers100(b *testing.B) {
	s := benchmarkReviewStore(b)
	ctx := b.Context()
	if err := s.UpsertClip(ctx, Clip{ID: "clip", Path: "clip.mov"}); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		for i := range 100 {
			marker := Marker{ClipID: "clip", TimeSec: float64(i), FrameNum: int64(i * 24), Body: "Review cut"}
			if _, err := s.CreateMarker(ctx, marker); err != nil {
				b.Fatal(err)
			}
		}
	}
}
