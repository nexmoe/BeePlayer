package harness

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// Store is the agent's SQLite database. It is safe for concurrent callers.
// Gets and deletes of missing records report fs.ErrNotExist.
type Store struct {
	db        *sqlite.DB
	imageDir  string
	temporary bool
}

// OpenStore opens or migrates the agent database. Use ":memory:" for an
// isolated database. Inline file parts are stored beside the database on disk.
func OpenStore(ctx context.Context, filename string) (*Store, error) {
	if filename == "" {
		return nil, fs.ErrInvalid
	}
	memory := filename == ":memory:"
	if !memory {
		absolute, err := filepath.Abs(filename)
		if err != nil {
			return nil, err
		}
		filename = absolute
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			return nil, err
		}
	}
	db, err := sqlite.Open(ctx, filename, sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	store := &Store{db: db, imageDir: filename + ".images", temporary: memory}
	if memory {
		store.imageDir, err = os.MkdirTemp("", "beeplayer-agent-images-")
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if err := store.migrate(ctx); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

// Close closes the database and removes temporary attachments for memory stores.
func (s *Store) Close() error {
	err := s.db.Close()
	if s.temporary {
		return errors.Join(err, os.RemoveAll(s.imageDir))
	}
	return err
}

const storeVersion = 7

func (s *Store) migrate(ctx context.Context) error {
	rows, err := s.db.Query(ctx, "PRAGMA journal_mode=WAL")
	if err != nil {
		return err
	}
	if mode := rows.Values[0][0].(string); mode != "wal" && !s.temporary {
		return fmt.Errorf("harness store: could not enable WAL (journal mode %s)", mode)
	}
	if _, err := s.db.Execute(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		return err
	}
	for _, pragma := range []string{
		"PRAGMA synchronous=NORMAL",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA cache_size=-32000",
		"PRAGMA mmap_size=268435456",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err := s.db.Query(ctx, pragma); err != nil {
			return err
		}
	}
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("PRAGMA user_version")
		if err != nil {
			return err
		}
		version := rows.Values[0][0].(int64)
		if version > storeVersion {
			return fmt.Errorf("harness store: unsupported schema version %d", version)
		}
		if version == storeVersion {
			return nil
		}
		switch version {
		case 0:
			for _, statement := range schema {
				if _, err := tx.Execute(statement); err != nil {
					return err
				}
			}
		case 1:
			if err := migrateChatTitles(tx); err != nil {
				return err
			}
			fallthrough
		case 2:
			if _, err := tx.Execute("ALTER TABLE agent_threads ADD COLUMN permission_mode TEXT NOT NULL DEFAULT 'auto'"); err != nil {
				return err
			}
		}
		for _, column := range []string{"origin_page", "origin_title", "origin_target"} {
			rows, err := tx.Query("SELECT 1 FROM pragma_table_info('agent_threads') WHERE name=?", column)
			if err != nil {
				return err
			}
			if len(rows.Values) == 0 {
				if _, err := tx.Execute("ALTER TABLE agent_threads ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
			}
		}
		for _, q := range []string{
			"CREATE TABLE IF NOT EXISTS agent_chat_state(thread_id TEXT PRIMARY KEY REFERENCES agent_threads(id) ON DELETE CASCADE, draft TEXT NOT NULL DEFAULT '', title_locked INTEGER NOT NULL DEFAULT 0)",
			"CREATE TABLE IF NOT EXISTS agent_extractions(message_id TEXT PRIMARY KEY REFERENCES agent_messages(id) ON DELETE CASCADE, calls INTEGER NOT NULL, suggestion TEXT NOT NULL DEFAULT '')",
			"CREATE TABLE IF NOT EXISTS agent_options(name TEXT PRIMARY KEY, value TEXT NOT NULL)",
			`CREATE TABLE IF NOT EXISTS agent_memories (
                id TEXT PRIMARY KEY NOT NULL, category TEXT NOT NULL, key TEXT NOT NULL,
                content TEXT NOT NULL, updated_at INTEGER NOT NULL, UNIQUE(category,key)
            )`,
		} {
			if _, err := tx.Execute(q); err != nil {
				return err
			}
		}
		_, err = tx.Execute(fmt.Sprintf("PRAGMA user_version=%d", storeVersion))
		return err
	})
}

// Version 1 saved localized UI placeholders as titles. Repair only those
// free chats once, without moving old conversations to the top of history.
func migrateChatTitles(tx *sqlite.Tx) error {
	rows, err := tx.Query(`SELECT t.id, (
		SELECT substr(m.text,1,512) FROM agent_messages m
		WHERE m.thread_id=t.id AND m.role='user' AND trim(m.text)<>''
		ORDER BY m.created_at, m.rowid LIMIT 1
	) FROM agent_threads t WHERE t.free_chat=1
		AND t.title IN ('', 'New chat', '新对话', '新しいチャット', '새 채팅')`)
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		if _, err := tx.Execute("UPDATE agent_threads SET title=? WHERE id=?", chatTitleFromMessage(readString(row[1])), row[0]); err != nil {
			return err
		}
	}
	return nil
}

func chatTitleFromMessage(text string) string {
	return shorten(strings.Join(strings.Fields(stripImageURLs(text)), " "), 60)
}

