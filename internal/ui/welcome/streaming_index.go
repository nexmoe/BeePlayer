package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *WelcomeWindow) streamingIndexHint(colors func() studio.Colors) {
	ui.Text(i18n.T("welcome.streaming.hint")).Style(s.Width(s.Fill), s.TextAlign(s.Start), s.LineHeight(1.45),
		s.Dynamic(func() s.Attr {
			size := float32(12)
			if tk := w.layoutTokens(); tk.BigScreen {
				size = tk.Type.Meta
			}
			return s.Of(s.FontSize(size), s.TextColor(colors().TextSecondary))
		}))
}

// Index entries have no video to extract a frame from. Keep the normal
// poster background and make the title readable until BeePlayer has art.
func (w *WelcomeWindow) renderIndexCoverTitle(card MediaCard, colors func() studio.Colors) {
	ui.Column().Role(ui.RoleNone).PassThrough(true).Label("Index Cover "+card.ID).
		Style(s.Position(s.Absolute), s.Insets(0), s.Padding(12), s.ZIndex(1), s.Gap(10), s.Align(s.Center), s.Justify(s.Center)).
		Children(func() {
			if src, ok := w.findSource(card.SourceID); ok && src.Kind.IsStreaming() {
				renderSourceTile(w.sourcePluginIcon(src.Kind, src.Config.PluginID), "Cover "+card.ID, 32, nil, colors)
			}
			ui.Text(card.Title).Role(ui.RoleNone).Style(
				s.Width(s.Fill), s.TextAlign(s.Center), s.MaxLines(3), s.Ellipsis("…"), s.FontWeight(s.Bold),
				s.Dynamic(func() s.Attr {
					size := float32(17)
					if tk := w.layoutTokens(); tk.BigScreen {
						size = tk.Type.SectionTitle
					}
					return s.Of(s.FontSize(size), s.TextColor(colors().TextPrimary))
				}),
			)
			if card.OriginalTitle != "" && card.OriginalTitle != card.Title {
				ui.Text(card.OriginalTitle).Role(ui.RoleNone).Style(
					s.Width(s.Fill), s.TextAlign(s.Center), s.MaxLines(2), s.Ellipsis("…"),
					s.Dynamic(func() s.Attr {
						size := float32(12)
						if tk := w.layoutTokens(); tk.BigScreen {
							size = tk.Type.Meta
						}
						return s.Of(s.FontSize(size), s.TextColor(colors().TextSecondary))
					}),
				)
			}
		})
}
