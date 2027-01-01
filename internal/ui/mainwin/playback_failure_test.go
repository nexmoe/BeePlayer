package mainwin

import (
	"context"
	"errors"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestPlaybackPreparationFeedback(t *testing.T) {
	mw, _, cfg, _ := newTestMainWindow(t)
	if err := cfg.Set(config.KeyShowBufferingThrobber, false); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(mw.View, 360, 480)
	t.Cleanup(tt.Close)
	var retryCtx context.Context
	var finishRetry func(error)
	stale, finishStale := mw.BeginPlaybackPreparation(nil)
	_, finish := mw.BeginPlaybackPreparation(func() {
		retryCtx, finishRetry = mw.BeginPlaybackPreparation(nil)
	})
	if !errors.Is(stale.Err(), context.Canceled) {
		t.Fatal("new playback did not cancel the previous preparation")
	}
	finishStale(errors.New("stale error"))
	tt.Frame()
	preparing, failed := i18n.T("player.preparing"), i18n.T("player.failure.title")
	if !tt.HasExactText(preparing) || tt.HasExactText(failed) {
		t.Fatalf("player should show preparation for the latest request: %v", tt.Texts())
	}
	finish(model.ErrPlaybackSourceUnavailable)
	tt.Frame()
	if tt.HasExactText(preparing) || !tt.HasExactText(failed) || !tt.HasText(i18n.T("player.failure.network")) {
		t.Fatalf("player should show the preparation failure: %v", tt.Texts())
	}
	if err := tt.Click(i18n.T("player.failure.retry")); err != nil {
		t.Fatal(err)
	}
	if retryCtx == nil || !tt.HasExactText(preparing) || tt.HasExactText(failed) {
		t.Fatalf("retry should start fresh preparation: %v", tt.Texts())
	}
	mw.cleanup()
	if !errors.Is(retryCtx.Err(), context.Canceled) {
		t.Fatal("closing the player did not cancel preparation")
	}
	finishRetry(errors.New("late error after close"))
	tt.Frame()
	if tt.HasExactText(preparing) || tt.HasExactText(failed) {
		t.Fatalf("preparation feedback remained after closing: %v", tt.Texts())
	}
}

func TestPlaybackFailureOverlay(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	tt := ui.NewTester(mw.View, 360, 480)
	t.Cleanup(tt.Close)
	title := i18n.T("player.failure.title")
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StateIdle
		s.PlaybackFailure = &player.PlaybackFailure{Title: "Episode 6", Network: true}
	})
	for range 4 {
		tt.Frame()
	}
	if !tt.HasExactText(title) || !tt.HasText(i18n.T("player.failure.network")) || !tt.HasText("Episode 6") {
		t.Fatalf("failure state missing from idle player: %v", tt.Texts())
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StateLoading
		s.PlaybackFailure = nil
	})
	for range 4 {
		tt.Frame()
	}
	if tt.HasExactText(title) {
		t.Fatal("failure remained visible after opening media")
	}
}

func TestPlaybackFailureCardRetryAndClamp(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)
	var retries int
	var shouldFail bool

	renderCard := func() {
		stageSize := ui.Current().Size()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0))).Children(func() {
			mw.renderPlaybackFailureCard(
				stageSize,
				stageSize,
				"S01E01 · 第01集",
				i18n.T("player.failure.network"),
				true,
				func() error {
					retries++
					if shouldFail {
						return errors.New("stream unreachable")
					}
					return nil
				},
			)
		})
	}

	tt := ui.NewTester(renderCard, 260, 360)
	t.Cleanup(tt.Close)
	for range 6 {
		tt.Frame()
	}

	retryLabel := i18n.T("player.failure.retry")
	if !tt.HasExactText(retryLabel) {
		t.Fatalf("expected retry button %q, texts=%v", retryLabel, tt.Texts())
	}
	if tt.HasText(i18n.T("player.failure.retryError")) {
		t.Fatalf("retry error should stay hidden before retry fails")
	}
	cardRect, ok := tt.Find(i18n.T("player.failure.title"))
	if !ok {
		t.Fatalf("expected failure card node")
	}
	if cardRect.W > 228.5 {
		t.Fatalf("failure card width %.1f exceeded clamped narrow viewport width 228", cardRect.W)
	}

	shouldFail = true
	if err := tt.Click(retryLabel); err != nil {
		t.Fatalf("click retry button: %v", err)
	}
	for range 6 {
		tt.Frame()
	}
	if retries != 1 {
		t.Fatalf("expected 1 retry invocation, got %d", retries)
	}
	if !tt.HasText(i18n.T("player.failure.retryError")) {
		t.Fatalf("expected retry error alert after failed retry, texts=%v", tt.Texts())
	}
}
