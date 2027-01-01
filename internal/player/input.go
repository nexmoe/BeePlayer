package player

import (
	"math"
	"runtime"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
)

// InputHandlers lets the UI supply actions that require a window.
type InputHandlers struct {
	Fullscreen  func()
	PIP         func()
	HideOSC     func()
	WindowScale func(float64)
	AppCommand  func(string) bool
	PluginKey   func(string) bool
}

func (c *Core) HandleKeyEvent(key string) bool {
	return c.HandleKeyEventWithDefault(key, nil)
}

// HandleKeyEventWithDefault gives plugins first access to dedicated player shortcuts.
func (c *Core) HandleKeyEventWithDefault(key string, action func()) bool {
	if c.Input.PluginKey != nil && c.Input.PluginKey(key) {
		return true
	}
	if c.manager != nil && c.manager.Deps.Plugins != nil {
		if c.manager.Deps.Plugins.DispatchInput(c.Label(), "keyDown", key) {
			return true
		}
	}
	if action != nil {
		action()
		return true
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
		if !b.IsAppCommand {
			if c.remotePlayback() != nil {
				if handled := c.handleRemoteBinding(b.Action); handled {
					return true
				}
			}
			// Built-in speed steppers follow the playback preference.
			if key == "[" || key == "]" {
				if len(b.Action) == 3 && b.Action[0] == "add" && b.Action[1] == "speed" {
					if step, err := strconv.ParseFloat(b.Action[2], 64); err == nil && math.Abs(step) == 0.1 {
						return c.adjustSpeed(math.Copysign(1, step), false) == nil
					}
				}
			}
			return c.MPV != nil && c.MPV.CommandString(b.RawAction) == nil
		}
		if len(b.Action) == 0 {
			return false
		}
		return c.HandleBindingCommand(b.Action[0])
	}
	return false
}

func (c *Core) handleRemoteBinding(action []string) bool {
	if len(action) == 2 && action[0] == "cycle" && action[1] == "pause" {
		_ = c.TogglePause()
		return true
	}
	if len(action) == 3 && action[0] == "set" && action[1] == "pause" {
		switch action[2] {
		case "yes":
			_ = c.Pause()
		case "no":
			_ = c.Resume()
		default:
			return false
		}
		return true
	}
	if len(action) < 2 || action[0] != "seek" {
		return false
	}
	seconds, err := strconv.ParseFloat(action[1], 64)
	if err != nil {
		return false
	}
	var mode string
	if len(action) > 2 {
		mode = strings.SplitN(action[2], "+", 2)[0]
	}
	switch mode {
	case "", "relative", "exact", "keyframes":
		_ = c.SeekBy(seconds)
	case "absolute":
		_ = c.SeekTo(seconds)
	case "absolute-percent":
		_ = c.SeekTo(c.PlaybackSnapshot().Duration * seconds / 100)
	default:
		return false
	}
	return true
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
		_ = c.SeekBy(delta)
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
