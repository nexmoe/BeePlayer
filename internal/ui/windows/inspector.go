package windows

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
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
// Tabs: General, Tracks, Status, Watch Later. Polls live libmpv properties every second while open.
type InspectorWindow struct {
	core *player.Core
	cfg  *config.Store

	mu           sync.Mutex
	win          *mygo.Window
	stopPoll     chan struct{}
	pollInterval time.Duration

	activeTab *ui.Signal[int]
	track     *ui.Signal[string]
	snap      *ui.Signal[player.InspectorSnapshot]
	watch     *ui.Signal[[]string]
	property  *ui.Signal[string]
	poster    uiPoster
}

// NewInspectorWindow creates a live media inspector window controller.
func NewInspectorWindow(core *player.Core, cfg *config.Store) *InspectorWindow {
	w := &InspectorWindow{
		core:         core,
		cfg:          cfg,
		pollInterval: time.Second,
		activeTab:    ui.NewSignal(0),
		track:        ui.NewSignal(""),
		snap:         ui.NewSignalFunc(player.InspectorSnapshot{}, nil),
		watch:        ui.NewSignalFunc([]string{}, slices.Equal),
		property:     ui.NewSignal(""),
	}
	if core != nil && core.Info != nil {
		w.snap.Set(player.InspectorSnapshot{Snapshot: core.Info.Snapshot()})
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
	if w.core == nil || w.core.Info == nil {
		return
	}
	next := w.core.ReadInspector(w.watch.Peek()...)
	w.poster.post(func() { w.snap.Set(next) })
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
	w.mu.Unlock()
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
				w.inspectorTextRow("Path", func(sn player.InspectorSnapshot) string { return sn.CurrentURL })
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
				kvRow("Chapters", func() string { return strconv.FormatInt(w.snap.Get().ChapterCount, 10) })
				kvRow("Editions", func() string { return strconv.FormatInt(w.snap.Get().EditionCount, 10) })
				w.inspectorTextRow("Comment", func(sn player.InspectorSnapshot) string { return sn.Comment })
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
				w.inspectorTextRow("Video Decoder", func(sn player.InspectorSnapshot) string { return sn.VideoDecoder })
				w.inspectorTextRow("Video Output", func(sn player.InspectorSnapshot) string { return sn.VideoOutput })
				kvRow("Container FPS", func() string { return inspectorFPS(w.snap.Get().FPS) })
				w.inspectorTextRow("Pixel Format", func(sn player.InspectorSnapshot) string { return sn.PixelFormat })
				w.inspectorTextRow("Hardware Pixel Format", func(sn player.InspectorSnapshot) string { return sn.HardwarePixelFormat })
				w.inspectorTextRow("Color Primaries", func(sn player.InspectorSnapshot) string {
					if sn.SignalPeak > 1 {
						return sn.Primaries + " (HDR)"
					}
					return sn.Primaries
				})
				w.inspectorTextRow("Transfer / Gamma", func(sn player.InspectorSnapshot) string { return sn.Transfer })
				w.inspectorTextRow("Color Matrix", func(sn player.InspectorSnapshot) string { return sn.ColorMatrix })
				w.inspectorTextRow("Color Levels", func(sn player.InspectorSnapshot) string { return sn.ColorLevels })
				w.inspectorTextRow("Output Color Space", func(sn player.InspectorSnapshot) string { return sn.OutputColorSpace })
				kvRow("Video Bitrate", func() string { return formatBitrate(w.snap.Get().VideoBitrate) })
				kvRow("Audio Codec", func() string {
					if c := w.snap.Get().AudioCodec; c != "" {
						return c
					}
					return "—"
				})
				w.inspectorTextRow("Audio Decoder", func(sn player.InspectorSnapshot) string { return sn.AudioDecoder })
				w.inspectorTextRow("Audio Output", func(sn player.InspectorSnapshot) string { return sn.AudioOutput })
				w.inspectorTextRow("Audio Sample Format", func(sn player.InspectorSnapshot) string { return sn.AudioFormat })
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
		ui.Column().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Table(allTracks, inspectorTrackKey, cols, func(t model.Track, col int) {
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
			}).Select(w.track).Label("Media Tracks").Style(s.Grow(1), s.Width(s.Fill))
			selected := ui.NewMemo(func() model.Track {
				tracks := allTracks.Get()
				for _, track := range tracks {
					if inspectorTrackKey(track) == w.track.Get() {
						return track
					}
				}
				if len(tracks) > 0 {
					return tracks[0]
				}
				return model.Track{}
			})
			ui.ScrollView().Style(s.Height(174), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(cardStyle(p)).Children(func() {
					kvRow("Source ID", func() string {
						if n, ok := w.snap.Get().TrackSourceIDs[inspectorTrackKey(selected.Get())]; ok {
							return strconv.FormatInt(n, 10)
						}
						return "—"
					})
					w.inspectorTextRow("External File", func(player.InspectorSnapshot) string { return selected.Get().ExternalFilename })
					w.inspectorTextRow("Decoder", func(player.InspectorSnapshot) string { return selected.Get().DecoderDesc })
					kvRow("Track FPS", func() string { return inspectorFPS(selected.Get().DemuxFPS) })
					kvRow("Track Bitrate", func() string { return formatBitrate(selected.Get().DemuxBitrate) })
					kvRow("Track Sample Rate", func() string {
						if rate := selected.Get().DemuxSampleRate; rate > 0 {
							return fmt.Sprintf("%d Hz", rate)
						}
						return "—"
					})
					w.inspectorTextRow("Track Channels", func(player.InspectorSnapshot) string { return selected.Get().DemuxChannels })
					kvRow("Track Flags", func() string {
						t := selected.Get()
						var flags []string
						for _, flag := range []struct {
							active bool
							label  string
						}{
							{t.Default, "Default"}, {t.Forced, "Forced"}, {t.Selected, "Selected"}, {t.External, "External"}, {t.AlbumArt, "Album art"},
						} {
							if flag.active {
								flags = append(flags, flag.label)
							}
						}
						if len(flags) == 0 {
							return "—"
						}
						return strings.Join(flags, ", ")
					})
				})
			})
		})
	})
}

