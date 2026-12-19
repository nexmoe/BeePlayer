package windows

import (
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// InspectorWindow implements IINA's 4-tab live InspectorWindowController.
// Tabs: General, Tracks, Status, Watch Later. Polls core.RefreshInspectorStats() every 1s while open.
type InspectorWindow struct {
	core *player.Core
	cfg  *config.Store

	mu          sync.Mutex
	win         *mygo.Window
	stopPoll    chan struct{}
	infoUnsub   func()
	pollInterval time.Duration

	activeTab *ui.Signal[int]
	snap      *ui.Signal[player.Snapshot]
	poster    uiPoster
}

// NewInspectorWindow creates a live media inspector window controller.
func NewInspectorWindow(core *player.Core, cfg *config.Store) *InspectorWindow {
	w := &InspectorWindow{
		core:         core,
		cfg:          cfg,
		pollInterval: time.Second,
		activeTab:    ui.NewSignal(0),
		snap:         ui.NewSignalFunc(player.Snapshot{}, nil),
	}
	if core != nil && core.Info != nil {
		w.snap.Set(core.Info.Snapshot())
		w.infoUnsub = core.Info.OnChange(func() {
			next := core.Info.Snapshot()
			w.poster.post(func() { w.snap.Set(next) })
		})
	}
	return w
}

// ActiveTab returns the currently selected tab index (0=General, 1=Tracks, 2=Status, 3=Watch Later).
func (w *InspectorWindow) ActiveTab() int { return w.activeTab.Peek() }

// SetActiveTab switches the inspector tab.
func (w *InspectorWindow) SetActiveTab(idx int) {
	if idx < 0 {
		idx = 0
	} else if idx > 3 {
		idx = 3
	}
	w.activeTab.Set(idx)
}

// PollOnce triggers an immediate live stats refresh from player.Core.
func (w *InspectorWindow) PollOnce() {
	if w.core == nil {
		return
	}
	w.core.RefreshInspectorStats()
	if w.core.Info != nil {
		next := w.core.Info.Snapshot()
		w.poster.post(func() { w.snap.Set(next) })
	}
}

func (w *InspectorWindow) startPolling() {
	w.mu.Lock()
	if w.stopPoll != nil {
		w.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	w.stopPoll = stop
	interval := w.pollInterval
	if interval <= 0 {
		interval = time.Second
	}
	w.mu.Unlock()

	go func() {
		w.PollOnce()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				w.PollOnce()
			}
		}
	}()
}

func (w *InspectorWindow) stopPolling() {
	w.mu.Lock()
	if w.stopPoll != nil {
		close(w.stopPoll)
		w.stopPoll = nil
	}
	w.mu.Unlock()
}

