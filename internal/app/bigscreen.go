package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/tvsound"
)

// Window and input routing belong to the UI thread. Cancel queued input as
// well as the subscription, since the manager can have deliveries in flight.
type bigScreenState struct {
	wasFullscreen bool
	entered       bool
	detectedTV    bool
	stopInput     func()
	stopMobile    func()
	stopGlass     func()
	playback      tvPlayback
	parked        map[*mygo.Window]*PlayerSession
}

func (a *Application) ToggleBigScreenMode() {
	a.SetBigScreenMode(!platform.IsBigScreen())
}

func (a *Application) SetBigScreenMode(on bool) {
	if a.closing.Load() || (on == a.bigScreen.entered && on == platform.IsBigScreen()) {
		return
	}
	w := a.WelcomeWindow
	if on {
		a.bigScreen.wasFullscreen = w != nil && w.IsOpen() && w.Window().IsFullScreen()
	}
	a.bigScreen.entered = on
	platform.SetBigScreenMode(on)
	if on {
		// Mark the player embedded before focusing Welcome. A desktop blur
		// should not trigger "pause when inactive" during the handoff.
		s := a.activeSession()
		if !platform.IsMobile() {
			for _, desktop := range a.Sessions {
				if desktop.Main != nil && !desktop.Main.IsEmbedded() {
					desktop.Main.ExitPIP()
				}
			}
		}
		presented := false
		if w != nil && s != nil && !s.Main.IsEmbedded() && !platform.IsMobile() {
			switch s.Core.Info.State() {
			case model.StateLoading, model.StatePlaying, model.StatePaused:
				a.presentPlayer(s)
				presented = true
			}
		}
		if !presented {
			a.showWelcome()
		}
		if w != nil && !platform.IsMobile() {
			a.parkDesktopPlayers()
		}
		a.enableTVControls()
	} else if !platform.IsTVOrBigScreen() {
		a.disableTVControls()
	}
	// A --tv development preview must stay at the display edge until dragged in.
	if w != nil && w.IsOpen() && !platform.IsMobile() && !w.IsBackgroundPreview() && !platform.BigScreenInPlace {
		full := on || a.bigScreen.wasFullscreen
		if win := w.Window(); win.IsFullScreen() != full {
			win.SetFullScreen(full)
		}
	}
	if !on && !platform.IsSingleWindow() && w != nil {
		w.CloseAuxSheet()
		// Closing a player clears the route immediately, but its core can
		// outlive the animation. Only the mounted player moves to desktop.
		s := a.embeddedSession()
		w.DetachPlayer(nil)
		for win, other := range a.bigScreen.parked {
			if !win.IsDestroyed() && !other.Main.IsEmbedded() && other.Core.Info.State() < model.StateStopping {
				win.Show()
			}
		}
		a.bigScreen.parked = nil
		if s == nil || s.Core.Info.State() >= model.StateStopping {
			return
		}
		s.Main.DetachEmbeddedHost()
		if s.Core.Info.Snapshot().InMiniPlayer {
			s.Core.Info.Update(func(p *player.Snapshot) { p.InMiniPlayer = false })
		}
		a.Players.SetActive(s.Core)
		if a.uiReady && mygo.App.IsReady() {
			a.showDesktopPlayer(s)
		}
	}
}

// Preserve only windows the user could see before entering Big Screen.
func (a *Application) parkDesktopPlayers() {
	a.bigScreen.parked = make(map[*mygo.Window]*PlayerSession)
	park := func(s *PlayerSession, win *mygo.Window) {
		if win != nil && !win.IsDestroyed() && win.IsVisible() {
			a.bigScreen.parked[win] = s
			win.Hide()
		}
	}
	for _, s := range a.Sessions {
		if s.Main == nil || s.Main.IsEmbedded() {
			continue
		}
		park(s, s.Main.Window())
		if s.Mini != nil {
			park(s, s.Mini.Window())
		}
	}
}

func (a *Application) activeSession() *PlayerSession {
	if a.Players != nil {
		if core := a.Players.Active(); core != nil {
			if s := a.Sessions[core.ID]; s != nil && s.Main != nil {
				return s
			}
		}
	}
	return nil
}

