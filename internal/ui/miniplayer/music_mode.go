package miniplayer

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var (
	musicBackground = s.Hex("#0B0C12")
	musicGlassTint  = s.RGBA(255, 255, 255, .14)
	musicGlassHover = s.RGBA(255, 255, 255, .24)

	musicMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true, Pose: true, Opacity: true,
	}
	musicArtworkMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 420 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)},
		Pose:      true, Opacity: true,
	}
	musicArtworkHeroTransition = &ui.Transition{
		Match:     "music-artwork",
		Animation: ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 426, Damping: 40.6}},
		Radius:    true, Shadow: true, Opacity: true,
	}
	musicCapsuleMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true, Pose: true, Opacity: true,
	}
)

func (m *MiniPlayerWindow) toggleMusicFullscreen() {
	if w := m.Window(); w != nil && !w.IsDestroyed() {
		w.ToggleFullScreen()
	}
}

type musicLyricsPage uint8

const (
	musicLyricsDefault musicLyricsPage = iota
	musicLyricsHidden
	musicLyricsVisible
)

func (m *MiniPlayerWindow) showsLyrics() bool {
	page := m.lyricsPage.Get()
	return page == musicLyricsVisible || (page == musicLyricsDefault && m.hasVideo())
}

func (m *MiniPlayerWindow) showArtworkPage() {
	m.lyricsPage.Set(musicLyricsHidden)
	m.SetPlaylistVisible(false)
}

func (m *MiniPlayerWindow) toggleLyricsPage() {
	if m.isPlaylistVisible.Peek() {
		m.lyricsPage.Set(musicLyricsVisible)
		m.SetPlaylistVisible(false)
		return
	}
	if ui.Untrack(m.showsLyrics) {
		m.lyricsPage.Set(musicLyricsHidden)
	} else {
		m.lyricsPage.Set(musicLyricsVisible)
	}
}

func (m *MiniPlayerWindow) toggleQueuePage() {
	m.SetPlaylistVisible(!m.isPlaylistVisible.Peek())
}

func (m *MiniPlayerWindow) renderMusicMode(size ui.Reader[ui.Size]) {
	wide := ui.NewMemo(func() bool {
		v := size.Get()
		return v.Width >= 760 && v.Height >= 430
	})
	panelVisible := ui.NewMemo(func() bool {
		return m.showsLyrics() || m.isPlaylistVisible.Get()
	})
	palette := ui.NewAsyncFunc(m.artBytes.Get,
		func(_ context.Context, artwork []byte) (musicPalette, error) {
			return paletteForArtwork(artwork), nil
		}, bytes.Equal)

	backdrop := newMusicBackdropState()

	ui.Column().Label(i18n.T("mini.windowTitle")).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), s.Background(musicBackground),
	).Children(func() {
		// Full-bleed animated OKLab 7x11 MeshGradient backdrop matching NeoMusic NowPlayingArtworkBackdrop.
		ui.Box().IgnoreInput(true).Style(
			s.Position(s.Absolute), s.Insets(0),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			pal := defaultMusicPalette
			isReal := false
			if palette.Err() == nil && !ui.IsPending(func() {
				pal = palette.Get()
				isReal = len(m.artBytes.Get()) > 0
			}) {
			}
			playing := m.snap.Get().State == model.StatePlaying
			showsLyrics := m.showsLyrics() && !m.isPlaylistVisible.Get()
			backdrop.paint(p, r, pal, isReal, showsLyrics, playing)
		})

		m.renderMusicTitlebar(wide)

		ui.Dynamic(func() {
			if wide.Get() {
				m.renderWideMusicLayout(size, wide, panelVisible)
			} else {
				m.renderPortraitMusicLayout(size, wide, panelVisible)
			}
		})
	})
}

func (m *MiniPlayerWindow) renderMusicTitlebar(wide ui.Reader[bool]) {
	chromeOpacity := func() float32 {
		if m.isHovered.Get() {
			return 1
		}
		return 0
	}
	ui.Row().DragWindow().Style(
		s.Height(34), s.Width(s.Fill), s.NoShrink(true),
		s.Align(s.Center), s.Padding(0, 14), s.Gap(4),
	).Children(func() {
		ui.Row().Style(
			s.Align(s.Center), s.Gap(4), s.NoShrink(true),
			s.Opacity(chromeOpacity), ui.Animate(musicMotion),
		).Children(func() {
			m.musicChromeIcon(func() *ui.SVG { return miniIcon("close") }, i18n.T("mini.close"), 28, 13, nil, m.Close)
			m.musicChromeIcon(func() *ui.SVG { return miniIcon("chevron-left") }, i18n.T("mini.returnToMain"), 28, 17, nil, m.returnToMainWindow)
		})
		ui.Box().PassThrough(true).Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			// Apple Music top dismissal grabber pill.
			ui.ButtonBase().Label(i18n.T("mini.returnToMain")).Tooltip(i18n.T("mini.returnToMain")).
				OnClick(m.returnToMainWindow).
				Style(
					s.Width(func() float32 {
						if wide.Get() {
							return 48
						}
						return 54
					}),
					s.Height(4), s.Radius(2),
					s.Background(s.RGBA(255, 255, 255, .32)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, .64))),
					s.Cursor(s.CursorPointer), ui.Animate(musicMotion),
				)
		})
		ui.Row().Style(
			s.Align(s.Center), s.Gap(4), s.NoShrink(true),
			s.Opacity(chromeOpacity), ui.Animate(musicMotion),
		).Children(func() {
			m.musicChromeIcon(func() *ui.SVG { return miniIcon("pin") }, i18n.T("mini.toggleAlwaysOnTop"), 28, 14, m.alwaysOnTop.Get, m.ToggleAlwaysOnTop)
			m.musicChromeIcon(func() *ui.SVG { return miniIcon("fullscreen") }, i18n.T("mini.fullscreen"), 28, 14, nil, m.toggleMusicFullscreen)
		})
	})
}

