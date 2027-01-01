package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func must[T any](t *testing.T, operation func() (T, error)) T {
	t.Helper()
	value, err := operation()
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func storeForTest(t *testing.T, filename string) *Store {
	t.Helper()
	store := must(t, func() (*Store, error) { return OpenStore(t.Context(), filename) })
	t.Cleanup(func() { check(t, store.Close()) })
	return store
}

func freeChat(t *testing.T, store *Store, title string) Thread {
	t.Helper()
	return must(t, func() (Thread, error) { return store.CreateFreeChat(t.Context(), "video", title) })
}

func TestStoreChatTitleMigration(t *testing.T) {
	// Given the localized placeholders saved by older builds, one custom chat
	// and a skill thread with a matching label.
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "agent.db")
	old := must(t, func() (*Store, error) { return OpenStore(ctx, path) })
	skill := must(t, func() (Thread, error) { return old.GetOrCreateThread(ctx, "video", "overview") })
	check(t, old.RenameThread(ctx, skill.ID, "新对话"))
	want := map[string]string{skill.ID: "新对话"}
	for _, placeholder := range []string{"New chat", "新对话", "新しいチャット", "새 채팅", "My title"} {
		th := freeChat(t, old, placeholder)
		check(t, old.PutMessage(ctx, Message{ThreadID: th.ID, ID: th.ID + "-1", Role: "user", Text: "  今晚\n  看什么？  "}))
		check(t, old.PutMessage(ctx, Message{ThreadID: th.ID, ID: th.ID + "-2", Role: "user", Text: "下一部"}))
		want[th.ID] = "今晚 看什么？"
		if placeholder == "My title" {
			want[th.ID] = placeholder
		}
	}
	empty := freeChat(t, old, "新对话")
	want[empty.ID] = ""
	before, err := old.ListHistory(ctx)
	check(t, err)
	_, err = old.db.Execute(ctx, "ALTER TABLE agent_threads DROP COLUMN permission_mode")
	check(t, err)
	for _, column := range []string{"origin_page", "origin_title", "origin_target"} {
		_, err = old.db.Execute(ctx, "ALTER TABLE agent_threads DROP COLUMN "+column)
		check(t, err)
	}
	_, err = old.db.Execute(ctx, "PRAGMA user_version=1")
	check(t, err)
	check(t, old.Close())

	// When the database is upgraded, only the placeholder titles are repaired.
	db := must(t, func() (*Store, error) { return OpenStore(ctx, path) })
	after, err := db.ListHistory(ctx)
	check(t, err)
	if len(after) != len(before) {
		t.Fatalf("lost history: %d -> %d", len(before), len(after))
	}
	for i, th := range after {
		if th.ID != before[i].ID || !th.UpdatedAt.Equal(before[i].UpdatedAt) || th.Title != want[th.ID] {
			t.Fatalf("unexpected history change: %+v -> %+v", before[i], th)
		}
	}

	// Then choosing the same text deliberately on a later build survives a restart.
	check(t, db.RenameThread(ctx, before[1].ID, "新对话"))
	check(t, db.Close())
	reopened := storeForTest(t, path)
	saved, err := reopened.GetThread(ctx, before[1].ID)
	check(t, err)
	if saved.Title != "新对话" {
		t.Fatalf("new custom name was overwritten: %q", saved.Title)
	}
}

