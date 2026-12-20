package miniplayer

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	DefaultWidth   = 300
	BaseHeight     = 72
	VideoHeight    = 220
	PlaylistHeight = 260
)

// MiniPlayerWindow implements IINA's 1:1 Music Mode MiniPlayer window.
// It shares the exact *ui.VideoPlayer from player.Core for zero-interruption transitions.
type MiniPlayerWindow struct {
	core    *player.Core
	cfg     *config.Store
	actions beeui.AppActions

	mu  sync.Mutex
	win *mygo.Window

	// Reactive UI state signals.
	snap              *ui.Signal[player.Snapshot]
	isVideoVisible    *ui.Signal[bool]
	isPlaylistVisible *ui.Signal[bool]
	isHovered         *ui.Signal[bool]
	showVolumeBar     *ui.Signal[bool]
	showRemainingTime *ui.Signal[bool]
	alwaysOnTop       *ui.Signal[bool]
	themePref         *ui.Signal[config.Theme]
	useLiquidGlass    *ui.Signal[bool]

	// Cached decoded album artwork bitmap.
	artBytes   []byte
	artworkSig *ui.Signal[ui.ImageSource]

	// Each signal keeps its latest update until the mounted view can apply it.
	postMu  sync.Mutex
	postCtx *ui.Context
	pending map[any]func()

	cleanups []func()
	closed   bool
}

// New constructs a MiniPlayerWindow controller for core.
func New(core *player.Core, cfg *config.Store, actions beeui.AppActions) *MiniPlayerWindow {
	var initial player.Snapshot
	if core != nil && core.Info != nil {
		initial = core.Info.Snapshot()
	}
	videoVisible, playlistVisible := true, false
	remainingTime, alwaysOnTop := false, false
	themePref, liquidGlass := config.ThemeDark, true
	if cfg != nil {
		videoVisible = cfg.Bool(config.KeyMusicModeShowAlbumArt)
		playlistVisible = cfg.Bool(config.KeyMusicModeShowPlaylist)
		remainingTime = cfg.Bool(config.KeyShowRemainingTime)
		alwaysOnTop = cfg.Bool(config.KeyAlwaysFloatOnTop)
		themePref = config.Theme(cfg.Int(config.KeyThemeMaterial))
		liquidGlass = cfg.Bool(config.KeyUseLiquidGlassOSC)
	}

	m := &MiniPlayerWindow{
		core:              core,
		cfg:               cfg,
		actions:           actions,
		snap:              ui.NewSignalFunc(initial, nil),
		isVideoVisible:    ui.NewSignal(videoVisible),
		isPlaylistVisible: ui.NewSignal(playlistVisible),
		isHovered:         ui.NewSignal(false),
		showVolumeBar:     ui.NewSignal(false),
		showRemainingTime: ui.NewSignal(remainingTime),
		alwaysOnTop:       ui.NewSignal(alwaysOnTop),
		themePref:         ui.NewSignal(themePref),
		useLiquidGlass:    ui.NewSignal(liquidGlass),
		artBytes:          initial.Artwork,
		artworkSig:        ui.NewSignal(decodeArtwork(initial.Artwork)),
	}

	if cfg != nil {
		sub := func(key config.Key, signal any, fn func()) {
			off := cfg.Subscribe(key, func(config.Key, any) { m.dispatch(signal, fn) })
			m.cleanups = append(m.cleanups, off)
		}
		sub(config.KeyThemeMaterial, m.themePref, func() {
			m.themePref.Set(config.Theme(cfg.Int(config.KeyThemeMaterial)))
		})
		sub(config.KeyUseLiquidGlassOSC, m.useLiquidGlass, func() {
			m.useLiquidGlass.Set(cfg.Bool(config.KeyUseLiquidGlassOSC))
		})
		sub(config.KeyAlwaysFloatOnTop, m.alwaysOnTop, func() {
			v := cfg.Bool(config.KeyAlwaysFloatOnTop)
			m.alwaysOnTop.Set(v)
			m.applyAlwaysOnTop(v)
		})
	}

	if core != nil && core.Info != nil {
		refresh := func() {
			m.dispatch(m.snap, func() {
				next := core.Info.Snapshot()
				m.snap.Set(next)
				if !bytes.Equal(m.artBytes, next.Artwork) {
					m.artBytes = next.Artwork
					m.artworkSig.Set(decodeArtwork(next.Artwork))
				}
			})
		}
		m.cleanups = append(m.cleanups, core.Info.OnChange(refresh))
		refresh()
	}

	return m
}

