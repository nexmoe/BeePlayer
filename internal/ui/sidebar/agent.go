package sidebar

import (
	"context"
	"errors"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
)

func (c *Controller) newAgentWorkspace() *agentpane.Workspace {
	host := agentpane.Host{
		Preferences:         c.cfg,
		Snapshot:            func() ui.Reader[player.Snapshot] { return c.snap },
		EmptyGreeting:       c.agentEmptyGreeting,
		DisableAnimations:   c.disableAnimations,
		Post:                c.dispatchAsync,
		FloatingChatVisible: c.floatingAgent.Visible,
		Show: func() {
			if !ui.Untrack(c.floatingAgent.Visible) {
				c.showGroup(GroupAgent)
			}
		},
		Active: func() bool {
			return ui.Untrack(c.floatingAgent.IsOpen) || c.trailingGroup.Peek() == GroupAgent
		},
		LiquidGlass: func() bool { return true },
		FloatingHeaderTopInset: func() float32 {
			if ui.Untrack(c.floatingAgent.Visible) {
				return 56
			}
			return 0
		},
		Morphing:      c.floatingAgent.IsMorphing,
		SeekForMedia:  c.seekAgentSeconds,
		OpenMediaLink: c.actions.OpenMediaLink,
	}
	if open := c.actions.OpenAgentOrigin; open != nil {
		host.OpenHistoryOrigin = func(origin harness.ThreadOrigin, mediaKey string) error {
			if err := open(origin, mediaKey); err != nil {
				return err
			}
			if ui.Untrack(c.floatingAgent.IsOpen) {
				c.floatingAgent.Hide(ui.Rect{}, false, true)
			}
			return nil
		}
	}
	if c.core != nil {
		host.MediaContext = c.agentMediaContext
		host.PlaybackSnapshot = c.core.PlaybackView
		if c.actions.ShowOnlineSubChooser != nil {
			host.ShowOnlineSubtitleResults = c.showAgentOnlineSubtitleResults
		}
		if configure := c.actions.ConfigureSubtitleSource; configure != nil {
			host.ConfigureSubtitleSource = func(providerID string) { configure(c.core, providerID, nil) }
		}
	}
	if open := c.actions.OpenSettingsWindow; open != nil {
		host.OpenSettings = func() {
			if ui.Untrack(c.floatingAgent.IsOpen) {
				c.floatingAgent.Hide(ui.Rect{}, false, true)
			}
			open("ai")
		}
	}
	if load := c.actions.LoadExternalSubDialog; load != nil {
		host.LoadSubtitles = func() { load(c.core) }
	}
	return agentpane.New(host)
}

func (c *Controller) seekAgentSeconds(mediaKey string, sec float64) error {
	if c.core == nil || c.core.Info == nil {
		return errors.New(i18n.T("sidebar.agent.seekOpenVideo"))
	}
	snapshot := c.core.PlaybackView()
	if snapshot.CurrentURL == "" || agent.MediaKeyForSnapshot(snapshot) != mediaKey {
		return errors.New(i18n.T("sidebar.agent.seekOpenVideo"))
	}
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || (snapshot.Duration > 0 && sec > snapshot.Duration) {
		return errors.New(i18n.T("sidebar.agent.seekUnavailable"))
	}
	if err := c.core.SeekToPlayback(sec, snapshot); err != nil {
		return errors.New(i18n.T("sidebar.agent.seekUnavailable"))
	}
	return nil
}

func (c *Controller) showAgentOnlineSubtitleResults(result subtitle.SearchResult) error {
	snapshot := c.core.Info.Snapshot()
	if snapshot.PlaybackGeneration != result.PlaybackGeneration || snapshot.SourceRevision != result.SourceRevision {
		return errors.New(i18n.T("sidebar.agent.subtitleMatch.expired"))
	}
	candidates := make([]subtitle.Candidate, 0, len(result.Candidates))
	for _, row := range result.Candidates {
		if candidate, ok := c.core.OnlineSubtitleCandidate(row.Handle); ok {
			candidates = append(candidates, candidate)
		}
	}
	if len(candidates) == 0 {
		return errors.New(i18n.T("sidebar.agent.subtitleMatch.expired"))
	}
	if ui.Untrack(c.floatingAgent.IsOpen) {
		c.floatingAgent.Hide(ui.Rect{}, false, true)
	}
	result.Candidates = candidates
	c.ShowOnlineSubtitleResults(result)
	return nil
}