func inspectorTrackKey(track model.Track) string {
	return fmt.Sprintf("%s:%d", track.Type, track.ID)
}

func (w *InspectorWindow) inspectorTextRow(label string, value func(player.InspectorSnapshot) string) {
	ui.Row().Style(s.Align(s.Start), s.Gap(12), s.Padding(3, 0)).Children(func() {
		ui.Text(label).Style(s.Width(130), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		ui.Text(func() string {
			if v := value(w.snap.Get()); v != "" {
				return v
			}
			return "—"
		}).Style(s.Grow(1), s.FontSize(12.5))
	})
}

func inspectorFPS(fps float64) string {
	if fps <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f fps", fps)
}

func (w *InspectorWindow) renderStatusTab(p theme.Palette) {
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(cardStyle(p)).Children(func() {
			ui.Text("Live Playback Telemetry").Style(s.FontSize(13), s.FontWeight(s.Semibold))
			kvRow("State", func() string { return w.snap.Get().State.String() })
			kvRow("Estimated Output FPS", func() string { return inspectorFPS(w.snap.Get().EstimatedFPS) })
			kvRow("Display FPS", func() string { return inspectorFPS(w.snap.Get().DisplayFPS) })
			kvRow("Estimated Display FPS", func() string { return inspectorFPS(w.snap.Get().EstimatedDisplayFPS) })
			kvRow("A/V Sync", func() string { return fmt.Sprintf("%+.3f s", w.snap.Get().AVSync) })
			kvRow("Total A/V Sync Change", func() string { return fmt.Sprintf("%+.3f s", w.snap.Get().TotalAVSync) })
			kvRow("Dropped Frames", func() string { return strconv.FormatInt(w.snap.Get().DroppedFrames, 10) })
			kvRow("Decoder Drops", func() string { return strconv.FormatInt(w.snap.Get().DecoderDroppedFrames, 10) })
			kvRow("Mistimed Frames", func() string { return strconv.FormatInt(w.snap.Get().MistimedFrames, 10) })
			kvRow("Demux Cache", func() string { return fmt.Sprintf("%.2f s", w.snap.Get().DemuxCacheDuration) })
			kvRow("Demux Cache Size", func() string { return formatBytes(w.snap.Get().CacheBytes) })
			kvRow("Cache Input Rate", func() string {
				if bytes := w.snap.Get().CacheSpeed; bytes > 0 {
					return formatBytes(bytes) + "/s"
				}
				return "—"
			})
			w.inspectorTextRow("Hardware Decoder", func(sn player.InspectorSnapshot) string { return sn.HWDecCurrent })
			kvRow("Playback Speed", func() string { return fmt.Sprintf("%.2fx", w.snap.Get().Speed) })
			kvRow("Position", func() string {
				sn := w.snap.Get()
				return fmt.Sprintf("%s / %s", model.FormatVideoTime(sn.Position, false), model.FormatVideoTime(sn.Duration, false))
			})
			ui.Text("Watched mpv Properties").Style(s.FontSize(13), s.FontWeight(s.Semibold))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.TextInput(w.property).Label("mpv property name").Placeholder("mpv property name").Style(s.Grow(1))
				ui.Button("Watch").OnClick(func() {
					name := strings.TrimSpace(w.property.Peek())
					if name == "" || slices.Contains(w.watch.Peek(), name) {
						return
					}
					w.watch.Set(append(slices.Clone(w.watch.Peek()), name))
					w.property.Set("")
					w.PollOnce()
				})
			})
			ui.For(w.watch, func(name string) string { return name }, func(name string) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1)).Children(func() {
						w.inspectorTextRow(name, func(sn player.InspectorSnapshot) string { return sn.Watched[name] })
					})
					ui.Button("Remove").Label("Remove " + name).OnClick(func() {
						w.watch.Set(slices.DeleteFunc(slices.Clone(w.watch.Peek()), func(value string) bool { return name == value }))
					})
				})
			})
		})
	})
}

