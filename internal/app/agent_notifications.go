package app

import (
	"context"
	"errors"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/profile"
)

type agentNotificationFunc func(context.Context, mygo.NotificationOptions, func())

func (a *Application) pendingAgentApprovals() int {
	if svc := a.Agent(); svc != nil {
		return svc.Approvals.PendingCount()
	}
	return 0
}

// One reminder per manual request, regardless of how many windows are
// subscribed to the conversation. Keep tool inputs off the lock screen.
func (a *Application) agentApprovalWaiting(id string) func() {
	a.agentApprovals.Refresh()
	ctx, cancel := context.WithCancel(context.Background())
	if notify := a.notifyAgent; notify != nil && !a.closing.Load() {
		locale := i18n.Locale()
		go notify(ctx, mygo.NotificationOptions{
			Group: "beeplayer-agent-approvals",
			Title: i18n.In(locale, "sidebar.agent.approval.title"),
			Body:  i18n.In(locale, "sidebar.agent.approval.body"),
		}, func() {
			if ctx.Err() == nil {
				a.openAgentApproval(id)
			}
		})
	}
	return func() {
		cancel()
		a.agentApprovals.Refresh()
	}
}

// ShowContext requests system permission on first delivery and can wait for
// the user. Keep that wait off both the UI and the approval dispatcher.
func showAgentNotification(ctx context.Context, opts mygo.NotificationOptions, open func()) {
	if ctx.Err() != nil || profile.IsDesktopTest() || !mygo.App.IsReady() || !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(opts)
	defer n.OnClick(open)()
	if err := n.ShowContext(ctx); err != nil {
		if ctx.Err() == nil && !errors.Is(err, mygo.ErrNotificationsDenied) {
			logger.Default().Logf(logger.General, logger.LevelWarning, "Agent notification: %v", err)
		}
		return
	}
	<-ctx.Done()
	n.Close()
}

// Called on the UI thread. A launcher click opens the oldest request. A
// notification click must still match its own request, even in a busy chat.
func (a *Application) openAgentApproval(id string) bool {
	svc := a.Agent()
	if svc == nil || a.closing.Load() {
		return false
	}
	for _, req := range svc.Approvals.Pending("") {
		if id != "" && req.ID != id {
			continue
		}
		th, err := svc.GetThread(context.Background(), req.ThreadID)
		if err != nil {
			continue
		}
		if a.openPlayerApproval(th.MediaKey, th.ID) {
			return true
		}
		if w := a.WelcomeWindow; w != nil {
			if w.IsOpen() {
				focusApprovalWindow(w.Window())
			} else if a.uiReady {
				a.showWelcome()
			}
			w.OpenAgentApproval(req.ID, th.ID)
			return true
		}
	}
	return false
}

func (a *Application) openPlayerApproval(mediaKey, threadID string) bool {
	if s := a.embeddedSession(); s != nil && agent.MediaKeyForSnapshot(s.Core.Info.Snapshot()) == mediaKey {
		a.WelcomeWindow.RestorePlayer()
		if a.WelcomeWindow.IsOpen() {
			focusApprovalWindow(a.WelcomeWindow.Window())
		}
		s.Sidebar.OpenAgentFreeChat(threadID)
		return true
	}
	for _, core := range a.Players.All() {
		s := a.Sessions[core.ID]
		if s == nil || s.Main.IsEmbedded() || agent.MediaKeyForSnapshot(core.Info.Snapshot()) != mediaKey {
			continue
		}
		if win := s.Main.Window(); win != nil && !win.IsDestroyed() {
			focusApprovalWindow(win)
			s.Sidebar.OpenAgentFreeChat(threadID)
			return true
		}
	}
	return false
}

func focusApprovalWindow(win *mygo.Window) {
	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Focus()
}
