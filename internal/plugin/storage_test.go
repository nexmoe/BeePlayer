package plugin

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestReactiveState(t *testing.T) {
	t.Run("user changes one nested value without allowing subscribers to edit the store", func(t *testing.T) {
		// Given a persisted namespace with a nested object.
		file := filepath.Join(t.TempDir(), "state.json")
		h := NewStateHub(file)
		initial := map[string]any{"account": map[string]any{"name": "Bee"}}
		if e := h.CreateStore("profile", initial, true); e != nil {
			t.Fatal(e)
		}
		initial["account"].(map[string]any)["name"] = "changed"
		if got := h.Get("profile", "account.name"); got != "Bee" {
			t.Fatal(got)
		}
		if e := h.CreateStore("temp", nil, false); e != nil {
			t.Fatal(e)
		}
		var names []string
		off := h.Subscribe("profile", "account", func(v any) {
			item := v.(map[string]any)
			names = append(names, item["name"].(string))
			item["name"] = "changed"
		})
		// When a user edits an account and the observer mutates its own snapshot.
		if e := h.Set("profile", "account.name", "Alice"); e != nil {
			t.Fatal(e)
		}
		if e := h.Patch("profile", map[string]any{"age": 30}); e != nil {
			t.Fatal(e)
		}
		off()
		h.Get("profile", "account").(map[string]any)["name"] = "changed"
		if e := h.Set("profile", "account.id", 7); e != nil {
			t.Fatal(e)
		}
		// Then only applicable snapshots arrive and the restart retains the real edit.
		if fmt.Sprint(names) != "[Alice]" || h.Get("profile", "account.name") != "Alice" {
			t.Fatal(names, h.Get("profile", ""))
		}
		loaded := NewStateHub(file)
		if e := loaded.CreateStore("profile", nil, true); e != nil {
			t.Fatal(e)
		}
		if loaded.Get("profile", "account.id") != float64(7) || loaded.Get("profile", "account.name") != "Alice" {
			t.Fatal(loaded.Get("profile", ""))
		}
		if e := loaded.Set("temp", "bad", 1); e == nil {
			t.Fatal("ephemeral namespace persisted")
		}
		if e := h.Set("profile", "bad", make(chan int)); e == nil {
			t.Fatal("non JSON accepted")
		}
	})
	t.Run("user keeps independent updates from simultaneous windows", func(t *testing.T) {
		// Given a single namespace used by several windows.
		h := NewStateHub()
		if e := h.CreateStore("ui", nil, false); e != nil {
			t.Fatal(e)
		}
		var wg sync.WaitGroup
		// When concurrent clients patch independent fields.
		for n := range 40 {
			wg.Go(func() {
				key := fmt.Sprint(n)
				off := h.Subscribe("ui", key, func(v any) {
					if v != float64(n) {
						t.Error(key, v)
					}
				})
				defer off()
				if e := h.Patch("ui", map[string]any{key: n}); e != nil {
					t.Error(e)
				}
				_ = h.Get("ui", key)
			})
		}
		wg.Wait()
		// Then no updates have been lost.
		if len(h.Get("ui", "").(map[string]any)) != 40 {
			t.Fatal(h.Get("ui", ""))
		}
	})
}

func TestPluginDB(t *testing.T) {
	t.Run("user can migrate once and roll back a failed transaction without bypassing the quota", func(t *testing.T) {
		// Given a real scoped SQLite file and a small quota.
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "store.sqlite")
		d, e := OpenPluginDB(ctx, path, 64<<10)
		if e != nil {
			t.Fatal(e)
		}
		defer d.Close()
		for pragma, want := range map[string]any{"journal_mode": "wal", "busy_timeout": int64(3000)} {
			rows, e := d.Query(ctx, "PRAGMA "+pragma)
			if e != nil || rows[0][strings.TrimPrefix(pragma, "busy_")] != want {
				t.Fatal(pragma, rows, e)
			}
		}
		migration := []sqlite.Statement{{SQL: "create table events(name text unique)"}}
		for range 2 {
			if e = d.Migrate(ctx, 1, migration); e != nil {
				t.Fatal(e)
			}
		}
		// When the user submits conflicting updates and attempts to exceed the quota.
		if _, e = d.Transaction(ctx, []sqlite.Statement{{SQL: "insert into events values(?)", Args: []any{"first"}}, {SQL: "insert into events values('first')"}}); e == nil {
			t.Fatal("duplicate accepted")
		}
		if _, e = d.Exec(ctx, "insert into events values(zeroblob(100000))"); e == nil {
			t.Fatal("quota not enforced")
		}
		for _, sql := range []string{"pragma max_page_count=999999", "/*test*/ PRAGMA busy_timeout=0", "ATTACH ':memory:' AS other", "select 1; pragma journal_mode=off"} {
			if _, e = d.Query(ctx, sql); e == nil {
				t.Fatal("unsafe statement", sql)
			}
		}
		// Then the table remains empty, usable and cancellable.
		if rows, e := d.Query(ctx, "select * from events"); e != nil || len(rows) != 0 {
			t.Fatal(rows, e)
		}
		if _, e = d.Exec(ctx, "insert into events values(?)", "valid"); e != nil {
			t.Fatal(e)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, e = d.Query(cancelled, "select * from events"); !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
		if e = d.Close(); e != nil {
			t.Fatal(e)
		}
		if _, e = d.Query(ctx, "select 1"); !errors.Is(e, sqlite.ErrClosed) {
			t.Fatal(e)
		}
	})
	t.Run("user queries a private database asynchronously from JavaScript", func(t *testing.T) {
		// Given a v2 plugin with storage permission.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{BeePlayerAPIVersion: 2, Permissions: []string{PermissionStorageDB}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		done := make(chan string, 1)
		off := i.SubscribeLogs(func(e LogEntry) { done <- e.Message })
		defer off()
		// When the plugin executes a migration, parameterized write and transaction.
		mustEval(t, i, `void (async () => {
 const db=beeplayer.db;
 await db.migrate(1,["create table events(id integer)"]);
 await db.exec("insert into events values(?)",[3]);
 await db.transaction([{sql:"insert into events values(?)",args:[4]}]);
 console.info((await db.query("select sum(id) as total from events"))[0].total)
 })().catch(e=>console.error(String(e)))`)
		// Then the asynchronous query returns the committed rows.
		select {
		case got := <-done:
			if got != "7" {
				t.Fatal(got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("database promise never settled")
		}
	})
}