var schema = []string{
	`CREATE TABLE agent_threads (
		id TEXT PRIMARY KEY NOT NULL, media_key TEXT NOT NULL, prompt_id TEXT NOT NULL,
		leaf_id TEXT NOT NULL DEFAULT '', title TEXT NOT NULL, thinking_level TEXT NOT NULL DEFAULT '',
		model_ref TEXT NOT NULL DEFAULT '', permission_mode TEXT NOT NULL DEFAULT 'auto', free_chat INTEGER NOT NULL, seq INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
		origin_page TEXT NOT NULL DEFAULT '', origin_title TEXT NOT NULL DEFAULT '', origin_target TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE UNIQUE INDEX agent_threads_prompt ON agent_threads(media_key, prompt_id) WHERE free_chat=0`,
	`CREATE INDEX agent_threads_history ON agent_threads(updated_at DESC, id)`,
	`CREATE INDEX agent_threads_media ON agent_threads(media_key, updated_at DESC, id)`,
	`CREATE TABLE agent_messages (
		id TEXT PRIMARY KEY NOT NULL, thread_id TEXT NOT NULL REFERENCES agent_threads(id) ON DELETE CASCADE,
		parent_id TEXT, run_id TEXT NOT NULL, role TEXT NOT NULL, text TEXT NOT NULL, thinking TEXT NOT NULL,
		thinking_ms INTEGER NOT NULL, parts_json TEXT NOT NULL, image_ids_json TEXT NOT NULL,
		ui_response_json TEXT NOT NULL, created_at INTEGER NOT NULL,
		UNIQUE(thread_id, id), FOREIGN KEY(thread_id, parent_id) REFERENCES agent_messages(thread_id, id)
	)`,
	`CREATE INDEX agent_messages_parent ON agent_messages(thread_id, parent_id)`,
	`CREATE TABLE agent_runs (
		id TEXT PRIMARY KEY NOT NULL, thread_id TEXT NOT NULL REFERENCES agent_threads(id) ON DELETE CASCADE,
		message_id TEXT NOT NULL, status TEXT NOT NULL, error TEXT NOT NULL, error_code TEXT NOT NULL,
		model_ref TEXT NOT NULL, provider_kind TEXT NOT NULL, usage_json TEXT NOT NULL,
		context_checkpoint_json TEXT NOT NULL, working_notes TEXT NOT NULL, acp_session_id TEXT NOT NULL,
		context_status_json TEXT NOT NULL, tools_json TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
	)`,
	`CREATE INDEX agent_runs_thread ON agent_runs(thread_id, created_at)`,
	`CREATE TABLE agent_artifacts (
		id TEXT PRIMARY KEY NOT NULL, thread_id TEXT NOT NULL REFERENCES agent_threads(id) ON DELETE CASCADE,
		run_id TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL, file_path TEXT NOT NULL, poster_path TEXT NOT NULL,
		media_type TEXT NOT NULL, start_sec REAL NOT NULL, end_sec REAL NOT NULL, width INTEGER NOT NULL,
		height INTEGER NOT NULL, created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX agent_artifacts_thread ON agent_artifacts(thread_id, created_at)`,
	`CREATE TABLE agent_tool_grants (
		thread_id TEXT NOT NULL REFERENCES agent_threads(id) ON DELETE CASCADE, grant_key TEXT NOT NULL,
		action TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(thread_id, grant_key)
	)`,
	`CREATE TABLE agent_providers (
		id TEXT PRIMARY KEY NOT NULL, kind TEXT NOT NULL, preset_id TEXT NOT NULL, name TEXT NOT NULL,
		base_url TEXT NOT NULL, model_id TEXT NOT NULL, cli_command TEXT NOT NULL, caps_json TEXT NOT NULL,
		secret_ref TEXT NOT NULL, enabled INTEGER NOT NULL, sort_order INTEGER NOT NULL, updated_at INTEGER NOT NULL
	)`,
	`CREATE TABLE agent_mcp_servers (
		id TEXT PRIMARY KEY NOT NULL, name TEXT NOT NULL, transport TEXT NOT NULL, config_json TEXT NOT NULL,
		approval_mode TEXT NOT NULL, enabled INTEGER NOT NULL, secret_ref TEXT NOT NULL, updated_at INTEGER NOT NULL
	)`,
	`CREATE TABLE agent_skill_prefs (
		skill_name TEXT PRIMARY KEY NOT NULL, enabled INTEGER NOT NULL, show_in_sidebar INTEGER NOT NULL,
		sort_order INTEGER NOT NULL, updated_at INTEGER NOT NULL
	)`,
}

// record shares the SQL mechanics for the store's typed tables.
type record[T any] struct {
	table   string
	columns []string
	keys    int
	read    func([]any) (T, error)
}

func (r record[T]) insert() string {
	return "INSERT INTO " + r.table + "(" + strings.Join(r.columns, ",") + ") VALUES (" +
		strings.TrimSuffix(strings.Repeat("?,", len(r.columns)), ",") + ")"
}

func (r record[T]) upsert(immutable ...string) string {
	var updates []string
	for _, col := range r.columns[r.keys:] {
		if !slices.Contains(immutable, col) {
			updates = append(updates, col+"=excluded."+col)
		}
	}
	return r.insert() + " ON CONFLICT(" + strings.Join(r.columns[:r.keys], ",") + ") DO UPDATE SET " +
		strings.Join(updates, ",")
}

func (r record[T]) selectSQL(suffix string) string {
	return "SELECT " + strings.Join(r.columns, ",") + " FROM " + r.table + " " + suffix
}

func (r record[T]) decode(rows sqlite.Rows, err error) ([]T, error) {
	if err != nil {
		return nil, err
	}
	values := make([]T, 0, len(rows.Values))
	for _, columns := range rows.Values {
		value, err := r.read(columns)
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", r.table, err)
		}
		values = append(values, value)
	}
	return values, nil
}

func (r record[T]) list(ctx context.Context, s *Store, suffix string, args ...any) ([]T, error) {
	return r.decode(s.db.Query(ctx, r.selectSQL(suffix), args...))
}

func (r record[T]) whereKey() string {
	return strings.Join(r.columns[:r.keys], "=? AND ") + "=?"
}

func (r record[T]) get(ctx context.Context, s *Store, key ...any) (T, error) {
	return one(r.list(ctx, s, "WHERE "+r.whereKey(), key...))
}

func (r record[T]) remove(ctx context.Context, s *Store, key ...any) error {
	return affected(s.db.Execute(ctx, "DELETE FROM "+r.table+" WHERE "+r.whereKey(), key...))
}

func one[T any](rows []T, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	if len(rows) == 0 {
		return zero, fs.ErrNotExist
	}
	return rows[0], nil
}

func affected(result sqlite.Result, err error) error {
	if err == nil && result.Changes == 0 {
		return fs.ErrNotExist
	}
	return err
}

