package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/egoist/mygo/plugins/sqlite"
)

const DefaultDBQuota int64 = 256 << 20

type PluginDB struct{ db *sqlite.DB }

func OpenPluginDB(ctx context.Context, path string, quota int64) (*PluginDB, error) {
	if quota <= 0 {
		quota = DefaultDBQuota
	}
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if st, err := os.Lstat(path + suffix); err == nil && !st.Mode().IsRegular() {
				return nil, errors.New("unsafe plugin database path")
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{BusyTimeout: 3 * time.Second})
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			db.Close()
		}
	}()
	for _, sql := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=3000",
		"PRAGMA trusted_schema=OFF",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA cache_size=-16000",
		"PRAGMA mmap_size=134217728",
	} {
		if _, err = db.Query(ctx, sql); err != nil {
			return nil, err
		}
	}
	rows, err := db.Query(ctx, "PRAGMA page_size")
	if err != nil {
		return nil, err
	}
	pages := quota / rows.Values[0][0].(int64)
	if pages < 1 {
		return nil, errors.New("database quota smaller than one page")
	}
	rows, err = db.Query(ctx, fmt.Sprintf("PRAGMA max_page_count=%d", pages))
	if err != nil {
		return nil, err
	}
	if rows.Values[0][0].(int64) > pages {
		return nil, errors.New("database exceeds plugin quota")
	}
	success = true
	return &PluginDB{db}, nil
}

// SQLite's authorizer rejects ATTACH, transaction control and VACUUM INTO.
// Only permit data statements and a small set of read-only introspection
// pragmas. In particular plugins may never reset max_page_count.
var dataSQL = regexp.MustCompile(`(?i)^\s*(?:select|with|insert|replace|update|delete|create|alter|drop|values|analyze|reindex)\b`)
var readPragma = regexp.MustCompile(`(?i)^\s*pragma\s+(?:page_size|page_count|max_page_count|journal_mode|busy_timeout|user_version|table_info\(\w+\))\s*;?\s*$`)

func checkSQL(sql string) error {
	if !dataSQL.MatchString(sql) && !readPragma.MatchString(sql) {
		return errors.New("statement not permitted in a plugin database")
	}
	return nil
}

func (d *PluginDB) Close() error { return d.db.Close() }
func (d *PluginDB) Exec(ctx context.Context, sql string, args ...any) (sqlite.Result, error) {
	if e := checkSQL(sql); e != nil {
		return sqlite.Result{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return d.db.Execute(ctx, sql, args...)
}

func (d *PluginDB) Query(ctx context.Context, sql string, args ...any) ([]map[string]any, error) {
	if e := checkSQL(sql); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := d.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, len(rows.Values))
	for n, row := range rows.Values {
		item := map[string]any{}
		for j, v := range row {
			item[rows.Columns[j]] = v
		}
		out[n] = item
	}
	return out, nil
}

func (d *PluginDB) Transaction(ctx context.Context, stmts []sqlite.Statement) ([]sqlite.Result, error) {
	for _, s := range stmts {
		if err := checkSQL(s.SQL); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return d.db.Transaction(ctx, stmts)
}

// Migrate commits the schema and user_version together. Repeating an
// already applied migration is safe, even from another player.
func (d *PluginDB) Migrate(ctx context.Context, version int, stmts []sqlite.Statement) error {
	if version < 1 || version > 2147483647 {
		return errors.New("invalid migration version")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return d.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("PRAGMA user_version")
		if err != nil {
			return err
		}
		if rows.Values[0][0].(int64) >= int64(version) {
			return nil
		}
		for _, s := range stmts {
			if err = checkSQL(s.SQL); err != nil {
				return err
			}
			if _, err = tx.Execute(s.SQL, s.Args...); err != nil {
				return err
			}
		}
		_, err = tx.Execute(fmt.Sprintf("PRAGMA user_version=%d", version))
		return err
	})
}

func statements(v any) ([]sqlite.Statement, error) {
	if sql, ok := v.(string); ok {
		return []sqlite.Statement{{SQL: sql}}, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, errors.New("expected statement array")
	}
	out := make([]sqlite.Statement, len(items))
	for n, item := range items {
		switch x := item.(type) {
		case string:
			out[n].SQL = x
		case map[string]any:
			out[n].SQL, _ = x["sql"].(string)
			out[n].Args, _ = x["args"].([]any)
			if out[n].Args == nil {
				out[n].Args, _ = x["params"].([]any)
			}
		case []any:
			if len(x) > 0 {
				out[n].SQL, _ = x[0].(string)
				out[n].Args = x[1:]
				if len(x) == 2 {
					if params, ok := x[1].([]any); ok {
						out[n].Args = params
					}
				}
			}
		}
		if out[n].SQL == "" {
			return nil, fmt.Errorf("missing SQL at statement %d", n)
		}
	}
	return out, nil
}

func (i *PluginInstance) dbAPI() map[string]any {
	api := map[string]any{}
	for _, op := range []string{"exec", "query", "transaction", "migrate"} {
		api[op] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if err := i.checkPermission(PermissionStorageDB); err != nil {
				return moejs.Undefined(), err
			}
			first, e := i.rt.ToGo(moejs.Arg(args, 0))
			if e != nil {
				return moejs.Undefined(), e
			}
			second, e := i.rt.ToGo(moejs.Arg(args, 1))
			if e != nil {
				return moejs.Undefined(), e
			}
			return i.async(func() (any, error) {
				d, err := i.openDB()
				if err != nil {
					return nil, err
				}
				sql, _ := first.(string)
				params, _ := second.([]any)
				switch op {
				case "exec":
					return d.Exec(i.ctx, sql, params...)
				case "query":
					return d.Query(i.ctx, sql, params...)
				case "transaction":
					stmts, e := statements(first)
					if e != nil {
						return nil, e
					}
					return d.Transaction(i.ctx, stmts)
				default:
					version, _ := first.(int64)
					stmts, e := statements(second)
					if e != nil {
						return nil, e
					}
					return nil, d.Migrate(i.ctx, int(version), stmts)
				}
			}), nil
		})
	}
	return api
}

func (i *PluginInstance) openDB() (*PluginDB, error) {
	i.dbMu.Lock()
	defer i.dbMu.Unlock()
	if i.db != nil {
		return i.db, nil
	}
	path := ":memory:"
	if i.opts.DataDir != "" {
		path = filepath.Join(i.opts.DataDir, "store.sqlite")
	}
	d, err := OpenPluginDB(i.ctx, path, i.opts.DBQuota)
	i.db = d
	return d, err
}

// async runs host work off-loop. JSON serialization also normalizes Go
// structs (including SQLite results) before creating JS values.
func (i *PluginInstance) async(work func() (any, error)) moejs.Value {
	p, settle := i.loop.NewPromise()
	i.workers.Add(1)
	go func() {
		defer i.workers.Done()
		result, err := work()
		var decoded any
		if err == nil {
			var data []byte
			data, err = json.Marshal(result)
			if err == nil {
				err = json.Unmarshal(data, &decoded)
			}
		}
		settle(func(rt *moejs.Runtime) (moejs.Value, error) {
			if err != nil {
				return moejs.Undefined(), err
			}
			return rt.FromGo(decoded)
		})
	}()
	return p
}
