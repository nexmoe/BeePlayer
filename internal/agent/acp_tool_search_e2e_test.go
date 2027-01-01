// Surface: agent service and persisted turns using the ACP subprocess and MCP proxy protocols.
package agent

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

const (
	acpToolSearchQuestion = "Privately choose a BeePlayer capability."
	acpToolSearchQuery    = "trouver le passage suivant"
	acpToolSearchResult   = "mcp__beeplayer_builtin__catalog_play"
)

func rankACPToolFixture(prompt string, proxy proxyServer) (string, bool) {
	if strings.Contains(prompt, "You are a tool search assistant") {
		if !strings.Contains(prompt, acpToolSearchQuery) || !strings.Contains(prompt, acpToolSearchResult) ||
			strings.Contains(prompt, acpToolSearchQuestion) || proxy.Command != "" {
			return "ranking session received private context or tools", true
		}
		return stringify(object{"tools": []string{"mcp__unknown__tool", acpToolSearchResult}}), true
	}
	if !strings.Contains(prompt, acpToolSearchQuestion) {
		return "", false
	}
	if len(proxy.Args) < 2 || len(proxy.Env) == 0 {
		return "conversation could not reach the tool proxy", true
	}
	port, err := strconv.Atoi(proxy.Args[1])
	if err != nil {
		return "conversation received an invalid proxy endpoint", true
	}
	params := object{"name": "ToolSearch", "arguments": object{"query": acpToolSearchQuery, "limit": 1}}
	request := stringify(object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params})
	var reply strings.Builder
	if err := acp.RunToolProxyRuntime(context.Background(), port, proxy.Env[0].Value, "test", strings.NewReader(request), &reply); err != nil {
		return "conversation could not search the catalog", true
	}
	if !strings.Contains(reply.String(), acpToolSearchResult) || !strings.Contains(reply.String(), "schema") ||
		strings.Contains(reply.String(), "mcp__unknown__tool") {
		return "conversation did not receive the ranked tool schema", true
	}
	return "Selected the episode player.", true
}

func TestAgentACPModelToolSearch(t *testing.T) {
	t.Run("user discovers a tool through a separate CLI ranking session", func(t *testing.T) {
		// Given a local ACP provider and BeePlayer's real desktop catalog.
		dir := t.TempDir()
		exe, err := os.Executable()
		noError(t, err)
		s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
		connectDesktopCatalog(t, s)
		ctx := t.Context()
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
		th, err := s.CreateThread(ctx, "beeplayer:home", "Tool discovery")
		noError(t, err)

		// When the CLI requests a tool using a French description.
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: acpToolSearchQuestion}, nil)
		reply, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)

		// Then the selected tool's schema is saved, and the conversation can
		// continue without exposing the conversation to the ranking peer.
		if reply.Text != "Selected the episode player." || len(run.Tools) != 1 || run.Tools[0].Name != "ToolSearch" {
			t.Fatalf("reply = %q, tool timeline = %+v", reply.Text, run.Tools)
		}
		for _, part := range reply.Parts {
			if part.Type == harness.PartToolResult && part.ToolName == "ToolSearch" {
				output := stringify(part.Output)
				if part.IsError || !strings.Contains(output, acpToolSearchResult) || !strings.Contains(output, "schema") {
					t.Fatalf("invalid saved discovery result: %s", output)
				}
				return
			}
		}
		t.Fatal("missing persisted ToolSearch result")
	})
}