func readString(value any) string {
	text, _ := value.(string)
	return text
}

func readTime(value any) time.Time { return time.UnixMicro(value.(int64)).UTC() }

func timeOrNow(value time.Time) int64 {
	if value.IsZero() {
		return time.Now().UnixMicro()
	}
	return value.UnixMicro()
}

func nullID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func decodeJSON(value any, dest any) error {
	decoder := json.NewDecoder(strings.NewReader(value.(string)))
	decoder.UseNumber()
	return decoder.Decode(dest)
}

var threads = record[ThreadSummary]{
	table: "agent_threads", keys: 1,
	columns: strings.Fields("id media_key prompt_id leaf_id title thinking_level model_ref free_chat seq created_at updated_at permission_mode origin_page origin_title origin_target"),
	read: func(row []any) (ThreadSummary, error) {
		return ThreadSummary{
			ID: readString(row[0]), MediaKey: readString(row[1]), PromptID: readString(row[2]), LeafID: readString(row[3]),
			Title: readString(row[4]), ThinkingLevel: ThinkingLevel(readString(row[5])), ModelRef: readString(row[6]),
			FreeChat: row[7].(int64) != 0, Seq: row[8].(int64), CreatedAt: readTime(row[9]), UpdatedAt: readTime(row[10]),
			PermissionMode: readString(row[11]),
			Origin:         ThreadOrigin{Page: readString(row[12]), Title: readString(row[13]), Target: readString(row[14])},
		}, nil
	},
}

// GetOrCreateThread returns the canonical thread for a media and prompt pair.
func (s *Store) GetOrCreateThread(ctx context.Context, mediaKey, promptID string, origin ...ThreadOrigin) (Thread, error) {
	if promptID == "" {
		return Thread{}, fs.ErrInvalid
	}
	return s.createThread(ctx, mediaKey, promptID, "", false, origin)
}

// CreateFreeChat always starts another chat for this media.
func (s *Store) CreateFreeChat(ctx context.Context, mediaKey, title string, origin ...ThreadOrigin) (Thread, error) {
	return s.createThread(ctx, mediaKey, "chat", title, true, origin)
}

func (s *Store) createThread(ctx context.Context, mediaKey, promptID, title string, free bool, origins []ThreadOrigin) (thread Thread, err error) {
	var origin ThreadOrigin
	if len(origins) > 0 {
		origin = origins[0]
	}
	err = s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		id := rand.Text()
		now := time.Now().UnixMicro()
		_, err := tx.Execute(`INSERT INTO agent_threads
			(id, media_key, prompt_id, title, free_chat, created_at, updated_at, origin_page, origin_title, origin_target, permission_mode)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE((
				SELECT value FROM agent_options WHERE name='defaultPermissionMode' AND value IN (?, ?, ?)
			), ?))
			ON CONFLICT(media_key,prompt_id) WHERE free_chat=0 DO UPDATE SET
				origin_page=excluded.origin_page, origin_title=excluded.origin_title, origin_target=excluded.origin_target
			WHERE agent_threads.origin_title='' AND excluded.origin_title<>''
				AND (agent_threads.origin_page='' OR agent_threads.origin_page=excluded.origin_page)`,
			id, mediaKey, promptID, stripImageURLs(title), free, now, now,
			origin.Page, stripImageURLs(origin.Title), origin.Target,
			PermissionModeAsk, PermissionModeAuto, PermissionModeBypass, PermissionModeAuto)
		if err != nil {
			return err
		}
		if free {
			thread, err = loadThread(tx, "WHERE id=?", id)
		} else {
			thread, err = loadThread(tx, "WHERE media_key=? AND prompt_id=? AND free_chat=0", mediaKey, promptID)
		}
		return err
	})
	if err != nil {
		return Thread{}, err
	}
	return thread, nil
}

// GetThread reads a consistent snapshot of the thread and all its branches.
func (s *Store) GetThread(ctx context.Context, id string) (thread Thread, err error) {
	err = s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		thread, err = loadThread(tx, "WHERE id=?", id)
		return err
	})
	if err != nil {
		return Thread{}, err
	}
	return thread, nil
}

func loadThread(tx *sqlite.Tx, suffix string, args ...any) (Thread, error) {
	summary, err := one(threads.decode(tx.Query(threads.selectSQL(suffix), args...)))
	if err != nil {
		return Thread{}, err
	}
	branch, err := messages.decode(tx.Query(messages.selectSQL("WHERE thread_id=? ORDER BY created_at, rowid"), summary.ID))
	if err != nil {
		return Thread{}, err
	}
	return Thread{
		ID: summary.ID, MediaKey: summary.MediaKey, Origin: summary.Origin, PromptID: summary.PromptID, LeafID: summary.LeafID,
		Title: summary.Title, ThinkingLevel: summary.ThinkingLevel, ModelRef: summary.ModelRef, PermissionMode: summary.PermissionMode,
		FreeChat: summary.FreeChat, Seq: summary.Seq, CreatedAt: summary.CreatedAt, UpdatedAt: summary.UpdatedAt,
		Messages: branch,
	}, nil
}

// ListThreads lists a media item's threads, most recently updated first.
func (s *Store) ListThreads(ctx context.Context, mediaKey string) ([]ThreadSummary, error) {
	return threads.list(ctx, s, "WHERE media_key=? ORDER BY updated_at DESC, id", mediaKey)
}

// ListHistory lists all threads, most recently updated first.
func (s *Store) ListHistory(ctx context.Context) ([]ThreadSummary, error) {
	return threads.list(ctx, s, "ORDER BY updated_at DESC, id")
}

const bumpThread = "updated_at=MAX(updated_at+1,?), seq=seq+1"

func (s *Store) RenameThread(ctx context.Context, id, title string) error {
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if err := affected(tx.Execute("UPDATE agent_threads SET title=?, "+bumpThread+" WHERE id=?", stripImageURLs(title), time.Now().UnixMicro(), id)); err != nil {
			return err
		}
		_, err := tx.Execute("INSERT INTO agent_chat_state(thread_id,title_locked) VALUES(?,1) ON CONFLICT(thread_id) DO UPDATE SET title_locked=1", id)
		return err
	})
}