func TestStoreBranchesAndHistory(t *testing.T) {
	ctx := t.Context()
	store := storeForTest(t, ":memory:")
	thread := must(t, func() (Thread, error) { return store.GetOrCreateThread(ctx, "video", "chat") })
	again := must(t, func() (Thread, error) { return store.GetOrCreateThread(ctx, "video", "chat") })
	if again.ID != thread.ID || again.FreeChat {
		t.Fatalf("canonical thread: %#v, %#v", thread, again)
	}
	freeA, freeB := freeChat(t, store, "first"), freeChat(t, store, "second")
	if !freeA.FreeChat || freeA.ID == freeB.ID || freeA.ID == thread.ID {
		t.Fatalf("free chats: %#v, %#v", freeA, freeB)
	}
	must(t, func() (Thread, error) { return store.GetOrCreateThread(ctx, "other", "overview") })
	check(t, store.RenameThread(ctx, thread.ID, "Renamed"))
	check(t, store.SetThreadModel(ctx, thread.ID, "provider/model", ThinkingHigh))
	base := time.Now().UTC().Truncate(time.Microsecond)
	for i, item := range []struct{ id, parent, role string }{
		{"user", "", "user"}, {"a", "user", "assistant"}, {"b", "user", "assistant"},
		{"c", "user", "assistant"}, {"next", "b", "user"},
	} {
		check(t, store.PutMessage(ctx, Message{
			ID: item.id, ThreadID: thread.ID, ParentID: item.parent, Role: item.role,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}))
	}
	check(t, store.SetLeafID(ctx, thread.ID, "next"))
	get := func() Thread { return must(t, func() (Thread, error) { return store.GetThread(ctx, thread.ID) }) }
	loaded := get()
	assertBranch := func(thread Thread, want ...string) {
		t.Helper()
		var ids []string
		for _, message := range SelectedBranchMessages(&thread) {
			ids = append(ids, message.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("branch %v, want %v", ids, want)
		}
	}
	assertBranch(loaded, "user", "b", "next")
	siblings, current := SiblingVersions(&loaded, "b")
	if len(siblings) != 3 || current != 1 || siblings[0].ID != "a" || siblings[2].ID != "c" {
		t.Fatalf("siblings %v, current %d", siblings, current)
	}
	if loaded.Title != "Renamed" || loaded.ThinkingLevel != ThinkingHigh || loaded.ModelRef != "provider/model" || loaded.Seq != 8 {
		t.Fatalf("metadata: %#v", loaded)
	}
	if err := store.SetLeafID(ctx, freeA.ID, "next"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cross-thread leaf: %v", err)
	}
	if err := store.PutMessage(ctx, Message{ID: "cross", ThreadID: freeA.ID, ParentID: "user"}); err == nil {
		t.Fatal("cross-thread parent accepted")
	}
	if err := store.PutMessage(ctx, Message{ID: "user", ThreadID: thread.ID, ParentID: "next"}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("cycle update: %v", err)
	}
	if err := store.PutMessage(ctx, Message{ID: "self", ThreadID: thread.ID, ParentID: "self"}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("self loop: %v", err)
	}
	check(t, store.SetLeafID(ctx, thread.ID, "c"))
	assertBranch(get(), "user", "c")
	check(t, store.SetLeafID(ctx, thread.ID, "next"))
	check(t, store.DeleteMessage(ctx, "b"))
	assertBranch(get(), "user")
	if _, err := store.GetMessage(ctx, "next"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("descendant was not deleted: %v", err)
	}
	media := must(t, func() ([]ThreadSummary, error) { return store.ListThreads(ctx, "video") })
	history := must(t, func() ([]ThreadSummary, error) { return store.ListHistory(ctx) })
	if len(media) != 3 || len(history) != 4 || history[0].ID != thread.ID || media[0].ID != thread.ID {
		t.Fatalf("media %v, history %v", media, history)
	}
	check(t, store.DeleteMessage(ctx, "user"))
	loaded = get()
	if loaded.LeafID != "" || len(loaded.Messages) != 0 {
		t.Fatalf("root deletion left tree state: %#v", loaded)
	}
}

func TestBranchHelpersWithInvalidTree(t *testing.T) {
	thread := &Thread{LeafID: "a", Messages: []Message{{ID: "a", ParentID: "b"}, {ID: "b", ParentID: "a"}}}
	branch := SelectedBranchMessages(thread)
	if len(branch) != 2 || branch[0].ID != "b" || branch[1].ID != "a" {
		t.Fatalf("cycle traversal: %v", branch)
	}
	thread.Messages[1].ParentID = "unknown"
	if branch := SelectedBranchMessages(thread); len(branch) != 2 {
		t.Fatalf("missing parent traversal: %v", branch)
	}
	thread.LeafID = "unknown"
	if branch := SelectedBranchMessages(thread); len(branch) != 0 {
		t.Fatalf("missing leaf traversal: %v", branch)
	}
	if versions, i := SiblingVersions(thread, "unknown"); versions != nil || i != -1 {
		t.Fatalf("missing siblings: %v %d", versions, i)
	}
}

func TestStoreRestartAndCRUD(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "agent.db")
	store := storeForTest(t, path)
	origin := ThreadOrigin{Page: "detail", Title: "The River", Target: "the-river-id"}
	thread := must(t, func() (Thread, error) { return store.CreateFreeChat(ctx, "video", "persisted", origin) })
	check(t, store.PutMessage(ctx, Message{
		ID: "message", ThreadID: thread.ID, RunID: "run", Role: "assistant", Text: "answer", Thinking: "notes", ThinkingMs: 27,
		Parts: []Part{{Type: PartText, Text: "answer"}}, ImageIDs: []string{"artifact"},
		UIResponse: &UIResponse{Action: "accept", Values: map[string]any{"chosen": true}},
	}))
	check(t, store.SetLeafID(ctx, thread.ID, "message"))
	run := Run{
		ID: "run", ThreadID: thread.ID, MessageID: "message", ModelRef: "p/model", ProviderKind: ProviderACPCLI, Status: RunRunning,
		Usage: Usage{InputTokens: 11, OutputTokens: 5, TTFTMs: 10, TokensPerSecond: 4.75}, WorkingNotes: "current",
		Checkpoint:    &Checkpoint{ThroughMessageID: "message", Goal: "overview", CoveredTimeRanges: []TimeRange{{EndSec: 90}}},
		ContextStatus: &ContextStatus{ContextWindow: 32_000, Compacted: true}, Tools: []ToolCall{{ID: "tool", Status: ToolPendingApproval}},
		ACPSessionID: "session",
	}
	check(t, store.PutRun(ctx, run))
	initial := must(t, func() (Run, error) { return store.GetRun(ctx, "run") })
	run.Status = RunInterrupted
	run.Error, run.ErrorCode, run.Tools[0].Status = "cancelled", "interrupted", ToolError
	check(t, store.PutRun(ctx, run))
	check(t, store.PutArtifact(ctx, Artifact{ID: "artifact", ThreadID: thread.ID, RunID: "run", FilePath: "capture.png",
		Name: "Frame", Kind: "image", Width: 10, Height: 20, StartSec: 1.5, PosterPath: "poster.png"}))
	check(t, store.PutToolGrant(ctx, ToolGrant{ThreadID: thread.ID, GrantKey: "write", Action: ApprovalAllow}))
	vision := false
	check(t, store.PutProvider(ctx, ProviderConfig{ID: "p", Kind: ProviderBYOK, BaseURL: "https://api.example/v1",
		Caps: CapabilityOverrides{Vision: &vision}, SecretRef: "provider/p", Enabled: true}))
	check(t, store.PutMCPServer(ctx, MCPServerConfig{ID: "m", Name: "Remote", Transport: "http", ApprovalMode: "ask",
		SecretRef: "mcp/m", Enabled: true, Config: map[string]any{"url": "https://mcp.example", "timeout": 45}}))
	check(t, store.PutSkillPref(ctx, SkillPref{SkillName: "overview", Enabled: true, ShowInSidebar: true, SortOrder: 2}))
	check(t, store.Close())

	store = storeForTest(t, path)
	history := must(t, func() ([]ThreadSummary, error) { return store.ListHistory(ctx) })
	if len(history) != 1 || history[0].Origin != origin {
		t.Fatalf("conversation origin after reopening: %+v", history)
	}
	loaded := must(t, func() (Thread, error) { return store.GetThread(ctx, thread.ID) })
	m := must(t, func() (Message, error) { return store.GetMessage(ctx, "message") })
	if loaded.LeafID != "message" || len(loaded.Messages) != 1 || m.ThinkingMs != 27 || m.UIResponse.Values["chosen"] != true ||
		m.Parts[0].Text != "answer" || m.ImageIDs[0] != "artifact" {
		t.Fatalf("message after reopening: %#v %#v", loaded, m)
	}
	r := must(t, func() (Run, error) { return store.GetRun(ctx, "run") })
	if r.Status != RunInterrupted || r.Usage != run.Usage || r.ACPSessionID != "session" || r.ErrorCode != "interrupted" ||
		r.Tools[0].Status != ToolError || r.Checkpoint.CoveredTimeRanges[0].EndSec != 90 || !r.ContextStatus.Compacted ||
		!r.CreatedAt.Equal(initial.CreatedAt) {
		t.Fatalf("run after reopening: %#v", r)
	}
	a := must(t, func() (Artifact, error) { return store.GetArtifact(ctx, "artifact") })
	g := must(t, func() (ToolGrant, error) { return store.GetToolGrant(ctx, thread.ID, "write") })
	p := must(t, func() (ProviderConfig, error) { return store.GetProvider(ctx, "p") })
	mcp := must(t, func() (MCPServerConfig, error) { return store.GetMCPServer(ctx, "m") })
	skill := must(t, func() (SkillPref, error) { return store.GetSkillPref(ctx, "overview") })
	if a.StartSec != 1.5 || a.PosterPath != "poster.png" || g.Action != ApprovalAllow || p.SecretRef != "provider/p" ||
		p.Caps.Vision == nil || *p.Caps.Vision || mcp.Config["timeout"] != json.Number("45") || !skill.ShowInSidebar {
		t.Fatalf("restart data: %#v %#v %#v %#v %#v", a, g, p, mcp, skill)
	}
	if err := store.PutProvider(ctx, ProviderConfig{ID: "bad", Kind: ProviderBYOK, BaseURL: "https://user:secret@host/"}); err == nil {
		t.Fatal("credentials in provider URL accepted")
	}
	if err := store.PutMCPServer(ctx, MCPServerConfig{
		ID: "bad", Transport: "http", Config: map[string]any{"headers": map[string]string{"Authorization": "Bearer secret"}},
	}); err == nil {
		t.Fatal("credentials in MCP headers accepted")
	}
	m.Text = "updated answer"
	createdAt := m.CreatedAt
	m.CreatedAt = time.Now().Add(time.Hour)
	check(t, store.PutMessage(ctx, m))
	updated := must(t, func() (Message, error) { return store.GetMessage(ctx, m.ID) })
	if updated.Text != m.Text || !updated.CreatedAt.Equal(createdAt) {
		t.Fatalf("message update: %#v", updated)
	}
	p.Name, a.Name, mcp.Enabled, skill.ShowInSidebar = "updated", "updated", false, false
	g.Action = ApprovalDeny
	check(t, store.PutProvider(ctx, p))
	check(t, store.PutArtifact(ctx, a))
	check(t, store.PutMCPServer(ctx, mcp))
	check(t, store.PutSkillPref(ctx, skill))
	check(t, store.PutToolGrant(ctx, g))

	allProviders := must(t, func() ([]ProviderConfig, error) { return store.ListProviders(ctx) })
	allServers := must(t, func() ([]MCPServerConfig, error) { return store.ListMCPServers(ctx) })
	allPrefs := must(t, func() ([]SkillPref, error) { return store.ListSkillPrefs(ctx) })
	allArtifacts := must(t, func() ([]Artifact, error) { return store.ListArtifacts(ctx, thread.ID) })
	allGrants := must(t, func() ([]ToolGrant, error) { return store.ListToolGrants(ctx, thread.ID) })
	if len(allProviders) != 1 || allProviders[0].Name != "updated" || len(allServers) != 1 || allServers[0].Enabled ||
		len(allPrefs) != 1 || allPrefs[0].ShowInSidebar || allArtifacts[0].Name != "updated" || allGrants[0].Action != ApprovalDeny {
		t.Fatalf("list after updates: %v %v %v %v %v", allProviders, allServers, allPrefs, allArtifacts, allGrants)
	}

	check(t, store.PutRun(ctx, Run{ID: "other", ThreadID: thread.ID, Status: RunCompleted}))
	check(t, store.DeleteRun(ctx, "other"))
	check(t, store.PutArtifact(ctx, Artifact{ID: "other", ThreadID: thread.ID, Kind: "video", FilePath: "clip.mp4"}))
	check(t, store.DeleteArtifact(ctx, "other"))
	check(t, store.PutToolGrant(ctx, ToolGrant{ThreadID: thread.ID, GrantKey: "other", Action: ApprovalAllow}))
	check(t, store.DeleteToolGrant(ctx, thread.ID, "other"))
	check(t, store.DeleteProvider(ctx, "p"))
	check(t, store.DeleteMCPServer(ctx, "m"))
	check(t, store.DeleteSkillPref(ctx, "overview"))
	check(t, store.DeleteThread(ctx, thread.ID))
	for _, table := range []string{"agent_threads", "agent_messages", "agent_runs", "agent_artifacts", "agent_tool_grants",
		"agent_providers", "agent_mcp_servers", "agent_skill_prefs"} {
		rows, err := store.db.Query(ctx, "SELECT count(*) FROM "+table)
		check(t, err)
		if rows.Values[0][0] != int64(0) {
			t.Fatalf("%s left rows: %v", table, rows)
		}
	}
	rows, err := store.db.Query(ctx, "PRAGMA foreign_keys")
	check(t, err)
	if rows.Values[0][0] != int64(1) {
		t.Fatalf("foreign keys: %v", rows.Values)
	}
	rows, err = store.db.Query(ctx, "PRAGMA journal_mode")
	check(t, err)
	if rows.Values[0][0] != "wal" {
		t.Fatalf("journal mode: %v", rows.Values)
	}
}

