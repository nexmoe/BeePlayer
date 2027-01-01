package app

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

// No extension manager is created on a clean profile. Software that has
// migrated to plugins is included by Manager.HostProfile, never by scanning
// a leftover binary directory.
func (a *Application) extensionInventory() func() map[string]string {
	var mu sync.Mutex
	var versions map[string]string
	var expires time.Time
	return func() map[string]string {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(expires) {
			return versions
		}
		expires = time.Now().Add(2 * time.Second)
		versions = map[string]string{}
		entries, err := os.ReadDir(filepath.Join(a.dataDir, "extensions"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			versions = nil
			return nil
		}
		if len(entries) == 0 {
			return versions
		}
		m, err := a.extensionManager()
		if err != nil {
			versions = nil
			return nil
		}
		for _, e := range entries {
			id := e.Name()
			if !e.IsDir() || id == extman.HDRScopes || id == extman.YTDLP {
				continue
			}
			if installed, err := m.Installed(id); err == nil {
				versions[id] = installed.Descriptor.Version
			} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrInvalid) {
				// A failed probe cannot prove absence. The manager will still add
				// known plugin-backed extensions to an incomplete inventory.
				versions = nil
				return nil
			}
		}
		return versions
	}
}

func (h *pluginHostsV2) requestCapability(id, permission string) bool {
	if !h.nativeReady.Load() || h.ctx.Err() != nil {
		return false
	}
	answer := make(chan bool, 1)
	h.onUI(func() {
		p := h.a.Plugins.Plugin(id)
		if p == nil || !p.Available() || h.ctx.Err() != nil {
			answer <- false
			return
		}
		name := p.Text(i18n.Locale(), p.Manifest.Name)
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Title:         i18n.Tf("settings.plugin.askAccess", map[string]any{"name": name}),
			Message:       i18n.T("settings.plugin.permission."+permission) + "\n" + id,
			Buttons:       []string{i18n.T("settings.plugin.allow"), i18n.T("settings.plugin.deny")},
			DefaultButton: 1, CancelButton: 1,
		})
		answer <- err == nil && res.Button == 0
	})
	select {
	case allowed := <-answer:
		return allowed
	case <-h.ctx.Done():
		return false
	}
}

func (h *pluginHostsV2) reviewPermissions(id string, diff plugin.PermissionDiff) bool {
	if !h.nativeReady.Load() || h.ctx.Err() != nil || h.a.pluginUpdateBusy() {
		return false
	}
	ready := make(chan *settings.PluginPageState, 1)
	h.onUI(func() {
		if h.ctx.Err() != nil {
			return
		}
		h.a.showSettings(settings.PagePlugin)
		ready <- h.a.SettingsWindow.Plugins()
	})
	select {
	case page := <-ready:
		return page.ConfirmPermissionChange(id, diff)
	case <-h.ctx.Done():
		return false
	}
}

func (a *Application) pluginUpdateBusy() bool {
	if a.closing.Load() {
		return true
	}
	if a.Players != nil {
		for _, c := range a.Players.All() {
			switch c.Info.State() {
			case model.StateLoading, model.StatePlaying, model.StatePaused:
				return true
			}
		}
	}
	a.media.mu.Lock()
	d := a.Downloads
	a.media.mu.Unlock()
	return d != nil && d.HasActive()
}

func (h *pluginHostsV2) startUpdates() {
	m := h.a.Plugins
	if m == nil || m.SafeMode {
		return
	}
	h.updates.Go(func() {
		idle := time.NewTicker(2 * time.Second)
		defer idle.Stop()
		var nextCheck time.Time
		for h.ctx.Err() == nil {
			changed := m.ApplyPending(h.ctx)
			if time.Now().After(nextCheck) {
				if m.HasAutomaticUpdates() {
					updated, err := h.a.pluginStore().CheckUpdates(h.ctx, m)
					if h.ctx.Err() != nil {
						return
					}
					mediaWarning("check plugin updates", err)
					changed = changed || updated
					nextCheck = time.Now().Add(6 * time.Hour)
				} else {
					nextCheck = time.Now().Add(time.Minute)
				}
			}
			if changed && h.ctx.Err() == nil {
				h.onUI(func() {
					if h.ctx.Err() == nil {
						h.a.pluginsChanged()
					}
				})
			}
			select {
			case <-idle.C:
			case <-h.ctx.Done():
				return
			}
		}
	})
}
