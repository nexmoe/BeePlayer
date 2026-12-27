package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// EnsureReviewService only allocates the adapter. The registry lives inside
// mediaPlatform even before Welcome initializes its providers or library.
func (a *Application) EnsureReviewService() *ReviewService {
	a.reviewMu.Lock()
	defer a.reviewMu.Unlock()
	if a.Review == nil && !a.closing.Load() {
		a.Review = NewReviewService(a.dataDir, a.Config, &a.media.sources, a.FFmpeg)
	}
	return a.Review
}

func (s *PlayerSession) closePanels() {
	if s.Review != nil {
		s.Review.Close()
	}
	if s.Sidebar != nil {
		s.Sidebar.Close()
	}
}

func (a *Application) stopReviewSessions() {
	if a.reviewOff != nil {
		a.reviewOff()
	}
	if a.reviewHost != nil {
		a.reviewHost.Close()
	}
	for _, s := range a.Sessions {
		if s != nil {
			s.closePanels()
		}
	}
}

func (a *Application) closeReviewService() error {
	a.reviewMu.Lock()
	svc := a.Review
	a.reviewMu.Unlock()
	if svc != nil {
		return svc.Close()
	}
	return nil
}

func (s *PlayerReviewSession) setSuggestion(reason string) {
	if s.StudioSuggestion.Peek() == reason {
		return
	}
	s.StudioSuggestion.Set(reason)
	if s.onSuggestion != nil {
		s.onSuggestion(reason)
	}
}

// A native player probes on a worker. Preserve a menu selection made while
// the current clip is loading, but never apply it to a subsequent clip.
func (s *PlayerReviewSession) withClip(run func()) {
	if s.ctx.Err() != nil {
		return
	}
	if _, err := s.current(); err == nil {
		run()
		return
	}
	if s.path != "" && s.LastError.Peek() == "" && s.controller.Snapshot().WorkspaceMode == review.ModeStudio {
		s.afterLoad = append(s.afterLoad, run)
		return
	}
	s.report(errors.New("no active review clip"))
}

func (s *PlayerReviewSession) enterStudio() bool {
	if s.ctx.Err() != nil {
		return false
	}
	if s.controller.Snapshot().WorkspaceMode != review.ModeStudio {
		if err := s.controller.SetWorkspaceMode(review.ModeStudio); err != nil {
			s.report(err)
			return false
		}
	}
	return true
}

func (a *Application) wireReview(s *PlayerSession) {
	svc := a.EnsureReviewService()
	if svc == nil {
		return
	}
	r := NewPlayerReviewSession(s.Core, svc)
	s.Review = r
	actions := r.HUDActions()
	r.onMarkersPane = func(open bool) {
		if open {
			s.Sidebar.ShowReviewMarkersTab()
		} else {
			s.Sidebar.HideAll()
		}
	}
	s.Main.SetReviewHUD(r.HUD, actions)
	s.Main.SetAudioMeterReader(r.AudioMeter)
	s.Main.SetLoupeReader(r.Loupe)
	s.Main.SetDrawController(r.Draw)
	s.Main.SetOnDropLUT(r.loadReviewLUT)
	s.Main.SetOnDropCompareB(r.compareFile)
	s.Main.SetOnQuickMarker(func(raw string) { r.report(r.quickMarker(raw)) })
	s.Main.SetOnQuickRate(func(n int) { r.withClip(func() { r.report(r.SetRating(n)) }) })
	s.Main.SetOnQuickColorLabel(func(label string) { r.withClip(func() { r.report(r.SetColorLabel(label)) }) })
	s.Main.SetOnToggleReject(func() { r.withClip(func() { r.report(r.ToggleRejected()) }) })
	r.onSuggestion = func(reason string) {
		if reason == "Camera filename" {
			reason = i18n.T("review.mode.cameraFilename")
		}
		s.Main.SetStudioSuggestBanner(reason, func() { r.enterStudio() }, func() { r.setSuggestion("") })
	}
	r.onSuggestion(r.StudioSuggestion.Peek())
	r.onWorkspace = func(studio bool) {
		if !studio {
			if r.HUD.Peek().MarkersPaneOpen {
				actions.OnToggleMarkersPane()
			}
			s.Sidebar.SetReviewMarkers(nil, nil, nil, uireview.MarkersPaneActions{})
			s.Sidebar.SetOnTranscriptCreateSubclip(nil)
			return
		}
		s.Sidebar.SetReviewMarkers(r.Clip, r.Markers, r.Subclips, r.MarkersPaneActions())
		s.Sidebar.SetOnTranscriptCreateSubclip(func(start, end float64, text string) {
			r.withClip(func() { r.report(r.CreateSubclipFromTranscript(start, end, text)) })
		})
	}
	r.onWorkspace(r.HUD.Peek().WorkspaceMode == review.ModeStudio)
}

