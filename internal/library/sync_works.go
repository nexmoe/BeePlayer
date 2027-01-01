package library

import (
	"context"
	"encoding/json"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	SyncKindWork       = "works"
	SyncKindWorkSeason = "work_seasons"
)

var (
	workIDPattern       = regexp.MustCompile("^work:[a-f0-9]{64}$")
	workProviderPattern = regexp.MustCompile("^[a-zA-Z0-9_.%:-]+(/[a-zA-Z0-9_.%:-]+)?@[a-zA-Z0-9_.+-]+$")
)

func portableWorkMetadata(meta MediaMetadata) MediaMetadata {
	meta.ScrapeDisabled = false
	meta.LogoURL = portableArtworkURL(meta.LogoURL)
	meta.StillURLs = slices.DeleteFunc(slices.Clone(meta.StillURLs), func(u string) bool { return !safeSyncURL(u) })
	meta.LocalLogoKey = ""
	meta.CatalogID, meta.PluginTitle, meta.PluginYear, meta.PluginLibrary = "", "", 0, nil
	if !publicSourceID.MatchString(meta.ManualProvider) || !publicSourceID.MatchString(meta.ManualExternalID) {
		meta.ManualProvider, meta.ManualExternalID = "", ""
	}
	cleanCast := func(c []CastMember) {
		for i := range c {
			c[i].ProfileURL = portableArtworkURL(c[i].ProfileURL)
		}
	}
	cleanCast(meta.CastMembers)
	for n, s := range meta.Seasons {
		s.PosterURL, s.BackdropURL = portableArtworkURL(s.PosterURL), portableArtworkURL(s.BackdropURL)
		s.ExternalIDs = catalogDetailIDs(s.ExternalIDs)
		cleanCast(s.CastMembers)
		meta.Seasons[n] = s
	}
	return meta
}

func portableWorkEpisodes(list []Episode, kind string) error {
	for i := range list {
		e := &list[i]
		if e.SeasonNum < 0 || e.EpisodeNum < 1 || kind != "series" {
			return fs.ErrInvalid
		}
		e.ID, e.SeriesID = "", ""
		e.StillKey = portableArtworkURL(e.StillKey)
	}
	return nil
}

// A work is independent of its playback sources. Only the public metadata and
// stable item aliases travel with it, never local artwork keys or plugin state.
func portableWork(w Work) (Work, error) {
	if !workIDPattern.MatchString(w.ID) || !eligibleWork(w.Item) || w.UpdatedAt.IsZero() {
		return Work{}, fs.ErrInvalid
	}
	w.removeLegacyTVmazeMetadata()
	item := w.Item
	meta := DecodeMediaMetadata(item.MetadataJSON)
	meta = portableWorkMetadata(meta)
	var ids map[string]string
	_ = json.Unmarshal([]byte(item.ExternalIDsJSON), &ids)
	raw, _ := json.Marshal(catalogDetailIDs(ids))
	w.Item = MediaItem{ID: w.ID, Kind: item.Kind, Title: item.Title, OriginalTitle: item.OriginalTitle, Year: item.Year,
		Overview: item.Overview, Creator: item.Creator, Rating: item.Rating, ScrapeLocked: item.ScrapeLocked, LocalTitle: item.LocalTitle,
		PosterKey: portableArtworkURL(item.PosterKey), BackdropKey: portableArtworkURL(item.BackdropKey),
		PosterFallbackURL: portableArtworkURL(item.PosterFallbackURL), MetadataJSON: EncodeMediaMetadata(meta),
		ExternalIDsJSON: string(raw), UpdatedAt: w.UpdatedAt}
	w.Aliases = slices.DeleteFunc(w.Aliases, func(a string) bool { return !publicSourceID.MatchString(a) || a == w.ID })
	slices.Sort(w.Aliases)
	w.Aliases = slices.Compact(w.Aliases)
	if err := portableWorkEpisodes(w.Episodes, item.Kind); err != nil {
		return Work{}, err
	}
	for lang, t := range w.Translations {
		if !publicSourceID.MatchString(lang) || t.Metadata.ScrapeLanguage != lang || t.Title == "" || t.Metadata.Live {
			return Work{}, fs.ErrInvalid
		}
		t.Metadata = portableWorkMetadata(translationMetadata(t.Metadata))
		t.PosterKey, t.BackdropKey = portableArtworkURL(t.PosterKey), portableArtworkURL(t.BackdropKey)
		if err := portableWorkEpisodes(t.Episodes, item.Kind); err != nil {
			return Work{}, err
		}
		slices.SortFunc(t.Episodes, compareWorkEpisode)
		w.Translations[lang] = t
	}
	return w, nil
}

// EditedAt orders explicit corrections, locks and unlocks independently of
// network refreshes and of the wall clock of a device uploading an old cache.
func WorkEditedAt(payload []byte) int64 {
	var w struct{ Item struct{ MetadataJSON string } }
	if json.Unmarshal(payload, &w) != nil {
		return 0
	}
	return DecodeMediaMetadata(w.Item.MetadataJSON).ScrapeEditedAt
}

type workSeason struct {
	SourceID string            `json:"source_id"`
	Origin   string            `json:"origin"`
	Provider string            `json:"provider"`
	ItemID   string            `json:"item_id"`
	Language string            `json:"language"`
	Season   int               `json:"season"`
	SavedAt  int64             `json:"saved_at"`
	Detail   vfs.CatalogDetail `json:"detail"`
}

