package welcome

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// AgentApprovals connects all launcher roots to the shared service without
// starting the service or keeping a second copy of the pending requests.
type AgentApprovals struct {
	Pending func() int
	Open    func(requestID string) bool

	poster uiPoster
	rev    ui.Signal[uint64]
}

// Refresh may run on a tool worker. Re-read the queue on the UI thread to
// account for concurrent decisions, cancellations and remounted launchers.
func (a *AgentApprovals) Refresh() {
	a.poster.postIfBound(func() { a.rev.Update(func(v uint64) uint64 { return v + 1 }) })
}

func (a *AgentApprovals) bind() func() int {
	if a == nil || a.Pending == nil {
		return func() int { return 0 }
	}
	a.poster.bind()
	return ui.NewMemo(func() int {
		a.rev.Get()
		return a.Pending()
	}).Get
}

// OpenAgentApproval opens an existing thread, including when the window is
// being recreated from a notification. The request is checked again on mount.
func (w *WelcomeWindow) OpenAgentApproval(requestID, threadID string) {
	h := &w.homeAgent
	if h.workspace == nil {
		h.deferredApproval = requestID
		return
	}
	if w.IsPlayerFullScreen() {
		w.MinimizePlayer()
	}
	h.minimized.Set(false)
	h.workspace.OpenChat(threadID)
}

func renderAgentApprovalBadge(pending func() int, colors func() studio.Colors, disableAnimations func() bool, compact bool) {
	if !compact {
		ui.Text(i18n.T("sidebar.agent.tool.needsApproval")).Style(
			s.FontSize(13.5), s.FontWeight(s.Semibold), s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
		)
	}
	badge := ui.Box().Style(s.Position(s.Relative), s.NoShrink(true))
	height, fontSize, pad := float32(20), float32(12), float32(6)
	if compact {
		badge.Style(s.Position(s.Absolute), s.Top(0), s.Right(0))
		height, fontSize, pad = 16, 10, 4
	}
	badgeColor := func() s.Color {
		if colors().Dark {
			return s.Hex("#FF453A")
		}
		return s.Hex("#FF3B30")
	}
	badge.Children(func() {
		if disableAnimations == nil || !ui.Untrack(disableAnimations) {
			ping := ui.Keyframes([]ui.Keyframe{
				{At: 0, Value: 0},
				{At: 1200 * time.Millisecond, Value: 1, Ease: ui.EaseOut},
			}, ui.KeyframeOptions{
				Repeat:      ui.RepeatForever,
				RepeatDelay: 1000 * time.Millisecond,
				NonMotion:   true,
			})
			ui.Box().Role(ui.RoleNone).PassThrough(true).Style(
				s.Position(s.Absolute), s.Insets(0), s.Radius(height/2),
				s.Dynamic(func() s.Attr { return s.Background(badgeColor()) }),
				ui.LiveOpacity(func() float32 { return 0.60 * (1 - ping.Get()) }),
				ui.LivePose(func() s.Transform {
					sc := 1 + 0.78*ping.Get()
					return s.Transform{
						Scale:   sc,
						OriginX: s.Frac(0.5),
						OriginY: s.Frac(0.5),
					}
				}),
			)
		}
		ui.Row().Label("Agent Approval Badge").Style(
			s.MinWidth(height), s.Height(height), s.Padding(0, pad), s.Radius(height/2),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.Background(badgeColor()) }),
		).Children(func() {
			ui.Text(func() string { return strconv.Itoa(pending()) }).Style(
				s.FontSize(fontSize), s.FontWeight(s.Bold), s.FontFeatures("tnum"),
				s.TextColor(s.Hex("#FFFFFF")),
			)
		})
	})
}