func (s *Store) setThreadPermissionMode(ctx context.Context, id, mode string) error {
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if err := affected(tx.Execute("UPDATE agent_threads SET permission_mode=? WHERE id=?", mode, id)); err != nil {
			return err
		}
		if mode == PermissionModeAsk {
			if _, err := tx.Execute("DELETE FROM agent_tool_grants WHERE thread_id=?", id); err != nil {
				return err
			}
		}
		_, err := tx.Execute(`INSERT INTO agent_options(name,value) VALUES('defaultPermissionMode',?)
			ON CONFLICT(name) DO UPDATE SET value=excluded.value`, mode)
		return err
	})
}

// SetThreadModel updates the model and reasoning preference together.
func (s *Store) SetThreadModel(ctx context.Context, id, modelRef string, thinking ThinkingLevel) error {
	return affected(s.db.Execute(ctx, "UPDATE agent_threads SET model_ref=?, thinking_level=?, "+bumpThread+" WHERE id=?",
		modelRef, string(thinking), time.Now().UnixMicro(), id))
}

// SetLeafID selects a message belonging to the thread. Empty clears selection.
func (s *Store) SetLeafID(ctx context.Context, threadID, leafID string) error {
	return affected(s.db.Execute(ctx, `UPDATE agent_threads SET leaf_id=?, `+bumpThread+`
		WHERE id=? AND (?='' OR EXISTS (SELECT 1 FROM agent_messages WHERE id=? AND thread_id=agent_threads.id))`,
		leafID, time.Now().UnixMicro(), threadID, leafID, leafID))
}

// DeleteThread removes the whole conversation and its store-owned images.
func (s *Store) DeleteThread(ctx context.Context, id string) error {
	return s.deleteWithImages(ctx, "thread_id", id, "DELETE FROM agent_threads WHERE id=?")
}

var messages = record[Message]{
	table: "agent_messages", keys: 1,
	columns: strings.Fields("id thread_id parent_id run_id role text thinking thinking_ms parts_json image_ids_json ui_response_json created_at"),
	read: func(row []any) (Message, error) {
		message := Message{
			ID: readString(row[0]), ThreadID: readString(row[1]), ParentID: readString(row[2]), RunID: readString(row[3]),
			Role: readString(row[4]), Text: readString(row[5]), Thinking: readString(row[6]), ThinkingMs: row[7].(int64),
			CreatedAt: readTime(row[11]),
		}
		err := errors.Join(decodeJSON(row[8], &message.Parts), decodeJSON(row[9], &message.ImageIDs), decodeJSON(row[10], &message.UIResponse))
		return message, err
	},
}

// PutMessage inserts or updates a message within its original thread and parent.
// Call SetLeafID to select any resulting branch.
func (s *Store) PutMessage(ctx context.Context, message Message) error {
	if message.ID == "" || message.ThreadID == "" || message.ParentID == message.ID {
		return fs.ErrInvalid
	}
	var createdFiles []string
	err := s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		parts, err := DehydrateImageParts(message.Parts, func(mediaType string, data []byte) (string, error) {
			id, path, err := s.saveImage(tx, message, mediaType, data)
			if path != "" {
				createdFiles = append(createdFiles, path)
			}
			return id, err
		})
		if err != nil {
			return err
		}
		if err = putMessage(tx, message, parts); err != nil {
			return err
		}
		_, err = tx.Execute("UPDATE agent_threads SET "+bumpThread+" WHERE id=?", time.Now().UnixMicro(), message.ThreadID)
		return err
	})
	if err != nil {
		for _, path := range createdFiles {
			_ = os.Remove(path)
		}
	}
	return err
}

func putMessage(tx *sqlite.Tx, message Message, parts []Part) error {
	imageIDs, err := encodeJSON(message.ImageIDs)
	if err != nil {
		return err
	}
	response, err := encodeJSON(message.UIResponse)
	if err != nil {
		return err
	}
	partsJSON, err := encodeJSON(parts)
	if err != nil {
		return err
	}
	result, err := tx.Execute(messages.upsert("thread_id", "parent_id", "created_at")+
		" WHERE agent_messages.thread_id=excluded.thread_id AND agent_messages.parent_id IS excluded.parent_id",
		message.ID, message.ThreadID, nullID(message.ParentID), message.RunID, message.Role, stripImageURLs(message.Text),
		stripImageURLs(message.Thinking), message.ThinkingMs, partsJSON, imageIDs, response, timeOrNow(message.CreatedAt))
	if err != nil {
		return err
	}
	if result.Changes == 0 {
		return fmt.Errorf("harness store: cannot move message to another parent or thread: %w", fs.ErrInvalid)
	}
	return nil
}

func (s *Store) GetMessage(ctx context.Context, id string) (Message, error) {
	return messages.get(ctx, s, id)
}

func (s *Store) ListMessages(ctx context.Context, threadID string) ([]Message, error) {
	return messages.list(ctx, s, "WHERE thread_id=? ORDER BY created_at, rowid", threadID)
}

const descendants = `WITH RECURSIVE branch(id) AS (
	SELECT ? UNION SELECT m.id FROM agent_messages m JOIN branch ON m.parent_id=branch.id
	WHERE m.thread_id=?
) `

// DeleteMessage removes a branch. A selected node in that branch falls back
// to the nearest surviving parent.
func (s *Store) DeleteMessage(ctx context.Context, id string) error {
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		message, err := one(messages.decode(tx.Query(messages.selectSQL("WHERE id=?"), id)))
		if err != nil {
			return err
		}
		_, err = tx.Execute(descendants+`UPDATE agent_threads
			SET leaf_id=CASE WHEN leaf_id IN (SELECT id FROM branch) THEN ? ELSE leaf_id END, `+bumpThread+" WHERE id=?",
			id, message.ThreadID, message.ParentID, time.Now().UnixMicro(), message.ThreadID)
		if err != nil {
			return err
		}
		_, err = tx.Execute(descendants+"DELETE FROM agent_messages WHERE id IN (SELECT id FROM branch)", id, message.ThreadID)
		return err
	})
}

