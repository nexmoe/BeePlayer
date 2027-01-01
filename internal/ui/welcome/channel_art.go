package welcome

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Logos are often transparent and much wider than a poster. Keep their
// original aspect ratio and give channels without artwork a readable tile.
func renderChannelArt(card MediaCard, bmp ui.Reader[artworkSlot], colors func() studio.Colors) {
	ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			return ui.GradientFill(ui.LinearGradient{Angle: 145, Stops: []ui.GradientStop{
				{Color: detailCastTint(card.Title).Alpha(0.36), At: 0}, {Color: colors().TileSurface, At: 1},
			}})
		})).Children(func() {
		ui.Show(func() bool { return bmp.Get().Ready() }, func() {
			ui.Image(func() ui.ImageSource { return bmp.Get().bmp }).Fit(ui.Contain).Label("Channel logo "+card.Title).Style(s.Position(s.Absolute), s.Insets(24))
		}, func() {
			ui.Show(func() bool { return bmp.Get().Loading() }, func() {
				artworkSpinner(20)
			}, func() {
				name, _, _ := strings.Cut(card.Title, " [")
				if card.OriginalTitle != "" {
					name = card.OriginalTitle
				}
				ui.Text(strings.TrimSpace(name)).Label("Channel name "+card.Title).Style(s.MaxWidth(s.Percent(88)), s.MaxLines(2), s.Ellipsis("…"), s.FontSize(19), s.FontWeight(s.Semibold), s.TextAlign(s.Center), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
			})
		})
		if len(card.Tags) > 0 {
			ui.Text(card.Tags[0]).Style(s.Position(s.Absolute), s.Top(8), s.Right(9), s.Radius(5), s.Padding(2, 5), s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(s.Hex("#FFFFFF")), s.Background(s.RGBA(10, 12, 16, 0.66)))
		}
		ui.Text(i18n.T("welcome.card.live")).Style(s.Position(s.Absolute), s.Left(9), s.Top(8), s.Radius(5), s.Padding(2, 5), s.FontSize(10), s.FontWeight(s.Semibold), s.LetterSpacing(.45), s.TextColor(s.Hex("#FFFFFF")), s.Background(s.RGBA(167, 40, 50, 0.94)))
	})
}