func (c *Controller) agentEmptyGreeting() agentpane.EmptyGreeting {
	if !ui.Untrack(c.floatingAgent.IsOpen) {
		return agentpane.EmptyGreeting{}
	}
	snapshot := c.snap.Get()
	title := i18n.T("sidebar.agent.chatEmptyTitle")
	if name := agentpane.ContextText(snapshot.DisplayTitle(true), 34); name != "" {
		title = i18n.Tf("sidebar.agent.greeting.detailNamed", map[string]any{"title": name})
	}
	return agentpane.EmptyGreeting{
		Title: title,
		Starters: []string{
			i18n.T("sidebar.agent.starter.playerScene"),
			i18n.T("sidebar.agent.starter.playerRecap"),
			i18n.T("sidebar.agent.starter.playerChapter"),
		},
	}
}

// Reuse the transcript pane's loader and resolve the current FFmpeg controller
// and subtitle preferences each time a new media binding is created.
func (c *Controller) agentMediaContext() agent.MediaContext {
	mc := agent.NewPlayerMediaContext(c.core, c.currentFFmpeg())
	mc.ControlWindow = c.agentWindowControl
	mc.SubtitleCodepage = c.defaultSubtitleCodepage()
	mc.SubtitleLanguages = c.preferredSubtitleLanguages()
	if c.transcriptLoader != nil {
		mc.TranscriptLoader = func(ctx context.Context, u string, track model.Track, tracks []model.Track, codepage string, languages []string) ([]subtitle.Cue, error) {
			return c.transcriptLoader.load(ctx, u, track, tracks, codepage, languages, false)
		}
	}
	return mc
}

// SetAgentWindowControl binds Agent commands to this sidebar's playback window.
func (c *Controller) SetAgentWindowControl(control agent.WindowControl) {
	c.agentWindowControl = control
}

// Agent returns this window's workspace without starting the shared service.
func (c *Controller) Agent() *agentpane.Workspace { return c.workspace }

func (c *Controller) FloatingAgent() *agentpane.FloatingWindow { return c.floatingAgent }

func (c *Controller) OpenFloatingAgent(anchor ui.Rect) {
	if c.IsShowing(beeui.SidebarAgent) {
		c.HideAll()
	}
	c.syncSnapIfDirty()
	c.floatingAgent.Show(anchor, true)
	c.workspace.Activate()
}

// SetAgentProvider registers the lazy factory for the in-process Agent service.
func (c *Controller) SetAgentProvider(ensure func() (*agent.Service, error)) {
	c.workspace.SetProvider(ensure)
}

func (c *Controller) SetAgentService(svc *agent.Service) { c.workspace.SetService(svc) }

// HasActiveOverlay lets the player defer shortcuts to Agent popovers and dialogs.
func (c *Controller) HasActiveOverlay() bool { return c.workspace.HasActiveOverlay() }

func (c *Controller) OpenAgentOverview()                { c.workspace.OpenOverview() }
func (c *Controller) OpenAgentSkill(name string)        { c.workspace.OpenSkill(name) }
func (c *Controller) OpenAgentFreeChat(threadID string) { c.workspace.OpenChat(threadID) }
func (c *Controller) NewAgentFreeChat()                 { c.workspace.NewChat() }
func (c *Controller) OpenAgentTranslate()               { c.workspace.OpenTranslate() }

func (c *Controller) SetAgentTimeOverride(currentSec, durationSec float64) {
	c.workspace.SetTimeOverride(currentSec, durationSec)
}

func (c *Controller) SetAgentImagePicker(fn func() ([]string, error)) {
	c.workspace.SetImagePicker(fn)
}
