package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

const BeePlayerMCPServerID = "beeplayer_builtin"

// Derive the guide from this turn's actual catalog. A disabled server or a
// similarly named tool from another server must not be advertised as built-in.
func beePlayerToolGuide(tools []Tool) string {
	local := make(map[string]string)
	for _, tool := range tools {
		if server, name, ok := mcp.ParseToolName(tool.Name); ok && server == BeePlayerMCPServerID {
			local[name] = tool.Name
		}
	}
	if len(local) == 0 {
		return ""
	}
	guide := []string{
		"For questions about this BeePlayer installation, use the relevant built-in BeePlayer MCP read tools before web search or giving setup steps. Tool names may have a client prefix.",
	}
	for _, step := range []struct{ name, usage string }{
		{"plugin_list", "For integrations and media source setup (including NAS), first inspect the installed plugins and their runtime state with includeBuiltin=true."},
		{"plugin_sources", "Check matching providers and actual configuration fields. Pass pluginId for a lazy plugin."},
		{"source_list", "Check which sources are already configured. A supported provider may have no saved connection."},
		{"plugin_store_list", "If no suitable integration is installed, search the store with includeBundledSources=true before suggesting a generic protocol."},
		{"settings_list", "Verify setting names and values before describing them."},
		{"library_search", "Find titles in the user's library."},
		{"library_list", "Browse and filter the existing personal library for recommendations, favorites, unwatched films and recently added media."},
		{"library_get", "Resolve the requested season and episode before playing a particular episode or version."},
		{"library_continue", "Find the saved playback or next episode and pass its resumeId to library_resume when asked to continue watching."},
		{"media_links", "When asked for BeePlayer links to the films or series being discussed, send all their titles in one call. If a translated title already missed, use the original title when known. Use the returned detailUrl for an unambiguous match and otherwise link to searchUrl in Markdown. A search link is available even when the title is absent from the indexed library."},
	} {
		if name := local[step.name]; name != "" {
			guide = append(guide, name+": "+step.usage)
		}
	}
	guide = append(guide, "Prefer a matching integration. Follow pagination when needed. Only search the web for missing external facts such as device instructions. Keep local details out of searches. If inspection fails or is denied, explain the gap. Do not make changes for a how-to question.")
	return strings.Join(guide, "\n")
}

var errReservedMCPServer = errors.New("MCP server is managed by BeePlayer")

func (s *Service) ListMCPServers(ctx context.Context) ([]MCPServerConfig, error) {
	return s.Store.ListMCPServers(ctx)
}
func (s *Service) ListMCPSnapshots() []mcp.ServerSnapshot { return s.MCP.Snapshot() }

func serverOptions(p MCPServerConfig) (mcp.ServerConfig, error) {
	var cfg mcp.ServerConfig
	b, err := json.Marshal(p.Config)
	if err != nil {
		return cfg, err
	}
	if err = json.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}
	if p.Transport != "" {
		cfg.Type = p.Transport
	}
	if p.ApprovalMode != "" {
		cfg.ApprovalMode = mcp.ApprovalMode(p.ApprovalMode)
	}
	b, err = mcp.ExportConfig(map[string]mcp.ServerConfig{p.ID: cfg})
	if err != nil {
		return cfg, err
	}
	normalized, err := mcp.ImportConfig(b)
	return normalized[p.ID], err
}
func RemoteMCPServer(p MCPServerConfig) (cfg mcp.ServerConfig, remote bool, hasHeaders bool) {
	if p.ID == "" || p.ID == BeePlayerMCPServerID || strings.ContainsAny(p.ID, "/\\\x00") {
		return cfg, false, false
	}
	cfg, err := serverOptions(p)
	if err != nil {
		return cfg, false, false
	}
	if cfg.Command != "" || len(cfg.Args) > 0 || cfg.Cwd != "" || len(cfg.Env) > 0 {
		return cfg, false, false
	}
	switch cfg.Type {
	case "http", "sse", "streamable-http":
	default:
		return cfg, false, false
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return cfg, false, false
	}
	return cfg, true, len(cfg.Headers) > 0
}

func (s *Service) SaveMCPServer(ctx context.Context, p MCPServerConfig) error {
	return s.saveMCPServer(ctx, p, nil)
}
func (s *Service) ApplySyncedMCPServer(ctx context.Context, p MCPServerConfig) error {
	return s.saveMCPServer(ctx, p, "sync")
}
func (s *Service) saveMCPServer(ctx context.Context, p MCPServerConfig, eventData any) error {
	if p.ID == BeePlayerMCPServerID {
		return errReservedMCPServer
	}
	cfg, err := serverOptions(p)
	if err != nil {
		return err
	}
	p.Transport, p.ApprovalMode, p.UpdatedAt = cfg.Type, string(cfg.ApprovalMode), time.Now()
	if err = s.Store.PutMCPServer(ctx, p); err != nil {
		return err
	}
	// Retire the old command and policy before a subsequent invocation.
	s.MCP.Disconnect(p.ID)
	s.Events.publish(Event{Type: "mcp.updated", Data: eventData})
	return nil
}
func (s *Service) DeleteMCPServer(ctx context.Context, id string) error {
	return s.deleteMCPServer(ctx, id, nil)
}
func (s *Service) DeleteSyncedMCPServer(ctx context.Context, id string) error {
	err := s.deleteMCPServer(ctx, id, "sync")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
func (s *Service) deleteMCPServer(ctx context.Context, id string, eventData any) error {
	if err := s.Store.DeleteMCPServer(ctx, id); err != nil {
		return err
	}
	if id != BeePlayerMCPServerID {
		s.MCP.Disconnect(id)
	}
	s.Events.publish(Event{Type: "mcp.updated", Data: eventData})
	return nil
}
func (s *Service) ImportMCPJSON(ctx context.Context, b []byte) error {
	servers, err := mcp.ImportConfig(b)
	if err != nil {
		return err
	}
	if _, exists := servers[BeePlayerMCPServerID]; exists {
		return errReservedMCPServer
	}
	for name, cfg := range servers {
		data, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		var config map[string]any
		if err = json.Unmarshal(data, &config); err != nil {
			return err
		}
		if err = s.SaveMCPServer(ctx, MCPServerConfig{ID: name, Name: name, Config: config, Enabled: true}); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) ExportMCPJSON(ctx context.Context) ([]byte, error) {
	list, err := s.ListMCPServers(ctx)
	if err != nil {
		return nil, err
	}
	servers := map[string]mcp.ServerConfig{}
	for _, p := range list {
		servers[p.ID], err = serverOptions(p)
		if err != nil {
			return nil, err
		}
	}
	return mcp.ExportConfig(servers)
}
func (s *Service) ConnectMCP(ctx context.Context, id string) error {
	if id == BeePlayerMCPServerID {
		return errReservedMCPServer
	}
	p, err := s.Store.GetMCPServer(ctx, id)
	if err != nil {
		return err
	}
	if !p.Enabled {
		return errors.New("MCP server disabled")
	}
	cfg, err := serverOptions(p)
	if err != nil {
		return err
	}
	return safeError(s.MCP.Connect(ctx, id, cfg))
}
func (s *Service) ReconnectMCP(ctx context.Context, id string) error { return s.ConnectMCP(ctx, id) }
func (s *Service) DisconnectMCP(id string) error {
	if id == BeePlayerMCPServerID {
		return errReservedMCPServer
	}
	return s.MCP.Disconnect(id)
}
