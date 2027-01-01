package harness

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/sqlite"
)

// Memory is a single fact or preference shared across home and video chats.
// Category and Key together identify the preference. Its ID survives edits.
type Memory struct {
	ID        string    `json:"id"`
	Category  string    `json:"category"`
	Key       string    `json:"key"`
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updatedAt"`
}

var memories = record[Memory]{
	table: "agent_memories", keys: 1, columns: strings.Fields("id category key content updated_at"),
	read: func(row []any) (Memory, error) {
		return Memory{ID: readString(row[0]), Category: readString(row[1]), Key: readString(row[2]), Content: readString(row[3]), UpdatedAt: readTime(row[4])}, nil
	},
}

// A resumed CLI session may still hold previously injected preferences. Start
// a fresh session if the preferences changed since that turn was admitted.
type memoryState struct {
	Enabled   bool  `json:"enabled"`
	ChangedAt int64 `json:"changedAt"`
}

const memoryStateSQL = `SELECT value FROM agent_options WHERE name='memory'`

func decodeMemoryState(rows sqlite.Rows, err error) (memoryState, error) {
	state := memoryState{Enabled: true}
	if err == nil && len(rows.Values) > 0 {
		err = json.Unmarshal([]byte(readString(rows.Values[0][0])), &state)
	}
	if err != nil {
		return memoryState{}, err
	}
	return state, nil
}

func (s *Service) MemoryEnabled(ctx context.Context) (bool, error) {
	state, err := decodeMemoryState(s.Store.db.Query(ctx, memoryStateSQL))
	return state.Enabled, err
}

func (s *Service) MemoryEnabledState(ctx context.Context) (enabled bool, set bool, err error) {
	rows, err := s.Store.db.Query(ctx, memoryStateSQL)
	if err != nil {
		return false, false, err
	}
	if len(rows.Values) == 0 {
		return true, false, nil
	}
	state, err := decodeMemoryState(rows, nil)
	return state.Enabled, true, err
}

// Settings can manage retained data while memory is off. A tool invocation,
// including one resumed after approval, must check the switch in the same
// transaction as its write.
func (s *Service) changeMemory(ctx context.Context, tool bool, edit func(*sqlite.Tx, *memoryState) (bool, error)) error {
	return s.changeMemoryEvent(ctx, tool, nil, edit)
}

func (s *Service) changeMemoryEvent(ctx context.Context, tool bool, eventData any, edit func(*sqlite.Tx, *memoryState) (bool, error)) error {
	var changed bool
	err := s.Store.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		state, err := decodeMemoryState(tx.Query(memoryStateSQL))
		if err != nil {
			return err
		}
		if tool && !state.Enabled {
			return ErrDenied
		}
		changed, err = edit(tx, &state)
		if err != nil || !changed {
			return err
		}
		state.ChangedAt = time.Now().UnixMicro()
		_, err = tx.Execute(`INSERT INTO agent_options(name,value) VALUES ('memory',?) ON CONFLICT(name) DO UPDATE SET value=excluded.value`, jsonText(state))
		return err
	})
	if err == nil && changed {
		s.Events.publish(Event{Type: "memories.updated", Data: eventData})
	}
	return err
}

func (s *Service) SetMemoryEnabled(ctx context.Context, enabled bool) error {
	return s.changeMemory(ctx, false, func(_ *sqlite.Tx, state *memoryState) (bool, error) {
		changed := enabled != state.Enabled
		state.Enabled = enabled
		return changed, nil
	})
}

func (s *Service) SetSyncedMemoryEnabled(ctx context.Context, enabled bool) error {
	return s.changeMemoryEvent(ctx, false, "sync", func(_ *sqlite.Tx, state *memoryState) (bool, error) {
		changed := enabled != state.Enabled
		state.Enabled = enabled
		return changed, nil
	})
}

func (s *Service) ListMemories(ctx context.Context) ([]Memory, error) {
	return memories.list(ctx, s.Store, "ORDER BY updated_at DESC, rowid DESC")
}

func (s *Service) GetMemory(ctx context.Context, id string) (Memory, error) {
	return memories.get(ctx, s.Store, id)
}

func (s *Service) SaveMemory(ctx context.Context, m Memory) (Memory, error) {
	saved, _, err := s.saveMemory(ctx, m, false)
	return saved, err
}

func (tc ToolContext) Remember(ctx context.Context, m Memory) (Memory, string, error) {
	m.ID = ""
	return tc.Service.saveMemory(ctx, m, true)
}

func memoryKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
func validMemoryField(text string, maxLen int) bool {
	return text != "" && utf8.ValidString(text) && !strings.ContainsRune(text, 0) && utf8.RuneCountInString(text) <= maxLen && !imageDataURL.MatchString(text)
}

func ValidMemoryIdentity(category, key string) bool {
	return category == memoryKey(category) && key == memoryKey(key) && validMemoryField(category, 32) && validMemoryField(key, 64)
}

func ValidMemoryContent(content string) bool {
	return strings.TrimSpace(content) == content && validMemoryField(content, 400)
}

func (s *Service) saveMemory(ctx context.Context, m Memory, tool bool) (Memory, string, error) {
	m.Category, m.Key, m.Content = memoryKey(m.Category), memoryKey(m.Key), strings.TrimSpace(m.Content)
	if !validMemoryField(m.Category, 32) || !validMemoryField(m.Key, 64) || !validMemoryField(m.Content, 400) {
		return Memory{}, "", fs.ErrInvalid
	}
	var action string
	err := s.changeMemory(ctx, tool, func(tx *sqlite.Tx, _ *memoryState) (bool, error) {
		old, err := one(memories.decode(tx.Query(memories.selectSQL("WHERE category=? AND key=?"), m.Category, m.Key)))
		switch {
		case err == nil:
			if !tool && old.ID != m.ID {
				return false, fs.ErrExist
			}
			if old.Content == m.Content {
				action, m = "unchanged", old
				return false, nil
			}
			m.ID = old.ID
		case !errors.Is(err, fs.ErrNotExist):
			return false, err
		}
		m.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
		if m.ID == "" {
			action, m.ID = "created", rand.Text()
			_, err = tx.Execute(memories.insert(), m.ID, m.Category, m.Key, m.Content, m.UpdatedAt.UnixMicro())
		} else {
			action = "updated"
			err = affected(tx.Execute("UPDATE agent_memories SET category=?,key=?,content=?,updated_at=? WHERE id=?", m.Category, m.Key, m.Content, m.UpdatedAt.UnixMicro(), m.ID))
		}
		return err == nil, err
	})
	if err != nil {
		return Memory{}, "", err
	}
	return m, action, nil
}

func (s *Service) DeleteMemory(ctx context.Context, id string) error {
	return s.deleteMemory(ctx, id, false)
}
func (tc ToolContext) Forget(ctx context.Context, id string) error {
	return tc.Service.deleteMemory(ctx, id, true)
}
func (s *Service) deleteMemory(ctx context.Context, id string, tool bool) error {
	return s.changeMemory(ctx, tool, func(tx *sqlite.Tx, _ *memoryState) (bool, error) {
		err := affected(tx.Execute("DELETE FROM agent_memories WHERE id=?", id))
		return err == nil, err
	})
}

func (s *Service) ApplySyncedMemory(ctx context.Context, m Memory) error {
	m.Category, m.Key, m.Content = memoryKey(m.Category), memoryKey(m.Key), strings.TrimSpace(m.Content)
	if !validMemoryField(m.Category, 32) || !validMemoryField(m.Key, 64) || !validMemoryField(m.Content, 400) {
		return fs.ErrInvalid
	}
	updatedAt := m.UpdatedAt.UTC().Truncate(time.Microsecond)
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC().Truncate(time.Microsecond)
	}
	return s.changeMemoryEvent(ctx, false, "sync", func(tx *sqlite.Tx, _ *memoryState) (bool, error) {
		old, err := one(memories.decode(tx.Query(memories.selectSQL("WHERE category=? AND key=?"), m.Category, m.Key)))
		switch {
		case err == nil:
			if old.Content == m.Content {
				return false, nil
			}
			err = affected(tx.Execute("UPDATE agent_memories SET content=?,updated_at=? WHERE id=?", m.Content, updatedAt.UnixMicro(), old.ID))
			return err == nil, err
		case errors.Is(err, fs.ErrNotExist):
			_, err = tx.Execute(memories.insert(), rand.Text(), m.Category, m.Key, m.Content, updatedAt.UnixMicro())
			return err == nil, err
		default:
			return false, err
		}
	})
}

func (s *Service) DeleteSyncedMemory(ctx context.Context, category, key string) error {
	category, key = memoryKey(category), memoryKey(key)
	if !validMemoryField(category, 32) || !validMemoryField(key, 64) {
		return fs.ErrInvalid
	}
	return s.changeMemoryEvent(ctx, false, "sync", func(tx *sqlite.Tx, _ *memoryState) (bool, error) {
		res, err := tx.Execute("DELETE FROM agent_memories WHERE category=? AND key=?", category, key)
		if err != nil {
			return false, err
		}
		return res.Changes > 0, nil
	})
}
