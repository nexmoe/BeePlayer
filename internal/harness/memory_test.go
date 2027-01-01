// Surface: Agent SQLite upgrades, preference management and privacy controls.
package harness

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSavedPreferences(t *testing.T) {
	t.Run("user upgrades a database from before memory and can edit preferences without losing a chat", func(t *testing.T) {
		// Given a version 4 store containing a conversation.
		dir := t.TempDir()
		ctx := t.Context()
		db, err := OpenStore(ctx, filepath.Join(dir, "agent", "agent.sqlite"))
		check(t, err)
		th := freeChat(t, db, "Saved conversation")
		_, err = db.db.Execute(ctx, "DROP TABLE agent_memories")
		check(t, err)
		_, err = db.db.Execute(ctx, "PRAGMA user_version=4")
		check(t, err)
		check(t, db.Close())
		// When the upgraded app creates an entry and then edits its category and key.
		s := openRunner(t, Config{DataDir: dir})
		m, err := s.SaveMemory(ctx, Memory{Category: " Interaction ", Key: "  Reply   Style ", Content: "Short responses"})
		check(t, err)
		if m.Category != "interaction" || m.Key != "reply style" {
			t.Fatal(m)
		}
		duplicate := Memory{Category: "INTERACTION", Key: "reply style", Content: "Not requested"}
		if _, err = s.SaveMemory(ctx, duplicate); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("duplicate overwritten: %v", err)
		}
		m.Category, m.Key = "recommendation", "style"
		m, err = s.SaveMemory(ctx, m)
		check(t, err)
		// Then the edit survives and the original chat remains intact.
		entries, err := s.ListMemories(ctx)
		check(t, err)
		chat, err := s.GetThread(ctx, th.ID)
		check(t, err)
		if chat.Title != "Saved conversation" || len(entries) != 1 || entries[0] != m {
			t.Fatalf("chat=%s entries=%v", chat.Title, entries)
		}
	})
	t.Run("user saves the same fact concurrently from multiple chats and sees a single entry", func(t *testing.T) {
		// Given a new shared fact.
		ctx := t.Context()
		s := openRunner(t, Config{})
		m := Memory{Category: "other", Key: "class", Content: "Reviews of movies about 2001"}
		// When independent tools write the same preference together.
		var group sync.WaitGroup
		for range 12 {
			group.Go(func() {
				if _, _, err := (ToolContext{Service: s}).Remember(ctx, m); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		// Then a case-insensitive search by the singular word resolves one entry.
		results, err := (ToolContext{Service: s}).Recall(ctx, "movie", "")
		check(t, err)
		if len(results) != 1 || results[0].Content != m.Content {
			t.Fatal(results)
		}
		results, err = (ToolContext{Service: s}).Recall(ctx, "2001", "other")
		check(t, err)
		if len(results) != 1 || results[0].Content != m.Content {
			t.Fatal(results)
		}
	})
	t.Run("user can remove a memory while disabled and a delayed edit cannot restore it", func(t *testing.T) {
		// Given memory is switched off after saving a fact.
		ctx := t.Context()
		s := openRunner(t, Config{})
		m, err := s.SaveMemory(ctx, Memory{Category: "personal", Key: "instrument", Content: "我会弹钢琴"})
		check(t, err)
		check(t, s.SetMemoryEnabled(ctx, false))
		tc := ToolContext{Service: s, ThreadID: "chat"}
		// When the user manages retained data from settings.
		if _, err = tc.Recall(ctx, "", ""); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled recall", err)
		}
		if _, _, err = tc.SearchConversations(ctx, "钢琴", 0, 10); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled search", err)
		}
		if err = tc.Forget(ctx, m.ID); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled forget", err)
		}
		check(t, s.DeleteMemory(ctx, m.ID))
		if _, err = s.SaveMemory(ctx, m); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("stale edit", err)
		}
		check(t, s.SetMemoryEnabled(ctx, true))
		// Then stale results do not reappear after enabling memory.
		entries, err := tc.Recall(ctx, "", "")
		check(t, err)
		if len(entries) != 0 {
			t.Fatalf("deleted memory restored: %+v", entries)
		}
	})
	t.Run("user can reject blank fields and oversized or binary input without damaging preferences", func(t *testing.T) {
		// Given an editable memory and a valid 400-character CJK entry.
		ctx := t.Context()
		s := openRunner(t, Config{})
		m, err := s.SaveMemory(ctx, Memory{Category: "personal", Key: "sample", Content: strings.Repeat("汉", 400)})
		check(t, err)
		// When invalid updates are attempted.
		bad := m
		for _, value := range []string{"   ", strings.Repeat("a", 401), "\x00", "data:image/jpeg;base64,AA=="} {
			bad.Content = value
			if _, err = s.SaveMemory(ctx, bad); !errors.Is(err, fs.ErrInvalid) {
				t.Fatalf("invalid value %q saved: %v", value, err)
			}
		}
		// Then the original survives unchanged.
		entries, err := s.ListMemories(ctx)
		check(t, err)
		if len(entries) != 1 || entries[0] != m {
			t.Fatal(entries)
		}
	})
	t.Run("synced memory operations upsert, delete idempotently, and tag events", func(t *testing.T) {
		ctx := t.Context()
		s := openRunner(t, Config{})
		enabled, set, err := s.MemoryEnabledState(ctx)
		check(t, err)
		if !enabled || set {
			t.Fatalf("initial MemoryEnabledState = (%v, %v), want (true, false)", enabled, set)
		}
		events := make(chan Event, 8)
		unsub := s.Events.Subscribe(func(ev Event) {
			if ev.Type == "memories.updated" {
				events <- ev
			}
		})
		defer unsub()

		check(t, s.ApplySyncedMemory(ctx, Memory{Category: "subtitle", Key: "lang", Content: "Prefer zh-Hans"}))
		ev := <-events
		if ev.Data != "sync" {
			t.Fatalf("synced apply event data = %v, want sync", ev.Data)
		}
		// Identical apply is a no-op and preserves the existing ID.
		rows, err := s.ListMemories(ctx)
		check(t, err)
		if len(rows) != 1 || rows[0].Content != "Prefer zh-Hans" {
			t.Fatalf("unexpected rows: %+v", rows)
		}
		firstID := rows[0].ID
		check(t, s.ApplySyncedMemory(ctx, Memory{Category: "subtitle", Key: "lang", Content: "Prefer zh-Hans"}))
		check(t, s.ApplySyncedMemory(ctx, Memory{Category: "subtitle", Key: "lang", Content: "Prefer bilingual"}))
		ev = <-events
		if ev.Data != "sync" {
			t.Fatalf("synced update event data = %v, want sync", ev.Data)
		}
		rows, err = s.ListMemories(ctx)
		check(t, err)
		if len(rows) != 1 || rows[0].ID != firstID || rows[0].Content != "Prefer bilingual" {
			t.Fatalf("expected in-place update preserving ID %q, got %+v", firstID, rows)
		}

		check(t, s.SetSyncedMemoryEnabled(ctx, false))
		ev = <-events
		if ev.Data != "sync" {
			t.Fatalf("synced toggle event data = %v, want sync", ev.Data)
		}
		enabled, set, err = s.MemoryEnabledState(ctx)
		check(t, err)
		if enabled || !set {
			t.Fatalf("MemoryEnabledState after disable = (%v, %v), want (false, true)", enabled, set)
		}

		check(t, s.DeleteSyncedMemory(ctx, "subtitle", "lang"))
		ev = <-events
		if ev.Data != "sync" {
			t.Fatalf("synced delete event data = %v, want sync", ev.Data)
		}
		// Second delete is idempotent.
		check(t, s.DeleteSyncedMemory(ctx, "subtitle", "lang"))
		rows, err = s.ListMemories(ctx)
		check(t, err)
		if len(rows) != 0 {
			t.Fatalf("expected empty memories after delete, got %+v", rows)
		}
	})
}