func (m *MiniPlayerWindow) dispatch(signal any, fn func()) {
	m.postMu.Lock()
	schedule := len(m.pending) == 0
	if m.pending == nil {
		m.pending = make(map[any]func())
	}
	m.pending[signal] = fn
	ctx := m.postCtx
	m.postMu.Unlock()
	if schedule && ctx != nil {
		ctx.Post(func() { m.applyPending(ctx) })
	}
}

func (m *MiniPlayerWindow) applyPending(ctx *ui.Context) {
	m.postMu.Lock()
	if m.postCtx != ctx {
		m.postMu.Unlock()
		return
	}
	pending := m.pending
	m.pending = nil
	m.postMu.Unlock()
	for _, fn := range pending {
		fn()
	}
}

func decodeArtwork(raw []byte) ui.ImageSource {
	if len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}

// TargetHeight computes the desired window height based on visible video and playlist drawers.
func (m *MiniPlayerWindow) TargetHeight() int {
	h := BaseHeight
	if m.isVideoVisible.Peek() {
		h += VideoHeight
	}
	if m.isPlaylistVisible.Peek() {
		h += PlaylistHeight
	}
	return h
}

// Show creates (if needed) and focuses the MiniPlayer window.
func (m *MiniPlayerWindow) Show() *mygo.Window {
	m.mu.Lock()
	if m.win != nil && !m.win.IsDestroyed() {
		w := m.win
		m.mu.Unlock()
		w.Show()
		w.Focus()
		return w
	}
	h := m.TargetHeight()
	onTop := m.alwaysOnTop.Peek()
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:             "BeePlayer Mini",
		Width:             DefaultWidth,
		Height:            h,
		MinWidth:          DefaultWidth,
		MinHeight:         BaseHeight,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		AlwaysOnTop:       onTop,
		CornerRadius:      12,
		StateKey:          "beeplayer.miniplayer",
		Content:           ui.View(m.View),
	})
	m.win = w
	m.mu.Unlock()

	if m.core != nil && m.core.Info != nil {
		m.core.Info.Update(func(sn *player.Snapshot) { sn.InMiniPlayer = true })
	}

	w.OnClosed(func() {
		m.mu.Lock()
		if m.win == w {
			m.win = nil
		}
		m.mu.Unlock()
		if m.core != nil && m.core.Info != nil {
			m.core.Info.Update(func(sn *player.Snapshot) { sn.InMiniPlayer = false })
		}
	})
	return w
}

// Close closes the MiniPlayer window and cleans up subscriptions.
func (m *MiniPlayerWindow) Close() {
	m.mu.Lock()
	w := m.win
	m.win = nil
	if !m.closed {
		m.closed = true
		for _, off := range m.cleanups {
			if off != nil {
				off()
			}
		}
		m.cleanups = nil
	}
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
	}
}

// Window returns the underlying *mygo.Window if currently open.
func (m *MiniPlayerWindow) Window() *mygo.Window {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.win
}

// IsOpen reports whether the MiniPlayer window is currently created and alive.
func (m *MiniPlayerWindow) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.win != nil && !m.win.IsDestroyed()
}

// IsVideoVisible reports whether the video/album artwork area is visible.
func (m *MiniPlayerWindow) IsVideoVisible() bool { return m.isVideoVisible.Peek() }

// SetVideoVisible toggles the video/album artwork section and persists preference.
func (m *MiniPlayerWindow) SetVideoVisible(visible bool) {
	m.isVideoVisible.Set(visible)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyMusicModeShowAlbumArt, visible)
	}
	m.syncWindowHeight()
}

