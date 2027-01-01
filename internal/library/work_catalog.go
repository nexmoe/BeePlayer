package library

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func bindCatalogWorkTx(tx *sqlite.Tx, alias, source string) error {
	_, err := tx.Execute("UPDATE work_aliases SET source_id=? WHERE alias=? AND source_id<>?", source, alias, source)
	return err
}

func upsertCatalogWorkTx(tx *sqlite.Tx, sourceID string, d vfs.CatalogDetail) error {
	return saveWorkDetailTx(tx, sourceID, d, time.Now().UTC())
}

func shareWorkAliasTx(tx *sqlite.Tx, alias string) error {
	_, err := tx.Execute("UPDATE work_aliases SET shared=1 WHERE alias=? AND alias GLOB 'catalog:*' AND shared=0", alias)
	return err
}

func saveCatalogHeaderTx(tx *sqlite.Tx, sourceID string, c vfs.CatalogCard) error {
	return saveCatalogMetadataTx(tx, sourceID, vfs.CatalogDetail{Card: c}, time.UnixMicro(1).UTC())
}

func saveWorkDetailTx(tx *sqlite.Tx, sourceID string, d vfs.CatalogDetail, at time.Time) error {
	if err := saveCatalogMetadataTx(tx, sourceID, d, at); err != nil {
		return err
	}
	return shareWorkAliasTx(tx, CatalogItemID(sourceID, d.Card.ID))
}

func saveCatalogMetadataTx(tx *sqlite.Tx, sourceID string, d vfs.CatalogDetail, at time.Time) error {
	c := d.Card
	if c.Live || sourceID == "" || c.ID == "" || c.Title == "" || c.MediaKind != "movie" && c.MediaKind != "series" {
		return nil
	}
	alias := CatalogItemID(sourceID, c.ID)
	m := MediaMetadata{Genres: c.Genres, Status: c.Status, Countries: c.Countries, RuntimeSec: c.RuntimeSec, Directors: c.Directors, Cast: c.Cast, Tagline: c.Tagline}
	if len(d.Seasons) > 0 {
		m.Seasons = map[int]SeasonMetadata{}
		for _, s := range d.Seasons {
			m.Seasons[s.Number] = SeasonMetadata{Number: s.Number, Title: cmp.Or(s.Title, s.DisplayTitle), OriginalTitle: s.OriginalTitle, Year: s.Year,
				Overview: s.Overview, PosterURL: publicCatalogArtwork(s.ArtworkURL), BackdropURL: publicCatalogArtwork(s.BackdropURL), Rating: s.Rating,
				Genres: s.Genres, Status: s.Status, Countries: s.Countries, RuntimeSec: s.RuntimeSec, Directors: s.Directors, Cast: s.Cast, ExternalIDs: catalogDetailIDs(s.ExternalIDs)}
		}
	}
	raw, _ := json.Marshal(catalogDetailIDs(c.ExternalIDs))
	item := MediaItem{Kind: c.MediaKind, Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year, Overview: c.Overview, Rating: c.Rating, Creator: c.Creator,
		PosterKey: publicCatalogArtwork(c.ArtworkURL), BackdropKey: publicCatalogArtwork(c.BackdropURL), ExternalIDsJSON: string(raw), MetadataJSON: EncodeMediaMetadata(m)}
	w := Work{Item: item, Aliases: []string{alias}, UpdatedAt: at}
	for _, ep := range d.Episodes {
		if len(d.Seasons) == 0 && d.DefaultSeason == 0 && ep.Season <= 1 {
			ep.Season = CatalogWorkSeason(c.Title, ep.Season)
		}
		w.Episodes = append(w.Episodes, Episode{SeasonNum: ep.Season, EpisodeNum: ep.Episode, Title: ep.Name, StillKey: publicCatalogArtwork(ep.ArtworkURL)})
	}
	if _, err := putWorkTx(tx, w, false); err != nil {
		return err
	}
	return bindCatalogWorkTx(tx, alias, sourceID)
}

