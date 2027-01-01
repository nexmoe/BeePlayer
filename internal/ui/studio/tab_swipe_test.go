package studio

import (
	"testing"
	"time"
)

func TestTabSwipeStateTransitionsAndEdgeExclusion(t *testing.T) {
	var st TabSwipeState
	t0 := time.Unix(1000, 0)

	// Starting within the left/right 24 DIP system back-swipe edge must be ignored.
	if st.Begin(10, 10, 390, true, true, t0) {
		t.Fatal("expected left-edge gesture start to be ignored")
	}
	if st.Begin(380, 380, 390, true, true, t0) {
		t.Fatal("expected right-edge gesture start to be ignored")
	}
	if st.Begin(200, 200, 390, false, false, t0) {
		t.Fatal("expected single-tab container not to arm swipe")
	}

	// Interior swipe left -> advances to next tab (+1).
	if !st.Begin(200, 200, 390, true, true, t0) {
		t.Fatal("expected interior start to arm tab swipe")
	}
	if dx, engaged := st.Update(195, t0.Add(16*time.Millisecond)); engaged || dx != 0 {
		t.Fatalf("expected sub-slop move not to engage, got engaged=%v dx=%.1f", engaged, dx)
	}
	dx, engaged := st.Update(110, t0.Add(80*time.Millisecond))
	if !engaged || dx >= 0 {
		t.Fatalf("expected horizontal swipe left to engage with negative dx, got engaged=%v dx=%.1f", engaged, dx)
	}
	if delta := st.End(90, t0.Add(120*time.Millisecond), false); delta != 1 {
		t.Fatalf("expected swipe left commit delta=+1, got %d", delta)
	}

	// Interior swipe right -> goes to previous tab (-1).
	if !st.Begin(150, 150, 390, true, true, t0) {
		t.Fatal("expected interior start to arm swipe right")
	}
	st.Update(260, t0.Add(90*time.Millisecond))
	if delta := st.End(280, t0.Add(130*time.Millisecond), false); delta != -1 {
		t.Fatalf("expected swipe right commit delta=-1, got %d", delta)
	}

	// Swiping past first tab applies rubber-band damping and does not commit.
	if !st.Begin(150, 150, 390, false, true, t0) {
		t.Fatal("expected start to arm when canNext=true")
	}
	damped, engaged := st.Update(270, t0.Add(80*time.Millisecond))
	if !engaged || damped > TabSwipeBoundaryMaxOffset+0.01 {
		t.Fatalf("expected rubber-band damping <= %.1f when canPrev=false, got engaged=%v dx=%.1f", TabSwipeBoundaryMaxOffset, engaged, damped)
	}
	if delta := st.End(270, t0.Add(140*time.Millisecond), false); delta != 0 {
		t.Fatalf("expected no commit when canPrev=false, got %d", delta)
	}

	// Canceled gesture never commits.
	st.Begin(200, 200, 390, true, true, t0)
	st.Update(80, t0.Add(60*time.Millisecond))
	if delta := st.End(80, t0.Add(100*time.Millisecond), true); delta != 0 {
		t.Fatalf("expected canceled swipe delta=0, got %d", delta)
	}
}