// renderWideMusicLayout implements Apple Music's iPad/macOS split stage (matching ipad-lyrics-landscape.jpg):
// centered single column on artwork page, balanced 2-column split when Lyrics or Queue is active,
// and a clean bottom corner bar.
func (m *MiniPlayerWindow) renderWideMusicLayout(size ui.Reader[ui.Size], wide, panelVisible ui.Reader[bool]) {
	artSide := ui.NewMemo(func() float32 {
		v := size.Get()
		hasPanel := panelVisible.Get()
		maxHeightFit := max(140, v.Height-315)
		if hasPanel {
			return min(v.Height*0.47, v.Width*0.35, maxHeightFit, 480)
		}
		return min(v.Height*0.50, v.Width*0.44, maxHeightFit, 500)
	})
	colWidth := ui.NewMemo(func() float32 {
		return max(280, artSide.Get())
	})
	hasStage := ui.NewMemo(func() bool {
		return m.showsArtworkStage() && artSide.Get() > 0
	})

	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.MaxWidth(1680), s.Grow(1), s.MinHeight(0),
			s.AlignSelf(s.Center), s.Align(s.Stretch), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				w := size.Get().Width
				hPad := min(110, max(28, w*0.055))
				gap := float32(0)
				if panelVisible.Get() {
					gap = min(96, max(36, w*0.055))
				}
				return s.Of(s.Padding(4, hPad, 6, hPad), s.Gap(gap))
			}),
		).Children(func() {
			// Left Column: Artwork + Track Meta + Progress + 5-btn Transport + Volume
			ui.Column().Label("MiniPlayer Control Deck").Style(
				s.Width(colWidth.Get), s.NoShrink(true),
				s.Align(s.Stretch), s.Justify(s.Center), s.Gap(14),
			).Children(func() {
				ui.Show(hasStage.Get, func() {
					m.renderWideArtworkStage(artSide)
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Show(func() bool { return !hasStage.Get() }, m.renderCompactCoverThumb)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(func() string { return m.displayTitle(m.snap.Get()) }).Style(
							s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
							s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)),
						)
						ui.Show(func() bool { return m.displaySubtitle(m.snap.Get()) != "" }, func() {
							ui.Text(func() string { return m.displaySubtitle(m.snap.Get()) }).Style(
								s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
								s.FontSize(15), s.FontWeight(s.Medium), s.TextColor(s.RGBA(255, 255, 255, .62)),
							)
						})
					})
					m.renderControlPlugins(func(icon func() *ui.SVG, label string, click func()) {
						m.musicGhostButton(icon, label, 32, 16, nil, click)
					})
					m.renderMusicEllipsisMenu()
				})

				m.renderAppleProgressControl(true)
				m.renderAppleTransport(true)
				m.renderAppleVolumeControl()
				ui.Box().Style(s.Width(s.Fill), s.MaxHeight(64), s.Overflow(s.Scroll)).Children(m.renderPluginStrip)
			})

			// Right Column: Resident Lyrics or Queue Panel
			ui.Show(panelVisible.Get, func() {
				ui.Column().Style(
					s.Width(0), s.Grow(1), s.MaxWidth(720), s.MinWidth(280), s.MinHeight(0),
					s.Overflow(s.Clip), s.Padding(8, 0, 8, 0),
				).Children(func() {
					ui.Show(m.isPlaylistVisible.Get, func() { m.renderMusicQueue(true) }, func() { m.renderMusicText(wide) })
				})
			})
		})

		m.renderWideBottomBar()
	})
}

func (m *MiniPlayerWindow) renderWideArtworkStage(artSide ui.Reader[float32]) {
	ui.Box().Style(
		s.Width(artSide.Get), s.Height(artSide.Get), s.AlignSelf(s.Center),
		s.Radius(14), s.NoShrink(true),
		s.Origin(0.5, 0.5), ui.Animate(musicArtworkMotion),
		s.Scale(func() float32 {
			if m.snap.Get().State == model.StatePlaying {
				return 1
			}
			return 0.92
		}),
		s.Shadow(func() s.BoxShadow {
			if m.snap.Get().State == model.StatePlaying {
				return s.BoxShadow{Y: 16, Blur: 38, Color: s.RGBA(0, 0, 0, .36)}
			}
			return s.BoxShadow{Y: 8, Blur: 18, Color: s.RGBA(0, 0, 0, .20)}
		}),
	).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(14), s.Overflow(s.Clip)).Children(func() {
			m.renderMusicArtwork()
			m.renderArtworkPluginOverlay()
		})
	})
}

