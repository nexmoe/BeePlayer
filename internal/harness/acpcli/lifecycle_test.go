// Adapted from Alma acpsession/{g_compactguard,turnguard}_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package acpcli

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestCompactGuardReadsWindowAndContext(t *testing.T) {
	// Given a user-configured CLI window in either plain or abbreviated form.
	for in, want := range map[string]int{"200000": 200000, "200k": 200000, "1M": 1000000, " 150_000 ": 150000, "auto": 0, "": 0, "12": 0} {
		// When reading that window and the CLI's own update.
		w, ok := CompactWindowOf(map[string]*string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW": &in})
		// Then invalid windows are ignored and zero usage is preserved.
		if w != want || ok != (want > 0) {
			t.Fatalf("window %q = %d", in, w)
		}
	}
	for _, n := range []int{0, 305922} {
		if used, ok := UsedOf(map[string]any{"sessionUpdate": "usage_update", "used": float64(n)}); !ok || used != n {
			t.Fatalf("used %d", used)
		}
	}
	if !CompactDue(305922, 200000) || !CompactDue(180000, 200000) || CompactDue(150000, 200000) || CompactDue(1, 0) {
		t.Fatal("due at 90 percent of the window")
	}
	if CompactCommand(true, nil) != "/compact" || CompactCommand(false, []AvailableCommand{{Name: "review"}, {Name: "compact"}}) != "/compact" || CompactCommand(false, []AvailableCommand{{Name: "/compress"}}) != "/compress" || CompactCommand(false, []AvailableCommand{{Name: "review"}}) != "" {
		t.Fatal("unexpected command")
	}
}

func TestGuardCancelIgnored(t *testing.T) {
	for _, cooperative := range []bool{true, false} {
		name := "user can stop an unresponsive agent after the grace period"
		if cooperative {
			name = "user stops a prompt without killing a cooperative agent"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Given an in-flight prompt and a virtual clock.
				cancelled := make(chan string, 1)
				ignored := make(chan time.Time, 1)
				finish := make(chan struct{})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				guard := NewTurnGuard(TurnHooks{OnCancelIgnored: func() { ignored <- time.Now() }}, 0)
				go guard.Prompt(ctx, "s1", func(id string) { cancelled <- id }, func() (any, error) { <-finish; return nil, nil })
				synctest.Wait()
				// When the user stops, the agent is notified immediately.
				start := time.Now()
				cancel()
				if id := <-cancelled; id != "s1" {
					t.Fatal(id)
				}
				// Then only a prompt still open after the full grace gets force-closed.
				if cooperative {
					close(finish)
					synctest.Wait()
					<-time.After(DefaultCancelGrace)
					synctest.Wait()
					if len(ignored) != 0 || guard.HasInflight() {
						t.Fatal("cancelled prompt remained active")
					}
				} else {
					if got := (<-ignored).Sub(start); got != 10*time.Second {
						t.Fatal(got)
					}
					close(finish)
				}
			})
		})
	}
}