func (s workSeason) id() string {
	return libraryID("workseason", s.SourceID, s.Origin, s.Provider, s.ItemID, s.Language, strconv.Itoa(s.Season))
}
func (s workSeason) key() CatalogDetailKey {
	return CatalogDetailKey{SourceID: s.SourceID, Provider: s.Provider, ItemID: s.ItemID, Language: s.Language, Season: s.Season}
}
func (s *workSeason) clean() error {
	if !publicSourceID.MatchString(s.SourceID) || len(s.Provider) > 512 || strings.Contains(s.Provider, "@dev:") ||
		!workProviderPattern.MatchString(s.Provider) ||
		(s.Language != "" && !publicSourceID.MatchString(s.Language)) || s.SavedAt <= 0 {
		return fs.ErrInvalid
	}
	d, err := cleanCatalogSeason(s.key(), s.Detail)
	s.Detail = d
	return err
}

type workOrigin struct {
	key         CatalogDetailKey
	fingerprint string
}

// Local source revisions are not comparable across installations. Bind a
// received route to a matching public configuration and the local revision.
func workOrigins(tx *sqlite.Tx) (map[string]workOrigin, error) {
	rows, err := tx.Query("SELECT " + strings.Join(sources.columns, ",") + ",sync_rev FROM sources")
	if err != nil {
		return nil, err
	}
	out := make(map[string]workOrigin)
	for _, r := range rows.Values {
		s := sources.decode(r)
		if !IsConfigSyncableSourceKind(s.Kind) || !publicSourceID.MatchString(s.ID) || !publicEndpoint(s.Endpoint) {
			continue
		}
		cfg, err := json.Marshal(publicLibrarySourceConfig(s.ConfigJSON, s.Kind))
		if err != nil {
			return nil, err
		}
		out[s.ID] = workOrigin{CatalogDetailKey{SourceID: s.ID, UpdatedAt: s.UpdatedAt, Revision: r[len(sources.columns)].(int64)}, libraryID("origin", s.ID, s.Kind, s.Endpoint, string(cfg))}
	}
	return out, nil
}

func (d *DB) ExportWorkRecords(ctx context.Context) (out []OutboxEntry, err error) {
	err = d.readWorks(ctx, func(tx *sqlite.Tx) error {
		works, err := exportWorksTx(tx)
		if err != nil {
			return err
		}
		for _, w := range works {
			w, err = portableWork(w)
			if err != nil {
				return err
			}
			data, err := json.Marshal(w)
			if err != nil {
				return err
			}
			out = append(out, OutboxEntry{Domain: SyncDomainLibrary, Kind: SyncKindWork, EntityKey: w.ID, HLC: legacyHLC(timeValue(w.UpdatedAt), 0), Payload: data})
		}
		origins, err := workOrigins(tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT c.source_id,c.provider,c.item_id,c.language,c.season,c.saved_at,c.detail FROM catalog_details c JOIN sources s
			ON c.source_id=s.id AND c.source_updated=s.updated_at AND c.source_revision=s.sync_rev ORDER BY c.source_id,c.item_id,c.language,c.season`)
		if err != nil {
			return err
		}
		for _, r := range rows.Values {
			o, ok := origins[readText(r[0])]
			if !ok {
				continue
			}
			s := workSeason{SourceID: o.key.SourceID, Origin: o.fingerprint, Provider: readText(r[1]), ItemID: readText(r[2]), Language: readText(r[3]), Season: int(r[4].(int64)), SavedAt: r[5].(int64)}
			if json.Unmarshal([]byte(readText(r[6])), &s.Detail) != nil || s.clean() != nil {
				continue
			}
			data, err := json.Marshal(s)
			if err != nil {
				return err
			}
			out = append(out, OutboxEntry{Domain: SyncDomainLibrary, Kind: SyncKindWorkSeason, EntityKey: s.id(), HLC: legacyHLC(s.SavedAt, 0), Payload: data})
		}
		return nil
	})
	return out, err
}

func (d *DB) ApplyWorkRecords(ctx context.Context, entries []OutboxEntry) error {
	var works []Work
	var seasons []workSeason
	for _, e := range entries {
		if e.Domain != SyncDomainLibrary || e.Deleted || !validDomainEntry(e) {
			return fs.ErrInvalid
		}
		switch e.Kind {
		case SyncKindWork:
			var w Work
			if json.Unmarshal(e.Payload, &w) != nil || e.EntityKey != w.ID {
				return fs.ErrInvalid
			}
			w, err := portableWork(w)
			if err != nil {
				return err
			}
			works = append(works, w)
		case SyncKindWorkSeason:
			var s workSeason
			if json.Unmarshal(e.Payload, &s) != nil || s.id() != e.EntityKey || s.clean() != nil {
				return fs.ErrInvalid
			}
			seasons = append(seasons, s)
		default:
			return fs.ErrInvalid
		}
	}
	mask := CatalogWorks
	if slices.ContainsFunc(works, func(w Work) bool { return DecodeMediaMetadata(w.Item.MetadataJSON).ScrapeEditedAt > 0 }) {
		mask |= CatalogItems
	}
	return d.db.TransactionFuncTables(ctx, mask, func(tx *sqlite.Tx) error {
		if err := materializeWorksTx(tx); err != nil {
			return err
		}
		if err := importWorksTx(tx, works); err != nil {
			return err
		}
		if len(seasons) == 0 {
			return nil
		}
		origins, err := workOrigins(tx)
		if err != nil {
			return err
		}
		for _, s := range seasons {
			o, ok := origins[s.SourceID]
			if !ok || o.fingerprint != s.Origin {
				continue
			}
			key := s.key()
			key.Revision, key.UpdatedAt = o.key.Revision, o.key.UpdatedAt
			if _, err := storeCatalogSeasonTx(tx, key, s.Detail, readTime(s.SavedAt)); err != nil {
				return err
			}
		}
		return nil
	})
}
