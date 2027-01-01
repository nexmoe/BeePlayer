// Adapted from Alma desktop-native/internal/app/{w5_activity,z5_actwheel}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	activityHoldTime   = 600 * time.Millisecond
	activitySettleTime = 700 * time.Millisecond
)

type activityScrollAnchor struct {
	list   *ui.ListElement[string, string]
	ctx    *ui.Context
	frames *ui.FrameLoop
	header ui.Element
	start  time.Time
	y      float32
}

func (a *Workspace) trackActivityScroll(list *ui.ListElement[string, string]) {
	anchor := &activityScrollAnchor{list: list, ctx: ui.Current()}
	// A zero-sized sibling places after the conversation list. MyGo can
	// lay out the corrected list again in the same frame, before painting.
	correction := ui.Box().PassThrough(true).
		Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).
		Placer(anchor)
	anchor.frames = ui.OnFrame(func(frame ui.Frame) bool {
		elapsed := frame.Now.Sub(anchor.start)
		if !anchor.header.Valid() || elapsed >= activitySettleTime {
			anchor.header = ui.Element{}
			return false
		}
		list.HoldPlace()
		if elapsed < activityHoldTime {
			correction.Relayout()
		}
		return true
	})
	anchor.frames.Stop()
	a.activityAnchor = anchor
	ui.OnCleanup(func() {
		if a.activityAnchor == anchor {
			a.activityAnchor = nil
		}
	})
}

func (a *Workspace) stopActivityScroll() {
	if anchor := a.activityAnchor; anchor != nil {
		anchor.header = ui.Element{}
		anchor.frames.Stop()
	}
}

func (a *activityScrollAnchor) hold(header ui.Element) {
	bounds := header.Bounds()
	if bounds.H <= 0 {
		return
	}
	a.header, a.start, a.y = header, a.ctx.Now(), bounds.Y
	a.frames.Start()
}

func (a *activityScrollAnchor) ContentSize() (float32, float32) { return 0, 0 }

func (a *activityScrollAnchor) Place(_, _ float32) {
	if !a.header.Valid() || a.ctx.Now().Sub(a.start) >= activityHoldTime {
		return
	}
	bounds := a.header.Bounds()
	if dy := bounds.Y - a.y; bounds.H > 0 && (dy < -0.5 || dy > 0.5) {
		a.list.ScrollBy(dy)
	}
}
