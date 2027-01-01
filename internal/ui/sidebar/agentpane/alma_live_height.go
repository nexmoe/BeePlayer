// Adapted from Alma desktop-native/internal/app/w5_floor.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	liveFloorRelease = 240 * time.Millisecond
	liveFloorSlack   = 0.4
	liveFloorHand    = 800 * time.Millisecond
)

// Keep spontaneous folds from bouncing a bottom-anchored conversation.
// Measure the natural height of the inner column, never the floor itself.
func renderLiveReply(live ui.Reader[bool], viewport ui.Reader[float32], opts replyOptions, render func(replyOptions)) {
	ctx := ui.Current()
	floor := ui.NewAnimated(0, ui.Animation{Duration: liveFloorRelease, Ease: ui.CubicBezier(0, 0, .58, 1)})
	var hand time.Time
	if opts.turnFoldRev != nil {
		ui.Watch(opts.turnFoldRev.Get, func(cur, prev int) {
			if cur != prev && ui.Untrack(live.Get) {
				hand = ctx.Now()
				floor.Jump(0)
			}
		})
	}
	onFold := opts.onFold
	opts.onFold = func(header ui.Element) {
		// Let an explicit fold reclaim its space through the collapse spring.
		if onFold != nil {
			onFold(header)
		}
		hand = ctx.Now()
		floor.Jump(0)
	}
	ui.Column().Label("Agent Assistant Streaming").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		return s.MinHeight(floor.Get())
	})).Children(func() {
		body := ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(6))
		body.Children(func() { render(opts) })
		size := body.Size()
		type measure struct {
			live         bool
			height, view float32
		}
		ui.Watch(func() measure {
			return measure{live.Get(), size.Get().Height, viewport.Get()}
		}, func(cur, prev measure) {
			h := cur.height
			switch {
			case cur.live:
				if h <= 0 {
					return
				}
				held := floor.Peek()
				if h > held || (!hand.IsZero() && ctx.Now().Sub(hand) < liveFloorHand) {
					held = h
				} else {
					held = min(held, h+liveFloorSlack*cur.view)
				}
				floor.Jump(held)
			case opts.DisableAnim || h < prev.height-.5:
				// A fold on the terminal frame or during release takes priority.
				floor.Jump(0)
			case prev.live:
				floor.Set(0)
			}
		})
	})
}