// Welcome asks for sources as soon as the host is installed. An empty list
// defers both the volume scan and the initial directory read until Studio.
type welcomeReviewHost struct {
	*ReviewCullHost
	window     *welcome.WelcomeWindow
	sources    []uireview.CullSourceItem
	refreshing bool
}

func (h *welcomeReviewHost) ListSources(ctx context.Context) ([]uireview.CullSourceItem, error) {
	if h.window.WorkspaceMode() != review.ModeStudio {
		return nil, nil
	}
	if h.refreshing {
		return h.sources, ctx.Err()
	}
	sources, err := h.ReviewCullHost.ListSources(ctx)
	if err == nil {
		h.sources = sources
	}
	return sources, err
}

func (h *welcomeReviewHost) ListDirectory(ctx context.Context, id, dir string) ([]uireview.CullEntry, error) {
	if h.refreshing {
		return h.directorySnapshot(id, dir)
	}
	return h.ReviewCullHost.ListDirectory(ctx, id, dir)
}

func (a *Application) reviewCullHost() *ReviewCullHost {
	if a.reviewHost == nil {
		a.reviewHost = NewReviewCullHost(a.EnsureReviewService(), a.openInStudio)
		a.reviewHost.thumbCache = a.ThumbnailCache
	}
	return a.reviewHost
}

func (a *Application) wireReviewWorkbench(w *welcome.WelcomeWindow) {
	host := &welcomeReviewHost{ReviewCullHost: a.reviewCullHost(), window: w}
	w.SetReviewCullHost(host)
	if a.reviewOff != nil {
		a.reviewOff()
	}
	// The native host posts coalesced probe and poster changes to the main thread.
	// Reload the selected directory, keeping its navigation and filters.
	if mygo.App.IsReady() {
		offProbe := host.SubscribeChanges(func(_, _ string) {
			if !a.closing.Load() && w.WorkspaceMode() == review.ModeStudio {
				// SetReviewCullHost synchronously asks for both lists. Serve a
				// snapshot so background results never trigger UI-thread I/O.
				host.refreshing = true
				w.SetReviewCullHost(host)
				host.refreshing = false
			}
		})
		// Saved VFS providers reconnect asynchronously after Welcome opens.
		// Refresh only the source strip on changes to the media platform.
		offSources := a.media.changes.subscribe(func() {
			mygo.App.WhenReady(func() {
				if !a.closing.Load() && w.WorkspaceMode() == review.ModeStudio {
					w.SetWorkspaceMode(review.ModeStudio)
				}
			})
		})
		a.reviewOff = func() { offProbe(); offSources() }
	}
}

// mpv ends and reopens A when starting or stopping comparison. A gateway
// token belongs to the clip, and must survive those same-URL reloads.
func (s *PlayerReviewSession) releaseStream() {
	if s.closeStream != nil {
		s.closeStream()
		s.streamURL, s.closeStream = "", nil
	}
}

