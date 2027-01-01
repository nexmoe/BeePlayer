package library

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Partial indexes keep raw single-source scans out of the welcome and sync
// projections, including when the library has many thousands of local files.
const syncWorkFilter = `WHERE w.id IN (
	SELECT id FROM works WHERE manual=1 UNION SELECT id FROM works WHERE translations<>'' UNION SELECT work_id FROM work_aliases WHERE shared=1)`
const projectedWorkFilter = `WHERE w.projected=1`

// Load metadata and children in three indexed queries. A full projection does
// not issue queries for each individual work or join every alias to each episode.
func listWorksHeadersTx(tx *sqlite.Tx, filter string, args ...any) ([]Work, error) {
	out, _, err := listWorksHeadersMapTx(tx, filter, args...)
	return out, err
}

func listWorksHeadersMapTx(tx *sqlite.Tx, filter string, args ...any) ([]Work, map[string]*Work, error) {
	rows, err := tx.Query("SELECT w.id,w.item,w.updated_at,w.translations FROM works w "+filter+" ORDER BY w.id", args...)
	if err != nil || len(rows.Values) == 0 {
		return nil, nil, err
	}
	out := make([]Work, len(rows.Values))
	byID := make(map[string]*Work, len(out))
	for i, r := range rows.Values {
		w := &out[i]
		w.ID, w.UpdatedAt = readText(r[0]), readTime(r[2].(int64))
		if err := json.Unmarshal([]byte(readText(r[1])), &w.Item); err != nil {
			return nil, nil, err
		}
		if raw := readText(r[3]); raw != "" {
			if err := json.Unmarshal([]byte(raw), &w.Translations); err != nil {
				return nil, nil, err
			}
		}
		w.removeLegacyTVmazeMetadata()
		byID[w.ID] = w
	}
	rows, err = tx.Query("SELECT a.work_id,a.alias FROM work_aliases a WHERE a.work_id IN (SELECT w.id FROM works w "+filter+") ORDER BY a.work_id,a.alias", args...)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows.Values {
		w := byID[readText(r[0])]
		w.Aliases = append(w.Aliases, readText(r[1]))
	}
	return out, byID, nil
}

func listWorksTx(tx *sqlite.Tx, filter string, args ...any) ([]Work, error) {
	out, byID, err := listWorksHeadersMapTx(tx, filter, args...)
	if err != nil || len(out) == 0 {
		return out, err
	}
	rows, err := tx.Query("SELECT e.work_id,e.metadata FROM work_episodes e WHERE e.work_id IN (SELECT w.id FROM works w "+filter+") ORDER BY e.work_id,e.season,e.episode", args...)
	if err != nil {
		return nil, err
	}
	for _, r := range rows.Values {
		var ep Episode
		if err := json.Unmarshal([]byte(readText(r[1])), &ep); err != nil {
			return nil, err
		}
		w := byID[readText(r[0])]
		w.Episodes = append(w.Episodes, ep)
	}
	return out, nil
}

func getWorkTx(tx *sqlite.Tx, alias string) (Work, error) {
	rows, err := listWorksTx(tx, "WHERE w.id=COALESCE((SELECT work_id FROM work_aliases WHERE alias=?),?)", alias, alias)
	if err != nil {
		return Work{}, err
	}
	if len(rows) == 0 {
		return Work{}, fs.ErrNotExist
	}
	return rows[0], nil
}

func workIdentity(item MediaItem) model.WorkIdentity {
	var ids map[string]string
	if item.ExternalIDsJSON != "" {
		_ = json.Unmarshal([]byte(item.ExternalIDsJSON), &ids)
	}
	return model.NewWorkIdentity(item.Kind, item.Title, item.OriginalTitle, item.Year, ids)
}

