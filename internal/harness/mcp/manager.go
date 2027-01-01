// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/acp"
)

type Tool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	ApprovalMode ApprovalMode    `json:"-"`
}
type Resource struct{ URI, Name, Description, MimeType string }
type ResourceTemplate struct{ URITemplate, Name, Description, MimeType string }
type ResourceContent struct{ URI, MimeType, Text, Blob string }
type ToolResult struct {
	Content           []json.RawMessage `json:"content"`
	StructuredContent json.RawMessage   `json:"structuredContent,omitempty"`
	IsError           bool              `json:"isError,omitempty"`
}
type ServerSnapshot struct {
	Name, Type   string
	Connected    bool
	ApprovalMode ApprovalMode
	Tools        []Tool
	Resources    []Resource
	Templates    []ResourceTemplate
}

type server struct {
	cfg      ServerConfig
	snapshot ServerSnapshot
	conn     *connection
}

// Set HTTP, OAuth and Approve before use. Ask mode fails closed if there
// is no dispatcher. Lifecycle changes never hold mu during a network call.
type Manager struct {
	HTTP    *http.Client
	OAuth   TokenProvider
	Approve func(ctx context.Context, server, tool string, args any) error
	mu      sync.RWMutex
	servers map[string]*server
	closed  bool
	close   sync.Once
	pending sync.WaitGroup
}

func NewManager() *Manager { return &Manager{servers: map[string]*server{}} }

// ConnectLoopback uses an application-owned credential that never enters an
// imported configuration, server snapshot or model tool definition.
func (m *Manager) ConnectLoopback(ctx context.Context, name, endpoint, authorization string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Scheme != "http" || authorization == "" {
		return errors.New("expected an authenticated local MCP HTTP endpoint")
	}
	return m.Connect(ctx, name, ServerConfig{
		Type: "http", URL: endpoint, ApprovalMode: Ask, authorization: authorization,
	})
}

func (m *Manager) Connect(ctx context.Context, name string, cfg ServerConfig) error {
	if !validServer(name) {
		return errors.New("invalid MCP server name")
	}
	if err := cfg.normalize(); err != nil {
		return err
	}
	cfg.Env = maps.Clone(cfg.Env)
	cfg.Headers = maps.Clone(cfg.Headers)
	cfg.ToolApproval = maps.Clone(cfg.ToolApproval)
	cfg.Args = slices.Clone(cfg.Args)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("MCP manager closed")
	}
	if m.servers == nil {
		m.servers = make(map[string]*server)
	}
	old := m.servers[name]
	c := newConnection()
	s := &server{cfg: cfg, conn: c, snapshot: ServerSnapshot{Name: name, Type: cfg.Type, ApprovalMode: cfg.ApprovalMode}}
	m.servers[name] = s
	m.pending.Add(1)
	m.mu.Unlock()
	defer m.pending.Done()
	if old != nil {
		old.conn.close()
	}
	startup, cancel := context.WithTimeout(ctx, cfg.timeout())
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	snapshot := s.snapshot
	err := c.start(startup, cfg, m.HTTP, m.OAuth)
	if err == nil {
		err = c.discover(startup, cfg, &snapshot)
	}
	m.mu.Lock()
	if err == nil {
		err = startup.Err()
	}
	if err == nil && (m.servers[name] != s || s.conn != c || m.closed || c.ctx.Err() != nil) {
		err = context.Canceled
	}
	if err == nil {
		snapshot.Connected = true
		s.snapshot = snapshot
	}
	m.mu.Unlock()
	if err != nil {
		c.close()
	}
	return err
}

func (m *Manager) Reconnect(ctx context.Context, name string) error {
	m.mu.RLock()
	s := m.servers[name]
	m.mu.RUnlock()
	if s == nil {
		return errors.New("unknown MCP server")
	}
	return m.Connect(ctx, name, s.cfg)
}

func (m *Manager) Disconnect(name string) error {
	m.mu.Lock()
	s := m.servers[name]
	if s == nil {
		m.mu.Unlock()
		return errors.New("unknown MCP server")
	}
	c := s.conn
	disconnected := *s
	disconnected.conn = nil
	disconnected.snapshot.Connected = false
	m.servers[name] = &disconnected
	m.pending.Add(1)
	m.mu.Unlock()
	defer m.pending.Done()
	c.close()
	return nil
}

func (m *Manager) Close() {
	m.close.Do(m.shutdown)
}

func (m *Manager) shutdown() {
	m.mu.Lock()
	m.closed = true
	servers := m.servers
	m.servers = nil
	m.mu.Unlock()
	for _, s := range servers {
		s.conn.close()
	}
	m.pending.Wait()
}

func (m *Manager) Snapshot() []ServerSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ServerSnapshot, 0, len(m.servers))
	for _, s := range m.servers {
		v := s.snapshot
		v.Connected = v.Connected && s.conn != nil && s.conn.ctx.Err() == nil
		v.Tools = slices.Clone(v.Tools)
		for i, t := range v.Tools {
			v.Tools[i].InputSchema = bytes.Clone(t.InputSchema)
		}
		v.Resources = slices.Clone(v.Resources)
		v.Templates = slices.Clone(v.Templates)
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b ServerSnapshot) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (m *Manager) lookup(server string) (*connection, ServerSnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.servers[server]
	if s == nil || !s.snapshot.Connected || s.conn == nil || s.conn.ctx.Err() != nil {
		return nil, ServerSnapshot{}, errors.New("MCP server not connected")
	}
	return s.conn, s.snapshot, nil
}

