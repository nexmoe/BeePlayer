// Includes TestDeferredToolsCalled from Alma server-go/internal/turns/runner_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

func TestConversationDeferredMCP(t *testing.T) {
	// Given a CLI session with more tools than are useful on most turns.
	var tools []Tool
	var calls int
	for _, name := range []string{"search", "load", "tag", "list"} {
		tools = append(tools, Tool{ToolDef: ToolDef{Name: mcp.FormatToolName("photos", name), Description: "browse albums", Parameters: json.RawMessage(`{"type":"object","properties":{"album":{"type":"string"}}}`)},
			Execute: func(_ context.Context, _ ToolContext, raw json.RawMessage) (ToolOutput, error) {
				calls++
				if name != "search" || string(raw) != `{"album":"family"}` {
					t.Errorf("unexpected call %s %s", name, raw)
				}
				return ToolOutput{Text: "family photos"}, nil
			}})
	}
	s := openRunner(t, Config{})
	tr := newChunkTestTurn(t, s, ProviderACPCLI)
	tr.tools = tools // registry after MCP discovery
	s.active[tr.thread.ID] = tr
	defer tr.finish(nil)
	tr.deferTools()
	proxies := s.proxyTools(tr.thread.ID)
	if len(proxies) != 2 {
		t.Fatalf("got %d proxy tools", len(proxies))
	}
	call, search := proxies[0], proxies[1]
	if call.Name != "CallMCPTool" || search.Name != "ToolSearch" {
		t.Fatalf("unexpected initial tools %s %s", call.Name, search.Name)
	}
	opts := ai.ToolExecutionOptions{Ctx: tr.ctx}
	target := tools[0].Name
	args := map[string]any{"name": target, "arguments": map[string]any{"album": "family"}}
	// When the model tries a cached name, only discovery can activate it.
	for _, input := range []any{args, map[string]any{"name": target}} {
		if _, err := call.Execute(input, opts); err == nil || calls != 0 {
			t.Fatal("called undiscovered tool")
		}
	}
	out, err := search.Execute(map[string]any{"query": "albums photos " + target, "limit": 1}, opts)
	check(t, err)
	if result := jsonText(out); !strings.Contains(result, target) || !strings.Contains(result, "schema") || strings.Contains(result, tools[1].Name) {
		t.Fatal(result)
	}
	// Then the selected tool receives its real arguments and other tools stay deferred.
	out, err = call.Execute(args, opts)
	check(t, err)
	if !strings.Contains(jsonText(out), "family photos") || calls != 1 {
		t.Fatalf("unexpected reply %v, calls %d", out, calls)
	}
	args["name"] = tools[1].Name
	if _, err := call.Execute(args, opts); err == nil || calls != 1 {
		t.Fatal("unrelated tool was activated")
	}
}

func TestDeferredToolsCalled(t *testing.T) {
	catalog := map[string]bool{"Bash": true, "WebFetch": true, "Read": true}
	active := func(n string) bool { return n == "Read" }
	calls := []ai.StreamPart{
		{Type: "tool-call", ToolCallID: "a", Invalid: true, Error: &ai.InvalidToolInputError{ToolName: "Bash"}},
		{Type: "tool-call", ToolCallID: "a", ToolName: "WebFetch", Invalid: true, Error: &ai.NoSuchToolError{ToolName: "WebFetch"}},
		{Type: "tool-call", ToolCallID: "b", ToolName: "Bash"},                // valid
		{Type: "tool-call", ToolCallID: "c", ToolName: "Read", Invalid: true}, // already active
		{Type: "tool-call", ToolCallID: "d", ToolName: "Nope", Invalid: true}, // not in the catalog
		{Type: "tool-call", ToolCallID: "", ToolName: "Bash", Invalid: true},  // no id
		{Type: "tool-call", ToolCallID: "e", ToolName: "x", Invalid: true, Error: &ai.NoSuchToolError{ToolName: "Bash"}},
	}
	got := deferredToolsCalled(calls, catalog, active)
	if len(got) != 2 || got[0] != (deferredCall{"a", "WebFetch"}) || got[1] != (deferredCall{"e", "Bash"}) {
		t.Fatalf("got %+v", got)
	}
	msgs := []ai.ModelMessage{
		{Role: "user", Content: "hi"},
		{Role: "tool", Parts: []ai.ModelPart{
			{Type: "tool-result", ToolCallID: "a", ToolName: "WebFetch", Output: &provider.ToolResultOutput{Type: "error-text", Value: "Model tried to call unavailable tool 'WebFetch'."}},
			{Type: "tool-result", ToolCallID: "z", ToolName: "Read", Output: &provider.ToolResultOutput{Type: "text", Value: "ok"}},
		}},
	}
	out, changed := noteDeferredToolsLoaded(msgs, got)
	if !changed || out[1].Parts[0].Output.Value != "Tool 'WebFetch' was not loaded yet; it is loaded now. Call it again with the same input." || out[1].Parts[1].Output.Value != "ok" {
		t.Fatalf("out = %+v", out)
	}
	if msgs[1].Parts[0].Output.Value == out[1].Parts[0].Output.Value {
		t.Fatal("input messages were mutated")
	}
	if _, changed := noteDeferredToolsLoaded(msgs, nil); changed {
		t.Fatal("changed with nothing loaded")
	}
}

