package tvcontrol

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*testTimer
}

type testTimer struct {
	clock    *testClock
	at       time.Time
	callback func()
	stopped  bool
}

func newTestClock() *testClock {
	return &testClock{now: time.Unix(100, 0)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) AfterFunc(delay time.Duration, callback func()) timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &testTimer{clock: c, at: c.now.Add(delay), callback: callback}
	c.timers = append(c.timers, timer)
	return timer
}

func (t *testTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	active := !t.stopped
	t.stopped = true
	return active
}

func (c *testClock) advance(delta time.Duration) {
	target := c.Now().Add(delta)
	for {
		c.mu.Lock()
		var due *testTimer
		for _, timer := range c.timers {
			if !timer.stopped && !timer.at.After(target) && (due == nil || timer.at.Before(due.at)) {
				due = timer
			}
		}
		if due == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		c.now = due.at
		due.stopped = true
		c.mu.Unlock()
		due.callback()
	}
}

func (c *testClock) elapseWithoutTimers(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

func TestProgressiveSeekMergesTaps(t *testing.T) {
	clock := newTestClock()
	var previews []SeekPreview
	var commits []float64
	seeker := newProgressiveSeeker(clock, func(preview SeekPreview) {
		previews = append(previews, preview)
	}, func(delta float64) { commits = append(commits, delta) })
	tap := func(direction SeekDirection, position float64) {
		seeker.Press(direction, position)
		clock.advance(30 * time.Millisecond)
		seeker.Release(direction)
	}

	tap(SeekRight, 100)
	clock.advance(seekDebounce - 10*time.Millisecond)
	seeker.Press(SeekRight, 103)
	clock.advance(50 * time.Millisecond)
	seeker.Release(SeekRight)
	clock.advance(100 * time.Millisecond)
	tap(SeekRight, 109)
	tap(SeekLeft, 111)
	clock.advance(seekDebounce - time.Nanosecond)
	if len(commits) != 0 {
		t.Fatalf("seek committed before debounce: %v", commits)
	}
	clock.advance(time.Nanosecond)
	if !slices.Equal(commits, []float64{20}) {
		t.Fatalf("merged commits = %v", commits)
	}
	want := []SeekPreview{{110, 10, 0}, {120, 20, 0}, {130, 30, 0}, {120, 20, 0}}
	if !slices.Equal(previews, want) {
		t.Fatalf("previews = %+v, want %+v", previews, want)
	}

	tap(SeekLeft, 4)
	tap(SeekRight, 4)
	clock.advance(seekDebounce)
	if len(commits) != 1 || previews[len(previews)-2].PositionSec != 0 || previews[len(previews)-1].PositionSec != 4 {
		t.Fatalf("opposite taps at the start: %+v, commits %v", previews, commits)
	}
}

func TestProgressiveSeekShuttle(t *testing.T) {
	clock := newTestClock()
	var previews []SeekPreview
	var commits []float64
	seeker := newProgressiveSeeker(clock, func(preview SeekPreview) {
		previews = append(previews, preview)
	}, func(delta float64) { commits = append(commits, delta) })

	seeker.Press(SeekLeft, 100)
	clock.advance(shuttleDelay - time.Nanosecond)
	if len(previews) != 0 {
		t.Fatalf("shuttle began early: %+v", previews)
	}
	seeker.Press(SeekLeft, 90) // Directional input repeat.
	seeker.Release(SeekRight)
	clock.advance(time.Nanosecond)
	if got := previews[len(previews)-1]; got != (SeekPreview{PositionSec: 100, Speed: 2}) {
		t.Fatalf("first shuttle preview: %+v", got)
	}
	for _, tier := range []struct {
		wait time.Duration
		want int
	}{{600 * time.Millisecond, 5}, {time.Second, 15}, {time.Second, 30}} {
		clock.advance(tier.wait)
		if got := previews[len(previews)-1].Speed; got != tier.want {
			t.Fatalf("shuttle speed %d, want %d", got, tier.want)
		}
	}
	clock.advance(250 * time.Millisecond)
	if len(commits) != 0 {
		t.Fatalf("commit while holding: %v", commits)
	}
	seeker.Release(SeekLeft)
	last := previews[len(previews)-1]
	if len(commits) != 1 || math.Abs(commits[0]-(-28.7)) > 1e-8 || math.Abs(last.PositionSec-71.3) > 1e-8 {
		t.Fatalf("final target %+v, commits %v", last, commits)
	}
	clock.advance(time.Second)
	if len(commits) != 1 || previews[len(previews)-1] != last {
		t.Fatal("shuttle timer survived release")
	}
}

func TestProgressiveSeekCancelAndQueuedTimers(t *testing.T) {
	clock := newTestClock()
	var commits []float64
	var previews []SeekPreview
	seeker := newProgressiveSeeker(clock, func(preview SeekPreview) {
		previews = append(previews, preview)
	}, func(delta float64) { commits = append(commits, delta) })
	seeker.Press(SeekRight, 40)
	seeker.Release(SeekRight)
	oldTimer := clock.timers[len(clock.timers)-1]
	seeker.Cancel()
	oldTimer.callback() // Simulate a timer already queued during cancellation.
	clock.advance(time.Second)
	if len(commits) != 0 {
		t.Fatalf("cancelled tap committed: %v", commits)
	}

	seeker.Press(SeekRight, 40)
	seeker.Release(SeekRight)
	seeker.Press(SeekLeft, 41)
	clock.advance(500 * time.Millisecond)
	seeker.Release(SeekLeft)
	if len(commits) != 1 || math.Abs(commits[0]-9.8) > 1e-8 {
		t.Fatalf("shuttle did not retain the tap preview: %v", commits)
	}

	seeker.Press(SeekRight, 55)
	clock.advance(shuttleDelay)
	shuttling := len(previews)
	seeker.Cancel()
	clock.advance(time.Second)
	seeker.Release(SeekRight)
	if len(commits) != 1 || len(previews) != shuttling {
		t.Fatalf("cancelled shuttle emitted more updates: %v, %v", commits, previews)
	}
}

func TestBackGuard(t *testing.T) {
	clock := newTestClock()
	guard := NewBackGuard(true)
	guard.now = clock.Now

	if guard.Press(false) != BackExit || guard.Press(true) != BackPromptConfirm {
		t.Fatal("guard must prompt only during playback")
	}
	clock.advance(backWindow + time.Nanosecond)
	if guard.Press(true) != BackPromptConfirm {
		t.Fatal("expired press exited playback")
	}
	clock.advance(backWindow)
	if guard.Press(true) != BackExit || guard.Press(true) != BackPromptConfirm {
		t.Fatal("second press should exit and disarm the guard")
	}
	guard.Reset()
	if guard.Press(true) != BackPromptConfirm {
		t.Fatal("reset must disarm the previous prompt")
	}
	guard.SetEnabled(false)
	if guard.Press(true) != BackExit {
		t.Fatal("disabled guard blocked exit")
	}
	guard.SetEnabled(true)
	if guard.Press(true) != BackPromptConfirm || guard.Press(false) != BackExit || guard.Press(true) != BackPromptConfirm {
		t.Fatal("a new playback session must start without an armed guard")
	}
}

func TestFocusMemoryLRU(t *testing.T) {
	memory := NewFocusMemory(2)
	memory.Remember("home", "hero")
	memory.Remember("library", "movie")
	if key, ok := memory.Restore("home"); !ok || key != "hero" {
		t.Fatalf("home focus = %q, %v", key, ok)
	}
	memory.Remember("sources", "smb")
	if _, ok := memory.Restore("library"); ok {
		t.Fatal("least recently used scope was retained")
	}
	memory.Remember("home", "continue")
	if key, ok := memory.Restore("home"); !ok || key != "continue" {
		t.Fatalf("updated focus = %q, %v", key, ok)
	}
	memory.Clear("home")
	memory.Clear("missing")
	if _, ok := memory.Restore("home"); ok {
		t.Fatal("cleared scope restored")
	}
	var zero FocusMemory
	zero.Remember("", "")
	if key, ok := zero.Restore(""); !ok || key != "" {
		t.Fatalf("empty focus key = %q, %v", key, ok)
	}
}

func TestFocusMemoryConcurrentAccess(t *testing.T) {
	memory := NewFocusMemory(2)
	var work sync.WaitGroup
	for range 8 {
		work.Go(func() {
			for range 100 {
				memory.Remember("home", "hero")
				memory.Restore("library")
				memory.Clear("home")
			}
		})
	}
	work.Wait()
}

func TestSafeApplyCountdownAndExpiry(t *testing.T) {
	clock := newTestClock()
	controller := &SafeApplyController{clock: clock}
	applied := false
	rollbackCount := 0
	err := controller.Apply(func() error {
		if controller.RemainingSeconds() != 0 {
			t.Fatal("countdown started before the setting was applied")
		}
		applied = true
		return nil
	}, func() {
		applied = false
		rollbackCount++
	})
	if err != nil || !applied || controller.RemainingSeconds() != 10 {
		t.Fatalf("initial apply: %v, applied %v, remaining %d", err, applied, controller.RemainingSeconds())
	}
	clock.advance(1100 * time.Millisecond)
	if got := controller.RemainingSeconds(); got != 9 {
		t.Fatalf("countdown = %d", got)
	}
	clock.advance(8899 * time.Millisecond)
	if !applied || controller.RemainingSeconds() != 1 {
		t.Fatal("setting rolled back early")
	}
	clock.advance(time.Millisecond)
	if applied || rollbackCount != 1 || controller.RemainingSeconds() != 0 || controller.Confirm() || controller.Cancel() {
		t.Fatal("expired setting did not roll back exactly once")
	}
}

func TestSafeApplyConfirmCancelReplaceAndFailure(t *testing.T) {
	clock := newTestClock()
	controller := &SafeApplyController{clock: clock}
	setting := 0
	apply := func(value int) {
		t.Helper()
		if err := controller.Apply(func() error { setting = value; return nil }, func() { setting = 0 }); err != nil {
			t.Fatal(err)
		}
	}
	apply(1)
	clock.advance(2 * time.Second)
	if !controller.Confirm() {
		t.Fatal("confirmation was rejected")
	}
	clock.advance(20 * time.Second)
	if setting != 1 || controller.RemainingSeconds() != 0 {
		t.Fatal("confirmed setting was rolled back")
	}
	apply(2)
	stale := clock.timers[len(clock.timers)-1]
	settingBeforeReplacement := -1
	err := controller.Apply(func() error {
		settingBeforeReplacement = setting
		setting = 3
		return nil
	}, func() { setting = 0 })
	if err != nil || settingBeforeReplacement != 0 {
		t.Fatalf("replacement did not roll back first: %v, value %d", err, settingBeforeReplacement)
	}
	stale.callback()
	if setting != 3 || !controller.Cancel() || setting != 0 || controller.Cancel() {
		t.Fatal("replacement rolled back the wrong change")
	}

	apply(4)
	clock.elapseWithoutTimers(applyTimeout)
	if controller.Confirm() || setting != 0 {
		t.Fatal("delayed timer allowed confirmation after expiry")
	}

	wantErr := errors.New("apply failed")
	err = controller.Apply(func() error { setting = 5; return wantErr }, func() { setting = 0 })
	if !errors.Is(err, wantErr) || setting != 0 || controller.RemainingSeconds() != 0 {
		t.Fatal("failed apply did not roll back its partial change")
	}
}

func TestSafeApplyConcurrentConfirmAndCancel(t *testing.T) {
	controller := &SafeApplyController{clock: newTestClock()}
	var rollbacks atomic.Int32
	if err := controller.Apply(func() error { return nil }, func() { rollbacks.Add(1) }); err != nil {
		t.Fatal(err)
	}

	var work sync.WaitGroup
	var confirmed, cancelled bool
	work.Go(func() { confirmed = controller.Confirm() })
	work.Go(func() { cancelled = controller.Cancel() })
	work.Wait()
	if confirmed == cancelled || (rollbacks.Load() == 1) != cancelled || controller.RemainingSeconds() != 0 {
		t.Fatalf("confirmed %v, cancelled %v, rollbacks %d", confirmed, cancelled, rollbacks.Load())
	}
}

func TestLANPairCompanion(t *testing.T) {
	clock := newTestClock()
	sources := make(chan MediaSource, 6)
	casts := make(chan string, 1)
	logs := &testLogs{Reader: strings.NewReader("diagnostic data"), closed: make(chan struct{})}
	server := newTestPairServer(t, clock, LANPairCallbacks{
		AddSource: func(_ context.Context, source MediaSource) error {
			sources <- source
			return nil
		},
		Cast: func(_ context.Context, address string) error {
			casts <- address
			return nil
		},
		DiagnosticLogs: func(context.Context) (io.ReadCloser, error) { return logs, nil },
	})
	info, err := server.Start()
	if err != nil {
		t.Fatal(err)
	}
	if !info.ExpiresAt.Equal(clock.Now().Add(pairLifetime)) || len(info.QR) != 41 {
		t.Fatalf("unexpected pairing metadata: %+v", info.ExpiresAt)
	}
	info.QR[0][0] = true
	again, err := server.Start()
	if err != nil || again.URL != info.URL || again.QR[0][0] {
		t.Fatalf("active session was not reused with a fresh QR snapshot: %v", err)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	header, body := pairRequest(t, client, http.MethodGet, info.URL, nil, http.StatusOK)
	if header.Get("Cache-Control") != "no-store" || header.Get("Referrer-Policy") != "no-referrer" ||
		!strings.Contains(body, "BeePlayer TV") || !strings.Contains(body, `action="source"`) ||
		!strings.Contains(body, `action="cast"`) || !strings.Contains(body, `href="logs"`) {
		t.Fatalf("incomplete companion page or headers: %+v", header)
	}
	parsed, err := url.Parse(info.URL)
	if err != nil {
		t.Fatal(err)
	}
	unpaired := info.URL[:len(info.URL)-len(parsed.Path)] + "/pair/incorrect/"
	pairRequest(t, client, http.MethodGet, unpaired, nil, http.StatusNotFound)
	pairRequest(t, client, http.MethodPost, unpaired+"cast", url.Values{"url": {"https://example.com"}}, http.StatusNotFound)
	pairRequest(t, client, http.MethodGet, info.URL+"cast", nil, http.StatusMethodNotAllowed)
	pairRequest(t, client, http.MethodPost, info.URL+"cast", url.Values{"url": {"file:///etc/hosts"}}, http.StatusBadRequest)
	pairRequest(t, client, http.MethodPost, info.URL+"cast", url.Values{"url": {strings.Repeat("x", maxFormBytes+1)}}, http.StatusRequestEntityTooLarge)
	if len(casts) != 0 {
		t.Fatal("invalid or unauthorized cast reached callback")
	}

	for _, protocol := range []SourceProtocol{SourceSMB, SourceWebDAV, SourceS3, SourceEmby, SourceJellyfin, SourcePlex} {
		sourceURL := "https://media.example.net"
		if protocol == SourceSMB {
			sourceURL = "smb://media.example.net/movies"
		}
		values := url.Values{
			"protocol": {string(protocol)}, "name": {"Movies"}, "url": {sourceURL}, "username": {"a"},
			"password": {"secret"}, "token": {"token"}, "bucket": {"videos"}, "region": {"auto"},
		}
		_, body := pairRequest(t, client, http.MethodPost, info.URL+"source", values, http.StatusOK)
		if !strings.Contains(body, "Source added.") || strings.Contains(body, `value="secret"`) {
			t.Fatal("source success response is missing or contains submitted credentials")
		}
		want := MediaSource{Protocol: protocol, Name: "Movies", URL: sourceURL, Username: "a", Password: "secret", Token: "token", Bucket: "videos", Region: "auto"}
		select {
		case got := <-sources:
			if got != want {
				t.Fatalf("source payload = %+v", got)
			}
		default:
			t.Fatal("source callback was omitted")
		}
	}

	pairRequest(t, client, http.MethodPost, info.URL+"cast", url.Values{"url": {" https://example.com/movie "}}, http.StatusOK)
	select {
	case got := <-casts:
		if got != "https://example.com/movie" {
			t.Fatalf("cast payload = %q", got)
		}
	default:
		t.Fatal("cast callback was omitted")
	}
	header, body = pairRequest(t, client, http.MethodGet, info.URL+"logs", nil, http.StatusOK)
	if body != "diagnostic data" || header.Get("Content-Disposition") != `attachment; filename="beeplayer-diagnostics.log"` {
		t.Fatalf("log response body %q, headers %+v", body, header)
	}
	select {
	case <-logs.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("diagnostics reader was not closed")
	}

	clock.advance(pairLifetime)
	pairRequest(t, client, http.MethodGet, info.URL, nil, http.StatusGone)
	rotated, err := server.Start()
	if err != nil || rotated.URL == info.URL {
		t.Fatalf("expired token was not rotated: %v", err)
	}
	pairRequest(t, client, http.MethodGet, rotated.URL, nil, http.StatusOK)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	rotatedURL, err := url.Parse(rotated.URL)
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.DialTimeout("tcp4", rotatedURL.Host, 5*time.Second)
	if err == nil {
		connection.Close()
		t.Fatal("listener is still open after Close")
	}
}

type testLogs struct {
	*strings.Reader
	closed chan struct{}
}

func (l *testLogs) Close() error {
	close(l.closed)
	return nil
}

func TestLANPairCallbackErrorsAndUnavailableActions(t *testing.T) {
	server := newTestPairServer(t, newTestClock(), LANPairCallbacks{
		AddSource: func(context.Context, MediaSource) error { return errors.New("private callback error") },
	})
	info, err := server.Start()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	pairRequest(t, client, http.MethodPost, info.URL+"source", url.Values{
		"protocol": {"s3"}, "url": {"https://media.example.com"},
	}, http.StatusBadRequest)
	_, body := pairRequest(t, client, http.MethodPost, info.URL+"source", url.Values{
		"protocol": {"s3"}, "url": {"https://media.example.com"}, "bucket": {"movies"},
	}, http.StatusBadGateway)
	if strings.Contains(body, "private callback error") {
		t.Fatal("callback error leaked to the browser")
	}
	pairRequest(t, client, http.MethodPost, info.URL+"cast", url.Values{"url": {"https://example.com/movie"}}, http.StatusServiceUnavailable)
	pairRequest(t, client, http.MethodGet, info.URL+"logs", nil, http.StatusServiceUnavailable)
}

func TestLANPairCloseCancelsInFlightRequest(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	server := newTestPairServer(t, newTestClock(), LANPairCallbacks{
		Cast: func(ctx context.Context, _ string) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		},
	})
	info, err := server.Start()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		resp, err := client.PostForm(info.URL+"cast", url.Values{"url": {"https://example.com/movie"}})
		if err == nil {
			resp.Body.Close()
		}
	}()
	await := func(signal chan struct{}, message string) {
		t.Helper()
		select {
		case <-signal:
		case <-time.After(5 * time.Second):
			t.Fatal(message)
		}
	}
	await(started, "cast callback did not start")
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	await(stopped, "cast callback did not receive cancellation")
	await(finished, "client request did not finish")
}