// ToggleVideo flips video/artwork visibility.
func (m *MiniPlayerWindow) ToggleVideo() {
	m.SetVideoVisible(!m.isVideoVisible.Peek())
}

// IsPlaylistVisible reports whether the expandable playlist drawer is open.
func (m *MiniPlayerWindow) IsPlaylistVisible() bool { return m.isPlaylistVisible.Peek() }

// SetPlaylistVisible toggles the expandable playlist drawer and persists preference.
func (m *MiniPlayerWindow) SetPlaylistVisible(visible bool) {
	m.isPlaylistVisible.Set(visible)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyMusicModeShowPlaylist, visible)
	}
	m.syncWindowHeight()
}

// TogglePlaylist flips playlist drawer visibility.
func (m *MiniPlayerWindow) TogglePlaylist() {
	m.SetPlaylistVisible(!m.isPlaylistVisible.Peek())
}

// IsHovered reports whether pointer hover controls are currently shown.
func (m *MiniPlayerWindow) IsHovered() bool { return m.isHovered.Peek() }

// SetHovered updates hover state (useful for UI tests and external triggers).
func (m *MiniPlayerWindow) SetHovered(hovered bool) { m.isHovered.Set(hovered) }

// IsAlwaysOnTop reports whether the MiniPlayer floats above other windows.
func (m *MiniPlayerWindow) IsAlwaysOnTop() bool { return m.alwaysOnTop.Peek() }

// ToggleAlwaysOnTop toggles floating always-on-top mode.
func (m *MiniPlayerWindow) ToggleAlwaysOnTop() {
	next := !m.alwaysOnTop.Peek()
	m.alwaysOnTop.Set(next)
	m.applyAlwaysOnTop(next)
}

// ToggleRemainingTime toggles between total duration and remaining time on the right label.
func (m *MiniPlayerWindow) ToggleRemainingTime() {
	next := !m.showRemainingTime.Peek()
	m.showRemainingTime.Set(next)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyShowRemainingTime, next)
	}
}

func (m *MiniPlayerWindow) applyAlwaysOnTop(onTop bool) {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.SetAlwaysOnTop(onTop)
	}
}

func (m *MiniPlayerWindow) syncWindowHeight() {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		b := w.Bounds()
		width := b.Width
		if width < DefaultWidth {
			width = DefaultWidth
		}
		w.SetSize(width, m.TargetHeight())
	}
}

func (m *MiniPlayerWindow) paletteTracked() theme.Palette {
	systemDark := true
	if ctx := ui.Current(); ctx != nil {
		systemDark = ctx.Theme().Dark
	}
	return theme.ResolvePalette(m.themePref.Get(), systemDark)
}

func (m *MiniPlayerWindow) displayTitle(sn player.Snapshot) string {
	if strings.TrimSpace(sn.MediaTitle) != "" {
		return sn.MediaTitle
	}
	if strings.TrimSpace(sn.Title) != "" {
		return sn.Title
	}
	if sn.CurrentURL != "" {
		return filepath.Base(sn.CurrentURL)
	}
	return "No Media Playing"
}

func (m *MiniPlayerWindow) displaySubtitle(sn player.Snapshot) string {
	artist := strings.TrimSpace(sn.Artist)
	album := strings.TrimSpace(sn.Album)
	switch {
	case artist != "" && album != "":
		return artist + " — " + album
	case artist != "":
		return artist
	case album != "":
		return album
	default:
		return ""
	}
}