func (a *Application) enableTVControls() {
	tvsound.SetConfig(a.Config)
	if w := a.WelcomeWindow; w != nil && a.Config != nil && a.bigScreen.stopGlass == nil {
		w.SetReducedGlass(a.Config.Bool(config.KeyTVLowEndNoGlass))
		a.bigScreen.stopGlass = a.Config.Subscribe(config.KeyTVLowEndNoGlass, func(_ config.Key, value any) {
			if platform.IsTVOrBigScreen() && !a.closing.Load() {
				w.SetReducedGlass(value.(bool))
			}
		})
	}
	a.startGamepad()
	a.watchTVPlayback()
}

func (a *Application) disableTVControls() {
	tvsound.SetConfig(nil)
	if stop := a.bigScreen.stopGlass; stop != nil {
		stop()
		a.bigScreen.stopGlass = nil
		if a.WelcomeWindow != nil && !a.closing.Load() {
			a.WelcomeWindow.SetReducedGlass(false)
		}
	}
	if platform.IsMobile() && !a.closing.Load() {
		// Handsets still need media keys and audio focus after leaving TV mode.
		a.updateTVPlayback()
		return
	}
	if stop := a.bigScreen.stopInput; stop != nil {
		stop()
		a.bigScreen.stopInput = nil
	}
	a.stopTVPlayback()
}

func (a *Application) stopBigScreen() {
	if stop := a.bigScreen.stopMobile; stop != nil {
		stop()
	}
	a.disableTVControls()
	if a.bigScreen.entered {
		platform.SetBigScreenMode(false)
	}
	if a.bigScreen.detectedTV {
		platform.SetTVDeviceDetected(false)
	}
}

func postToUI(fn func()) {
	if mygo.App.IsReady() {
		mygo.App.WhenReady(fn)
	} else {
		fn()
	}
}

func (a *Application) startGamepad() {
	if a.bigScreen.stopInput != nil || a.closing.Load() {
		return
	}
	if a.gamepadManager == nil {
		a.gamepadManager = gamepad.NewManager()
	}
	m := a.gamepadManager
	var stopMapping func()
	if a.Config != nil {
		stopMapping = a.Config.Subscribe(config.KeyTVSwapConfirmBack, func(_ config.Key, value any) { m.SetSwapConfirmBack(value.(bool)) })
		m.SetSwapConfirmBack(a.Config.Bool(config.KeyTVSwapConfirmBack))
	}
	ctx, cancel := context.WithCancel(context.Background())
	off := m.Subscribe(func(ev gamepad.Event) {
		postToUI(func() {
			if ctx.Err() == nil && !a.closing.Load() {
				a.dispatchGamepad(ev)
			}
		})
	})
	a.bigScreen.stopInput = func() {
		cancel()
		if stopMapping != nil {
			stopMapping()
		}
		off()
		m.Stop()
	}
	m.Start(ctx)
}

func (a *Application) inputSession() *PlayerSession {
	// The manager's last focused desktop player can still be playing
	// behind Welcome, even after the visible player was dismissed.
	if platform.IsTVOrBigScreen() {
		return a.embeddedSession()
	}
	return a.activeSession()
}

func (a *Application) dispatchGamepad(ev gamepad.Event) {
	w, s := a.WelcomeWindow, a.inputSession()
	if w != nil && ev.Pressed {
		w.SetInputDevice(ev.Device)
	}
	if s != nil && ev.Pressed {
		s.Main.SetInputDevice(ev.Device)
	}
	// A sheet above the player owns Back, even while playback continues.
	overlay := w != nil && w.HasModalOverlay()
	if s != nil && !overlay && (w != nil && w.IsPlayerFullScreen() || !s.Main.IsEmbedded() && s.Core.Info.State() == model.StatePlaying) {
		s.Main.HandleGamepadAction(ev)
		return
	}
	if w != nil {
		w.HandleGamepadAction(ev)
	}
}

