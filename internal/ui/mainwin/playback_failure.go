package mainwin

import (
	"context"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	playbackFailureMinW = float32(236)
	playbackFailureMaxW = float32(288)
)

type playbackPreparation struct {
	cancel context.CancelFunc
	retry  func()
	err    error
}

// BeginPlaybackPreparation ties off-thread media preparation to this window.
// Call it and its completion callback on the UI thread.
func (w *MainWindow) BeginPlaybackPreparation(retry func()) (context.Context, func(error)) {
	w.CancelPlaybackPreparation()
	ctx, cancel := context.WithCancel(context.Background())
	request := &playbackPreparation{cancel: cancel}
	w.playbackPreparation.Set(request)
	return ctx, func(err error) {
		if w.playbackPreparation.Peek() != request {
			return
		}
		if err == nil {
			w.CancelPlaybackPreparation()
			return
		}
		cancel()
		w.playbackPreparation.Set(&playbackPreparation{retry: retry, err: err})
	}
}

func (w *MainWindow) CancelPlaybackPreparation() {
	if w.playbackPreparation == nil {
		return
	}
	if current := w.playbackPreparation.Peek(); current != nil {
		if current.cancel != nil {
			current.cancel()
		}
		w.playbackPreparation.Set(nil)
	}
}

func (w *MainWindow) isPreparingPlayback() bool {
	current := w.playbackPreparation.Get()
	return current != nil && current.cancel != nil
}

func (w *MainWindow) renderPlaybackFailure(stageSize ui.Reader[ui.Size]) {
	failure := ui.NewMemo(func() *player.PlaybackFailure {
		snap := w.structSnapSig.Get()
		if snap.State == model.StateIdle {
			return snap.PlaybackFailure
		}
		return nil
	})
	viewSize := ui.Current().Size()

	ui.Dynamic(func() {
		if preparation := w.playbackPreparation.Get(); preparation != nil {
			if preparation.cancel == nil {
				description := i18n.T("player.failure.media")
				if errors.Is(preparation.err, model.ErrPlaybackSourceUnavailable) || errors.Is(preparation.err, context.DeadlineExceeded) || errors.Is(preparation.err, vfs.ErrCatalogNetwork) {
					description = i18n.T("player.failure.network")
				}
				w.renderPlaybackFailureCard(stageSize, viewSize, "", description, preparation.retry != nil, func() error {
					preparation.retry()
					return nil
				})
			}
			return
		}
		current := failure.Get()
		if current == nil {
			return
		}
		description := i18n.T("player.failure.media")
		if current.Network {
			description = i18n.T("player.failure.network")
		}
		w.renderPlaybackFailureCard(stageSize, viewSize, player.FormatEpisodeDisplayTitle(current.Title), description, current.CanRetry(), func() error {
			return w.core.RetryPlaybackFailure(current)
		})
	})
}

