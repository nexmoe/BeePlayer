package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/model"
)

const (
	historyMigration            = "history.json-v1"
	seasonMetadataMigration     = "series-season-metadata-v1"
	localPersonalVideoMigration = "local-personal-video-v1"
)

func (d *DB) migrateSeriesSeasonMetadata(ctx context.Context) error {
	const query = "SELECT 1 FROM data_migrations WHERE name=?"
	rows, err := d.db.Query(ctx, query, seasonMetadataMigration)
	if err != nil || len(rows.Values) != 0 {
		return err
	}
	return d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query(query, seasonMetadataMigration)
		if err != nil || len(rows.Values) != 0 {
			return err
		}
		if _, err := tx.Execute(`UPDATE media_items SET scrape_pending=1
			WHERE kind='series' AND scrape_locked=0 AND scrape_pending=0
			AND metadata_json NOT LIKE '%"seasons"%'`); err != nil {
			return err
		}
		_, err = tx.Execute("INSERT INTO data_migrations VALUES (?)", seasonMetadataMigration)
		return err
	})
}

func (d *DB) migrateLocalPersonalVideos(ctx context.Context) error {
	const query = "SELECT 1 FROM data_migrations WHERE name=?"
	rows, err := d.db.Query(ctx, query, localPersonalVideoMigration)
	if err != nil || len(rows.Values) != 0 {
		return err
	}
	return d.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		rows, err := tx.Query(query, localPersonalVideoMigration)
		if err != nil || len(rows.Values) != 0 {
			return 0, err
		}
		candidates, err := txList(tx, items, `WHERE kind='movie' AND scrape_locked=0 AND overview='' AND rating=0
			AND external_ids_json IN ('','{}')
			AND (poster_key='' OR poster_key LIKE 'frame:%' OR poster_key LIKE 'embedded:%')`)
		if err != nil {
			return 0, err
		}
		var touched CatalogMask
		for _, item := range candidates {
			if !isUnenrichedMovieRow(item) {
				continue
			}
			attached, err := listMovieSourceFilesTx(tx, item.ID)
			if err != nil {
				return 0, err
			}
			if len(attached) == 0 {
				continue
			}
			allStorage := true
			for _, f := range attached {
				if !isStorageSourceKind(f.sourceKind) {
					allStorage = false
					break
				}
			}
			if !allStorage {
				continue
			}
			var toDemote []movieFileSource
			if !item.scrapePending && canDemoteAttachedMovieFiles(attached) {
				toDemote = attached
			} else {
				for _, f := range attached {
					if isCinemaReleaseName(f.file.Path) {
						continue
					}
					parsed := ParseFilename(f.file.Path)
					if isPersonalVideoFilename(f.file.Path) || isShortUntaggedVideo(f.file.Path, parsed, f.file.DurationSec) {
						toDemote = append(toDemote, f)
					}
				}
			}
			if len(toDemote) == 0 {
				continue
			}
			mask, err := demoteMovieFilesToVideoTx(tx, item, len(attached), toDemote, true)
			if err != nil {
				return 0, err
			}
			touched |= mask
		}
		if _, err := tx.Execute("INSERT INTO data_migrations VALUES (?)", localPersonalVideoMigration); err != nil {
			return 0, err
		}
		return touched, nil
	})
}

// LegacyMediaKey preserves local locations. Network locations use a stable
// digest so old URLs containing passwords or signed queries stay out of SQLite.
func LegacyMediaKey(location string) string {
	if strings.Contains(location, "://") {
		return fmt.Sprintf("legacy-url:%x", sha256.Sum256([]byte(location)))
	}
	return location
}

func (d *DB) MigrateHistory(ctx context.Context, filename string) error {
	query := "SELECT 1 FROM data_migrations WHERE name=?"
	rows, err := d.db.Query(ctx, query, historyMigration)
	if err != nil || len(rows.Values) != 0 {
		return err
	}
	data, err := os.ReadFile(filename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var entries []model.HistoryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("decode playback history: %w", err)
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[j].Date.Before(entries[i].Date) })
	return d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query(query, historyMigration)
		if err != nil || len(rows.Values) != 0 {
			return err
		}
		insert := progress.insert() + " ON CONFLICT(media_key) DO NOTHING"
		for _, e := range entries {
			if strings.TrimSpace(e.URL) == "" {
				continue
			}
			v := WatchProgress{
				MediaKey: LegacyMediaKey(e.URL), PositionSec: max(0, e.Progress.Seconds()), DurationSec: max(0, e.Duration.Seconds()),
				Watched: e.Duration > 0 && e.Progress >= e.Duration, LastPlayedAt: e.Date, UpdatedAt: e.Date, SyncRev: 1,
			}
			if _, err := tx.Execute(insert, progress.values(v)...); err != nil {
				return err
			}
		}
		_, err = tx.Execute("INSERT INTO data_migrations VALUES (?)", historyMigration)
		return err
	})
}

func validateSourceConfig(raw string) error {
	if raw == "" {
		return nil
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(raw), &config); err != nil || config == nil {
		return errors.New("source config must be a JSON object")
	}
	var inspect func(any) bool
	inspect = func(value any) bool {
		switch v := value.(type) {
		case map[string]any:
			for k, item := range v {
				key := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(k))
				switch key {
				case "password", "passphrase", "privatekey", "accesskeyid", "secretaccesskey", "secret", "apikey", "token", "accesstoken", "bearertoken", "refreshtoken", "sessiontoken", "authorization", "credentials":
					return false
				}
				if !inspect(item) {
					return false
				}
			}
		case []any:
			for _, item := range v {
				if !inspect(item) {
					return false
				}
			}
		case string:
			if strings.Contains(v, "://") {
				u, err := url.Parse(v)
				return err == nil && u.User == nil && u.RawQuery == "" && u.Fragment == ""
			}
		}
		return true
	}
	if !inspect(config) {
		return errors.New("source config must use secret_ref for credentials")
	}
	return nil
}