// renderPortraitMusicLayout implements Apple Music's Portrait / Narrow UI
// (matching player.jpg for Artwork Page and synced-lyrics.jpg / ipad-lyrics-portrait.jpg for Lyrics & Queue).
func (m *MiniPlayerWindow) renderPortraitMusicLayout(size ui.Reader[ui.Size], wide, panelVisible ui.Reader[bool]) {
	showVolume := ui.NewMemo(func() bool {
		return size.Get().Height >= 540
	})
	showBottomBar := ui.NewMemo(func() bool {
		return size.Get().Height >= 310
	})
	portraitArtSide := ui.NewMemo(func() float32 {
		v := size.Get()
		reserved := float32(280)
		if !showVolume.Get() {
			reserved -= 40
		}
		if !showBottomBar.Get() {
			reserved -= 46
		}
		availH := v.Height - reserved
		if availH < 100 {
			return 0
		}
		availW := max(100, v.Width-56)
		return min(availW, availH, 380)
	})
	hasStage := ui.NewMemo(func() bool {
		return m.showsArtworkStage() && portraitArtSide.Get() > 0
	})

	ui.Column().Style(
		s.Width(s.Fill), s.MaxWidth(480), s.Grow(1), s.MinHeight(0),
		s.AlignSelf(s.Center),
		s.Padding(0, 20, 8, 20), s.Gap(8),
	).Children(func() {
		// Upper Stage: either Full Artwork Page (when !panelVisible) OR Compact Song Header + Lyrics/Queue.
		ui.Show(panelVisible.Get, func() {
			// 1. Compact Song Header (54x54 matched-geometry artwork + title + artist + ellipsis).
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Padding(2, 0, 4, 0), s.NoShrink(true)).Children(func() {
				m.renderPortraitHeaderThumbnail()
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(func() string { return m.displayTitle(m.snap.Get()) }).Style(
						s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
						s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)),
					)
					ui.Show(func() bool { return m.displaySubtitle(m.snap.Get()) != "" }, func() {
						ui.Text(func() string { return m.displaySubtitle(m.snap.Get()) }).Style(
							s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
							s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(s.RGBA(255, 255, 255, .62)),
						)
					})
				})
				m.renderControlPlugins(func(icon func() *ui.SVG, label string, click func()) {
					m.musicGhostButton(icon, label, 30, 15, nil, click)
				})
				m.renderMusicEllipsisMenu()
			})

			// 2. Lyrics or Queue Drawer filling the middle stage.
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
				ui.Show(m.isPlaylistVisible.Get, func() { m.renderMusicQueue(false) }, func() { m.renderMusicText(wide) })
			})
		}, func() {
			// Portrait Artwork Page (player.jpg): centered square artwork + track title/artist/actions.
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(16)).Children(func() {
				ui.Show(hasStage.Get, func() {
					ui.Box().Style(
						s.Width(portraitArtSide.Get), s.Height(portraitArtSide.Get),
						s.Radius(14), s.NoShrink(true),
						s.Origin(0.5, 0.5), ui.Animate(musicArtworkHeroTransition),
						s.Scale(func() float32 {
							if m.snap.Get().State == model.StatePlaying {
								return 1
							}
							return 0.86
						}),
						s.Shadow(func() s.BoxShadow {
							if m.snap.Get().State == model.StatePlaying {
								return s.BoxShadow{Y: 16, Blur: 36, Color: s.RGBA(0, 0, 0, .36)}
							}
							return s.BoxShadow{Y: 8, Blur: 18, Color: s.RGBA(0, 0, 0, .20)}
						}),
					).Children(func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(14), s.Overflow(s.Clip)).Children(func() {
							m.renderMusicArtwork()
							m.renderArtworkPluginOverlay()
						})
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Show(func() bool { return !hasStage.Get() }, m.renderCompactCoverThumb)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(func() string { return m.displayTitle(m.snap.Get()) }).Style(
							s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
							s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)),
						)
						ui.Show(func() bool { return m.displaySubtitle(m.snap.Get()) != "" }, func() {
							ui.Text(func() string { return m.displaySubtitle(m.snap.Get()) }).Style(
								s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
								s.FontSize(16), s.FontWeight(s.Medium), s.TextColor(s.RGBA(255, 255, 255, .62)),
							)
						})
					})
					m.renderControlPlugins(func(icon func() *ui.SVG, label string, click func()) {
						m.musicGhostButton(icon, label, 32, 16, nil, click)
					})
					m.renderMusicEllipsisMenu()
				})
			})
		})

		// Persistent Bottom Controls (Progress + Transport + Volume + Page Selector).
		ui.Column().Label("MiniPlayer Control Deck").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Align(s.Stretch), s.Gap(8),
		).Children(func() {
			m.renderAppleProgressControl(false)
			m.renderAppleTransport(false)
			ui.Show(showVolume.Get, m.renderAppleVolumeControl)
			ui.Box().Style(s.Width(s.Fill), s.MaxHeight(64), s.Overflow(s.Scroll)).Children(m.renderPluginStrip)
			ui.Show(showBottomBar.Get, m.renderPortraitBottomBar)
		})
	})
}

func (m *MiniPlayerWindow) renderPortraitHeaderThumbnail() {
	ui.ButtonBase().
		Label(i18n.T("mini.albumArtwork")).
		Tooltip(i18n.T("mini.albumArtwork")).
		OnClick(m.showArtworkPage).
		Style(
			s.Width(54), s.Height(54), s.Radius(8), s.NoShrink(true),
			s.Overflow(s.Clip), s.Cursor(s.CursorPointer),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, .28)}),
			s.Pressed(s.Scale(0.94)), ui.Animate(musicArtworkHeroTransition),
		).Children(func() {
		m.renderMusicArtwork()
	})
}

func (m *MiniPlayerWindow) renderMusicArtwork() {
	content := ui.NewMemo(func() int {
		snapshot := m.snap.Get()
		if m.core != nil && (snapshot.IsAudioOnly == model.MediaNotAudio || (m.artworkSig.Get() == nil && hasAlbumArtTrack(snapshot))) {
			return 1
		}
		if m.artworkSig.Get() != nil {
			return 2
		}
		return 0
	})
	ui.Dynamic(func() {
		switch content.Get() {
		case 1:
			if vp := m.core.VideoPlayer(); vp != nil {
				ui.Video(vp).Fit(ui.Contain).Label("MiniPlayer Video").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#08090E")))
				return
			}
		case 2:
			ui.Image(m.artworkSig).Fit(ui.Cover).Label(i18n.T("mini.albumArtwork")).Style(s.Width(s.Fill), s.Height(s.Fill))
			return
		}
		ui.Column().Label(i18n.T("mini.albumArtwork")).Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
			ui.GradientFill(ui.LinearGradient{Angle: 140, From: s.RGBA(255, 255, 255, .14), To: s.RGBA(255, 255, 255, .05), Oklab: true}),
		).Children(func() {
			ui.Icon(miniIcon("music")).Style(s.Width(44), s.Height(44), s.TextColor(s.RGBA(255, 255, 255, .48)))
		})
	})
}

