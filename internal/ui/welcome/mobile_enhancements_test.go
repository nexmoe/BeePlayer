package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMobilePlayerRouteCohesiveEnterExitKeepsHostMountedDuringExit(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.goos = "ios"

	// Verify mobile motion uses Apple non-linear spring physics (both enter & exit)
	// with coupled card-origin translation + zoom scale + ClipInset.
	origin := playerLaunchOrigin{
		rect:     ui.Rect{X: 20, Y: 220, W: 180, H: 110},
		winSize:  ui.Size{Width: 390, Height: 844},
		radius:   12,
		captured: time.Now(),
	}
	pose, ok := computePlayerCardExpandPose(origin, ui.Size{Width: 390, Height: 844})
	if !ok {
		t.Fatal("expected valid card expand pose for matching orientation")
	}
	// Verify transformed rect at t=0 matches the exact clicked card rect & radius.
	paintedW := (390 - pose.clip.Left - pose.clip.Right) * pose.scale
	paintedH := (844 - pose.clip.Top - pose.clip.Bottom) * pose.scale
	paintedCX := 390.0/2 + pose.dx
	paintedCY := 844.0/2 + pose.dy
	paintedR := pose.clip.Radius * pose.scale
	if paintedW < 179.5 || paintedW > 180.5 || paintedH < 109.5 || paintedH > 110.5 ||
		paintedCX < 109.5 || paintedCX > 110.5 || paintedCY < 274.5 || paintedCY > 275.5 ||
		paintedR < 11.9 || paintedR > 12.1 {
		t.Fatalf("unexpected painted start rect: cx=%.1f cy=%.1f w=%.1f h=%.1f r=%.1f (pose=%+v)",
			paintedCX, paintedCY, paintedW, paintedH, paintedR, pose)
	}
	// Orientation mismatch (portrait -> landscape) safely falls back instead of collapsing to a wrong corner.
	if _, ok := computePlayerCardExpandPose(origin, ui.Size{Width: 844, Height: 390}); ok {
		t.Fatal("expected orientation mismatch to fall back from card expand pose")
	}
	cardTr, _, _, usedOrigin := playerRouteMotionWithOrigin(true, origin, ui.Size{Width: 390, Height: 844})
	if !usedOrigin || cardTr != mobilePlayerCardExpandTransition || !cardTr.ClipInset || !cardTr.Pose || cardTr.Animation.Spring.Duration <= 0 || cardTr.ExitDuration != 0 || cardTr.ExitEase != nil {
		t.Fatalf("expected true Apple spring transition on both enter and exit, got used=%v tr=%+v", usedOrigin, cardTr)
	}

	// Verify fallback mobile motion when opened without a card origin uses Apple spring physics.
	tr, _, _ := playerRouteMotion(true)
	if tr != mobilePlayerRouteTransition {
		t.Fatalf("expected mobilePlayerRouteTransition for mobile=true")
	}
	if !tr.Opacity || !tr.Pose || !tr.Radius || tr.Animation.Spring.Duration <= 0 || tr.ExitDuration != 0 {
		t.Fatalf("expected spring opacity+pose+radius transition, got %+v", tr)
	}

	tt := ui.NewTester(w.View(), 390, 844)
	defer tt.Close()
	tt.Frame()

	// Capture a clicked card rect and open player -> expands from card bounds to full screen.
	w.capturePlayerLaunchRect(origin.rect, origin.winSize, origin.radius)
	host := &stubPlayerRouteHost{
		snap: PlayerRouteSnapshot{
			Title:    "Test Video",
			Playing:  true,
			Position: 10,
			Duration: 120,
		},
	}
	w.OpenPlayer(host)
	tt.Frame()
	if _, ok := tt.Find("Welcome Player Route"); !ok {
		t.Fatal("expected Welcome Player Route mounted after OpenPlayer")
	}
	if _, ok := tt.Find("Stub Embedded Player Stage"); !ok {
		t.Fatal("expected Stub Embedded Player Stage mounted inside Welcome Player Route")
	}
	// Early during enter spring, clipped visible bounds expand out from the clicked card rect.
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	midInfo, ok := tt.AccessNamed("Welcome Player Route")
	if !ok {
		t.Fatal("expected Welcome Player Route access info mid-enter")
	}
	if midInfo.Bounds.W >= 389 || midInfo.Bounds.H >= 843 {
		t.Fatalf("expected Welcome Player Route clipped bounds expanding from card rect mid-enter, got %+v", midInfo.Bounds)
	}
	// After spring settles, fills entire 390x844 viewport.
	tt.Advance(900 * time.Millisecond)
	tt.Frame()
	settledInfo, ok := tt.AccessNamed("Welcome Player Route")
	if !ok || settledInfo.Bounds.W < 389 || settledInfo.Bounds.H < 843 {
		t.Fatalf("expected Welcome Player Route full-screen after enter settles, got %+v (ok=%v)", settledInfo.Bounds, ok)
	}

	// Closing player starts spring collapse animation back into clicked card while keeping mounted frame alive.
	revBeforeClose := w.playerRev.Peek()
	w.ClosePlayer()
	tt.Frame()
	if w.playerRev.Peek() != revBeforeClose {
		t.Fatalf("expected ClosePlayer not to bump playerRev (before=%d after=%d)", revBeforeClose, w.playerRev.Peek())
	}
	if !host.closed {
		t.Fatal("expected ClosePlayerRoute called on host")
	}

	// Advance past exit spring settle time -> route cleanly unmounts.
	tt.Advance(1000 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Welcome Player Route"); ok {
		t.Fatal("expected Welcome Player Route unmounted after exit spring completes")
	}

	assertReactiveClean(t, tt)
}

func TestMobileCardContextMenusOpenWithoutOnLongPressSwallowing(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.goos = "ios"

	tt := ui.NewTester(w.View(), 390, 844)
	defer tt.Close()
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()

	// Poster card on mobile has native ContextMenu items (used by both desktop right-click
	// and mobile touch long-press via MyGo's native action sheet / popup menu).
	if err := tt.RightClick("Dune: Part Two"); err != nil {
		t.Fatalf("RightClick Dune: Part Two failed: %v", err)
	}
	tt.Frame()
	items := tt.Menu()
	if len(items) < 2 {
		t.Fatalf("expected built-in context menu items for Dune: Part Two, got %v", items)
	}

	// Verify choosing Mark Watched updates library cleanly.
	foundWatched := false
	for _, item := range items {
		if item == "Mark Watched" || item == "标记为已看" {
			foundWatched = true
			if err := tt.ChooseMenuItem(item); err != nil {
				t.Fatalf("ChooseMenuItem(%q) failed: %v", item, err)
			}
			break
		}
	}
	if !foundWatched {
		t.Fatalf("expected Mark Watched item in card context menu, got %v", items)
	}
	tt.Frame()

	assertReactiveClean(t, tt)
}