// The pre-work implementation kept manual corrections separate from the
// detail cache, including corrections for titles no longer in the LRU.
func migrateWorkChoices(tx *sqlite.Tx) error {
	rows, err := tx.Query(`SELECT c.source_id,c.item_id,c.choice FROM catalog_scrape_choices c
		JOIN sources s ON s.id=c.source_id AND s.updated_at=c.source_updated AND s.sync_rev=c.source_rev`)
	if err != nil {
		return err
	}
	for _, r := range rows.Values {
		var c CatalogScrapeChoice
		if json.Unmarshal([]byte(readText(r[2])), &c) != nil {
			continue
		}
		source := readText(r[0])
		alias := CatalogItemID(source, readText(r[1]))
		old, err := getWorkTx(tx, alias)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if old.ID == "" {
			cards, err := tx.Query("SELECT card_json FROM catalog_items WHERE id=?", alias)
			if err != nil {
				return err
			}
			if len(cards.Values) > 0 {
				var card vfs.CatalogCard
				if json.Unmarshal([]byte(readText(cards.Values[0][0])), &card) == nil {
					old.Item.Kind, old.Item.Title = card.MediaKind, card.Title
				}
			}
		}
		item := MediaItem{Kind: cmp.Or(old.Item.Kind, "movie"), Title: old.Item.Title, ScrapeLocked: c.Locked}
		m := MediaMetadata{ManualMatch: c.Provider != "", ManualProvider: c.Provider, ManualExternalID: c.ID, ScrapeLanguage: c.Language, ScrapeEditedAt: time.Now().UnixMicro()}
		ids := map[string]string{}
		var eps []Episode
		for _, result := range c.Results {
			d := result.Detail
			if id := d.ExternalID; id != "" {
				ids[result.Provider] = id
			}
			for k, v := range d.ExternalIDs {
				if ids[k] == "" {
					ids[k] = v
				}
			}
			if result.Primary || item.Overview == "" {
				item.Title = cmp.Or(d.Title, item.Title)
				item.OriginalTitle, item.Year, item.Overview, item.Rating, item.Creator = d.OriginalTitle, d.Year, d.Overview, d.Rating, d.Creator
				item.PosterKey, item.BackdropKey = d.PosterURL, d.BackdropURL
				m.Genres, m.Status, m.Countries, m.RuntimeSec, m.Directors, m.Cast, m.CastMembers, m.Ratings, m.Tagline = d.Genres, d.Status, d.Countries, d.RuntimeSec, d.Directors, d.Cast, d.CastMembers, d.Ratings, d.Tagline
			}
			if result.Number > 0 || len(result.Season.Episodes) > 0 {
				item.Kind = "series"
				if m.Seasons == nil {
					m.Seasons = map[int]SeasonMetadata{}
				}
				sm := m.Seasons[result.Number]
				sm.Number = result.Number
				mergeScrapeDetailIntoSeason(&sm, ids, result.Provider, result.Season.Detail, result.Season.AirDate, c.Language)
				m.Seasons[result.Number] = sm
				m.ScrapedSeasons = append(m.ScrapedSeasons, result.Number)
				for _, ep := range result.Season.Episodes {
					eps = append(eps, Episode{SeasonNum: result.Number, EpisodeNum: ep.Episode, Title: ep.Title, Overview: ep.Overview, StillKey: ep.StillURL, AirDate: ep.AirDate, RuntimeSec: ep.RuntimeSec})
				}
			}
		}
		if item.Title == "" {
			continue
		}
		if c.Provider != "" {
			ids[c.Provider] = c.ID
		}
		raw, _ := json.Marshal(ids)
		item.ExternalIDsJSON = string(raw)
		item.MetadataJSON = EncodeMediaMetadata(m)
		if _, err := putWorkTx(tx, Work{Item: item, Episodes: eps, Aliases: []string{alias}}, true); err != nil {
			return err
		}
		if err := bindCatalogWorkTx(tx, alias, source); err != nil {
			return err
		}
	}
	return nil
}