// Android reports uptime, not wall time. Leave Timestamp unset so the
// manager times repeats and long presses on the same clock as native pads.
func androidGamepadEvent(key mobilebridge.KeyEvent) (gamepad.Event, bool) {
	name := strings.TrimPrefix(strings.ToUpper(key.Name), "KEYCODE_")
	if name == "" {
		name = androidKeyNames[key.Code]
	}
	action, ok := androidActions[name]
	if !ok || key.Repeat > 0 && key.Down && action > gamepad.ActionRight {
		return gamepad.Event{}, false
	}
	device := gamepad.ControllerKind(key.VendorID, key.DeviceName)
	// Android reports named buttons, unlike the physical face positions of
	// the desktop drivers. Nintendo's secondary button is Y, not X.
	if device == gamepad.DeviceSwitch {
		switch name {
		case "BUTTON_Y":
			action = gamepad.ActionSubtitle
		case "BUTTON_X":
			action = gamepad.ActionAudio
		}
	}
	if device == gamepad.DeviceGeneric && !strings.HasPrefix(name, "BUTTON_") {
		device = gamepad.DeviceRemote
	}
	return gamepad.Event{
		Action: action, Device: device, Pressed: key.Down, Repeat: key.Down && key.Repeat > 0,
		LongPress: key.LongPress, ControllerName: "android:" + strconv.Itoa(key.DeviceID),
	}, true
}

var androidKeyNames = map[int]string{
	4: "BACK", 19: "DPAD_UP", 20: "DPAD_DOWN", 21: "DPAD_LEFT", 22: "DPAD_RIGHT", 23: "DPAD_CENTER",
	82: "MENU", 85: "MEDIA_PLAY_PAUSE", 87: "MEDIA_NEXT", 88: "MEDIA_PREVIOUS", 89: "MEDIA_REWIND", 90: "MEDIA_FAST_FORWARD",
	96: "BUTTON_A", 97: "BUTTON_B", 99: "BUTTON_X", 100: "BUTTON_Y", 102: "BUTTON_L1", 103: "BUTTON_R1",
	104: "BUTTON_L2", 105: "BUTTON_R2", 108: "BUTTON_START", 165: "INFO", 175: "CAPTIONS",
}

var androidActions = map[string]gamepad.Action{
	"MEDIA_PLAY_PAUSE": gamepad.ActionPlayPause, "MEDIA_FAST_FORWARD": gamepad.ActionSeekForward,
	"MEDIA_REWIND": gamepad.ActionSeekBack, "MEDIA_NEXT": gamepad.ActionNextTab, "MEDIA_PREVIOUS": gamepad.ActionPrevTab,
	"CAPTIONS": gamepad.ActionSubtitle, "MENU": gamepad.ActionMenu, "INFO": gamepad.ActionMenu, "BACK": gamepad.ActionBack,
	"BUTTON_A": gamepad.ActionConfirm, "BUTTON_B": gamepad.ActionBack, "BUTTON_X": gamepad.ActionSubtitle, "BUTTON_Y": gamepad.ActionAudio,
	"BUTTON_L1": gamepad.ActionPrevTab, "BUTTON_R1": gamepad.ActionNextTab, "BUTTON_L2": gamepad.ActionSeekBack,
	"BUTTON_R2": gamepad.ActionSeekForward, "BUTTON_START": gamepad.ActionMenu,
	"DPAD_UP": gamepad.ActionUp, "DPAD_DOWN": gamepad.ActionDown, "DPAD_LEFT": gamepad.ActionLeft,
	"DPAD_RIGHT": gamepad.ActionRight, "DPAD_CENTER": gamepad.ActionConfirm,
}

func (a *Application) handleMobileKey(key mobilebridge.KeyEvent) {
	if ev, ok := androidGamepadEvent(key); ok && a.gamepadManager != nil && !a.closing.Load() {
		// A native D-pad key already drives MyGo, including its text fields.
		// Only update the device hints here, never dispatch the action twice.
		if key.Native {
			if ev.Pressed && !ev.Repeat {
				postToUI(func() {
					if a.closing.Load() {
						return
					}
					if w := a.WelcomeWindow; w != nil {
						w.SetInputDevice(ev.Device)
					}
					if s := a.inputSession(); s != nil {
						s.Main.SetInputDevice(ev.Device)
					}
				})
			}
			return
		}
		a.gamepadManager.InjectEvent(ev)
	}
}