// View builds the native MyGo view hierarchy for MiniPlayerWindow.
func (m *MiniPlayerWindow) View() {
	if ctx := ui.Current(); ctx != nil {
		m.postMu.Lock()
		m.postCtx = ctx
		hasPending := len(m.pending) != 0
		m.postMu.Unlock()
		if hasPending {
			ctx.Post(func() { m.applyPending(ctx) })
		}
		ui.OnCleanup(func() {
			m.postMu.Lock()
			if m.postCtx == ctx {
				m.postCtx = nil
			}
			m.postMu.Unlock()
		})
	}

	ui.Column().
		Style(s.Dynamic(func() s.Attr {
			p := m.paletteTracked()
			return s.Of(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Background(p.WindowBg),
				s.TextColor(p.TextPrimary),
				s.Align(s.Stretch),
			)
		})).
		OnHover(func(in bool) {
			m.isHovered.Set(in)
		}).
		Children(func() {
			// 1. Toggleable Video / Album Artwork Area
			ui.Show(m.isVideoVisible.Get, func() {
				m.renderMediaVisualArea()
			})

			// 2. Compact Controls + Media Info + Progress Slider (~72px)
			m.renderControlBar()

			// 3. Inline Volume Bar (toggled by volume icon)
			ui.Show(m.showVolumeBar.Get, func() {
				m.renderVolumeStrip()
			})

			// 4. Expandable Playlist Drawer reusing sidebar.RenderPlaylistPanel
			ui.Show(m.isPlaylistVisible.Get, func() {
				ui.Column().
					Style(s.Dynamic(func() s.Attr {
						p := m.paletteTracked()
						return s.Of(
							s.Grow(1),
							s.MinHeight(180),
							s.Width(s.Fill),
							s.BorderWidth(1, 0, 0, 0),
							s.BorderColor(p.BorderSubtle),
							s.Background(p.SurfaceBg),
						)
					})).
					Children(func() {
						sidebar.RenderPlaylistPanel(m.core, m.cfg, m.actions, m.snap, true)
					})
			})
		})
}

func (m *MiniPlayerWindow) renderMediaVisualArea() {
	ui.Box().
		DragWindow().
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(VideoHeight),
			s.Background(s.RGB(10, 10, 12)),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
		)).
		Children(func() {
			ui.Dynamic(func() {
				sn := m.snap.Get()
				art := m.artworkSig.Get()
				// Reuse exact same core.VideoPlayer() when video stream is present!
				if m.core != nil && sn.IsAudioOnly != model.MediaIsAudio && (sn.VideoWidth > 0 || len(sn.VideoTracks) > 0 || art == nil) {
					if vp := m.core.VideoPlayer(); vp != nil {
						ui.Video(vp).
							Fit(ui.Contain).
							Label("MiniPlayer Video").
							Style(s.Width(s.Fill), s.Height(s.Fill))
						return
					}
				}
				if art != nil {
					ui.Image(m.artworkSig).
						Fit(ui.Cover).
						Label("Album Artwork").
						Style(s.Width(s.Fill), s.Height(s.Fill))
					return
				}
				// Default music artwork icon fallback
				ui.Column().
					Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
					Children(func() {
						ui.Icon(theme.Icon("music")).Style(s.Width(52), s.Height(52), s.TextColor(s.Palette.TextMuted))
					})
			})

			// Floating top bar over video/artwork revealed on hover
			ui.Show(m.isHovered.Get, func() {
				ui.Row().
					Style(s.Of(
						s.Position(s.Absolute),
						s.Top(8),
						s.Left(8),
						s.Right(8),
						s.Align(s.Center),
						s.Gap(6),
					)).
					Children(func() {
						m.pillIconButton("close", "Close MiniPlayer", func() {
							m.Close()
						})
						m.pillIconButton("fullscreen", "Return to Main Window", func() {
							if m.actions.ToggleMusicMode != nil {
								m.actions.ToggleMusicMode(m.core)
							}
						})
						ui.Box().Style(s.Grow(1))
						m.pillIconButton("pin", "Toggle Always on Top", func() {
							m.ToggleAlwaysOnTop()
						})
					})
			})
		})
}

func (m *MiniPlayerWindow) pillIconButton(iconName, label string, onClick func()) {
	ui.ButtonBase().
		Label(label).
		Tooltip(label).
		Style(s.Of(
			s.Width(24),
			s.Height(24),
			s.Radius(12),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.TextColor(s.RGB(255, 255, 255)),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18))),
		)).
		MaterialFunc(func() ui.Material {
			return theme.InteractiveGlassMaterial(m.useLiquidGlass.Get(), s.RGBA(20, 20, 24, 0.45))
		}).
		OnClick(onClick).
		Children(func() {
			ui.Icon(theme.Icon(iconName)).Style(s.Width(12), s.Height(12))
		})
}

