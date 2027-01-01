package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
)

type desktopMCP struct {
	mu     sync.Mutex
	server *plugincmd.MCPHTTPServer
	token  string
	off    func()
}

func (a *Application) registerMCPHTTP(client ipc.Client) {
	refresh := func() {
		if err := a.refreshMCPHTTP(client); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "BeePlayer MCP: %v", err)
		}
		a.agentMu.Lock()
		defer a.agentMu.Unlock()
		a.syncAgentMCP()
	}
	a.mcpHTTP.off = a.Config.Subscribe(config.KeyMCPServerEnabled, func(config.Key, any) { refresh() })
	refresh()
}

func (a *Application) refreshMCPHTTP(client ipc.Client) error {
	a.mcpHTTP.mu.Lock()
	defer a.mcpHTTP.mu.Unlock()
	if a.closing.Load() || !a.Config.Bool(config.KeyMCPServerEnabled) {
		return a.mcpHTTP.closeServer()
	}
	if a.mcpHTTP.server != nil {
		return nil
	}
	token, err := loadMCPHTTPToken(a.dataDir)
	if err != nil {
		return err
	}
	port := a.Config.Int(config.KeyMCPServerPort)
	server, err := plugincmd.ListenMCPHTTP(port, token, a.dataDir, buildVersion(), client)
	if err != nil && port != 0 {
		server, err = plugincmd.ListenMCPHTTP(0, token, a.dataDir, buildVersion(), client)
	}
	if err != nil {
		return err
	}
	a.mcpHTTP.server = server
	a.mcpHTTP.token = token
	if port != server.Port {
		return a.Config.Set(config.KeyMCPServerPort, server.Port)
	}
	return nil
}

func loadMCPHTTPToken(dir string) (string, error) {
	path := filepath.Join(dir, ".mcp-token")
	token, err := os.ReadFile(path)
	if err == nil {
		if decoded, err := hex.DecodeString(string(token)); err != nil || len(decoded) != 32 {
			return "", errors.New("invalid BeePlayer MCP token file")
		}
		return string(token), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var secret [32]byte
	rand.Read(secret[:])
	value := hex.EncodeToString(secret[:])
	file, err := os.CreateTemp(dir, ".mcp-token-*") // Mode 0600 in the per-user application directory.
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(value)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", fmt.Errorf("save BeePlayer MCP token: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return "", fmt.Errorf("publish BeePlayer MCP token: %w", err)
	}
	return value, nil
}

func (a *Application) mcpHTTPConnection() (url, authorization string) {
	a.mcpHTTP.mu.Lock()
	defer a.mcpHTTP.mu.Unlock()
	if a.mcpHTTP.server == nil {
		return "", ""
	}
	return a.mcpHTTP.server.URL(), "Bearer " + a.mcpHTTP.token
}

func (a *Application) closeMCPHTTP() {
	if a.mcpHTTP.off != nil {
		a.mcpHTTP.off()
	}
	a.mcpHTTP.mu.Lock()
	defer a.mcpHTTP.mu.Unlock()
	a.shutdownErr = errors.Join(a.shutdownErr, a.mcpHTTP.closeServer())
}

func (m *desktopMCP) closeServer() error {
	if m.server == nil {
		return nil
	}
	err := m.server.Close()
	m.server, m.token = nil, ""
	return err
}