var runs = record[Run]{
	table: "agent_runs", keys: 1,
	columns: strings.Fields("id thread_id message_id status error error_code model_ref provider_kind usage_json context_checkpoint_json working_notes acp_session_id context_status_json tools_json created_at updated_at"),
	read: func(row []any) (Run, error) {
		run := Run{
			ID: readString(row[0]), ThreadID: readString(row[1]), MessageID: readString(row[2]), Status: RunStatus(readString(row[3])),
			Error: readString(row[4]), ErrorCode: readString(row[5]), ModelRef: readString(row[6]), ProviderKind: ProviderKind(readString(row[7])),
			WorkingNotes: readString(row[10]), ACPSessionID: readString(row[11]), CreatedAt: readTime(row[14]), UpdatedAt: readTime(row[15]),
		}
		err := errors.Join(decodeJSON(row[8], &run.Usage), decodeJSON(row[9], &run.Checkpoint),
			decodeJSON(row[12], &run.ContextStatus), decodeJSON(row[13], &run.Tools))
		return run, err
	},
}

func (s *Store) PutRun(ctx context.Context, run Run) error {
	if run.ID == "" || run.ThreadID == "" {
		return fs.ErrInvalid
	}
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error { return putRun(tx, run) })
}
func putRun(tx *sqlite.Tx, run Run) error {
	usage, err := encodeJSON(run.Usage)
	if err != nil {
		return err
	}
	checkpoint, err := encodeJSON(run.Checkpoint)
	if err != nil {
		return err
	}
	status, err := encodeJSON(run.ContextStatus)
	if err != nil {
		return err
	}
	tools, err := encodeJSON(run.Tools)
	if err != nil {
		return err
	}
	return affected(tx.Execute(runs.upsert("thread_id", "created_at")+" WHERE agent_runs.thread_id=excluded.thread_id",
		run.ID, run.ThreadID, run.MessageID, string(run.Status), stripImageURLs(run.Error), run.ErrorCode, run.ModelRef,
		string(run.ProviderKind), usage, checkpoint, stripImageURLs(run.WorkingNotes), run.ACPSessionID, status,
		tools, timeOrNow(run.CreatedAt), timeOrNow(run.UpdatedAt)))
}

func (s *Store) GetRun(ctx context.Context, id string) (Run, error) {
	return runs.get(ctx, s, id)
}

func (s *Store) ListRuns(ctx context.Context, threadID string) ([]Run, error) {
	return runs.list(ctx, s, "WHERE thread_id=? ORDER BY created_at, rowid", threadID)
}

func (s *Store) DeleteRun(ctx context.Context, id string) error {
	return runs.remove(ctx, s, id)
}

var artifacts = record[Artifact]{
	table: "agent_artifacts", keys: 1,
	columns: strings.Fields("id thread_id run_id kind name file_path poster_path media_type start_sec end_sec width height created_at"),
	read: func(row []any) (Artifact, error) {
		return Artifact{
			ID: readString(row[0]), ThreadID: readString(row[1]), RunID: readString(row[2]), Kind: readString(row[3]),
			Name: readString(row[4]), FilePath: readString(row[5]), PosterPath: readString(row[6]), MediaType: readString(row[7]),
			StartSec: row[8].(float64), EndSec: row[9].(float64), Width: int(row[10].(int64)), Height: int(row[11].(int64)),
			CreatedAt: readTime(row[12]),
		}, nil
	},
}

func artifactValues(a Artifact) []any {
	return []any{a.ID, a.ThreadID, a.RunID, a.Kind, stripImageURLs(a.Name), a.FilePath, a.PosterPath, a.MediaType,
		a.StartSec, a.EndSec, a.Width, a.Height, timeOrNow(a.CreatedAt)}
}

func (s *Store) PutArtifact(ctx context.Context, a Artifact) error {
	if a.ID == "" || a.ThreadID == "" || a.FilePath == "" ||
		strings.HasPrefix(strings.ToLower(a.FilePath), "data:") || strings.HasPrefix(strings.ToLower(a.PosterPath), "data:") {
		return fs.ErrInvalid
	}
	return affected(s.db.Execute(ctx, artifacts.upsert("thread_id", "created_at")+
		` WHERE agent_artifacts.thread_id=excluded.thread_id
		  AND (agent_artifacts.id NOT GLOB 'inline-*' OR agent_artifacts.file_path=excluded.file_path)`, artifactValues(a)...))
}

func (s *Store) GetArtifact(ctx context.Context, id string) (Artifact, error) {
	return artifacts.get(ctx, s, id)
}

func (s *Store) ListArtifacts(ctx context.Context, threadID string) ([]Artifact, error) {
	return artifacts.list(ctx, s, "WHERE thread_id=? ORDER BY created_at, rowid", threadID)
}

func (s *Store) DeleteArtifact(ctx context.Context, id string) error {
	return s.deleteWithImages(ctx, "id", id, "DELETE FROM agent_artifacts WHERE id=?")
}

// deleteWithImages gathers paths before SQLite cascades the metadata. Managed
// files have unique paths, so a concurrent reinsert cannot reuse a removed path.
func (s *Store) deleteWithImages(ctx context.Context, column, id, statement string) error {
	var paths []string
	err := s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("SELECT file_path FROM agent_artifacts WHERE id GLOB 'inline-*' AND "+column+"=?", id)
		if err != nil {
			return err
		}
		for _, row := range rows.Values {
			path := readString(row[0])
			if filepath.Dir(path) == s.imageDir && strings.HasPrefix(filepath.Base(path), "attachment-") {
				paths = append(paths, path)
			}
		}
		return affected(tx.Execute(statement, id))
	})
	if err != nil {
		return err
	}
	for _, path := range paths {
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}
	return err
}