func (m *MiniPlayerWindow) renderAppleProgressControl(wide bool) {
	ui.Show(func() bool { return m.snap.Get().CanSeek() }, func() {
		posSig := ui.NewSignal(m.snap.Peek().Position)
		ui.Watch(func() float64 { return m.snap.Get().Position }, func(pos, _ float64) {
			posSig.Set(pos)
		})
		hovered := ui.NewSignal(false)
		dragging := ui.NewSignal(false)
		durFn := func() float64 {
			d := m.snap.Get().Duration
			if d <= 0 {
				return 1
			}
			return d
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
			var sliderEl ui.Element
			sliderEl = ui.SliderBase(posSig, 0.0, durFn).
				Label(i18n.T("mini.playbackProgress")).
				Style(s.Width(s.Fill), s.Height(18), s.Cursor(s.CursorPointer)).
				OnHover(func(in bool) {
					hovered.Set(in)
					sliderEl.Repaint()
				}).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button == 0 {
							dragging.Set(true)
							sliderEl.Repaint()
						}
					case ui.PointerRelease, ui.PointerCancel:
						dragging.Set(false)
						sliderEl.Repaint()
					}
				}).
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
					active := hovered.Get() || dragging.Get()
					trackH := float32(7)
					if active {
						trackH = 11
					}
					trackY := r.Y + (r.H-trackH)/2
					trackR := trackH / 2
					p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}, s.RGBA(255, 255, 255, .20), trackR)
					if fillW := r.W * ratio; fillW > 0 {
						fillAlpha := float32(0.58)
						if active {
							fillAlpha = 0.90
						}
						p.Clip(ui.Rect{X: r.X, Y: trackY, W: fillW, H: trackH}, trackR, func() {
							p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}, s.RGBA(255, 255, 255, fillAlpha), trackR)
						})
					}
				}).
				OnChange(func() {
					if m.core != nil {
						_ = m.core.SeekFromSlider(posSig.Peek())
					}
				})

			// Time labels + centered Apple Music Audio Quality pill.
			ui.Row().Style(s.Width(s.Fill), s.Height(18), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				timeColor := func() s.Color {
					if hovered.Get() || dragging.Get() {
						return s.RGBA(255, 255, 255, .88)
					}
					return s.RGBA(255, 255, 255, .44)
				}
				ui.Text(func() string {
					sn := m.snap.Get()
					return formatMiniTime(sn.Position, sn.Duration >= 3600)
				}).Style(
					s.MinWidth(40), s.NoShrink(true),
					s.Font("monospace"), s.FontSize(11.5), s.FontWeight(s.Medium), s.FontFeatures("tnum"),
					s.TextColor(timeColor),
				)

				m.renderAudioQualityPill(wide)

				ui.ButtonBase().
					Label(i18n.T("mini.toggleRemainingTime")).
					Tooltip(i18n.T("mini.toggleRemainingTime")).
					Style(s.MinWidth(40), s.NoShrink(true), s.Cursor(s.CursorPointer), s.TextColor(timeColor), s.Hover(s.TextColor(s.RGBA(255, 255, 255, .90)))).
					OnClick(m.ToggleRemainingTime).
					Children(func() {
						ui.Text(func() string {
							sn := m.snap.Get()
							incH := sn.Duration >= 3600
							if m.showRemainingTime.Get() {
								rem := sn.Remaining
								if rem <= 0 && sn.Duration > sn.Position {
									rem = sn.Duration - sn.Position
								}
								return "-" + formatMiniTime(rem, incH)
							}
							return formatMiniTime(sn.Duration, incH)
						}).Style(s.TextAlign(s.End), s.Font("monospace"), s.FontSize(11.5), s.FontWeight(s.Medium), s.FontFeatures("tnum"))
					})
			})
		})
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				if m.snap.Get().Live {
					return i18n.T("welcome.card.live")
				}
				return i18n.T("osc.network.title")
			}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.RGBA(255, 255, 255, .64)))
			m.renderAudioQualityPill(wide)
		})
	})
}

func (m *MiniPlayerWindow) renderAudioQualityPill(wide bool) {
	_ = wide
	ui.Show(func() bool {
		return resolveMusicAudioQuality(m.snap.Get()).kind != qualityNone
	}, func() {
		q := ui.NewMemo(func() musicAudioQuality {
			return resolveMusicAudioQuality(m.snap.Get())
		})
		btn := ui.ButtonBase().
			Label(func() string { return q.Get().badge }).
			Tooltip(func() string { return q.Get().detail }).
			Style(
				s.Padding(2, 6), s.Radius(4), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.Center), s.Gap(4),
				s.Background(s.RGBA(255, 255, 255, .11)),
				s.Hover(s.Background(s.RGBA(255, 255, 255, .18))),
				s.Cursor(s.CursorPointer), ui.Animate(musicCapsuleMotion),
			)
		btn.Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Box().Style(s.Width(13), s.Height(10)).Draw(func(p *ui.Painter, r ui.Rect) {
					kind := q.Get().kind
					var heights []float32
					switch kind {
					case qualityHiRes:
						heights = []float32{0.25, 0.55, 0.85, 1.0, 0.55, 0.88, 0.45}
					case qualityLossless:
						heights = []float32{0.30, 0.65, 1.0, 0.48, 0.82, 0.35}
					case qualityHigh:
						heights = []float32{0.36, 0.72, 1.0, 0.72, 0.36}
					default:
						heights = []float32{0.44, 0.85, 0.58}
					}
					barW := float32(1.4)
					gap := float32(1.1)
					totalW := float32(len(heights))*barW + float32(len(heights)-1)*gap
					x := r.X + (r.W-totalW)/2
					col := s.RGBA(255, 255, 255, .58)
					for _, hFrac := range heights {
						bh := max(barW, hFrac*r.H)
						by := r.Y + (r.H-bh)/2
						p.Fill(ui.Rect{X: x, Y: by, W: barW, H: bh}, col, barW/2)
						x += barW + gap
					}
				})
				ui.Text(func() string { return q.Get().badge }).Style(
					s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(s.RGBA(255, 255, 255, .56)),
				)
			})
		})
		attachMusicMenu(btn, 240, s.Start, func(menu *studio.MenuBuilder) {
			ui.DynamicOn(func() string { return q.Get().detail }, func(detail string) {
				if detail != "" {
					menu.Item(detail, false, nil).Disabled(true)
				}
			})
		})
	})
}

func (m *MiniPlayerWindow) renderAppleTransport(wide bool) {
	if wide {
		ui.Row().Style(s.Width(s.Fill), s.Height(52), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			m.musicModeToggleButton(
				func() *ui.SVG { return miniIcon("shuffle") },
				i18n.T("keybind.cmd.playlist-shuffle"),
				36, 17,
				func() bool { return m.snap.Get().Shuffle },
				m.playbackAction((*player.Core).ToggleShuffle),
			)
			m.musicTransportGlyph(func() *ui.SVG { return appleMusicIcon("prev") }, i18n.T("mini.previousTrack"), 44, 28, 20,
				m.playbackAction((*player.Core).PlaylistPrev))
			m.musicPlayPauseButton(52, 30)
			m.musicTransportGlyph(func() *ui.SVG { return appleMusicIcon("next") }, i18n.T("mini.nextTrack"), 44, 28, 20,
				m.playbackAction((*player.Core).PlaylistNext))

			repeat := m.musicModeToggleButton(
				func() *ui.SVG {
					if m.snap.Get().FileLoop {
						return appleMusicIcon("repeat-one")
					}
					return miniIcon("loop")
				},
				i18n.T("mini.repeat"),
				36, 17,
				func() bool { sn := m.snap.Get(); return sn.FileLoop || sn.PlaylistLoop },
				nil,
			)
			m.attachMusicRepeatMenu(repeat)
		})
		return
	}

	// Portrait Apple Music Transport: Prev · Play/Pause · Next (matching player.jpg).
	ui.Row().Style(s.Width(s.Fill), s.MaxWidth(320), s.AlignSelf(s.Center), s.Height(58), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		m.musicTransportGlyph(func() *ui.SVG { return appleMusicIcon("prev") }, i18n.T("mini.previousTrack"), 52, 34, 24,
			m.playbackAction((*player.Core).PlaylistPrev))
		m.musicPlayPauseButton(60, 36)
		m.musicTransportGlyph(func() *ui.SVG { return appleMusicIcon("next") }, i18n.T("mini.nextTrack"), 52, 34, 24,
			m.playbackAction((*player.Core).PlaylistNext))
	})
}