func newTestPairServer(t *testing.T, clock *testClock, callbacks LANPairCallbacks) *LANPairServer {
	t.Helper()
	server := NewLANPairServer(callbacks)
	server.now = clock.Now
	server.address = func() (netip.Addr, error) { return netip.MustParseAddr("127.0.0.1"), nil }
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	return server
}

func pairRequest(t *testing.T, client *http.Client, method, address string, form url.Values, want int) (http.Header, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != want {
		t.Fatalf("%s %s status %d, want %d", method, address, response.StatusCode, want)
	}
	return response.Header, string(body)
}

func TestPairingQRStructureAndCapacity(t *testing.T) {
	const payload = "http://192.168.100.254:65535/pair/0123456789abcdef0123456789abcdef/"
	matrix, err := pairingQR(payload)
	if err != nil {
		t.Fatal(err)
	}
	for y, row := range matrix {
		if len(row) != 41 {
			t.Fatalf("QR row %d width = %d", y, len(row))
		}
		for x, dark := range row {
			if (x < 4 || y < 4 || x >= 37 || y >= 37) && dark {
				t.Fatalf("dark module in quiet zone at %d,%d", x, y)
			}
		}
	}
	for _, position := range [][2]int{{7, 7}, {7, 33}, {33, 7}, {30, 30}} {
		if !matrix[position[0]][position[1]] {
			t.Fatalf("missing finder/alignment center at %v", position)
		}
	}
	changed, err := pairingQR(payload[:len(payload)-2] + "e/")
	if err != nil || slices.EqualFunc(matrix, changed, slices.Equal) {
		t.Fatal("changing the token did not change the QR")
	}
	if _, err := pairingQR(strings.Repeat("a", 79)); err == nil {
		t.Fatal("oversize QR payload was accepted")
	}
}