var toolGrants = record[ToolGrant]{
	table: "agent_tool_grants", keys: 2,
	columns: strings.Fields("thread_id grant_key action created_at"),
	read: func(row []any) (ToolGrant, error) {
		return ToolGrant{
			ThreadID: readString(row[0]), GrantKey: readString(row[1]), Action: ApprovalAction(readString(row[2])),
			CreatedAt: readTime(row[3]),
		}, nil
	},
}

func (s *Store) PutToolGrant(ctx context.Context, grant ToolGrant) error {
	if grant.ThreadID == "" || grant.GrantKey == "" || (grant.Action != ApprovalAllow && grant.Action != ApprovalDeny) {
		return fs.ErrInvalid
	}
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		rows, err := tx.Query("SELECT permission_mode FROM agent_threads WHERE id=?", grant.ThreadID)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return fs.ErrNotExist
		}
		if readString(rows.Values[0][0]) == PermissionModeAsk {
			return nil
		}
		_, err = tx.Execute(toolGrants.upsert("created_at"), grant.ThreadID, grant.GrantKey, string(grant.Action), timeOrNow(grant.CreatedAt))
		return err
	})
}

func (s *Store) GetToolGrant(ctx context.Context, threadID, key string) (ToolGrant, error) {
	return toolGrants.get(ctx, s, threadID, key)
}

func (s *Store) ListToolGrants(ctx context.Context, threadID string) ([]ToolGrant, error) {
	return toolGrants.list(ctx, s, "WHERE thread_id=? ORDER BY created_at, grant_key", threadID)
}

func (s *Store) DeleteToolGrant(ctx context.Context, threadID, key string) error {
	return toolGrants.remove(ctx, s, threadID, key)
}

var providers = record[ProviderConfig]{
	table: "agent_providers", keys: 1,
	columns: strings.Fields("id kind preset_id name base_url model_id cli_command caps_json secret_ref enabled sort_order updated_at"),
	read: func(row []any) (ProviderConfig, error) {
		p := ProviderConfig{
			ID: readString(row[0]), Kind: ProviderKind(readString(row[1])), PresetID: readString(row[2]), Name: readString(row[3]),
			BaseURL: readString(row[4]), ModelID: readString(row[5]), CLICommand: readString(row[6]), SecretRef: readString(row[8]),
			Enabled: row[9].(int64) != 0, SortOrder: int(row[10].(int64)), UpdatedAt: readTime(row[11]),
		}
		var details providerDetails
		err := decodeJSON(row[7], &details)
		p.Caps, p.catalog = details.CapabilityOverrides, details.Models
		return p, err
	},
}

func (s *Store) PutProvider(ctx context.Context, p ProviderConfig) error {
	if p.ID == "" || (p.Kind != ProviderBYOK && p.Kind != ProviderACPCLI) {
		return fs.ErrInvalid
	}
	if err := publicEndpoint(p.BaseURL); err != nil {
		return err
	}
	caps, err := encodeJSON(providerDetails{CapabilityOverrides: p.Caps, Models: p.catalog})
	if err != nil {
		return err
	}
	_, err = s.db.Execute(ctx, providers.upsert(), p.ID, string(p.Kind), p.PresetID, p.Name, p.BaseURL, p.ModelID,
		p.CLICommand, caps, p.SecretRef, p.Enabled, p.SortOrder, timeOrNow(p.UpdatedAt))
	return err
}

func (s *Store) GetProvider(ctx context.Context, id string) (ProviderConfig, error) {
	return providers.get(ctx, s, id)
}

func (s *Store) ListProviders(ctx context.Context) ([]ProviderConfig, error) {
	return providers.list(ctx, s, "ORDER BY sort_order, id")
}

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	return providers.remove(ctx, s, id)
}

var mcpServers = record[MCPServerConfig]{
	table: "agent_mcp_servers", keys: 1,
	columns: strings.Fields("id name transport config_json approval_mode enabled secret_ref updated_at"),
	read: func(row []any) (MCPServerConfig, error) {
		m := MCPServerConfig{
			ID: readString(row[0]), Name: readString(row[1]), Transport: readString(row[2]), ApprovalMode: readString(row[4]),
			Enabled: row[5].(int64) != 0, SecretRef: readString(row[6]), UpdatedAt: readTime(row[7]),
		}
		err := decodeJSON(row[3], &m.Config)
		return m, err
	},
}

func (s *Store) PutMCPServer(ctx context.Context, m MCPServerConfig) error {
	if m.ID == "" || !slices.Contains([]string{"stdio", "sse", "http"}, m.Transport) {
		return fs.ErrInvalid
	}
	for _, key := range []string{"url", "baseUrl", "endpoint"} {
		if endpoint, ok := m.Config[key].(string); ok {
			if err := publicEndpoint(endpoint); err != nil {
				return err
			}
		}
	}
	config, err := encodeJSON(m.Config)
	if err != nil {
		return err
	}
	var publicConfig any
	if err := decodeJSON(config, &publicConfig); err != nil {
		return err
	}
	if containsCredentials(publicConfig) {
		return errors.New("harness store: MCP credentials must use a secret reference")
	}
	_, err = s.db.Execute(ctx, mcpServers.upsert(), m.ID, m.Name, m.Transport, config, m.ApprovalMode,
		m.Enabled, m.SecretRef, timeOrNow(m.UpdatedAt))
	return err
}

func (s *Store) GetMCPServer(ctx context.Context, id string) (MCPServerConfig, error) {
	return mcpServers.get(ctx, s, id)
}

func (s *Store) ListMCPServers(ctx context.Context) ([]MCPServerConfig, error) {
	return mcpServers.list(ctx, s, "ORDER BY name, id")
}

func (s *Store) DeleteMCPServer(ctx context.Context, id string) error {
	return mcpServers.remove(ctx, s, id)
}

func publicEndpoint(endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.User != nil {
		return errors.New("harness store: invalid endpoint or credentials in endpoint")
	}
	for key := range parsed.Query() {
		switch strings.ToLower(key) {
		case "key", "api_key", "apikey", "access_token", "refresh_token", "token", "password":
			return errors.New("harness store: endpoint credentials must use a secret reference")
		}
	}
	return nil
}