func (m *MiniPlayerWindow) renderControlBar() {
	ui.Column().
		DragWindow().
		Style(s.Dynamic(func() s.Attr {
			p := m.paletteTracked()
			return s.Of(
				s.Width(s.Fill),
				s.MinHeight(BaseHeight),
				s.Padding(6, 10, 8, 10),
				s.Gap(6),
				s.Align(s.Stretch),
				s.Background(p.SurfaceBg),
			)
		})).
		Children(func() {
			// Upper row: media info (default) OR playback transport controls (on hover)
			ui.Show(m.isHovered.Get, func() {
				m.renderHoverControlsRow()
			}, func() {
				m.renderMediaInfoRow()
			})

			// Lower row: compact PlaySlider with elapsed / total-or-remaining time
			m.renderPlaySliderRow()
		})
}

func (m *MiniPlayerWindow) renderMediaInfoRow() {
	ui.Column().
		Style(s.Height(36), s.Align(s.Center), s.Justify(s.Center), s.Gap(2)).
		Children(func() {
			ui.Text(func() string {
				return m.displayTitle(m.snap.Get())
			}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true))

			ui.Show(func() bool {
				return m.displaySubtitle(m.snap.Get()) != ""
			}, func() {
				ui.Text(func() string {
					return m.displaySubtitle(m.snap.Get())
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
		})
}

func (m *MiniPlayerWindow) renderHoverControlsRow() {
	iconBtn := func(iconName, label string, active func() bool, onClick func()) {
		ui.ButtonBase().
			Label(label).
			Tooltip(label).
			Style(s.Dynamic(func() s.Attr {
				p := m.paletteTracked()
				fg := p.TextPrimary
				bg := s.Transparent
				if active != nil && active() {
					fg = p.AccentText
					bg = p.Accent
				}
				return s.Of(
					s.Width(28),
					s.Height(28),
					s.Radius(7),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(bg),
					s.TextColor(fg),
					s.Hover(s.Background(p.ControlHoverBg)),
				)
			})).
			OnClick(onClick).
			Children(func() {
				ui.Icon(theme.Icon(iconName)).Style(s.Width(14), s.Height(14))
			})
	}

	ui.Row().
		Style(s.Height(36), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(4)).
		Children(func() {
			// Volume toggle
			iconBtn("volume", "Volume", m.showVolumeBar.Get, func() {
				m.showVolumeBar.Set(!m.showVolumeBar.Peek())
			})

			// Transport: Prev / Play-Pause / Next
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				iconBtn("prev", "Previous Track", nil, func() {
					if m.core != nil {
						_ = m.core.PlaylistPrev()
					}
				})

				ui.ButtonBase().
					Label("Play or Pause").
					Tooltip("Play / Pause").
					Style(s.Of(
						s.Width(32),
						s.Height(32),
						s.Radius(16),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.Palette.Accent),
						s.TextColor(s.Palette.AccentText),
					)).
					OnClick(func() {
						if m.core != nil {
							_ = m.core.TogglePause()
						}
					}).
					Children(func() {
						ui.Dynamic(func() {
							icon := "play"
							if m.snap.Get().State == model.StatePlaying {
								icon = "pause"
							}
							ui.Icon(theme.Icon(icon)).Style(s.Width(14), s.Height(14))
						})
					})

				iconBtn("next", "Next Track", nil, func() {
					if m.core != nil {
						_ = m.core.PlaylistNext()
					}
				})
			})

			// Right cluster: Toggle Video, Toggle Playlist, Return to Main Window
			ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
				iconBtn("video", "Toggle Video or Artwork", m.isVideoVisible.Get, func() {
					m.ToggleVideo()
				})
				iconBtn("playlist", "Toggle Playlist", m.isPlaylistVisible.Get, func() {
					m.TogglePlaylist()
				})
				iconBtn("fullscreen", "Return to Main Window", nil, func() {
					if m.actions.ToggleMusicMode != nil {
						m.actions.ToggleMusicMode(m.core)
					}
				})
			})
		})
}

