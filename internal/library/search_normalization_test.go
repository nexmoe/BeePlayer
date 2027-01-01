package library

import (
	"slices"
	"testing"
)

func TestSearchNormalizationMixedScripts(t *testing.T) {
	const title = "  Ｘ無間道 / Café__4K ! "
	if got := normalizedText(title, false); got != "x无间道 cafe 4k" {
		t.Fatalf("normalized %q", got)
	}
	if got := normalizedText(title, true); got != "x 无 间 道 cafe 4k" {
		t.Fatalf("split Han %q", got)
	}
	full, short, syllables := titlePinyin(title)
	if full != "xwujiandaocafe4k" || short != "xwjdcafe4k" || syllables != "x wu jian dao cafe 4k" {
		t.Fatalf("pinyin %q, %q, %q", full, short, syllables)
	}
	if got := indexGrams([]string{"x无间", "ababa", "ab", "z"}); !slices.Equal(got, []string{"gab", "gba", "gx无", "g无间"}) {
		t.Fatalf("grams %q", got)
	}
}

func TestSearchTypoUsesStoredPinyinAndEpisode(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	item := MediaItem{ID: "series", Kind: "series", Title: "無間道", PinyinFull: "alternate"}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	ep := Episode{ID: "episode", SeriesID: item.ID, SeasonNum: 2, EpisodeNum: 3}
	if err := db.PutEpisode(ctx, ep); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"wujiando S02E03", "alternte S02E03", "S02E03"} {
		got, err := db.Search(ctx, query, 1)
		if err != nil || len(got) != 1 || got[0].Item != item || got[0].Episode == nil || *got[0].Episode != ep {
			t.Fatalf("%q: %+v %v", query, got, err)
		}
	}
}
