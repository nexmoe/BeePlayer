package mainwin

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func videoFit(_ bool) ui.Fit {
	return ui.Contain
}

func sidebarVideoFit(_, _ bool) ui.Fit {
	return ui.Contain
}

func showTransferIndicator(snap player.Snapshot, buffering, seeking bool) bool {
	return (buffering && (snap.PausedForCache || snap.Buffering || (snap.State == model.StateLoading && snap.IsNetworkResource))) ||
		(seeking && snap.Seeking)
}

func minimizeEntersPIP(cfg *config.Store, snap player.Snapshot) bool {
	if !cfg.Bool(config.KeyTogglePipByMinimizingWindow) || (snap.State != model.StatePlaying && snap.State != model.StatePaused) {
		return false
	}
	return !cfg.Bool(config.KeyTogglePipByMinimizingWindowForVideoOnly) || snap.IsAudioOnly == model.MediaNotAudio
}

func (w *MainWindow) onMinimize() {
	if w.core == nil {
		return
	}
	snap := w.core.Info.Snapshot()
	if w.cfg.Bool(config.KeyPauseWhenMinimized) && snap.State == model.StatePlaying {
		_ = w.core.Pause()
	}
	if minimizeEntersPIP(w.cfg, snap) {
		w.togglePIP(true)
	}
}

// SetVideoSize applies an absolute scale from the video menu or the video-size gesture.
func (w *MainWindow) SetVideoSize(scale float64) {
	w.resizeVideoWindow(func(videoWidth, stageWidth int) float64 {
		if stageWidth <= 0 {
			return 0
		}
		displayScale := 1.0
		if w.cfg.Bool(config.KeyUsePhysicalResolution) && mygo.App.IsReady() {
			displayScale = max(1, mygo.Screen.DisplayMatching(w.aspect.hostWin.Bounds()).ScaleFactor)
		}
		return (float64(videoWidth) * scale / displayScale) / float64(stageWidth)
	})
}
