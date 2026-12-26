package library

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

func populateSearch(ctx context.Context, db *DB) error {
	return db.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for i := range 5000 {
			item := MediaItem{ID: fmt.Sprintf("movie-%04d", i), Kind: "movie", Title: fmt.Sprintf("Archive Film %04d", i), Year: 1980 + i%45}
			switch i {
			case 765:
				item.Title, item.OriginalTitle, item.Year = "無間道", "Infernal Affairs", 2002
			case 2200:
				item.Title, item.OriginalTitle, item.Year = "星际穿越", "Interstellar", 2014
			case 3781:
				item.Kind, item.Title, item.OriginalTitle, item.Year = "series", "權力的遊戲", "Game of Thrones", 2011
			}
			if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
				return err
			}
		}
		e := Episode{ID: "got-2-3", SeriesID: "movie-3781", SeasonNum: 2, EpisodeNum: 3, Title: "What Is Dead May Never Die"}
		_, err := tx.Execute(episodes.upsert(), episodes.values(e)...)
		return err
	})
}

func TestSearch5000FTS5(t *testing.T) {
	db, err := Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := populateSearch(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ query, id, ep string }{
		{"無間道", "movie-0765", ""}, {"无间道", "movie-0765", ""}, {"wjd", "movie-0765", ""},
		{"wu jian dao", "movie-0765", ""}, {"wujiand", "movie-0765", ""},
		{"infernal aff 2002", "movie-0765", ""}, {"interstellr", "movie-2200", ""},
		{"archive film 4822", "movie-4822", ""}, {"S02E03 权力的游戏", "movie-3781", "got-2-3"},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			var timings []time.Duration
			for range 5 {
				start := time.Now()
				got, err := db.Search(t.Context(), test.query, 12)
				timings = append(timings, time.Since(start))
				if err != nil || len(got) == 0 || got[0].Item.ID != test.id {
					t.Fatalf("search %q: %+v, %v", test.query, got, err)
				}
				if test.ep != "" && (got[0].Episode == nil || got[0].Episode.ID != test.ep) {
					t.Fatalf("wrong episode for %q: %+v", test.query, got[0].Episode)
				}
			}
			// Use the median to avoid charging the query for an isolated
			// scheduler pause while packages build or test in parallel.
			slices.Sort(timings)
			median := timings[len(timings)/2]
			if median >= 30*time.Millisecond {
				t.Errorf("search %q took a median of %s on 5,000 titles", test.query, median)
			}
			t.Logf("5,000-title search median %s", median)
		})
	}
}

func BenchmarkSearch5000FTS5(b *testing.B) {
	db, err := Open(b.Context(), ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err := populateSearch(b.Context(), db); err != nil {
		b.Fatal(err)
	}
	for _, query := range []string{"interstellr", "wujiandao", "archive film", "Game of Thrones S02E03"} {
		b.Run(query, func(b *testing.B) {
			for b.Loop() {
				got, err := db.Search(b.Context(), query, 12)
				if err != nil || len(got) == 0 {
					b.Fatalf("search %q: %v %v", query, got, err)
				}
			}
		})
	}
}
