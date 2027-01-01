package welcome

import "testing"

func TestCatalogMergeWorkIdentity(t *testing.T) {
	card := func(source, title string, year int, tmdb string) MediaCard {
		c := MediaCard{ID: source, SourceID: source, Kind: MediaSeries, Title: title, Year: year}
		if tmdb != "" {
			c.ExternalIDs = map[string]string{"tmdb": tmdb}
		}
		return c
	}
	base := card("local", "怪奇物语", 2016, "1")
	first := card("a", "怪奇物语 第1季", 2016, "")
	for _, other := range []MediaCard{
		card("b", "怪奇物语第一季", 2017, ""),
		card("b", "怪奇物语第二季", 2016, "1"),
		card("b", "怪奇物语普通话版", 2016, "1"),
		card("b", "怪奇物语", 2016, "2"),
	} {
		got, origins := mergeCatalogCards([]MediaCard{first, base, other})
		if len(got) != 2 || got[0].ID != first.ID || len(origins[first.ID]) != 2 || got[1].ID != other.ID {
			t.Fatalf("incorrect merge with %+v: %+v", other, got)
		}
	}
}

func TestCatalogMergePersistedWork(t *testing.T) {
	local := MediaCard{ID: "indexed", SourceID: "local", Kind: MediaSeries, WorkID: "work:one", Title: "Stranger Things", Year: 2016, ExternalIDs: map[string]string{"tmdb": "1"}}
	online := MediaCard{ID: "catalog:show", SourceID: "site", Kind: MediaSeries, WorkID: local.WorkID, Title: "怪奇物语 第一季"}
	got, origins := mergeCatalogCards([]MediaCard{local, online})
	if len(got) != 1 || got[0].ID != local.ID || len(origins[local.ID]) != 2 {
		t.Fatal("persisted alias lost without matching display names", got)
	}
	for _, tc := range []struct {
		name   string
		change func(*MediaCard)
	}{
		{"distinct persisted work", func(c *MediaCard) { c.WorkID = "work:two"; c.ExternalIDs = local.ExternalIDs }},
		{"edition", func(c *MediaCard) { c.Title = "怪奇物语 普通话版" }},
		{"different season", func(c *MediaCard) { c.Title = "怪奇物语 第二季" }},
		{"different year", func(c *MediaCard) { c.Year = 2024 }},
		{"conflicting ID", func(c *MediaCard) { c.ExternalIDs = map[string]string{"tmdb": "2"} }},
		{"movie", func(c *MediaCard) { c.Kind = MediaMovie }},
		{"live", func(c *MediaCard) { c.Live = true }},
		{"another entry at same source", func(c *MediaCard) { c.SourceID = local.SourceID }},
		{"same source alias with conflicting ID", func(c *MediaCard) {
			c.SourceID = local.SourceID
			c.CatalogID = local.ID
			c.ExternalIDs = map[string]string{"tmdb": "2"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := online
			tc.change(&other)
			if got, _ := mergeCatalogCards([]MediaCard{local, other}); len(got) != 2 {
				t.Fatal("conflicting work merged", got)
			}
		})
	}
	conflict := online
	conflict.ID, conflict.SourceID = "catalog:other", "backup"
	conflict.ExternalIDs = map[string]string{"tmdb": "2"}
	if got, _ := mergeCatalogCards([]MediaCard{online, local, conflict}); len(got) != 2 {
		t.Fatal("alias without IDs bridged conflicting works", got)
	}
	another, unbound := local, local
	another.ID, another.SourceID, another.WorkID = "another", "backup", "work:two"
	unbound.ID, unbound.SourceID, unbound.WorkID, unbound.ExternalIDs = "unbound", "third", "", nil
	if got, _ := mergeCatalogCards([]MediaCard{local, unbound, another}); len(got) != 3 {
		t.Fatal("weak match chose between distinct persisted works", got)
	}
}
