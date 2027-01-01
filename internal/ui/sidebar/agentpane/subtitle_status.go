package agentpane

import (
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

type subtitleAvailability uint8

const (
	agentSubNone subtitleAvailability = iota
	agentSubBitmapOnly
	agentSubAvailable
)

func subtitleAvailabilityForTracks(tracks []model.Track) subtitleAvailability {
	status := agentSubNone
	for _, track := range tracks {
		if track.ID <= 0 {
			continue
		}
		if subtitle.IsTextSubtitleCodec(track.Codec) {
			return agentSubAvailable
		}
		status = agentSubBitmapOnly
	}
	return status
}

func (a *Workspace) subtitleAvailability() subtitleAvailability {
	if a == nil || a.host.MediaContext == nil {
		return agentSubAvailable
	}
	return subtitleAvailabilityForTracks(a.host.Snapshot().Peek().SubTracks)
}

func (a *Workspace) showVideoSubtitleStatus() bool {
	snap := a.host.Snapshot().Get()
	return a.host.MediaContext != nil && a.floatingTopInset() > 0 &&
		(snap.State == model.StatePlaying || snap.State == model.StatePaused) &&
		snap.IsAudioOnly != model.MediaIsAudio && (snap.CurrentURL != "" || snap.MediaKey != "") &&
		a.threadMatchesMedia(a.activeThreadID.Get()) && !a.composerErrorMissingSub.Get()
}

func (a *Workspace) renderVideoSubtitleStatus(status subtitleAvailability) {
	icon, label := "captions-off", i18n.T("sidebar.agent.videoSubtitles.unavailable")
	switch status {
	case agentSubAvailable:
		icon, label = "captions-bubble", i18n.T("sidebar.agent.videoSubtitles.available")
	case agentSubBitmapOnly:
		label = i18n.T("sidebar.agent.videoSubtitles.bitmapOnly")
	}

	useGlass := func() bool { return a.useLiquidGlass() && (a.isDark() || !a.isMorphing()) }
	ui.Row().Label("Agent Video Subtitle Status").
		MaterialFunc(func() ui.Material {
			if useGlass() {
				return glass.Glass{Style: glass.Clear, Clarity: 0.6}
			}
			return nil
		}).
		Style(
			s.MaxWidth(s.Fill), s.MinHeight(30), s.Margin(0, 0, 4, 0), s.Padding(0, 11),
			s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.Radius(999),
			s.Dynamic(func() s.Attr {
				palette := a.palette()
				if useGlass() {
					return s.TextColor(palette.TextSecondary)
				}
				return s.Of(s.TextColor(palette.TextSecondary), s.Background(palette.Tint(0.08)))
			}),
		).
		Children(func() {
			ui.Row().Style(s.MinWidth(0), s.Shrink(1), s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Icon(chrome.Icon(icon)).Role(ui.RoleNone).Style(s.Width(13), s.Height(13), s.NoShrink(true))
				ui.Text(label).Role(ui.RoleStatus).Style(s.MinWidth(0), s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"))
			})
		})
}

func (a *Workspace) renderLoadSubtitleButton(palette chrome.Palette) {
	label := i18n.T("sidebar.agent.loadSubtitle")
	ui.ButtonBase().Label(label).OnClick(a.host.LoadSubtitles).
		Style(
			s.Height(24), s.Padding(0, 9), s.Radius(6), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Background(palette.Tint(0.10)), s.BorderWidth(1), s.BorderColor(palette.Tint(0.16)),
			s.TextColor(palette.TextPrimary), s.Hover(s.Background(palette.Tint(0.16))),
		).
		Children(func() {
			ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
		})
}
