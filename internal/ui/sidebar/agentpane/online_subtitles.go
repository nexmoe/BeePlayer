package agentpane

import (
	"encoding/json"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func (a *Workspace) renderOnlineSubtitleActions(msg harness.Message) {
	if a.host.ShowOnlineSubtitleResults == nil && a.host.ConfigureSubtitleSource == nil {
		return
	}
	for i := len(msg.Parts) - 1; i >= 0; i-- {
		part := msg.Parts[i]
		if part.ToolName != agent.FindOnlineSubtitlesTool || part.IsError || part.Output == nil ||
			(part.Type != harness.PartToolCall && part.Type != harness.PartToolResult) || part.ParentToolCallID != "" {
			continue
		}
		raw, err := json.Marshal(part.Output)
		if err != nil {
			continue
		}
		var result subtitle.SearchResult
		if json.Unmarshal(raw, &result) != nil {
			continue
		}
		var missing []string
		for _, source := range result.Sources {
			if source.State == subtitle.SourceNotConfigured || source.State == subtitle.SourceUnauthorized {
				missing = append(missing, source.ID)
			}
		}
		needsSettings := len(missing) > 0 || len(result.Sources) == 0
		if len(result.Candidates) == 0 && !needsSettings {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			if show := a.host.ShowOnlineSubtitleResults; show != nil && len(result.Candidates) > 0 {
				a.onlineSubtitleButton(i18n.T("sidebar.agent.subtitleMatch.results"), func() {
					if err := show(result); err != nil {
						a.setComposerError(err.Error(), false)
					}
				})
			}
			if configure := a.host.ConfigureSubtitleSource; configure != nil && needsSettings {
				providerID := ""
				if len(missing) == 1 {
					providerID = missing[0]
				}
				a.onlineSubtitleButton(i18n.T("sidebar.agent.subtitleMatch.settings"), func() { configure(providerID) })
			}
		})
		return
	}
}

func (a *Workspace) onlineSubtitleButton(label string, click func()) {
	tk := a.palette()
	ui.ButtonBase().Label(label).OnClick(click).
		Style(s.Height(28), s.Padding(0, 9), s.Radius(6), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Background(tk.Tint(0.10)),
			s.TextColor(tk.TextPrimary), s.Hover(s.Background(tk.Tint(0.16)))).
		Children(func() { ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium)) })
}