func (w *MainWindow) renderPlaybackFailureCard(stageSize ui.Reader[ui.Size], viewSize ui.Reader[ui.Size], itemTitle, description string, canRetry bool, onRetry func() error) {
	retrying := ui.NewSignal(false)
	retryFailed := ui.NewSignal(false)

	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Align(s.Center), s.Justify(s.Center), s.Padding(16),
	).Children(func() {
		card := ui.Column().Label(i18n.T("player.failure.title"))
		components.StyleCinemaPopoverSurface(card, components.CinemaPopoverRadius, w.useVideoGlass)
		card.Style(s.Dynamic(func() s.Attr {
			tv := w.isBigScreen()
			minW := playbackFailureMinW
			maxW := playbackFailureMaxW
			padTop, padH, padBottom := float32(18), float32(22), float32(18)
			if tv {
				minW = 340
				maxW = 420
				padTop, padH, padBottom = 26, 30, 26
			}
			var stageW float32
			if stageSize != nil {
				stageW = stageSize.Get().Width
			}
			if stageW <= 0 && viewSize != nil {
				stageW = viewSize.Get().Width
			}
			if stageW > 0 {
				avail := max(float32(180), stageW-32)
				if avail < maxW {
					maxW = avail
				}
				if avail < minW {
					minW = avail
				}
			}
			return s.Of(
				s.MinWidth(minW),
				s.MaxWidth(maxW),
				s.Padding(padTop, padH, padBottom, padH),
				s.Align(s.Center),
				s.Overflow(s.Clip),
			)
		})).Children(func() {
			// Clean monochrome line icon matching BufferIndicatorView & cinema OSC stroke weight.
			ui.Icon(theme.Icon("close")).Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
				iconSz := float32(22)
				if w.isBigScreen() {
					iconSz = 30
				}
				return s.Of(
					s.Width(iconSz),
					s.Height(iconSz),
					s.NoShrink(true),
					s.TextColor(s.RGBA(255, 255, 255, 0.80)),
				)
			}))

			// Primary failure heading.
			ui.Text(i18n.T("player.failure.title")).Style(s.Dynamic(func() s.Attr {
				fs := float32(14)
				mt := float32(10)
				if w.isBigScreen() {
					fs = 20
					mt = 14
				}
				return s.Of(
					s.Margin(mt, 0, 0, 0),
					s.FontSize(fs),
					s.FontWeight(s.Semibold),
					s.LineHeight(1.3),
					s.TextAlign(s.Center),
					s.TextColor(s.RGBA(255, 255, 255, 0.95)),
				)
			}))

			// Optional episode / media title on a clean single line.
			if itemTitle != "" {
				ui.Text(itemTitle).Style(s.Dynamic(func() s.Attr {
					fs := float32(12)
					mt := float32(4)
					if w.isBigScreen() {
						fs = 16
						mt = 6
					}
					return s.Of(
						s.Margin(mt, 0, 0, 0),
						s.MaxWidth(s.Fill),
						s.FontSize(fs),
						s.FontWeight(s.Medium),
						s.LineHeight(1.35),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Center),
						s.TextColor(s.RGBA(255, 255, 255, 0.72)),
					)
				}))
			}

			// Secondary failure reason.
			ui.Text(description).Style(s.Dynamic(func() s.Attr {
				fs := float32(12)
				mt := float32(5)
				if itemTitle != "" {
					mt = 3
				}
				if w.isBigScreen() {
					fs = 15.5
					mt = 6
				}
				return s.Of(
					s.Margin(mt, 0, 0, 0),
					s.MaxWidth(s.Fill),
					s.FontSize(fs),
					s.LineHeight(1.45),
					s.TextAlign(s.Center),
					s.TextColor(s.RGBA(255, 255, 255, 0.54)),
				)
			}))

			// Frosted translucent cinema pill retry action.
			if canRetry && onRetry != nil {
				retryLabel := i18n.T("player.failure.retry")
				retry := func() {
					if retrying.Peek() {
						return
					}
					retrying.Set(true)
					retryFailed.Set(false)
					if err := onRetry(); err != nil {
						retrying.Set(false)
						retryFailed.Set(true)
					} else if w.isBigScreenPeek() && w.controlsVisible.Peek() {
						// Move off the disappearing Retry action before its focus is lost.
						w.focusTVControls()
					}
				}
				btn := ui.ButtonBase().FocusRing(false).Label(retryLabel).Disabled(retrying.Get).OnClick(retry)
				w.bigScreen.retry.add(tvPlayerButton{Element: btn, action: retry, disabled: retrying.Get, label: retryLabel})
				if w.isBigScreenPeek() && !w.anyOSCPopoverOpenPeek() && !w.isAnySidebarOpenPeek() {
					btn.AutoFocus(ui.FocusOptions{FocusVisible: true})
				}
				btn.
					Style(
						s.Radius(999),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Background(s.RGBA(255, 255, 255, 0.14)),
						s.Hover(
							s.Background(s.RGBA(255, 255, 255, 0.22)),
						),
						s.Pressed(
							s.Scale(0.97),
							s.Background(s.RGBA(255, 255, 255, 0.28)),
						),
						s.Disabled(s.Opacity(0.45)),
						ui.Animate(cinemaBtnTransition),
						s.Dynamic(func() s.Attr {
							if w.isBigScreen() {
								return s.Of(
									s.Margin(18, 0, 0, 0),
									s.Height(44),
									s.MinWidth(132),
									s.Padding(0, 22),
									s.Gap(8),
									w.tvFocusRingStyle(),
								)
							}
							return s.Of(
								s.Margin(14, 0, 0, 0),
								s.Height(32),
								s.MinWidth(92),
								s.Padding(0, 16),
								s.Gap(6),
							)
						}),
					).
					Children(func() {
						ui.Icon(theme.Icon("rotate-cw")).Role(ui.RoleNone).PassThrough(true).Style(s.Dynamic(func() s.Attr {
							sz := float32(13)
							if w.isBigScreen() {
								sz = 17
							}
							return s.Of(
								s.Width(sz),
								s.Height(sz),
								s.NoShrink(true),
								s.TextColor(s.RGBA(255, 255, 255, 0.88)),
							)
						}))
						ui.Text(retryLabel).PassThrough(true).Style(s.Dynamic(func() s.Attr {
							fs := float32(12.5)
							if w.isBigScreen() {
								fs = 16.5
							}
							return s.Of(
								s.FontSize(fs),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.TextColor(s.RGBA(255, 255, 255, 0.95)),
							)
						}))
					})
			}

			ui.Show(retryFailed.Get, func() {
				ui.Text(i18n.T("player.failure.retryError")).Role(ui.RoleAlert).Style(s.Dynamic(func() s.Attr {
					fs := float32(11.5)
					mt := float32(10)
					if w.isBigScreen() {
						fs = 14.5
						mt = 12
					}
					return s.Of(
						s.Margin(mt, 0, 0, 0),
						s.MaxWidth(s.Fill),
						s.FontSize(fs),
						s.LineHeight(1.4),
						s.TextAlign(s.Center),
						s.TextColor(s.RGB(255, 105, 97)),
					)
				}))
			})
		})
	})
}