func (m *MiniPlayerWindow) musicPlayPauseButton(hitSide, glyphSide float32) {
	ui.ButtonBase().Label(i18n.T("osc.playOrPause")).Tooltip(i18n.T("mini.playPauseTooltip")).
		OnClick(m.playbackAction((*player.Core).TogglePause)).
		Style(
			s.Width(hitSide), s.Height(hitSide), s.NoShrink(true), s.Radius(hitSide/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(s.Transparent), s.TextColor(s.RGB(255, 255, 255)),
			s.Hover(s.Background(s.RGBA(255, 255, 255, .12))),
			s.Pressed(s.Scale(0.88), s.Background(s.RGBA(255, 255, 255, .18))),
			s.Cursor(s.CursorPointer), ui.Animate(musicMotion),
		).Children(func() {
		ui.Icon(func() *ui.SVG {
			if m.snap.Get().State == model.StatePlaying {
				return appleMusicIcon("pause")
			}
			return appleMusicIcon("play")
		}).Style(s.Width(glyphSide), s.Height(glyphSide), s.Dynamic(func() s.Attr {
			if m.snap.Get().State != model.StatePlaying {
				return s.X(1.5)
			}
			return s.X(0)
		}))
	})
}

func (m *MiniPlayerWindow) musicTransportGlyph(icon func() *ui.SVG, label string, hitSide, glyphW, glyphH float32, click func()) {
	ui.ButtonBase().Label(label).Tooltip(label).
		OnClick(click).
		Style(
			s.Width(hitSide), s.Height(hitSide), s.NoShrink(true), s.Radius(hitSide/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(s.Transparent), s.TextColor(s.RGB(255, 255, 255)),
			s.Hover(s.Background(s.RGBA(255, 255, 255, .12))),
			s.Pressed(s.Scale(0.88), s.Background(s.RGBA(255, 255, 255, .18))),
			s.Cursor(s.CursorPointer), ui.Animate(musicMotion),
		).Children(func() {
		ui.Icon(icon).Style(s.Width(glyphW), s.Height(glyphH))
	})
}

func (m *MiniPlayerWindow) renderAppleVolumeControl() {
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
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(false)

	ui.Row().Label(i18n.T("mini.volume")).Style(
		s.Width(s.Fill), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Gap(10),
	).Children(func() {
		iconColor := func() s.Color {
			if hovered.Get() || dragging.Get() {
				return s.RGBA(255, 255, 255, .92)
			}
			return s.RGBA(255, 255, 255, .52)
		}
		ui.ButtonBase().Label(i18n.T("mini.mute")).Tooltip(i18n.T("mini.mute")).
			OnClick(m.playbackAction((*player.Core).ToggleMute)).
			Style(s.Width(22), s.Height(22), s.Radius(11), s.Align(s.Center), s.Justify(s.Center),
				s.TextColor(iconColor), s.Hover(s.TextColor(s.RGB(255, 255, 255))),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Icon(func() *ui.SVG {
				if m.snap.Get().Muted || m.snap.Get().Volume <= 0 {
					return appleMusicIcon("speaker-mute")
				}
				return appleMusicIcon("speaker-low")
			}).Style(s.Width(13), s.Height(13))
		})

		var volEl ui.Element
		volEl = ui.SliderBase(volSig, 0, maxVol).
			Label(i18n.T("mini.volumeSlider")).
			Style(s.Grow(1), s.Height(18), s.Cursor(s.CursorPointer)).
			OnHover(func(in bool) {
				hovered.Set(in)
				volEl.Repaint()
			}).
			OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button == 0 {
						dragging.Set(true)
						volEl.Repaint()
					}
				case ui.PointerRelease, ui.PointerCancel:
					dragging.Set(false)
					volEl.Repaint()
				}
			}).
			Draw(func(p *ui.Painter, r ui.Rect) {
				vol := volSig.Get()
				ratio := float32(0)
				if maxVol > 0 {
					ratio = float32(vol / maxVol)
					if ratio < 0 {
						ratio = 0
					} else if ratio > 1 {
						ratio = 1
					}
				}
				active := hovered.Get() || dragging.Get()
				trackH := float32(7)
				if active {
					trackH = 11
				}
				trackY := r.Y + (r.H-trackH)/2
				trackR := trackH / 2
				p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}, s.RGBA(255, 255, 255, .20), trackR)
				if fillW := r.W * ratio; fillW > 0 {
					alpha := float32(0.58)
					if active {
						alpha = 0.90
					}
					p.Clip(ui.Rect{X: r.X, Y: trackY, W: fillW, H: trackH}, trackR, func() {
						p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}, s.RGBA(255, 255, 255, alpha), trackR)
					})
				}
			}).
			OnChange(func() {
				if m.core != nil {
					_ = m.core.SetVolume(volSig.Peek())
				}
			})

		ui.ButtonBase().Label(i18n.T("mini.volume")).
			OnClick(func() {
				if m.core != nil {
					_ = m.core.SetVolume(maxVol)
				}
			}).
			Style(s.Width(22), s.Height(22), s.Radius(11), s.Align(s.Center), s.Justify(s.Center),
				s.TextColor(iconColor), s.Hover(s.TextColor(s.RGB(255, 255, 255))),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Icon(appleMusicIcon("speaker-high")).Style(s.Width(17), s.Height(14))
		})
	})
}

