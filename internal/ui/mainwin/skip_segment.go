package mainwin

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	skipSegmentBottomWithOSC   = float32(96)
	skipSegmentBottomHiddenOSC = float32(24)
	skipSegmentRightInset      = float32(20)
)

// FormatSkipSegmentLabel returns the localized floating pill label for a skippable media segment.
func FormatSkipSegmentLabel(seg model.MediaSegment) string {
	switch seg.Kind {
	case model.SegmentIntro:
		return i18n.T("player.segment.skipIntro")
	case model.SegmentOutro:
		return i18n.T("player.segment.skipOutro")
	case model.SegmentRecap:
		return i18n.T("player.segment.skipRecap")
	case model.SegmentPreview:
		return i18n.T("player.segment.skipPreview")
	case model.SegmentCommercial:
		return i18n.T("player.segment.skipCommercial")
	default:
		if label := strings.TrimSpace(seg.Label); label != "" {
			return label
		}
		return i18n.T("player.segment.skipIntro")
	}
}

func (w *MainWindow) skipSegmentBottomInset() float32 {
	if w.shouldShowFadeableControls() {
		return skipSegmentBottomWithOSC
	}
	return skipSegmentBottomHiddenOSC
}

func (w *MainWindow) renderSkipSegmentPill() {
	ui.Show(func() bool {
		snap := w.snapSig.Get()
		return snap.ActiveSegment != nil && !w.cropActiveSig.Get() && !snap.InMiniPlayer
	}, func() {
		ui.Box().
			Style(s.Dynamic(func() s.Attr {
				return s.Of(
					s.Position(s.Absolute),
					s.Bottom(w.skipSegmentBottomInset()),
					s.Right(skipSegmentRightInset),
				)
			})).
			Children(func() {
				pill := ui.Row().
					Role(ui.RoleNone).
					Label("Skip Segment Pill").
					Style(
						s.Height(36),
						s.Padding(0, 3, 0, 0),
						s.Radius(999),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(14, 14, 18, 0.84)),
						s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
						s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.40)}),
						s.Enter(s.Opacity(0), s.Y(6)),
						s.Exit(s.Opacity(0), s.Y(6)),
					)
				if !w.disableAnimSig.Peek() {
					pill.Style(ui.Animate(hdrBadgeTransition))
				}
				pill.Children(func() {
					ui.ButtonBase().
						Label("Skip Active Segment").
						OnClick(func() {
							if w.core != nil {
								w.core.SkipActiveSegment()
							}
						}).
						Style(
							s.Height(34),
							s.Padding(0, 12, 0, 14),
							s.Radius(999, 0, 0, 999),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(6),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.12))),
							s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
						).
						Children(func() {
							ui.Text(func() string {
								snap := w.snapSig.Get()
								if snap.ActiveSegment == nil {
									return ""
								}
								return FormatSkipSegmentLabel(*snap.ActiveSegment)
							}).
								PassThrough(true).
								Style(
									s.FontSize(12.5),
									s.FontWeight(s.Semibold),
									s.SingleLine(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.96)),
								)
							ui.Icon(theme.Icon("next")).
								Role(ui.RoleNone).
								PassThrough(true).
								Style(
									s.Width(13),
									s.Height(13),
									s.NoShrink(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.86)),
								)
						})

					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Width(1),
							s.Height(14),
							s.NoShrink(true),
							s.Background(s.RGBA(255, 255, 255, 0.16)),
						)

					ui.ButtonBase().
						Label("Dismiss Skip Segment").
						Tooltip(i18n.T("common.dismiss")).
						OnClick(func() {
							if w.core != nil {
								w.core.DismissActiveSegment()
							}
						}).
						Style(
							s.Width(28),
							s.Height(28),
							s.Margin(0, 0, 0, 3),
							s.Radius(14),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
							s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.20))),
						).
						Children(func() {
							ui.Icon(theme.Icon("x")).
								Role(ui.RoleNone).
								PassThrough(true).
								Style(
									s.Width(12),
									s.Height(12),
									s.NoShrink(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.78)),
								)
						})
				})
			})
	})
}
