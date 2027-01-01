// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Package mcp connects to external Model Context Protocol servers.
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

type ApprovalMode string

const (
	Deny ApprovalMode = "deny"
	Auto ApprovalMode = "auto"
	Ask  ApprovalMode = "ask"
)

// OAuth is an opt-in reference to the injected provider. Env and Headers
// in serialized configurations are for non-secret settings.
type ServerConfig struct {
	Type              string                  `json:"type,omitempty"`
	Command           string                  `json:"command,omitempty"`
	Args              []string                `json:"args,omitempty"`
	Env               map[string]string       `json:"env,omitempty"`
	Cwd               string                  `json:"cwd,omitempty"`
	URL               string                  `json:"url,omitempty"`
	Headers           map[string]string       `json:"headers,omitempty"`
	OAuth             bool                    `json:"oauth,omitempty"`
	StartupTimeoutSec float64                 `json:"startupTimeoutSec,omitempty"`
	ApprovalMode      ApprovalMode            `json:"approvalMode,omitempty"`
	ToolApproval      map[string]ApprovalMode `json:"toolApproval,omitempty"`
	authorization     string                  // Runtime-only credential for a trusted loopback service.
}

func (c *ServerConfig) UnmarshalJSON(b []byte) error {
	type plain ServerConfig
	var in struct {
		plain
		Timeout float64 `json:"startup_timeout_sec"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	*c = ServerConfig(in.plain)
	if c.StartupTimeoutSec == 0 {
		c.StartupTimeoutSec = in.Timeout
	}
	return nil
}

func (c *ServerConfig) normalize() error {
	if c.Type == "" {
		c.Type = "stdio"
		if c.URL != "" {
			c.Type = "http"
		}
	}
	if c.Type == "streamable-http" || c.Type == "streamableHttp" {
		c.Type = "http"
	}
	switch c.Type {
	case "stdio":
		if strings.TrimSpace(c.Command) == "" || c.URL != "" || c.OAuth {
			return errors.New("expected a stdio command")
		}
	case "sse", "http":
		u, e := url.Parse(c.URL)
		if e != nil || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") || c.Command != "" {
			return errors.New("invalid remote MCP URL")
		}
		for k := range u.Query() {
			if sensitive(k) {
				return errors.New("store credentials outside the MCP URL")
			}
		}
	default:
		return errors.New("unsupported MCP transport")
	}
	for _, arg := range c.Args {
		arg = strings.TrimSpace(arg)
		key, _, assigned := strings.Cut(arg, "=")
		if !assigned && !strings.HasPrefix(arg, "-") {
			continue
		}
		key = strings.ToLower(strings.ReplaceAll(strings.TrimLeft(key, "-"), "-", "_"))
		for _, suffix := range []string{"apikey", "api_key", "authorization", "password", "secret", "token", "cookie"} {
			if key == suffix || strings.HasSuffix(key, "_"+suffix) {
				return errors.New("MCP credentials cannot be passed as command arguments")
			}
		}
	}
	for _, m := range []map[string]string{c.Headers, c.Env} {
		for k, v := range m {
			if sensitive(k) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "bearer ") {
				return errors.New("MCP credentials require a secret store")
			}
		}
	}
	if c.ApprovalMode == "" {
		c.ApprovalMode = Ask
	}
	if c.ApprovalMode != Ask && c.ApprovalMode != Auto && c.ApprovalMode != Deny {
		return errors.New("invalid approval mode")
	}
	for _, p := range c.ToolApproval {
		if p != Ask && p != Auto && p != Deny {
			return errors.New("invalid tool approval mode")
		}
	}
	if c.StartupTimeoutSec < 0 || math.IsNaN(c.StartupTimeoutSec) || math.IsInf(c.StartupTimeoutSec, 0) {
		return errors.New("invalid startup timeout")
	}
	return nil
}

func sensitive(k string) bool {
	k = strings.ToLower(strings.ReplaceAll(k, "-", "_"))
	return strings.Contains(k, "authorization") || strings.Contains(k, "token") || strings.Contains(k, "password") || strings.Contains(k, "secret") || strings.Contains(k, "api_key") || k == "apikey" || k == "cookie"
}

func (c ServerConfig) timeout() time.Duration {
	if c.StartupTimeoutSec == 0 {
		return 120 * time.Second
	}
	return time.Duration(min(86400, c.StartupTimeoutSec) * float64(time.Second))
}

type file struct {
	Servers map[string]ServerConfig `json:"mcpServers"`
}

func ImportConfig(b []byte) (map[string]ServerConfig, error) {
	var f file
	if json.Unmarshal(b, &f) != nil || f.Servers == nil {
		return nil, errors.New("invalid mcpServers configuration")
	}
	for n, c := range f.Servers {
		if !validServer(n) {
			return nil, errors.New("invalid MCP server name")
		}
		if err := c.normalize(); err != nil {
			return nil, fmt.Errorf("MCP config %q: %w", n, err)
		}
		f.Servers[n] = c
	}
	return f.Servers, nil
}

func ExportConfig(servers map[string]ServerConfig) ([]byte, error) {
	f := file{Servers: map[string]ServerConfig{}}
	for name, c := range servers {
		if !validServer(name) {
			return nil, errors.New("invalid MCP server name")
		}
		if err := c.normalize(); err != nil {
			return nil, err
		}
		f.Servers[name] = c
	}
	return json.MarshalIndent(f, "", "  ")
}

func validServer(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.Contains(s, "__") && !strings.HasSuffix(s, "_")
}
func FormatToolName(server, tool string) string {
	if !validServer(server) || tool == "" {
		return ""
	}
	return "mcp__" + server + "__" + tool
}
func ParseToolName(name string) (server, tool string, ok bool) {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return "", "", false
	}
	server, tool, ok = strings.Cut(rest, "__")
	return server, tool, ok && validServer(server) && tool != ""
}