func workLookupKeys(w model.WorkIdentity) []string {
	var keys []string
	for k, v := range w.ExternalIDs {
		if model.CanonicalWorkID(k) {
			keys = append(keys, libraryID("identity", w.Kind, w.Edition, w.Season, k, v))
		}
	}
	if w.Year > 0 {
		for _, title := range []string{w.Title, w.OriginalTitle} {
			if title != "" {
				keys = append(keys, libraryID("identity", w.Kind, w.Edition, w.Season, strconv.Itoa(w.Year), title))
			}
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func findWorkTx(tx *sqlite.Tx, item MediaItem, exclude string) (Work, error) {
	if item.Kind != "movie" && item.Kind != "series" || DecodeMediaMetadata(item.MetadataJSON).Live {
		return Work{}, fs.ErrNotExist
	}
	identity := workIdentity(item)
	keys := workLookupKeys(identity)
	if len(keys) == 0 {
		return Work{}, fs.ErrNotExist
	}
	args := []any{exclude}
	for _, k := range keys {
		args = append(args, k)
	}
	rows, err := tx.Query("SELECT w.id,w.item,w.translations FROM works w WHERE w.id<>? AND w.id IN (SELECT work_id FROM work_keys WHERE lookup IN (?"+strings.Repeat(",?", len(keys)-1)+"))", args...)
	if err != nil {
		return Work{}, err
	}
	var found string
	strong, ambiguous := false, false
	for _, r := range rows.Values {
		var candidate MediaItem
		if err := json.Unmarshal([]byte(readText(r[1])), &candidate); err != nil {
			return Work{}, err
		}
		matched, shared := identity.Match(workIdentity(candidate))
		if !matched && readText(r[2]) != "" && identity.Compatible(workIdentity(candidate)) {
			var names map[string]WorkTranslation
			if err := json.Unmarshal([]byte(readText(r[2])), &names); err != nil {
				return Work{}, err
			}
			for _, name := range names {
				candidate.Title, candidate.OriginalTitle = name.Title, name.OriginalTitle
				if matched, shared = identity.Match(workIdentity(candidate)); matched {
					break
				}
			}
		}
		if !matched || strong && !shared {
			continue
		}
		if found != "" && shared == strong {
			ambiguous = true
			continue
		}
		found, strong, ambiguous = readText(r[0]), shared, false
	}
	if found == "" || ambiguous {
		return Work{}, fs.ErrNotExist
	}
	return getWorkTx(tx, found)
}

func storeWorkTx(tx *sqlite.Tx, w Work) error {
	m := DecodeMediaMetadata(w.Item.MetadataJSON)
	raw, err := json.Marshal(w.Item)
	if err != nil {
		return err
	}
	manual := w.Item.ScrapeLocked || m.ManualMatch || m.ScrapeEditedAt > 0
	projected := manual || len(w.Translations) > 0 || len(w.Aliases) > 1 || slices.ContainsFunc(w.Aliases, func(a string) bool { return strings.HasPrefix(a, "catalog:") })
	var translations string
	if len(w.Translations) > 0 {
		data, err := json.Marshal(w.Translations)
		if err != nil {
			return err
		}
		translations = string(data)
	}
	_, err = tx.Execute(`INSERT INTO works(id,item,updated_at,manual,projected,translations) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
		item=excluded.item, updated_at=excluded.updated_at, manual=excluded.manual, projected=excluded.projected, translations=excluded.translations`,
		w.ID, string(raw), timeValue(w.UpdatedAt), manual, projected, translations)
	if err != nil {
		return err
	}
	for _, alias := range w.Aliases {
		if alias == w.ID || alias == "" {
			continue
		}
		if _, err := tx.Execute(`INSERT INTO work_aliases(alias,work_id) VALUES(?,?) ON CONFLICT(alias) DO UPDATE SET work_id=excluded.work_id WHERE work_id<>excluded.work_id`, alias, w.ID); err != nil {
			return err
		}
	}
	if _, err := tx.Execute("DELETE FROM work_keys WHERE work_id=?", w.ID); err != nil {
		return err
	}
	keys := workLookupKeys(workIdentity(w.Item))
	for _, tr := range w.Translations {
		name := w.Item
		name.Title, name.OriginalTitle = tr.Title, tr.OriginalTitle
		keys = append(keys, workLookupKeys(workIdentity(name))...)
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if _, err := tx.Execute("INSERT INTO work_keys VALUES(?,?)", key, w.ID); err != nil {
			return err
		}
	}
	for _, ep := range w.Episodes {
		raw, err := json.Marshal(ep)
		if err != nil {
			return err
		}
		if _, err = tx.Execute(`INSERT INTO work_episodes VALUES(?,?,?,?) ON CONFLICT(work_id,season,episode)
			DO UPDATE SET metadata=excluded.metadata WHERE metadata<>excluded.metadata`, w.ID, ep.SeasonNum, ep.EpisodeNum, string(raw)); err != nil {
			return err
		}
	}
	return nil
}

func putWorkTx(tx *sqlite.Tx, in Work, force bool) (Work, error) {
	if !eligibleWork(in.Item) || len(in.Aliases) == 0 || in.Aliases[0] == "" {
		return Work{}, fs.ErrInvalid
	}
	if in.UpdatedAt.IsZero() {
		in.UpdatedAt = time.Now().UTC()
	}
	in.UpdatedAt = in.UpdatedAt.UTC().Truncate(time.Microsecond)
	in.removeLegacyTVmazeMetadata()
	in.seedTranslations()
	// Catalog, scanner and sync paths can all reach an existing work by
	// different aliases. A reconfigured source may reuse an opaque item ID.
	var prior Work
	var detached string
	for _, alias := range in.Aliases {
		w, err := getWorkTx(tx, alias)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Work{}, err
		}
		if !force && conflictingWork(w.Item, in.Item) && !w.Item.ScrapeLocked && !DecodeMediaMetadata(w.Item.MetadataJSON).ManualMatch && DecodeMediaMetadata(in.Item.MetadataJSON).ScrapeEditedAt == 0 {
			detached = w.ID
			continue
		}
		prior = w
		break
	}
	if prior.ID == "" {
		var err error
		prior, err = findWorkTx(tx, in.Item, detached)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Work{}, err
		}
	}
	id := prior.ID
	if id == "" {
		id = in.ID
		if id == "" {
			id = libraryID("work", in.Aliases[0])
		}
		if id == detached {
			id = libraryID("work", in.Aliases[0], in.Item.Title, strconv.Itoa(in.Item.Year), in.Item.ExternalIDsJSON)
		}
	}
	if in.ID != "" && in.ID != id {
		in.Aliases = append(in.Aliases, in.ID)
	}
	merged, reset := mergeWork(id, prior, in, force)
	// A provisional scan can have neither a year nor a public ID. When a
	// scrape supplies new evidence, join its previously independent work
	// to an unambiguous existing work and retain the old ID as a redirect.
	var redirect string
	if prior.ID != "" && !slices.Equal(workLookupKeys(workIdentity(prior.Item)), workLookupKeys(workIdentity(merged.Item))) {
		target, err := findWorkTx(tx, merged.Item, id)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Work{}, err
		}
		if target.ID != "" {
			redirect, id = id, target.ID
			merged.Aliases = append(merged.Aliases, redirect)
			merged, reset = mergeWork(id, target, merged, force)
		}
	}
	if reset {
		if _, err := tx.Execute("DELETE FROM work_episodes WHERE work_id=?", id); err != nil {
			return Work{}, err
		}
	}
	if err := storeWorkTx(tx, merged); err != nil {
		return Work{}, err
	}
	if redirect != "" {
		if _, err := tx.Execute("DELETE FROM works WHERE id=?", redirect); err != nil {
			return Work{}, err
		}
	}
	if detached != "" && detached != id {
		if _, err := tx.Execute("DELETE FROM works WHERE id=? AND NOT EXISTS(SELECT 1 FROM work_aliases WHERE work_id=?)", detached, detached); err != nil {
			return Work{}, err
		}
	}
	return merged, nil
}