func (m *Manager) ReadResource(ctx context.Context, server, uri string) ([]ResourceContent, error) {
	c, _, err := m.lookup(server)
	if err != nil {
		return nil, err
	}
	var r struct{ Contents []ResourceContent }
	err = c.request(ctx, "resources/read", map[string]string{"uri": uri}, &r)
	return r.Contents, err
}

type requireApprovalKey struct{}

// WithRequiredApproval lets a conversation require a decision even for tools
// marked Auto, without modifying the shared server or relaxing a Deny policy.
func WithRequiredApproval(ctx context.Context) context.Context {
	return context.WithValue(ctx, requireApprovalKey{}, true)
}

func (m *Manager) CallTool(ctx context.Context, server, name string, args any) (ToolResult, error) {
	c, s, err := m.lookup(server)
	if err != nil {
		return ToolResult{}, err
	}
	i := slices.IndexFunc(s.Tools, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return ToolResult{}, errors.New("unknown MCP tool")
	}
	if s.Tools[i].ApprovalMode == Deny {
		return ToolResult{}, errors.New("MCP tool denied by policy")
	}
	if s.Tools[i].ApprovalMode != Auto || ctx.Value(requireApprovalKey{}) == true {
		if m.Approve == nil {
			return ToolResult{}, errors.New("MCP approval required")
		}
		if err = m.Approve(ctx, server, name, args); err != nil {
			return ToolResult{}, err
		}
	}
	if args == nil {
		args = struct{}{}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var result ToolResult
	err = c.request(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, &result)
	return result, err
}

// ProxyTools routes each call through current connection and approval state.
func (m *Manager) ProxyTools() []acp.Tool {
	var out []acp.Tool
	for _, s := range m.Snapshot() {
		if !s.Connected {
			continue
		}
		for _, t := range s.Tools {
			out = append(out, acp.Tool{Name: FormatToolName(s.Name, t.Name), Description: t.Description, InputSchema: t.InputSchema,
				Execute: func(input any, o ai.ToolExecutionOptions) (any, error) {
					return m.CallTool(o.Ctx, s.Name, t.Name, input)
				}})
		}
	}
	return out
}

func (c *connection) discover(ctx context.Context, cfg ServerConfig, s *ServerSnapshot) error {
	var handshake struct {
		ProtocolVersion string
		Capabilities    map[string]json.RawMessage
	}
	init := map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "BeePlayer", "version": "1"}, "capabilities": struct{}{}}
	if err := c.request(ctx, "initialize", init, &handshake); err != nil {
		return err
	}
	if handshake.ProtocolVersion == "" || handshake.Capabilities == nil {
		return errors.New("invalid MCP handshake")
	}
	c.version.Store(handshake.ProtocolVersion)
	if err := c.request(ctx, "notifications/initialized", nil, nil); err != nil {
		return err
	}
	var err error
	if _, ok := handshake.Capabilities["tools"]; ok {
		s.Tools, err = listAll[Tool](ctx, c, "tools/list", "tools")
		if err != nil {
			return err
		}
		names := map[string]bool{}
		for i, t := range s.Tools {
			if t.Name == "" || names[t.Name] {
				return errors.New("invalid or duplicate MCP tool")
			}
			names[t.Name] = true
			mode := cfg.ApprovalMode
			if p, ok := cfg.ToolApproval[t.Name]; ok && mode != Deny {
				mode = p
			}
			s.Tools[i].ApprovalMode = mode
		}
	}
	if _, ok := handshake.Capabilities["resources"]; ok {
		s.Resources, err = listAll[Resource](ctx, c, "resources/list", "resources")
		if err != nil {
			return err
		}
		s.Templates, err = listAll[ResourceTemplate](ctx, c, "resources/templates/list", "resourceTemplates")
		var re *rpcError
		if errors.As(err, &re) && re.Code == -32601 {
			return nil
		}
	}
	return err
}

func listAll[T any](ctx context.Context, c *connection, method, key string) ([]T, error) {
	var all []T
	params := map[string]string{}
	seen := make(map[string]bool)
	for range 1000 {
		var page map[string]json.RawMessage
		if err := c.request(ctx, method, params, &page); err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		var items []T
		if json.Unmarshal(page[key], &items) != nil || items == nil {
			return nil, fmt.Errorf("invalid %s page", method)
		}
		all = append(all, items...)
		raw, ok := page["nextCursor"]
		if !ok {
			return all, nil
		}
		var cursor string
		if json.Unmarshal(raw, &cursor) != nil || seen[cursor] {
			return nil, fmt.Errorf("invalid or repeated %s cursor", method)
		}
		if cursor == "" {
			return all, nil
		}
		seen[cursor] = true
		params = map[string]string{"cursor": cursor}
	}
	return nil, fmt.Errorf("%s exceeded 1000 pages", method)
}
