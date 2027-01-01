package mainwin

import (
	"context"
	"errors"
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

func (w *MainWindow) bindAgentWindowControl() {
	if host, ok := w.sidebars.(interface{ SetAgentWindowControl(agent.WindowControl) }); ok {
		host.SetAgentWindowControl(w.ControlAgentWindow)
	}
}

func (w *MainWindow) ControlAgentWindow(ctx context.Context, command agent.WindowCommand) (map[string]any, error) {
	type outcome struct {
		value map[string]any
		err   error
	}
	result := make(chan outcome, 1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !w.PostToView(func() {
		if err := ctx.Err(); err != nil {
			result <- outcome{err: err}
			return
		}
		if w.closed.Load() || w.core == nil {
			result <- outcome{err: errors.New("this playback window is closed")}
			return
		}
		snapshot := w.core.Info.Snapshot()
		if snapshot.State >= model.StateShuttingDown || snapshot.PlaybackGeneration != command.PlaybackGeneration ||
			agent.MediaKeyForSnapshot(snapshot) != command.MediaKey {
			result <- outcome{err: errors.New("the playback item changed before the window command ran")}
			return
		}
		value, err := w.applyAgentWindowCommand(command)
		result <- outcome{value, err}
	}) {
		return nil, errors.New("this playback window is not mounted")
	}
	select {
	case reply := <-result:
		return reply.value, reply.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *MainWindow) applyAgentWindowCommand(command agent.WindowCommand) (map[string]any, error) {
	win := w.Window()
	desktop := !w.IsEmbedded() && win != nil && !win.IsDestroyed()
	switch command.Action {
	case "state":
		fullscreen := w.isFullScreenSig.Peek()
		if w.isMobileChromePeek() {
			fullscreen = ui.Untrack(w.isMobileFullscreenActive)
		}
		state := map[string]any{
			"fullscreen": fullscreen, "onTop": w.isOnTopSig.Peek(), "videoFill": w.IsVideoFillEnabled(),
			"pictureInPicture": w.pipStatusSig.Peek() != platform.PIPNotInPIP, "controlsVisible": w.controlsVisible.Peek(),
			"sidebarOpen": w.isAnySidebarOpenPeek(), "embedded": w.IsEmbedded(),
		}
		if desktop {
			bounds := win.Bounds()
			state["bounds"] = map[string]int{"x": bounds.X, "y": bounds.Y, "width": bounds.Width, "height": bounds.Height}
			state["minimized"], state["maximized"] = win.IsMinimized(), win.IsMaximized()
		}
		return state, nil
	case "fullscreen", "on_top", "pip", "video_fill", "controls":
		if command.Enabled == nil {
			return nil, errors.New("enabled is required")
		}
		if err := w.setAgentWindowOption(command.Action, *command.Enabled, desktop); err != nil {
			return nil, err
		}
	case "minimize":
		if w.IsEmbedded() {
			w.requestEmbeddedMinimize()
		} else if desktop {
			win.Minimize()
		} else {
			return nil, errors.New("there is no native window to minimize")
		}
	case "maximize", "restore", "focus", "scale", "actual_size", "set_bounds":
		if !desktop {
			return nil, errors.New("this action requires a separate desktop playback window")
		}
		if err := w.adjustAgentDesktopWindow(win, command); err != nil {
			return nil, err
		}
	case "close":
		w.Close()
	case "panel":
		if err := w.openAgentPlayerPanel(command.Panel); err != nil {
			return nil, err
		}
	case "music_mode":
		if w.actions.ToggleMusicMode == nil {
			return nil, errors.New("music mode is unavailable")
		}
		w.actions.ToggleMusicMode(w.core)
	default:
		return nil, errors.New("unknown window action")
	}
	return map[string]any{"ok": true, "action": command.Action}, nil
}

func (w *MainWindow) setAgentWindowOption(action string, enabled, desktop bool) error {
	switch action {
	case "fullscreen":
		if w.isMobileChromePeek() {
			if ui.Untrack(w.isMobileFullscreenActive) != enabled {
				w.toggleMobileSmartFullscreen()
			}
		} else if desktop {
			if w.isFullScreenSig.Peek() != enabled {
				w.SetFullScreen(enabled)
			}
		} else {
			return errors.New("fullscreen is unavailable on this playback surface")
		}
	case "on_top":
		if !desktop {
			return errors.New("always-on-top requires a separate desktop playback window")
		}
		w.SetOnTop(enabled)
	case "pip":
		active := w.pipStatusSig.Peek() != platform.PIPNotInPIP
		if enabled == active {
			return nil
		}
		if !desktop && !w.supportsMobilePIP() {
			return errors.New("picture-in-picture is unavailable on this playback surface")
		}
		if enabled {
			if desktop && playbackAspect(w.core.PlaybackView(), true, false) <= 0 {
				return errors.New("picture-in-picture requires a video track")
			}
			w.TogglePIP()
		} else if desktop {
			w.ExitPIP()
		} else {
			return errors.New("close the system picture-in-picture window to return to playback")
		}
	case "video_fill":
		if err := w.applyVideoFill(enabled); err != nil {
			return err
		}
		w.videoFillSig.Set(enabled)
	case "controls":
		if enabled {
			w.FadeInControls()
		} else {
			w.closeOSCPopovers()
			w.FadeOutControls()
		}
	}
	return nil
}

func (w *MainWindow) adjustAgentDesktopWindow(win *mygo.Window, command agent.WindowCommand) error {
	switch command.Action {
	case "maximize":
		if win.IsFullScreen() {
			return errors.New("exit fullscreen before maximizing the window")
		}
		if !win.IsMaximized() {
			w.toggleTitlebarMaximize()
		}
	case "restore":
		if win.IsFullScreen() {
			w.SetFullScreen(false)
		} else if win.IsMinimized() {
			win.Restore()
		} else if win.IsMaximized() {
			w.toggleTitlebarMaximize()
		}
	case "focus":
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
	case "scale":
		scale := command.Value
		if scale == nil || math.IsNaN(*scale) || *scale < .1 || *scale > 5 {
			return errors.New("scale requires a value between 0.1 and 5")
		}
		if win.IsFullScreen() || win.IsMaximized() || win.IsMinimized() {
			return errors.New("restore the desktop window before scaling it")
		}
		w.scaleVideoWindow(*scale)
	case "actual_size":
		if win.IsFullScreen() || win.IsMaximized() || win.IsMinimized() {
			return errors.New("restore the desktop window before changing its size")
		}
		w.restoreVideoWindowSize()
	case "set_bounds":
		if win.IsFullScreen() || win.IsMaximized() || win.IsMinimized() {
			return errors.New("restore the desktop window before moving or resizing it")
		}
		geometry := command.Geometry
		if geometry == nil || geometry.X == nil && geometry.Y == nil && geometry.Width == nil && geometry.Height == nil {
			return errors.New("geometry requires at least one coordinate or dimension")
		}
		bounds := win.Bounds()
		for _, part := range []struct {
			target *int
			value  *int
			min    int
		}{{&bounds.X, geometry.X, -32768}, {&bounds.Y, geometry.Y, -32768}, {&bounds.Width, geometry.Width, 1}, {&bounds.Height, geometry.Height, 1}} {
			if part.value == nil {
				continue
			}
			if *part.value < part.min || *part.value > 32768 {
				return errors.New("geometry coordinate or dimension is out of range")
			}
			*part.target = *part.value
		}
		win.SetBounds(bounds)
	}
	return nil
}

func (w *MainWindow) openAgentPlayerPanel(panel string) error {
	switch panel {
	case "none":
		w.closeOSCPopovers()
		if w.sidebars != nil {
			w.sidebars.HideAll()
		}
	case "transcript", "playlist", "plugins":
		if w.sidebars == nil {
			return errors.New("the playback sidebar is unavailable")
		}
		w.closeOSCPopovers()
		w.showSidebarTab(beeui.SidebarTab(panel))
	case "overview":
		host, ok := w.sidebars.(interface{ OpenAgentOverview() })
		if !ok {
			return errors.New("the overview panel is unavailable")
		}
		if floating := w.floatingAgentHost(); floating != nil && ui.Untrack(floating.FloatingAgent().Visible) {
			floating.Agent().DismissOverlays()
			floating.FloatingAgent().Hide(ui.Rect{}, false, false)
		}
		host.OpenAgentOverview()
	case "markers":
		host, ok := w.sidebars.(interface{ ShowReviewMarkersTab() })
		if !ok {
			return errors.New("the markers panel is unavailable")
		}
		host.ShowReviewMarkersTab()
	case "quick_settings", "audio", "subtitles", "secondary_subtitles":
		pages := map[string]components.QuickSettingsPage{
			"quick_settings": components.QuickSettingsPageRoot, "audio": components.QuickSettingsPageAudio,
			"subtitles": components.QuickSettingsPagePrimarySub, "secondary_subtitles": components.QuickSettingsPageSecondarySub,
		}
		w.settingsPopoverPage.Set(pages[panel])
		w.setExclusivePopover(w.settingsPopoverOpen, true)
	case "chapters":
		w.setExclusivePopover(w.chaptersPopoverOpen, true)
	case "sources":
		choices, _, _, _ := w.playbackSourceState()
		if len(choices) == 0 {
			return errors.New("there are no alternative playback sources")
		}
		w.setExclusivePopover(w.sourcePopoverOpen, true)
	case "network":
		w.setExclusivePopover(w.networkPopoverOpen, true)
	case "speed":
		w.setExclusivePopover(w.speedPopoverOpen, true)
	case "volume":
		w.setExclusivePopover(w.volumePopoverOpen, true)
	case "online_subtitles":
		if w.actions.ShowOnlineSubChooser != nil {
			w.actions.ShowOnlineSubChooser(w.core)
		} else if host, ok := w.sidebars.(interface{ ShowOnlineSubtitles() }); ok {
			host.ShowOnlineSubtitles()
		} else {
			return errors.New("online subtitle search is unavailable")
		}
	case "video_settings":
		if w.actions.OpenSettingsWindow == nil {
			return errors.New("video settings are unavailable")
		}
		w.openVideoSettings()
	case "audio_filters", "video_filters", "inspector":
		open := map[string]func(){"audio_filters": w.actions.OpenAudioFilterWindow,
			"video_filters": w.actions.OpenVideoFilterWindow, "inspector": w.actions.OpenInspectorWindow}[panel]
		if open == nil {
			return errors.New("the requested panel is unavailable")
		}
		open()
	default:
		return errors.New("unknown playback panel")
	}
	return nil
}