// Show creates (if needed) and focuses the InspectorWindow, starting 1s telemetry polling.
func (w *InspectorWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		w.startPolling()
		win.Show()
		win.Focus()
		return win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     "Inspector",
		Width:     540,
		Height:    460,
		MinWidth:  440,
		MinHeight: 360,
		StateKey:  "beeplayer.inspector",
		Content:   ui.View(w.View),
	})
	w.win = win
	w.mu.Unlock()

	w.startPolling()
	win.OnClosed(func() {
		w.stopPolling()
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	return win
}

// Close closes the inspector window and stops background polling.
func (w *InspectorWindow) Close() {
	w.stopPolling()
	w.mu.Lock()
	win := w.win
	w.win = nil
	unsub := w.infoUnsub
	w.infoUnsub = nil
	w.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the inspector window is open.
func (w *InspectorWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// View builds the 4-tab Inspector UI.
func (w *InspectorWindow) View() {
	w.poster.bind()
	p := resolvePalette(w.cfg)

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(14), s.Gap(12))).
		Children(func() {
			ui.Tabs(w.activeTab, "General", "Tracks", "Status", "Watch Later").Label("Inspector Tabs")
			ui.TabPanels(w.activeTab,
				func() { w.renderGeneralTab(p) },
				func() { w.renderTracksTab(p) },
				func() { w.renderStatusTab(p) },
				func() { w.renderWatchLaterTab(p) },
			).Style(s.Grow(1), s.Width(s.Fill))
		})
}

func (w *InspectorWindow) renderGeneralTab(p theme.Palette) {
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(12), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(cardStyle(p)).Children(func() {
				ui.Text("File Information").Style(s.FontSize(13), s.FontWeight(s.Semibold))
				kvRow("Path", func() string {
					if u := w.snap.Get().CurrentURL; u != "" {
						return u
					}
					return "—"
				})
				kvRow("Title", func() string {
					sn := w.snap.Get()
					if sn.MediaTitle != "" {
						return sn.MediaTitle
					}
					if sn.Title != "" {
						return sn.Title
					}
					return "—"
				})
				kvRow("Format", func() string {
					if f := w.snap.Get().FileFormat; f != "" {
						return f
					}
					return "—"
				})
				kvRow("File Size", func() string { return formatBytes(w.snap.Get().FileSize) })
				kvRow("Duration", func() string {
					d := w.snap.Get().Duration
					if d <= 0 {
						return "—"
					}
					return model.FormatVideoTime(d, false)
				})
			})

			ui.Column().Style(cardStyle(p)).Children(func() {
				ui.Text("Media Summary").Style(s.FontSize(13), s.FontWeight(s.Semibold))
				kvRow("Video Codec", func() string {
					if c := w.snap.Get().VideoCodec; c != "" {
						return c
					}
					return "—"
				})
				kvRow("Resolution", func() string {
					sn := w.snap.Get()
					if sn.VideoWidth <= 0 || sn.VideoHeight <= 0 {
						return "—"
					}
					return fmt.Sprintf("%d × %d", sn.VideoWidth, sn.VideoHeight)
				})
				kvRow("Video Bitrate", func() string { return formatBitrate(w.snap.Get().VideoBitrate) })
				kvRow("Audio Codec", func() string {
					if c := w.snap.Get().AudioCodec; c != "" {
						return c
					}
					return "—"
				})
				kvRow("Audio Bitrate", func() string { return formatBitrate(w.snap.Get().AudioBitrate) })
				kvRow("Audio Format", func() string {
					sn := w.snap.Get()
					if sn.SampleRate <= 0 && sn.Channels == "" {
						return "—"
					}
					return fmt.Sprintf("%d Hz, %s", sn.SampleRate, sn.Channels)
				})
			})
		})
	})
}

func (w *InspectorWindow) renderTracksTab(p theme.Palette) {
	allTracks := ui.NewMemoFunc(func() []model.Track {
		sn := w.snap.Get()
		out := make([]model.Track, 0, len(sn.VideoTracks)+len(sn.AudioTracks)+len(sn.SubTracks))
		out = append(out, sn.VideoTracks...)
		out = append(out, sn.AudioTracks...)
		out = append(out, sn.SubTracks...)
		return out
	}, nil)

	cols := []ui.TableColumn{
		{Title: "Type", Width: 68},
		{Title: "ID", Width: 42},
		{Title: "Title", MinWidth: 130},
		{Title: "Lang", Width: 58},
		{Title: "Codec", Width: 84},
		{Title: "Details", Width: 110},
	}

	ui.Show(func() bool { return len(allTracks.Get()) == 0 }, func() {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text("No media tracks loaded").Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
		})
	}, func() {
		ui.Table(allTracks, func(t model.Track) string {
			return fmt.Sprintf("%s:%d", t.Type, t.ID)
		}, cols, func(t model.Track, col int) {
			switch col {
			case 0:
				ui.Text(string(t.Type)).Style(s.FontSize(11.5))
			case 1:
				ui.Text(strconv.Itoa(t.ID)).Style(s.FontSize(11.5))
			case 2:
				title := t.Title
				if title == "" {
					title = t.ReadableTitle()
				}
				if t.Selected {
					title = "● " + title
				}
				ui.Text(title).Style(s.FontSize(11.5), s.SingleLine(true))
			case 3:
				lang := t.Lang
				if lang == "" {
					lang = "—"
				}
				ui.Text(lang).Style(s.FontSize(11.5))
			case 4:
				codec := t.Codec
				if codec == "" {
					codec = "—"
				}
				ui.Text(codec).Style(s.FontSize(11.5))
			case 5:
				detail := "—"
				switch t.Type {
				case model.TrackVideo:
					if t.DemuxW > 0 && t.DemuxH > 0 {
						detail = fmt.Sprintf("%dx%d %.2ffps", t.DemuxW, t.DemuxH, t.DemuxFPS)
					}
				case model.TrackAudio:
					if t.DemuxSampleRate > 0 {
						detail = fmt.Sprintf("%dHz %s", t.DemuxSampleRate, t.DemuxChannels)
					}
				case model.TrackSub:
					if t.External {
						detail = "External"
					} else if t.Default {
						detail = "Default"
					}
				}
				ui.Text(detail).Style(s.FontSize(11.5), s.SingleLine(true))
			}
		}).Label("Media Tracks").Style(s.Grow(1), s.Width(s.Fill))
	})
}