func (m *MiniPlayerWindow) renderPlaySliderRow() {
	posSig := ui.NewSignal(m.snap.Peek().Position)
	ui.Watch(func() float64 { return m.snap.Get().Position }, func(pos, _ float64) {
		posSig.Set(pos)
	})

	durFn := func() float64 {
		d := m.snap.Get().Duration
		if d <= 0 {
			return 1
		}
		return d
	}

	ui.Row().
		Style(s.Align(s.Center), s.Gap(6)).
		Children(func() {
			ui.Text(func() string {
				return model.FormatVideoTime(m.snap.Get().Position, false)
			}).Style(s.Width(38), s.TextAlign(s.End), s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))

			ui.SliderBase(posSig, 0.0, durFn).
				Label("Playback Progress").
				Style(s.Grow(1), s.Height(14)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					dur := durFn()
					pos := posSig.Get()
					ratio := float32(0)
					if dur > 0 {
						ratio = float32(pos / dur)
						if ratio < 0 {
							ratio = 0
						} else if ratio > 1 {
							ratio = 1
						}
					}
					trackY := r.Y + r.H/2 - 2
					p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: 4}, s.Palette.Border, 2)
					if fillW := r.W * ratio; fillW > 0 {
						p.Fill(ui.Rect{X: r.X, Y: trackY, W: fillW, H: 4}, s.Palette.Accent, 2)
					}
					knobX := r.X + r.W*ratio - 5
					p.Fill(ui.Rect{X: knobX, Y: r.Y + r.H/2 - 5, W: 10, H: 10}, s.Palette.Text, 5)
				}).
				OnChange(func() {
					if m.core != nil {
						_ = m.core.SeekFromSlider(posSig.Peek())
					}
				})

			ui.ButtonBase().
				Label("Toggle Remaining Time").
				Style(s.Width(42)).
				OnClick(m.ToggleRemainingTime).
				Children(func() {
					ui.Text(func() string {
						sn := m.snap.Get()
						if m.showRemainingTime.Get() {
							return "-" + model.FormatVideoTime(sn.Remaining, false)
						}
						return model.FormatVideoTime(sn.Duration, false)
					}).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				})
		})
}

func (m *MiniPlayerWindow) renderVolumeStrip() {
	maxVol := 100.0
	if m.cfg != nil {
		if mv := m.cfg.Int(config.KeyMaxVolume); mv > 0 {
			maxVol = float64(mv)
		}
	}
	volSig := ui.NewSignal(m.snap.Peek().Volume)
	ui.Watch(func() float64 { return m.snap.Get().Volume }, func(v, _ float64) {
		volSig.Set(v)
	})

	ui.Row().
		Style(s.Padding(4, 12, 6, 12), s.Align(s.Center), s.Gap(8), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border)).
		Children(func() {
			ui.ButtonBase().
				Label("Mute").
				Style(s.Padding(3), s.Radius(4)).
				OnClick(func() {
					if m.core != nil {
						_ = m.core.ToggleMute()
					}
				}).
				Children(func() {
					ui.Dynamic(func() {
						name := "volume"
						if m.snap.Get().Muted {
							name = "volume-mute"
						}
						ui.Icon(theme.Icon(name)).Style(s.Width(14), s.Height(14))
					})
				})

			ui.Slider(volSig, 0, maxVol).
				Label("MiniPlayer Volume").
				Style(s.Grow(1)).
				OnChange(func() {
					if m.core != nil {
						_ = m.core.SetVolume(volSig.Peek())
					}
				})

			ui.Text(func() string {
				return fmt.Sprintf("%.0f%%", volSig.Get())
			}).Style(s.Width(36), s.TextAlign(s.End), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
}
