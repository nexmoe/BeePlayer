package app

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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
	}
	if path, err := exec.LookPath("beeplayer-cli"); err == nil && filepath.IsAbs(path) {
		return path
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
		return a.agentSvc, nil
	}
	svc, err := agent.NewService(agent.Config{DataDir: a.dataDir, Secrets: agentSecrets{a.Secrets}, CLIBinaryPath: cliBinary(), Locale: i18n.Locale})
	if err != nil {
		return nil, err
	}
	a.agentSvc = svc
	return svc, nil
}
