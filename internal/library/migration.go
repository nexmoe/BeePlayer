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
	historyMigration        = "history.json-v1"
	seasonMetadataMigration = "series-season-metadata-v1"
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