func (m *MiniPlayerWindow) renderWideBottomBar() {
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.MaxHeight(72), s.Overflow(s.Scroll)).Children(m.renderPluginStrip)
		ui.Row().Style(
			s.Width(s.Fill), s.Height(48), s.Padding(0, 28, 8, 28),
			s.Align(s.Center), s.Justify(s.End), s.Gap(10),
		).Children(m.renderMusicPageButtons)
	})
}

func (m *MiniPlayerWindow) renderPortraitBottomBar() {
	ui.Row().Style(
		s.Width(s.Fill), s.MaxWidth(320), s.AlignSelf(s.Center), s.Height(44),
		s.Align(s.Center), s.Justify(s.SpaceBetween),
	).Children(m.renderMusicPageButtons)
}

func (m *MiniPlayerWindow) renderMusicPageButtons() {
	lyricsActive := func() bool { return !m.isPlaylistVisible.Get() && m.showsLyrics() }
	m.renderApplePageButton(
		func() *ui.SVG {
			if lyricsActive() {
				return appleMusicIcon("lyrics-fill")
			}
			return appleMusicIcon("lyrics")
		},
		i18n.T("mini.lyrics"), lyricsActive, false, m.toggleLyricsPage,
	)
	m.renderApplePageButton(
		func() *ui.SVG { return appleMusicIcon("queue") },
		i18n.T("sidebar.playlist"), m.isPlaylistVisible.Get, true, m.toggleQueuePage,
	)
}

func (m *MiniPlayerWindow) renderApplePageButton(icon func() *ui.SVG, label string, active func() bool, queueBadge bool, click func()) {
	btn := ui.ButtonBase().Label(label).Tooltip(label).OnClick(click).Style(
		s.Width(40), s.Height(40), s.Radius(20), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Pressed(s.Scale(0.92)), ui.Animate(musicMotion),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, .86)),
					s.TextColor(s.Hex("#181920")),
					s.Hover(s.Background(s.RGBA(255, 255, 255, .95))),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(s.RGBA(255, 255, 255, .56)),
				s.Hover(s.Background(s.RGBA(255, 255, 255, .14)), s.TextColor(s.RGBA(255, 255, 255, .92))),
			)
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(20), s.Height(20))
		if queueBadge {
			ui.Show(func() bool {
				sn := m.snap.Get()
				return !active() && (sn.FileLoop || sn.PlaylistLoop || sn.Shuffle)
			}, func() {
				ui.Box().PassThrough(true).Style(
					s.Position(s.Absolute), s.Top(2), s.Right(1),
					s.Width(15), s.Height(15), s.Radius(7.5),
					s.Align(s.Center), s.Justify(s.Center),
					s.Background(s.RGBA(255, 255, 255, .24)),
				).Children(func() {
					ui.Icon(func() *ui.SVG {
						sn := m.snap.Get()
						if sn.FileLoop {
							return appleMusicIcon("repeat-one")
						}
						if sn.PlaylistLoop {
							return miniIcon("loop")
						}
						return miniIcon("shuffle")
					}).Style(s.Width(9), s.Height(9), s.TextColor(s.RGBA(255, 255, 255, .92)))
				})
			})
		}
	})
	if active != nil {
		btn.AccessSelected(active)
	}
}

// renderMusicQueue renders an Apple Music-styled Playing Next queue view.
func (m *MiniPlayerWindow) renderMusicQueue(wide bool) {
	var covers components.BitmapRefs
	fadeBlack := s.RGB(0, 0, 0)
	edgeFade := ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: s.Transparent, At: 0},
			{Color: fadeBlack, At: 0.03},
			{Color: fadeBlack, At: 0.90},
			{Color: s.Transparent, At: 1},
		},
	}

	ui.Column().Label("MiniPlayer Playlist Drawer").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Gap(10)).Children(func() {
		// Header: "Playing Next" + Shuffle/Repeat pills (in portrait where transport shows 3 buttons).
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(4, 12, 0, 12), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(i18n.T("mini.upNext")).Style(
				s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)),
			)
			if !wide {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					m.queueModePill(
						func() *ui.SVG { return miniIcon("shuffle") },
						i18n.T("keybind.cmd.playlist-shuffle"),
						func() bool { return m.snap.Get().Shuffle },
						m.playbackAction((*player.Core).ToggleShuffle),
					)
					rep := m.queueModePill(
						func() *ui.SVG {
							if m.snap.Get().FileLoop {
								return appleMusicIcon("repeat-one")
							}
							return miniIcon("loop")
						},
						i18n.T("mini.repeat"),
						func() bool { sn := m.snap.Get(); return sn.FileLoop || sn.PlaylistLoop },
						nil,
					)
					m.attachMusicRepeatMenu(rep)
				})
			}
		})

		type queueEntry struct {
			idx  int
			key  string
			item model.PlaylistItem
		}
		entries := ui.NewMemoFunc(func() []queueEntry {
			items := m.snap.Get().Playlist
			out := make([]queueEntry, len(items))
			for i, it := range items {
				out[i] = queueEntry{idx: i, key: fmt.Sprintf("%d:%s", i, it.Filename), item: it}
			}
			return out
		}, func(a, b []queueEntry) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].key != b[i].key || a[i].item.Title != b[i].item.Title ||
					a[i].item.Artist != b[i].item.Artist || a[i].item.IsCurrent != b[i].item.IsCurrent ||
					a[i].item.ArtworkKey != b[i].item.ArtworkKey {
					return false
				}
			}
			return true
		})

		ui.Show(func() bool { return len(entries.Get()) > 0 }, func() {
			list := ui.List(entries.Get, func(e queueEntry) string { return e.key }, func(e queueEntry, _ ui.ListRow) {
				m.renderAppleQueueRow(e.idx, e.item, e.key, &covers)
			}).EstimatedRowHeight(64).Overscan(6).Label(i18n.T("sidebar.playlist"))
			list.Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(0, 4)).Mask(ui.Mask{Image: edgeFade})
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(20)).Children(func() {
				ui.Text(i18n.T("mini.noMediaPlaying")).Style(s.FontSize(14), s.TextColor(s.RGBA(255, 255, 255, .56)))
			})
		})
	})
}