// containsCredentials catches common credential slots in imported MCP headers,
// OAuth configuration and process environments.
func containsCredentials(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			key = strings.ToLower(strings.ReplaceAll(key, "-", "_"))
			switch key {
			case "authorization", "proxy_authorization", "apikey", "x_api_key", "api_key",
				"access_token", "refresh_token", "client_secret", "password", "token":
				if item != nil && item != "" {
					return true
				}
			default:
				if strings.HasSuffix(key, "_api_key") && item != nil && item != "" {
					return true
				}
			}
			if containsCredentials(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if containsCredentials(item) {
				return true
			}
		}
	}
	return false
}

var skillPrefs = record[SkillPref]{
	table: "agent_skill_prefs", keys: 1,
	columns: strings.Fields("skill_name enabled show_in_sidebar sort_order updated_at"),
	read: func(row []any) (SkillPref, error) {
		return SkillPref{
			SkillName: readString(row[0]), Enabled: row[1].(int64) != 0, ShowInSidebar: row[2].(int64) != 0,
			SortOrder: int(row[3].(int64)), UpdatedAt: readTime(row[4]),
		}, nil
	},
}

func (s *Store) PutSkillPref(ctx context.Context, pref SkillPref) error {
	if pref.SkillName == "" {
		return fs.ErrInvalid
	}
	_, err := s.db.Execute(ctx, skillPrefs.upsert(), pref.SkillName, pref.Enabled, pref.ShowInSidebar, pref.SortOrder,
		timeOrNow(pref.UpdatedAt))
	return err
}

func (s *Store) GetSkillPref(ctx context.Context, name string) (SkillPref, error) {
	return skillPrefs.get(ctx, s, name)
}

func (s *Store) ListSkillPrefs(ctx context.Context) ([]SkillPref, error) {
	return skillPrefs.list(ctx, s, "ORDER BY sort_order, skill_name")
}

func (s *Store) DeleteSkillPref(ctx context.Context, name string) error {
	return skillPrefs.remove(ctx, s, name)
}

const missingImage = "[Image unavailable]"
const artifactURL = "artifact://"

var imageDataURL = regexp.MustCompile(`(?i)data:image/[a-z0-9.+_-]+(?:;[a-z0-9+=._-]+)*;base64,[a-z0-9+/_=\r\n%-]*`)

func stripImageURLs(text string) string {
	return imageDataURL.ReplaceAllString(text, missingImage)
}

func encodeJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	var payload any
	if err := decodeJSON(string(data), &payload); err != nil {
		return "", err
	}
	data, err = json.Marshal(scrubImagePayload(payload))
	return string(data), err
}

// scrubImagePayload handles image data URLs in text and conventional MCP or
// provider binary image fields in otherwise untyped JSON.
func scrubImagePayload(value any) any {
	switch v := value.(type) {
	case string:
		return stripImageURLs(v)
	case []any:
		for i, item := range v {
			v[i] = scrubImagePayload(item)
		}
	case map[string]any:
		kind, _ := v["type"].(string)
		mediaType, _ := v["mimeType"].(string)
		for _, key := range []string{"mediaType", "media_type"} {
			if candidate, ok := v[key].(string); ok && isImageType(candidate) {
				mediaType = candidate
			}
		}
		source, _ := v["source"].(map[string]any)
		if kind == "image" && source != nil && source["type"] == "base64" {
			source["data"] = missingImage
		}
		for key, item := range v {
			switch strings.ToLower(key) {
			case "image_base64", "imagebase64", "thumbbase64", "b64_json":
				v[key] = missingImage
			case "data", "base64":
				if kind == "image" || isImageType(mediaType) {
					v[key] = missingImage
				} else {
					v[key] = scrubImagePayload(item)
				}
			default:
				v[key] = scrubImagePayload(item)
			}
		}
	}
	return value
}

func isImageType(mediaType string) bool {
	mediaType = strings.ToLower(mediaType)
	return mediaType == "image" || strings.HasPrefix(mediaType, "image/")
}

func unavailableImage(part Part) Part {
	part.Type = PartText
	part.Text = missingImage
	part.MediaType, part.URL = "", ""
	return part
}

// DehydrateImageParts makes a copy of the parts and replaces inline image file
// URLs with local artifact references. save receives valid decoded image data
// when a part has no artifact ID. With no saver it becomes a readable placeholder.
func DehydrateImageParts(parts []Part, save func(mediaType string, data []byte) (string, error)) ([]Part, error) {
	out := slices.Clone(parts)
	for i, part := range out {
		lowerURL := strings.ToLower(part.URL)
		if !strings.HasPrefix(lowerURL, "data:") ||
			(!strings.HasPrefix(lowerURL, "data:image/") && !isImageType(part.MediaType)) {
			continue
		}
		if len(part.ArtifactIDs) > 0 && part.ArtifactIDs[0] != "" {
			part.URL = artifactURL + part.ArtifactIDs[0]
			out[i] = part
			continue
		}
		meta, encoded, ok := strings.Cut(part.URL[5:], ",")
		// Parse the MIME parameters separately from the final base64 flag.
		index := strings.LastIndexByte(meta, ';')
		if !ok || index < 0 || !strings.EqualFold(meta[index+1:], "base64") || save == nil {
			out[i] = unavailableImage(part)
			continue
		}
		mediaType, _, parseErr := mime.ParseMediaType(meta[:index])
		data, err := base64.StdEncoding.DecodeString(encoded)
		if parseErr == nil && mediaType == "application/octet-stream" && isImageType(part.MediaType) {
			mediaType, _, parseErr = mime.ParseMediaType(part.MediaType)
		}
		if parseErr != nil || err != nil || len(data) == 0 || !strings.HasPrefix(mediaType, "image/") {
			out[i] = unavailableImage(part)
			continue
		}
		id, err := save(mediaType, data)
		if err != nil {
			return nil, err
		}
		if id == "" {
			out[i] = unavailableImage(part)
			continue
		}
		part.MediaType = mediaType
		part.ArtifactIDs = []string{id}
		part.URL = artifactURL + id
		out[i] = part
	}
	return out, nil
}

