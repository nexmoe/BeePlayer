package player

import (
	"math"
	"runtime"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
)

// InputHandlers lets the UI supply actions that require a window.
type InputHandlers struct {
	Fullscreen  func()
	PIP         func()
	HideOSC     func()
	WindowScale func(float64)
	IINACommand func(string) bool
	PluginKey   func(string) bool
}

func (c *Core) HandleKeyEvent(key string) bool {
	if c.Input.PluginKey != nil && c.Input.PluginKey(key) {
		return true
	}
	if c.manager != nil && c.manager.Deps.Plugins != nil {
		if c.manager.Deps.Plugins.DispatchInput(c.Label(), "keyDown", key) {
			return true
		}
	}
	if c.manager == nil || c.manager.Deps.Keybinds == nil {
		return false
	}
	profile := c.manager.Deps.Config.String(config.KeyCurrentInputConfigName)
	bindings, err := c.manager.Deps.Keybinds.LoadForPlatform(profile, runtime.GOOS)
	if err != nil {
		return false
	}
	key = keybind.NormalizeKey(key)
	for i := len(bindings) - 1; i >= 0; i-- {
		b := bindings[i]
		if b.NormalizedKey != key {
			continue
		}
		if !b.IsIINACommand {
			return c.MPV != nil && c.MPV.CommandString(b.RawAction) == nil
		}
		if len(b.Action) == 0 {
			return false
		}
		switch b.Action[0] {
		case "toggle-pip":
			if c.Input.PIP != nil {
				c.Input.PIP()
				return true
			}
		case "reset-speed":
			return c.ResetSpeed() == nil
		case "ab-loop":
			return c.ABLoop() == nil
		case "toggle-pause":
			return c.TogglePause() == nil
		}
		if c.Input.IINACommand != nil {
			return c.Input.IINACommand(b.Action[0])
		}
		return false
	}
	return false
}
func (c *Core) HandleMouseAction(action config.MouseClickAction) {
	switch action {
	case config.MouseClickActionFullscreen:
		if c.Input.Fullscreen != nil {
			c.Input.Fullscreen()
		}
	case config.MouseClickActionPause:
		_ = c.TogglePause()
	case config.MouseClickActionHideOSC:
		if c.Input.HideOSC != nil {
			c.Input.HideOSC()
		}
	case config.MouseClickActionTogglePIP:
		if c.Input.PIP != nil {
			c.Input.PIP()
		}
	case config.MouseClickActionAbLoop:
		_ = c.ABLoop()
	case config.MouseClickActionResetSpeed:
		_ = c.ResetSpeed()
	}
}
func (c *Core) HandleScrollAction(action config.ScrollAction, delta float64) {
	if math.IsNaN(delta) || math.IsInf(delta, 0) {
		return
	}
	switch action {
	case config.ScrollActionVolume:
		_ = c.ChangeVolume(delta)
	case config.ScrollActionSeek:
		_ = c.Seek(delta, false)
	case config.ScrollActionPlaybackSpeed:
		_ = c.SetSpeed(c.Info.Snapshot().Speed + delta)
	}
}
func (c *Core) HandlePinchAction(action config.PinchAction, scale float64) {
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return
	}
	switch action {
	case config.PinchActionFullscreen:
		if c.Input.Fullscreen != nil {
			c.Input.Fullscreen()
		}
	case config.PinchActionWindowSize:
		if c.Input.WindowScale != nil {
			c.Input.WindowScale(scale)
		}
	}
}