func (w *InspectorWindow) renderWatchLaterTab(p theme.Palette) {
	resumeEnabled := true
	if w.cfg != nil {
		resumeEnabled = w.cfg.Bool(config.KeyResumeLastPosition)
	}

	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(cardStyle(p)).Children(func() {
			ui.Text("Watch Later Configuration").Style(s.FontSize(13), s.FontWeight(s.Semibold))
			kvRow("Resume Playback", func() string {
				sn := w.snap.Get()
				if sn.ResumePlaybackKnown {
					if sn.ResumePlayback {
						return "Enabled"
					}
					return "Disabled"
				}
				if resumeEnabled {
					return "Enabled"
				}
				return "Disabled"
			})
			w.inspectorTextRow("Watch Later MD5", func(sn player.InspectorSnapshot) string { return sn.WatchLaterHash })
			w.inspectorTextRow("Resume File", func(sn player.InspectorSnapshot) string { return sn.WatchLaterFile })
			kvRow("Current Position", func() string {
				return model.FormatVideoTime(w.snap.Get().Position, false)
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button("Copy MD5 Hash").OnClick(func() {
					if h := w.snap.Peek().WatchLaterHash; h != "" && ui.Current() != nil {
						ui.Current().WriteClipboard(h)
					}
				})
				ui.Button("Refresh Now").OnClick(w.PollOnce)
			})
			ui.Text(func() string {
				sn := w.snap.Get()
				if sn.WatchLaterError != "" {
					return sn.WatchLaterError
				}
				if sn.WatchLaterContents == "" {
					return "No saved resume settings"
				}
				return sn.WatchLaterContents
			}).Style(s.FontSize(12.5))
		})
	})
}