func TestStoreImageDehydration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "agent.db")
	store := storeForTest(t, path)
	thread := freeChat(t, store, "images")
	raw := []byte("\x89PNG\r\n\x1a\ninline attachment bytes")
	payload := base64.StdEncoding.EncodeToString(raw)
	inline := "data:image/png;base64," + payload
	input := []Part{
		{Type: PartFile, URL: inline, MediaType: "image/png"},
		{Type: PartText, Text: "embedded " + inline},
		{Type: PartToolResult, Output: map[string]any{"content": []any{
			map[string]any{"type": "image", "data": payload, "mimeType": "image/png"},
			map[string]any{"image_base64": payload},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": payload}},
		}}},
	}
	message := Message{ID: "image", ThreadID: thread.ID, Role: "user", Text: inline, Parts: input}
	check(t, store.PutMessage(ctx, message))
	check(t, store.PutMessage(ctx, message))
	check(t, store.Close())
	store = storeForTest(t, path)
	saved := must(t, func() (Message, error) { return store.GetMessage(ctx, "image") })
	attachments := must(t, func() ([]Artifact, error) { return store.ListArtifacts(ctx, thread.ID) })
	jsonRow, err := json.Marshal(saved)
	check(t, err)
	if bytes.Contains(jsonRow, []byte(payload)) || bytes.Contains(jsonRow, []byte("data:image")) || saved.Text != missingImage ||
		len(attachments) != 1 || saved.Parts[0].URL != artifactURL+attachments[0].ID || input[0].URL != inline {
		t.Fatalf("dehydration: %s, artifacts %v", jsonRow, attachments)
	}
	onDisk := must(t, func() ([]byte, error) { return os.ReadFile(path) })
	if bytes.Contains(onDisk, []byte(payload)) {
		t.Fatal("database file contains inline image")
	}
	rehydrated := RehydrateImageParts(saved.Parts, attachments)
	if rehydrated[0].URL != inline || rehydrated[0].Type != PartFile || !strings.HasPrefix(saved.Parts[0].URL, artifactURL) {
		t.Fatalf("rehydration: %v", rehydrated)
	}
	check(t, os.Remove(attachments[0].FilePath))
	missing := RehydrateImageParts(saved.Parts, attachments)
	if missing[0].Type != PartText || missing[0].Text != "[Image unavailable]" || missing[0].URL != "" {
		t.Fatalf("missing image: %#v", missing[0])
	}
	if err := store.PutMessage(ctx, Message{ID: "broken", ThreadID: thread.ID, ParentID: "missing", Parts: input}); err == nil {
		t.Fatal("invalid parent accepted")
	}
	files := must(t, func() ([]os.DirEntry, error) { return os.ReadDir(store.imageDir) })
	if len(files) != 0 {
		t.Fatalf("transaction rollback left attachment files: %v", files)
	}
	check(t, store.PutMessage(ctx, message))
	current := must(t, func() (Artifact, error) { return store.GetArtifact(ctx, attachments[0].ID) })
	if current.FilePath == attachments[0].FilePath {
		t.Fatal("missing attachment was not recreated")
	}
	check(t, store.DeleteThread(ctx, thread.ID))
	if _, err := os.Stat(current.FilePath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("thread deletion left its managed attachment: %v", err)
	}
}