func (w *InspectorWindow) renderStatusTab(p theme.Palette) {
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(cardStyle(p)).Children(func() {
			ui.Text("Live Playback Telemetry").Style(s.FontSize(13), s.FontWeight(s.Semibold))
			kvRow("State", func() string { return w.snap.Get().State.String() })
			kvRow("Estimated FPS", func() string {
				fps := w.snap.Get().EstimatedFPS
				if fps <= 0 {
					fps = w.snap.Get().FPS
				}
				return fmt.Sprintf("%.2f fps", fps)
			})
			kvRow("A/V Sync", func() string {
				return fmt.Sprintf("%+.3f s", w.snap.Get().AVSync)
			})
			kvRow("Dropped Frames", func() string {
				return strconv.FormatInt(w.snap.Get().DroppedFrames, 10)
			})
			kvRow("Demux Cache", func() string {
				return fmt.Sprintf("%.2f s", w.snap.Get().DemuxCacheDuration)
			})
			kvRow("Hardware Decoder", func() string {
				sn := w.snap.Get()
				if sn.HWDecCurrent != "" {
					return sn.HWDecCurrent
				}
				if sn.HWDec != "" {
					return sn.HWDec
				}
				return "none"
			})
			kvRow("Playback Speed", func() string {
				return fmt.Sprintf("%.2fx", w.snap.Get().Speed)
			})
			kvRow("Position", func() string {
				sn := w.snap.Get()
				return fmt.Sprintf("%s / %s",
					model.FormatVideoTime(sn.Position, false),
					model.FormatVideoTime(sn.Duration, false),
				)
			})
		})
	})
}

func (w *InspectorWindow) renderWatchLaterTab(p theme.Palette) {
	resumeEnabled := true
	if w.cfg != nil {
		resumeEnabled = w.cfg.Bool(config.KeyResumeLastPosition)
	}
	copied := ui.NewSignal(false)

	ui.Column().Style(cardStyle(p)).Children(func() {
		ui.Text("Watch Later Configuration").Style(s.FontSize(13), s.FontWeight(s.Semibold))
		kvRow("Resume Playback", func() string {
			if resumeEnabled {
				return "Enabled"
			}
			return "Disabled"
		})
		kvRow("Watch Later MD5", func() string {
			if h := w.snap.Get().WatchLaterHash; h != "" {
				return h
			}
			if u := w.snap.Get().CurrentURL; u != "" {
				return player.ComputeWatchLaterHash(u, false)
			}
			return "—"
		})
		kvRow("Current Position", func() string {
			return model.FormatVideoTime(w.snap.Get().Position, false)
		})

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(6, 0, 0, 0)).Children(func() {
			ui.Button(func() string {
				if copied.Get() {
					return "Copied Hash"
				}
				return "Copy MD5 Hash"
			}).OnClick(func() {
				h := w.snap.Peek().WatchLaterHash
				if h == "" && w.snap.Peek().CurrentURL != "" {
					h = player.ComputeWatchLaterHash(w.snap.Peek().CurrentURL, false)
				}
				if h != "" && ui.Current() != nil {
					ui.Current().WriteClipboard(h)
					copied.Set(true)
				}
			})
			ui.Button("Refresh Now").OnClick(w.PollOnce)
		})
	})
}
