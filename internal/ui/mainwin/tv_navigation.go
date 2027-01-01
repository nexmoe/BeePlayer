package mainwin

import (
	"runtime"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/tvsound"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

// Controller input has no native key on desktop. Reuse the real buttons and
// their actions, ordered by their live positions (including plugin buttons).
type tvPlayerButton struct {
	ui.Element
	action   func()
	disabled func() bool
	play     bool
	label    string
}

type tvButtonGroup map[ui.Element]tvPlayerButton

func (g *tvButtonGroup) add(b tvPlayerButton) {
	if *g == nil {
		*g = make(tvButtonGroup)
	}
	(*g)[b.Element] = b
	ui.OnCleanup(func() { delete(*g, b.Element) })
}

func (g tvButtonGroup) focused() tvPlayerButton {
	for _, b := range g {
		if b.Valid() && b.Focused() {
			return b
		}
	}
	return tvPlayerButton{}
}

func (g tvButtonGroup) move(horizontal bool, step int) {
	cur := g.focused()
	var best tvPlayerButton
	var distance float32
	axis := func(b tvPlayerButton) float32 {
		r := b.Bounds()
		if horizontal {
			return r.X + r.W/2
		}
		return r.Y + r.H/2
	}
	for _, b := range g {
		// Scrollable menu items can be revealed by Focus. The transport is
		// clipped, so buttons outside it must never claim a directional step.
		if !b.Valid() || b.LayoutBounds().Empty() || (horizontal && b.Shown().Empty()) || (b.disabled != nil && ui.Untrack(b.disabled)) {
			continue
		}
		d := axis(b)
		if cur.Valid() && step != 0 {
			d = (d - axis(cur)) * float32(step)
			if d <= 0 {
				continue
			}
		} else if b.play {
			best = b
			break
		}
		if !best.Valid() || d < distance {
			best, distance = b, d
		}
	}
	if best.Valid() {
		opts := ui.FocusOptions{FocusVisible: true}
		best.Focus(opts)
		if !best.Focused() && horizontal && step == 0 {
			// A hidden transport ignores input until its visibility binding runs.
			best.AutoFocus(opts)
		}
	}
}

func (g tvButtonGroup) activate() {
	b := g.focused()
	if b.Valid() && b.action != nil && (b.disabled == nil || !ui.Untrack(b.disabled)) {
		b.action()
	}
}

func (w *MainWindow) tvMenuButton(btn ui.Element, action func(), selected bool) {
	if w.settingsPopoverOpen.Peek() && w.settingsPopoverPage.Peek() == components.QuickSettingsPageRoot {
		w.bigScreen.settingsFromRoot = true
	}
	g := &w.bigScreen.menu
	if len(*g) == 0 || selected {
		btn.AutoFocus(ui.FocusOptions{FocusVisible: true})
	}
	g.add(tvPlayerButton{Element: btn, action: action})
	btn.OnKey(w.tvKey).OnKeyUp(w.tvKeyUp)
}

var tvActions = map[ui.Key]gamepad.Action{
	ui.KeyUp: gamepad.ActionUp, ui.KeyDown: gamepad.ActionDown,
	ui.KeyLeft: gamepad.ActionLeft, ui.KeyRight: gamepad.ActionRight,
	ui.KeyEscape: gamepad.ActionBack, ui.KeyEnter: gamepad.ActionConfirm,
	ui.KeySpace: gamepad.ActionPlayPause, ui.KeyS: gamepad.ActionSubtitle,
	ui.KeyA: gamepad.ActionAudio, ui.KeyContextMenu: gamepad.ActionMenu,
}

func (w *MainWindow) tvKeyUp(ev ui.KeyEvent) bool {
	if !w.isBigScreenPeek() || ev.Mods != 0 {
		return false
	}
	action, ok := tvActions[ev.Key]
	// A short tap produces its first preview on release, even while the
	// transport is visible but has no focus. Unmatched releases are ignored.
	if (action == gamepad.ActionLeft || action == gamepad.ActionRight) && !w.onlineSubtitlePageShowing() {
		w.HandleGamepadAction(gamepad.Event{Action: action, Device: w.InputDevice()})
	}
	return ok
}

func tvPlayerKeyActionForOS(goos string, ev ui.KeyEvent) (gamepad.Action, bool) {
	if ev.Mods != 0 {
		if goos == "darwin" {
			switch {
			case ev.Mods == ui.Ctrl && ev.Key == ui.KeyEnter:
				return gamepad.ActionMenu, true
			case ev.Mods == ui.Cmd|ui.Shift && ev.Key == ui.KeyBracketLeft:
				return gamepad.ActionPrevTab, true
			case ev.Mods == ui.Cmd|ui.Shift && ev.Key == ui.KeyBracketRight:
				return gamepad.ActionNextTab, true
			}
			return 0, false
		}
		switch {
		case ev.Mods == ui.Shift && ev.Key == ui.KeyF10:
			return gamepad.ActionMenu, true
		case ev.Mods == ui.Alt && ev.Key == ui.KeyLeft:
			return gamepad.ActionBack, true
		case ev.Mods == ui.Ctrl && ev.Key == ui.KeyPageUp:
			return gamepad.ActionPrevTab, true
		case ev.Mods == ui.Ctrl && ev.Key == ui.KeyPageDown:
			return gamepad.ActionNextTab, true
		}
		return 0, false
	}
	a, ok := tvActions[ev.Key]
	return a, ok
}

func (w *MainWindow) tvKey(ev ui.KeyEvent) bool {
	if !w.isBigScreenPeek() {
		return false
	}
	dev := gamepad.DeviceKeyboard
	if platform.IsMobile() {
		dev = w.InputDevice()
	}
	a, ok := tvPlayerKeyActionForOS(runtime.GOOS, ev)
	if !ok {
		return false
	}
	return w.HandleGamepadAction(gamepad.Event{Device: dev, Action: a, Pressed: true, Repeat: ev.Repeat})
}

// HandleGamepadAction handles keyboard, controller and remote input through
// one feedback path. Consuming an event does not itself warrant a sound.
func (w *MainWindow) HandleGamepadAction(ev gamepad.Event) bool {
	handled, sound := w.routeTVInput(ev)
	if sound != 0 {
		ev.Action = sound
		tvsound.Play(ev)
	}
	return handled
}

// Only include UI changes. Playback, volume, speed, seek previews and
// incidental OSD messages must never trigger an additional sound.
type tvFeedbackState struct {
	networkSection                      int
	focus                               ui.Element
	page                                components.QuickSettingsPage
	adjustment                          TVAdjustmentKind
	controls, popup, sidebar, remaining bool
}

func (w *MainWindow) tvFeedback() tvFeedbackState {
	adjustment, _ := w.ActiveMinimalAdjustment()
	state := tvFeedbackState{
		page: w.settingsPopoverPage.Peek(), adjustment: adjustment,
		controls: w.controlsVisible.Peek(), popup: w.anyOSCPopoverOpenPeek(),
		sidebar: w.isAnySidebarOpenPeek(), remaining: w.showRemainingSig.Peek(),
	}
	if section := w.bigScreen.networkSection; section != nil {
		state.networkSection = section.Peek()
	}
	for _, group := range []tvButtonGroup{w.bigScreen.menu, w.bigScreen.onlineSubtitles, w.bigScreen.playlist, w.bigScreen.retry, w.bigScreen.transport, w.bigScreen.header} {
		if btn := group.focused(); btn.Valid() {
			state.focus = btn.Element
			break
		}
	}
	return state
}

func (w *MainWindow) routeTVInput(ev gamepad.Event) (bool, gamepad.Action) {
	if !ev.Pressed || ev.Repeat || ev.LongPress || !w.isBigScreenPeek() {
		return w.dispatchTVAction(ev), 0
	}
	switch ev.Action {
	case gamepad.ActionSeekBack, gamepad.ActionSeekForward, gamepad.ActionPlayPause, gamepad.ActionNextTab, gamepad.ActionPrevTab, gamepad.ActionScroll:
		return w.dispatchTVAction(ev), 0
	}
	before := w.tvFeedback()
	if !w.dispatchTVAction(ev) {
		return false, 0
	}
	after := w.tvFeedback()
	if before == after {
		return true, 0
	}
	switch ev.Action {
	case gamepad.ActionUp, gamepad.ActionDown, gamepad.ActionLeft, gamepad.ActionRight:
		if before.page != after.page {
			return true, gamepad.ActionBack
		}
		if before.focus != after.focus || !before.controls && after.controls {
			return true, ev.Action
		}
	case gamepad.ActionConfirm:
		if before.popup != after.popup || before.page != after.page || before.sidebar != after.sidebar ||
			before.adjustment != after.adjustment || before.remaining != after.remaining || before.networkSection != after.networkSection {
			return true, gamepad.ActionConfirm
		}
	case gamepad.ActionBack:
		return true, gamepad.ActionBack
	case gamepad.ActionMenu, gamepad.ActionAudio, gamepad.ActionSubtitle:
		if before.popup && !after.popup || before.controls && !after.controls {
			return true, gamepad.ActionBack
		}
		return true, gamepad.ActionConfirm
	}
	return true, 0
}

func (w *MainWindow) focusTVControls() {
	w.FadeInControls()
	w.bigScreen.transport.move(true, 0)
}

func (w *MainWindow) onlineSubtitlePageShowing() bool {
	host, ok := w.sidebars.(interface{ OnlineSubtitlesShowing() bool })
	return ok && host.OnlineSubtitlesShowing()
}

func (w *MainWindow) bindTVOnlineSubtitleControl(btn ui.Element, action func(), initial bool) {
	if !w.isBigScreenPeek() {
		return
	}
	g := &w.bigScreen.onlineSubtitles
	btn.Style(tvMenuFocusRingStyle()).OnKey(w.tvKey).OnKeyUp(w.tvKeyUp)
	if initial && !g.focused().Valid() {
		btn.AutoFocus(ui.FocusOptions{FocusVisible: true})
	}
	g.add(tvPlayerButton{Element: btn, action: func() {
		action()
		if !w.onlineSubtitlePageShowing() {
			w.restoreTVAfterOnlineSubtitles()
		}
	}})
}

func (w *MainWindow) restoreTVAfterOnlineSubtitles() {
	if w.tvPlaylistShowing() {
		w.bigScreen.playlist.move(false, 0)
		if w.bigScreen.playlist.focused().Valid() {
			return
		}
	}
	w.focusTVControls()
}

func (g tvButtonGroup) focusedRow() tvButtonGroup {
	focused := g.focused()
	if !focused.Valid() {
		return g
	}
	row := make(tvButtonGroup)
	bounds := focused.Bounds()
	for item, b := range g {
		other := b.Bounds()
		if b.Valid() && other.Y < bounds.Y+bounds.H && bounds.Y < other.Y+other.H {
			row[item] = b
		}
	}
	return row
}

func (w *MainWindow) handleTVNavigation(ev gamepad.Event) bool {
	if ev.Action > gamepad.ActionConfirm {
		return false
	}
	if _, active := w.ActiveMinimalAdjustment(); active {
		if ev.Action == gamepad.ActionConfirm {
			w.CloseMinimalAdjustmentBar(true)
			return true
		}
		return false
	}
	if w.anyOSCPopoverOpenPeek() {
		if w.networkPopoverOpen.Peek() {
			switch ev.Action {
			case gamepad.ActionLeft:
				w.bigScreen.menu.move(true, -1)
			case gamepad.ActionRight:
				w.bigScreen.menu.move(true, 1)
			case gamepad.ActionConfirm:
				if !ev.LongPress {
					w.bigScreen.menu.activate()
				}
			}
		} else if w.settingsPopoverOpen.Peek() || w.chaptersPopoverOpen.Peek() || w.sourcePopoverOpen.Peek() || w.pluginOverflowOpen.Peek() {
			switch ev.Action {
			case gamepad.ActionUp:
				w.bigScreen.menu.move(false, -1)
			case gamepad.ActionDown:
				w.bigScreen.menu.move(false, 1)
			case gamepad.ActionConfirm:
				if !ev.LongPress {
					w.bigScreen.menu.activate()
				}
			case gamepad.ActionLeft:
				if w.settingsPopoverOpen.Peek() && w.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
					w.settingsPopoverPage.Set(components.QuickSettingsPageRoot)
				}
			}
		} else if w.speedPopoverOpen.Peek() && w.core != nil {
			switch ev.Action {
			case gamepad.ActionLeft, gamepad.ActionDown:
				_ = w.core.SetSpeed(components.ClampSpeed(w.CurrentSnapshot().Speed - .25))
			case gamepad.ActionRight, gamepad.ActionUp:
				_ = w.core.SetSpeed(components.ClampSpeed(w.CurrentSnapshot().Speed + .25))
			case gamepad.ActionConfirm:
				w.closeOSCPopovers()
			}
		}
		return true
	}
	if w.onlineSubtitlePageShowing() {
		buttons := w.bigScreen.onlineSubtitles
		switch ev.Action {
		case gamepad.ActionUp:
			buttons.move(false, -1)
		case gamepad.ActionDown:
			buttons.move(false, 1)
		case gamepad.ActionLeft:
			buttons.focusedRow().move(true, -1)
		case gamepad.ActionRight:
			buttons.focusedRow().move(true, 1)
		case gamepad.ActionConfirm:
			if !ev.LongPress {
				buttons.activate()
			}
		}
		return true
	}
	if w.tvPlaylistShowing() {
		switch ev.Action {
		case gamepad.ActionUp:
			w.bigScreen.playlist.move(false, -1)
		case gamepad.ActionDown:
			w.bigScreen.playlist.move(false, 1)
		case gamepad.ActionConfirm:
			if !ev.LongPress {
				w.bigScreen.playlist.activate()
			}
		}
		return true
	}
	row := w.bigScreen.transport
	inHeader := w.bigScreen.header.focused().Valid()
	// The retry action is between the header and the playback controls.
	if retry := w.bigScreen.retry; len(retry) > 0 {
		if retry.focused().Valid() {
			switch ev.Action {
			case gamepad.ActionConfirm:
				if !ev.LongPress {
					retry.activate()
				}
			case gamepad.ActionUp:
				w.FadeInControls()
				w.bigScreen.header.move(true, 0)
			case gamepad.ActionDown:
				w.focusTVControls()
			}
			return true
		}
		if (ev.Action == gamepad.ActionUp && !inHeader) || (ev.Action == gamepad.ActionDown && inHeader) {
			retry.move(false, 0)
			if retry.focused().Valid() {
				return true
			}
		}
	}
	if ev.Action == gamepad.ActionUp && w.controlsVisible.Peek() && (row.focused().Valid() || inHeader) {
		w.FadeInControls()
		if !inHeader {
			w.bigScreen.header.move(true, 0)
		}
		return true
	}
	if ev.Action == gamepad.ActionUp || ev.Action == gamepad.ActionDown {
		w.focusTVControls()
		return true
	}
	if inHeader {
		row = w.bigScreen.header
	}
	if w.controlsVisible.Peek() && row.focused().Valid() {
		w.FadeInControls()
		switch ev.Action {
		case gamepad.ActionLeft:
			row.move(true, -1)
		case gamepad.ActionRight:
			row.move(true, 1)
		case gamepad.ActionConfirm:
			if !ev.LongPress {
				row.activate()
			}
		}
		return true
	}
	return false
}

func (w *MainWindow) registerTVControl(btn ui.Element, opts cinemaIconButtonOpts) {
	if opts.DisabledFunc != nil {
		ui.Watch(func() bool { return w.isBigScreen() && opts.DisabledFunc() }, func(disabled, _ bool) {
			if disabled && btn.Focused() && w.controlsVisible.Peek() {
				w.bigScreen.transport.move(true, 0)
			}
		})
	}
	w.bigScreen.transport.add(tvPlayerButton{Element: btn, action: opts.OnClick, disabled: opts.DisabledFunc, play: opts.Primary, label: opts.Label})
}
