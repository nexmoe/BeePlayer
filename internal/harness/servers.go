package harness

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

const BeePlayerMCPServerID = "beeplayer_builtin"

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
func (s *Service) SaveMCPServer(ctx context.Context, p MCPServerConfig) error {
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
	return nil
}
func (s *Service) DeleteMCPServer(ctx context.Context, id string) error {
	if err := s.Store.DeleteMCPServer(ctx, id); err != nil {
		return err
	}
	if id != BeePlayerMCPServerID {
		s.MCP.Disconnect(id)
	}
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