func imageArtifactID(part Part) (string, bool) {
	if part.Type != PartFile {
		return "", false
	}
	if id, ok := strings.CutPrefix(part.URL, artifactURL); ok {
		return id, true
	}
	if part.URL == "" && isImageType(part.MediaType) && len(part.ArtifactIDs) > 0 {
		return part.ArtifactIDs[0], true
	}
	return "", false
}

func indexArtifacts(catalog []Artifact) map[string]Artifact {
	byID := make(map[string]Artifact, len(catalog))
	for _, a := range catalog {
		byID[a.ID] = a
	}
	return byID
}

// Encode directly into the model payload to avoid holding the raw image,
// an intermediate data URL and another decoded image at the same time.
func encodeImageArtifact(a Artifact, mediaType string) (string, string) {
	if a.Kind != "image" {
		return "", ""
	}
	file, err := os.Open(a.FilePath)
	if err != nil {
		return "", ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", ""
	}
	var source io.Reader = file
	if !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
		mediaType = a.MediaType
	}
	if !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
		reader := bufio.NewReader(file)
		prefix, _ := reader.Peek(512)
		mediaType = http.DetectContentType(prefix)
		if !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
			return "", ""
		}
		source = reader
	}
	var encoded strings.Builder
	if info.Size() < int64(math.MaxInt/4)*3 {
		encoded.Grow(base64.StdEncoding.EncodedLen(int(info.Size())))
	}
	writer := base64.NewEncoder(base64.StdEncoding, &encoded)
	n, copyErr := io.Copy(writer, source)
	if err := writer.Close(); err != nil || copyErr != nil || n == 0 {
		return "", ""
	}
	return mediaType, encoded.String()
}

// RehydrateImageParts loads image files from the supplied artifact catalog on
// demand. Missing images become text parts. The saved parts are left intact.
func RehydrateImageParts(parts []Part, catalog []Artifact) []Part {
	byID := indexArtifacts(catalog)
	out := slices.Clone(parts)
	for i, part := range out {
		id, isRef := imageArtifactID(part)
		if !isRef {
			continue
		}
		mediaType, encoded := encodeImageArtifact(byID[id], part.MediaType)
		if encoded == "" {
			out[i] = unavailableImage(part)
			continue
		}
		part.MediaType = mediaType
		part.URL = "data:" + mediaType + ";base64," + encoded
		out[i] = part
	}
	return out
}

func (s *Store) saveImage(tx *sqlite.Tx, message Message, mediaType string, data []byte) (id, path string, err error) {
	hash := sha256.New()
	fmt.Fprintf(hash, "%q/%q/%s:", message.ThreadID, message.ID, mediaType)
	hash.Write(data)
	id = fmt.Sprintf("inline-%x", hash.Sum(nil))
	rows, err := tx.Query("SELECT file_path FROM agent_artifacts WHERE id=? AND thread_id=?", id, message.ThreadID)
	if err != nil {
		return "", "", err
	}
	if len(rows.Values) > 0 {
		previous := readString(rows.Values[0][0])
		info, err := os.Stat(previous)
		if err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
			return id, "", nil
		}
	}
	if err := os.MkdirAll(s.imageDir, 0700); err != nil {
		return "", "", err
	}
	file, err := os.CreateTemp(s.imageDir, "attachment-")
	if err != nil {
		return "", "", err
	}
	path = file.Name()
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", path, err
	}
	a := Artifact{
		ID: id, ThreadID: message.ThreadID, RunID: message.RunID,
		Kind: "image", Name: "Image attachment", FilePath: path, MediaType: mediaType,
	}
	_, err = tx.Execute(artifacts.insert()+` ON CONFLICT(id) DO UPDATE SET file_path=excluded.file_path
		WHERE agent_artifacts.thread_id=excluded.thread_id`, artifactValues(a)...)
	return id, path, err
}

// commitPatch atomically advances the cursor and writes already-dehydrated
// messages. Readers can never see an assistant node without its run or parent.
func (s *Store) commitPatch(ctx context.Context, p *ThreadPatch, initial bool, level ThinkingLevel, title string) error {
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		// Alma msgtree.InsertTx: branch changes and failed replacements become
		// visible with their corresponding rows in a single transaction.
		for _, id := range p.RemovedMessageIDs {
			if _, err := tx.Execute("DELETE FROM agent_messages WHERE thread_id=? AND id=?", p.ThreadID, id); err != nil {
				return err
			}
		}
		for _, m := range p.Messages {
			if err := putMessage(tx, m, m.Parts); err != nil {
				return err
			}
		}
		if err := putRun(tx, *p.Run); err != nil {
			return err
		}
		// Later stream updates must preserve a model or title picked during this run.
		if initial {
			if _, err := tx.Execute(`UPDATE agent_threads SET model_ref=?, thinking_level=?,
				title=CASE WHEN title='' THEN ? ELSE title END WHERE id=?`, p.Run.ModelRef, string(level), title, p.ThreadID); err != nil {
				return err
			}
		}
		rows, err := tx.Query("UPDATE agent_threads SET leaf_id=?, "+bumpThread+" WHERE id=? RETURNING seq", *p.LeafID, time.Now().UnixMicro(), p.ThreadID)
		if err != nil {
			return err
		}
		if len(rows.Values) != 1 {
			return fs.ErrNotExist
		}
		p.Seq = rows.Values[0][0].(int64)
		return nil
	})
}

func (s *Store) SaveDraft(ctx context.Context, id, text string) error {
	_, err := s.db.Execute(ctx, "INSERT INTO agent_chat_state(thread_id,draft) VALUES(?,?) ON CONFLICT(thread_id) DO UPDATE SET draft=excluded.draft", id, text)
	return err
}
func (s *Store) LoadDraft(ctx context.Context, id string) string {
	rows, err := s.db.Query(ctx, "SELECT draft FROM agent_chat_state WHERE thread_id=?", id)
	if err != nil || len(rows.Values) == 0 {
		return ""
	}
	return readString(rows.Values[0][0])
}