func (m *MiniPlayerWindow) renderAppleQueueRow(idx int, item model.PlaylistItem, rowKey string, covers *components.BitmapRefs) {
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = filepath.Base(item.Filename)
	}
	subtitle := strings.TrimSpace(item.Artist)
	if item.Duration > 0 {
		dur := formatMiniTime(item.Duration, item.Duration >= 3600)
		if subtitle != "" {
			subtitle += " · " + dur
		} else {
			subtitle = dur
		}
	}

	loader := m.currentPosterLoader()
	var resolved *ui.Bitmap
	if loader != nil {
		resolved, _ = loader.PeekItem(item)
	}
	initial := resolved
	if initial == nil {
		initial = covers.Get(rowKey)
	} else {
		covers.Remember(rowKey, initial)
	}
	coverBmp := ui.NewSignal(initial)
	if resolved == nil && loader != nil {
		view := ui.Current()
		ctx, cancel := context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		loader.RequestItem(ctx, item, m.artBytes.Peek(), func(bmp *ui.Bitmap) {
			if bmp == nil || ctx.Err() != nil {
				return
			}
			view.Post(func() {
				if ctx.Err() == nil {
					covers.Remember(rowKey, bmp)
					coverBmp.Set(bmp)
				}
			})
		})
	}

	isCurrent := func() bool {
		sn := m.snap.Get()
		return item.IsCurrent || (sn.CurrentPlaylistIndex == idx && idx >= 0)
	}

	ui.ButtonBase().Label(title).OnClick(func() {
		if m.core != nil {
			_ = m.core.PlayPlaylistIndex(idx)
		}
	}).Style(
		s.Width(s.Fill), s.Padding(8, 10), s.Radius(12), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if isCurrent() {
				return s.Of(s.Background(s.RGBA(255, 255, 255, .14)), s.Hover(s.Background(s.RGBA(255, 255, 255, .20))))
			}
			return s.Of(s.Background(s.Transparent), s.Hover(s.Background(s.RGBA(255, 255, 255, .10))))
		}),
		s.Pressed(s.Scale(0.985)), ui.Animate(musicMotion),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Box().Label("Playlist Item Cover").Style(
				s.Width(48), s.Height(48), s.Radius(6), s.NoShrink(true),
				s.Overflow(s.Clip), s.Background(s.RGBA(255, 255, 255, .10)),
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Dynamic(func() {
					if bmp := coverBmp.Get(); bmp != nil {
						ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
						return
					}
					if isCurrent() && m.artworkSig.Get() != nil {
						ui.Image(m.artworkSig).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
						return
					}
					ui.Icon(miniIcon("music")).Style(s.Width(20), s.Height(20), s.TextColor(s.RGBA(255, 255, 255, .44)))
				})
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(
					s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
					s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)),
				)
				if subtitle != "" {
					ui.Text(subtitle).Style(
						s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
						s.FontSize(13), s.TextColor(s.RGBA(255, 255, 255, .58)),
					)
				}
			})
			ui.Show(isCurrent, func() {
				ui.Box().Style(s.Width(14), s.Height(12), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
					bars := [3]float32{0.55, 1.0, 0.72}
					bw := float32(2.4)
					gap := float32(2)
					x := r.X + (r.W-(3*bw+2*gap))/2
					for _, h := range bars {
						bh := h * r.H
						p.Fill(ui.Rect{X: x, Y: r.Y + r.H - bh, W: bw, H: bh}, s.RGBA(255, 255, 255, .86), bw/2)
						x += bw + gap
					}
				})
			})
		})
	})
}

func (m *MiniPlayerWindow) queueModePill(icon func() *ui.SVG, label string, active func() bool, click func()) ui.Element {
	btn := ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(42), s.Height(30), s.Radius(15), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Pressed(s.Scale(0.94)), ui.Animate(musicMotion),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, .86)),
					s.TextColor(s.Hex("#181920")),
					s.Hover(s.Background(s.RGBA(255, 255, 255, .94))),
				)
			}
			return s.Of(
				s.Background(s.RGBA(255, 255, 255, .14)),
				s.TextColor(s.RGBA(255, 255, 255, .85)),
				s.Hover(s.Background(s.RGBA(255, 255, 255, .22))),
			)
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15))
	})
	if click != nil {
		btn.OnClick(click)
	}
	if active != nil {
		btn.AccessSelected(active)
	}
	return btn
}

func (m *MiniPlayerWindow) renderMusicEllipsisMenu() {
	btn := ui.ButtonBase().Label(i18n.T("mini.moreActions")).Tooltip(i18n.T("mini.moreActions")).Style(
		s.Width(32), s.Height(32), s.Radius(16), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(musicGlassTint), s.TextColor(s.RGB(255, 255, 255)),
		s.Hover(s.Background(musicGlassHover)), s.Pressed(s.Scale(0.92)),
		s.Cursor(s.CursorPointer), ui.Animate(musicMotion),
	).Children(func() {
		ui.Icon(appleMusicIcon("ellipsis")).Style(s.Width(17), s.Height(17))
	})
	attachMusicMenu(btn, 240, s.End, func(menu *studio.MenuBuilder) {
		m.buildMusicTextMenu(menu)
		menu.Separator()
		ui.Show(m.hasVideo, func() {
			menu.CheckItem(i18n.T("mini.toggleVideoOrArtwork"), musicMenuChecked(m.isVideoVisible.Get), m.ToggleVideo)
		})
		menu.CheckItem(i18n.T("mini.toggleAlwaysOnTop"), musicMenuChecked(m.alwaysOnTop.Get), m.ToggleAlwaysOnTop)
		menu.Item(i18n.T("mini.returnToMain"), false, m.returnToMainWindow)
	})
}

func (m *MiniPlayerWindow) musicChromeIcon(icon func() *ui.SVG, label string, side, glyph float32, active func() bool, click func()) ui.Element {
	button := ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(side), s.Height(side), s.NoShrink(true), s.Radius(side/2), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), ui.Animate(musicMotion), s.Pressed(s.Scale(.92)),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(s.Background(s.RGBA(255, 255, 255, .26)), s.TextColor(s.RGB(255, 255, 255)), s.Hover(s.Background(s.RGBA(255, 255, 255, .34))))
			}
			return s.Of(s.Background(s.Transparent), s.TextColor(s.RGBA(255, 255, 255, .64)), s.Hover(s.Background(s.RGBA(255, 255, 255, .14)), s.TextColor(s.RGB(255, 255, 255))))
		}),
	).Children(func() { ui.Icon(icon).Style(s.Width(glyph), s.Height(glyph)) })
	if click != nil {
		button.OnClick(click)
	}
	if active != nil {
		button.AccessSelected(active)
	}
	return button
}