func TestStoreConcurrentOperations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "agent.db")
	first, second := storeForTest(t, path), storeForTest(t, path)
	const count = 24
	var wg sync.WaitGroup
	ids := make(chan string, count)
	for i := range count {
		wg.Go(func() {
			store := first
			if i%2 == 0 {
				store = second
			}
			thread, err := store.GetOrCreateThread(ctx, "video", "overview")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- thread.ID
			id := fmt.Sprintf("message-%d", i)
			if err := store.PutMessage(ctx, Message{ID: id, ThreadID: thread.ID, Role: "assistant"}); err != nil {
				t.Error(err)
				return
			}
			if err := store.SetLeafID(ctx, thread.ID, id); err != nil {
				t.Error(err)
			}
			if _, err := store.ListHistory(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	close(ids)
	thread := must(t, func() (Thread, error) { return first.GetOrCreateThread(ctx, "video", "overview") })
	for id := range ids {
		if id != thread.ID {
			t.Fatalf("canonical id %q, got %q", thread.ID, id)
		}
	}
	if len(thread.Messages) != count || thread.Seq != 2*count || len(SelectedBranchMessages(&thread)) != 1 {
		t.Fatalf("concurrent writes lost: messages %d seq %d leaf %q", len(thread.Messages), thread.Seq, thread.LeafID)
	}
}