func (a *Application) openInStudio(sourceID, name string) {
	svc := a.EnsureReviewService()
	if svc == nil || a.closing.Load() {
		return
	}
	native := mygo.App.IsReady()
	resolve := func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		input, release, err := svc.PlaybackURL(ctx, sourceID, name)
		open := func() {
			if a.closing.Load() {
				if release != nil {
					release()
				}
				return
			}
			if err != nil {
				a.performCommand("open review clip", err)
				return
			}
			core := a.Players.ActiveOrNewForMenuAction(a.Config.Bool(config.KeyAlwaysOpenInNewWindow))
			session := a.session(core)
			media := player.TrackedMedia{URL: input, Loopback: strings.HasPrefix(input, "http://127.0.0.1:")}
			if err := core.OpenTrackedMedia(media); err != nil {
				release()
				a.performCommand("open review clip", err)
				return
			}
			session.Review.releaseStream()
			session.Review.streamURL, session.Review.closeStream = input, release
			session.Review.enterStudio()
			if a.uiReady && mygo.App.IsReady() {
				if core.Info.Snapshot().InMiniPlayer && a.Actions.ToggleMusicMode != nil {
					a.Actions.ToggleMusicMode(core)
				}
				session.Main.Show()
			}
		}
		if native {
			mygo.App.WhenReady(open)
		} else {
			open()
		}
	}
	if native {
		svc.runBrowse(context.Background(), resolve)
	} else {
		resolve(context.Background())
	}
}

func chooseReviewLUTPath() (string, error) {
	if !mygo.App.IsReady() {
		return "", errors.New("select a LUT file")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   i18n.T("review.lut.load"),
		Filters: []mygo.FileFilter{{Name: "LUT", Extensions: []string{"cube", "3dl"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (s *PlayerReviewSession) loadReviewLUT(path string) {
	if path != "" && s.enterStudio() {
		s.withClip(func() { s.HUDActions().OnSelectTechLUT(path) })
	}
}

func (a *Application) withReviewMenu(d menu.MenuDeps) menu.MenuDeps {
	session := func(c *player.Core) *PlayerReviewSession {
		if c == nil || a.closing.Load() {
			return nil
		}
		r := a.session(c).Review
		if r == nil || r.ctx.Err() != nil {
			return nil
		}
		return r
	}
	studio := func(c *player.Core) *PlayerReviewSession {
		if r := session(c); r != nil && r.enterStudio() {
			return r
		}
		return nil
	}
	d.OnToggleStudioMode = func(c *player.Core) {
		if r := session(c); r != nil {
			if r.controller.Snapshot().WorkspaceMode == review.ModeStudio {
				r.report(r.controller.SetWorkspaceMode(review.ModeCinema))
			} else {
				r.enterStudio()
			}
		}
	}
	d.OnOpenStudioWorkbench = func() {
		if a.closing.Load() {
			return
		}
		if a.WelcomeWindow == nil {
			a.WelcomeWindow = a.newWelcomeWindow(Version)
		}
		a.WelcomeWindow.SetWorkspaceMode(review.ModeStudio)
		a.showWelcome()
	}
	d.OnSetReviewColorPreset = func(c *player.Core, preset string) {
		if r := studio(c); r != nil {
			r.report(r.controller.SetColorPreset(color.Preset(preset)))
		}
	}
	d.OnLoadReviewLUT = func(c *player.Core) {
		if r := session(c); r != nil {
			path, err := r.ChooseLUTPath()
			if err != nil {
				r.report(err)
				return
			}
			r.loadReviewLUT(path)
		}
	}
	d.OnToggleReviewLUTBypass = func(c *player.Core) {
		if r := studio(c); r != nil {
			r.report(r.controller.ToggleLUTBypass())
		}
	}
	d.OnSetReviewGuide = func(c *player.Core, aspect string) {
		if r := studio(c); r != nil {
			r.set(config.KeyReviewGuideAspect, aspect)
		}
	}
	d.OnToggleReviewScopes = func(c *player.Core) {
		if r := studio(c); r != nil {
			r.HUDActions().OnToggleScopes()
		}
	}
	d.OnToggleReviewAudioMeters = func(c *player.Core) {
		if r := studio(c); r != nil {
			r.HUDActions().OnToggleAudioMeter()
		}
	}
	d.OnOpenCompareFile = func(c *player.Core) {
		if r := session(c); r != nil {
			r.report(r.openCompareFile())
		}
	}
	d.OnExportReviewNLE = func(c *player.Core, format string) {
		if r := studio(c); r != nil {
			r.withClip(func() { r.MarkersPaneActions().OnExport(reviewFormat(uireview.ExportFormat(format))) })
		}
	}
	return d
}
