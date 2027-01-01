package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

type agentSecrets struct{ store *config.SecretsStore }

func (s agentSecrets) Set(ref string, b []byte) error { return s.store.Set("agent."+ref, b) }
func (s agentSecrets) Get(ref string) ([]byte, error) {
	b, err := s.store.Get("agent." + ref)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, fs.ErrNotExist
	}
	return b, err
}
func (s agentSecrets) Delete(ref string) error {
	err := s.store.Delete("agent." + ref)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return err
}
func cliBinary() string {
	if exe, err := os.Executable(); err == nil {
		if path, err := exec.LookPath(filepath.Join(filepath.Dir(exe), "beeplayer-cli")); err == nil {
			return path
		}
		// The desktop entry point also handles --mcp-proxy. Prefer this
		// build over an unrelated CLI on the user's PATH.
		return exe
	}
	return ""
}

// Agent never initializes storage or starts a process.
func (a *Application) Agent() *agent.Service {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	return a.agentSvc
}
func (a *Application) EnsureAgent() (*agent.Service, error) {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	if a.closing.Load() {
		return nil, harness.ErrClosed
	}
	if a.agentSvc != nil {
		a.syncAgentMCP()
		return a.agentSvc, nil
	}
	svc, err := agent.NewService(agent.Config{DataDir: a.dataDir, Secrets: agentSecrets{a.Secrets}, CLIBinaryPath: cliBinary(), Locale: i18n.Locale,
		CallPlaybackMCP: plugincmd.CallScopedPlaybackMCP})
	if err != nil {
		return nil, err
	}
	svc.Approvals.OnWaiting = a.agentApprovalWaiting
	svc.Subscribe(func(ev harness.Event) {
		if ev.Data == "sync" {
			return
		}
		switch ev.Type {
		case "memories.updated", "skills.updated", "agent.settings.updated", "thread.permission":
			a.syncChanged(syncv2.DomainSettings)
		case "providers.updated", "mcp.updated":
			a.syncChanged(syncv2.DomainSettings)
			a.syncChanged(syncv2.DomainSecrets)
		}
	})
	a.agentSvc = svc
	a.syncAgentMCP()
	return svc, nil
}

// syncAgentMCP requires agentMu so lazy creation and server changes cannot
// race to replace the connection.
func (a *Application) syncAgentMCP() {
	if a.agentSvc == nil || a.closing.Load() {
		return
	}
	url, authorization := a.mcpHTTPConnection()
	if url == a.agentMCPURL {
		return
	}
	if url == "" {
		_ = a.agentSvc.MCP.Disconnect(harness.BeePlayerMCPServerID)
		a.agentMCPURL = ""
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.agentSvc.MCP.ConnectLoopback(ctx, harness.BeePlayerMCPServerID, url, authorization); err != nil {
		a.agentMCPURL = ""
		logger.Default().Logf(logger.General, logger.LevelWarning, "Built-in agent MCP: %v", err)
		return
	}
	a.agentMCPURL = url
}