func (m *MiniPlayerWindow) musicGhostButton(icon func() *ui.SVG, label string, side, glyph float32, active func() bool, click func()) ui.Element {
	button := ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(side), s.Height(side), s.NoShrink(true), s.Radius(side/2), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), ui.Animate(musicMotion), s.Pressed(s.Scale(.92)),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(s.Background(s.RGBA(255, 255, 255, .22)), s.TextColor(s.RGB(255, 255, 255)), s.Hover(s.Background(s.RGBA(255, 255, 255, .30))))
			}
			return s.Of(s.Background(s.Transparent), s.TextColor(s.RGBA(255, 255, 255, .60)), s.Hover(s.Background(s.RGBA(255, 255, 255, .14)), s.TextColor(s.RGB(255, 255, 255))))
		}),
	).Children(func() { ui.Icon(icon).Style(s.Width(glyph), s.Height(glyph)) })
	if click != nil {
		button.OnClick(click)
	}
	if active != nil {
		button.AccessSelected(active)
	}
	return button
}

func (m *MiniPlayerWindow) musicModeToggleButton(icon func() *ui.SVG, label string, side, glyph float32, active func() bool, click func()) ui.Element {
	button := ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(side), s.Height(side), s.NoShrink(true), s.Radius(side/2), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), ui.Animate(musicMotion), s.Pressed(s.Scale(.92)),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(s.Background(s.RGBA(255, 255, 255, .86)), s.TextColor(s.Hex("#181920")), s.Hover(s.Background(s.RGBA(255, 255, 255, .95))))
			}
			return s.Of(s.Background(s.Transparent), s.TextColor(s.RGBA(255, 255, 255, .60)), s.Hover(s.Background(s.RGBA(255, 255, 255, .14)), s.TextColor(s.RGB(255, 255, 255))))
		}),
	).Children(func() { ui.Icon(icon).Style(s.Width(glyph), s.Height(glyph)) })
	if click != nil {
		button.OnClick(click)
	}
	if active != nil {
		button.AccessSelected(active)
	}
	return button
}

func (m *MiniPlayerWindow) setMusicRepeat(file, playlist bool) {
	if m.core == nil {
		return
	}
	sn := m.core.Info.Snapshot()
	if sn.FileLoop != file {
		_ = m.core.ToggleFileLoop()
	}
	if sn.PlaylistLoop != playlist {
		_ = m.core.TogglePlaylistLoop()
	}
}

func (m *MiniPlayerWindow) playbackAction(action func(*player.Core) error) func() {
	return func() {
		if m.core != nil {
			_ = action(m.core)
		}
	}
}

func attachMusicMenu(trigger ui.Element, width float32, align s.Alignment, build func(*studio.MenuBuilder)) {
	studio.AttachMenu(trigger, ui.NewSignal(false), "", width, func() studio.Colors {
		return studio.DarkColors
	}, build, ui.Placement{Side: ui.SideTop, Align: align, Offset: 8, EdgeMargin: 12})
}

func (m *MiniPlayerWindow) attachMusicRepeatMenu(trigger ui.Element) {
	attachMusicMenu(trigger, 212, s.Start, func(menu *studio.MenuBuilder) {
		off := musicMenuChecked(func() bool {
			sn := m.snap.Get()
			return !sn.FileLoop && !sn.PlaylistLoop
		})
		playlist := musicMenuChecked(func() bool {
			sn := m.snap.Get()
			return sn.PlaylistLoop && !sn.FileLoop
		})
		file := musicMenuChecked(func() bool { return m.snap.Get().FileLoop })
		menu.CheckItem(i18n.T("common.off"), off, func() { m.setMusicRepeat(false, false) })
		menu.CheckItem(i18n.T("menu.playback.playlistLoop"), playlist, func() { m.setMusicRepeat(false, true) })
		menu.CheckItem(i18n.T("menu.playback.fileLoop"), file, func() { m.setMusicRepeat(true, false) })
	})
}

// MenuBase toggles its check signal before running the action. Mirror playback
// state here so the action remains the sole writer of the underlying setting.
func musicMenuChecked(read func() bool) *ui.Signal[bool] {
	checked := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(next, _ bool) { checked.Set(next) })
	return checked
}

func (m *MiniPlayerWindow) renderControlPlugins(button func(func() *ui.SVG, string, func())) {
	ui.Dynamic(func() {
		_ = m.pluginUISig.Get()
		_ = m.pluginRegRev.Get()
		reg, _, _ := m.pluginUIDeps()
		if reg == nil {
			return
		}
		builtins := []pluginui.BuiltinItem{
			{ID: "prev", AnchorID: pluginui.AnchorMiniPlayerPrev},
			{ID: "playPause", AnchorID: pluginui.AnchorMiniPlayerPlayPause},
			{ID: "next", AnchorID: pluginui.AnchorMiniPlayerNext},
		}
		for _, item := range reg.ResolveSlot(pluginui.SlotMiniPlayerControls, builtins, nil).Items {
			if item.IsBuiltin() || item.Mutation == nil {
				continue
			}
			mutation := *item.Mutation
			label := strings.TrimSpace(mutation.Surface.Title)
			if label == "" {
				label = mutation.ID
			}
			button(func() *ui.SVG { return resolveMiniPluginIcon(mutation.Surface.Icon) }, label, func() {
				m.dispatchPluginAction(mutation, pluginui.SlotMiniPlayerControls)
			})
		}
	})
}

func (m *MiniPlayerWindow) importMusicText(media string) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: m.Window(), Title: i18n.T("mini.openTextFile"),
		Filters: []mygo.FileFilter{{Name: i18n.T("mini.textSources"), Extensions: musicTextExtensions}},
	})
	if err == nil && len(paths) != 0 {
		m.setTextOverride(media, musicTextOverride{path: paths[0]})
	}
}