func TestBeePlayerToolSearchByChineseIntent(t *testing.T) {
	svc := openRunner(t, Config{})
	tr := newChunkTestTurn(t, svc, ProviderACPCLI)
	defer tr.finish(nil)
	for _, name := range []string{"media_links", "catalog_play", "library_resume", "player_clip", "player_tracks", "source_scan_start"} {
		tr.tools = append(tr.tools, Tool{ToolDef: ToolDef{Name: mcp.FormatToolName(BeePlayerMCPServerID, name), Description: "BeePlayer capability"}})
	}
	tr.deferTools()
	search := tr.tools[len(tr.tools)-1]
	if search.Name != "ToolSearch" {
		t.Fatal("expected deferred tool search")
	}
	if !tr.activeTools[mcp.FormatToolName(BeePlayerMCPServerID, "media_links")] {
		t.Fatal("links should be directly available to the assistant")
	}
	for query, name := range map[string]string{
		"播第二季第三集":  "catalog_play",
		"接着看上次的片子": "library_resume",
	} {
		raw, err := json.Marshal(map[string]any{"query": query, "limit": 1})
		check(t, err)
		res, err := search.Execute(t.Context(), ToolContext{}, raw)
		check(t, err)
		if got := jsonText(res.JSON); !strings.Contains(got, mcp.FormatToolName(BeePlayerMCPServerID, name)) {
			t.Fatalf("ToolSearch(%q) returned %s", query, got)
		}
	}
}

func TestToolSearchWithSharedNames(t *testing.T) {
	t.Run("user finds the window's clip exporter and chooses between two screenshot providers", func(t *testing.T) {
		// Given a bound player and two servers with the same screenshot tool.
		const desktop = "mcp__beeplayer_builtin__player_capture"
		const external = "mcp__other__player_capture"
		s := openRunner(t, Config{})
		tr := newChunkTestTurn(t, s, ProviderACPCLI)
		tr.tools = []Tool{
			{ToolDef: ToolDef{Name: "create_clip"}, ScopedMCP: "player_clip", DeferLoading: true},
			{ToolDef: ToolDef{Name: desktop}},
			{ToolDef: ToolDef{Name: external}},
		}
		s.active[tr.thread.ID] = tr
		defer tr.finish(nil)
		tr.deferTools()
		// When the CLI asks for the bound exporter and the desktop provider first.
		for _, tool := range s.proxyTools(tr.thread.ID) {
			if tool.Name != "ToolSearch" {
				continue
			}
			if !strings.Contains(tool.Description, desktop) || !strings.Contains(tool.Description, external) {
				t.Fatal("the index must distinguish both screenshot providers")
			}
			out, err := tool.Execute(map[string]any{"query": "导出片段，" + desktop + "," + external, "limit": 2}, ai.ToolExecutionOptions{Ctx: tr.ctx})
			check(t, err)
			// Then the limit keeps only the requested window and desktop tools.
			got := jsonText(out)
			if !strings.Contains(got, "create_clip") || !strings.Contains(got, desktop) || strings.Contains(got, external) {
				t.Fatalf("unexpected selection %s", got)
			}
			return
		}
		t.Fatal("tool discovery unavailable")
	})
}
