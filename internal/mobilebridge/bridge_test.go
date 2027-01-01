package mobilebridge

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

func TestPluginManifest(t *testing.T) {
	var cfg struct {
		Mobile struct {
			ID           string
			IOS, Android struct {
				Class   string
				Sources []string
			}
		}
	}
	data, err := os.ReadFile("mygo-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Mobile.ID != pluginID {
		t.Fatalf("plugin ID %q", cfg.Mobile.ID)
	}
	for _, p := range []struct {
		Class   string
		Sources []string
	}{cfg.Mobile.IOS, cfg.Mobile.Android} {
		if p.Class != "BeePlayerBridgePlugin" || len(p.Sources) == 0 {
			t.Fatalf("missing plugin registration: %+v", p)
		}
		for _, pattern := range p.Sources {
			files, err := fs.Glob(os.DirFS("."), pattern)
			if err != nil || len(files) < 2 {
				t.Fatalf("sources %q: %v %v", pattern, files, err)
			}
		}
	}
}

func TestNoHost(t *testing.T) {
	if Available() {
		t.Skip("running inside a host")
	}
	ctx := t.Context()
	_, viewErr := NewVideoView(nil, false, nil)
	_, pickErr := PickDirectory(ctx)
	_, fdErr := OpenDocument(ctx, "tree", "file")
	_, scopeErr := StartAccessing(ctx, "bookmark")
	_, codecErr := HardwareDecoders(ctx)
	_, tvErr := IsAndroidTV(ctx)
	_, surroundErr := AudioSPDIF(ctx)
	for _, err := range []error{viewErr, pickErr, fdErr, scopeErr, codecErr, tvErr, surroundErr,
		EnterPiP(ctx, 16, 9), SetFrameRate(ctx, 23.976), RequestAudioFocus(ctx), AbandonAudioFocus(ctx),
		SetVolume(ctx, 0.5), SetBrightness(ctx, 0.4), SetTabBarTitles(ctx, []string{"Home", "Library"}),
		SetTabBarHidden(ctx, true), SetTabBarHidden(ctx, false),
		SetNativePlayerChrome(ctx, true), SetNativePlayerChrome(ctx, false)} {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("expected unsupported, got %v", err)
		}
	}
	if err := SetTabBarTitles(ctx, nil); err != nil {
		t.Fatalf("empty SetTabBarTitles should be no-op, got %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := OpenDocument(cancelled, "tree", "file"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestControlBounds(t *testing.T) {
	ctx := t.Context()
	for _, err := range []error{SetVolume(ctx, math.NaN()), SetVolume(ctx, -0.1), SetBrightness(ctx, 1.01),
		EnterPiP(ctx, 0, 9), SetFrameRate(ctx, math.Inf(1)), SetFrameRate(ctx, -1)} {
		if !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("invalid input: %v", err)
		}
	}
}

func TestSynchronousSurfaceDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release, done := make(chan SurfaceEvent, 1), make(chan struct{}), make(chan struct{})
		v := &VideoView{token: nextToken.Add(1), onSurface: func(e SurfaceEvent) {
			entered <- e
			<-release
		}}
		views.Store(v.token, v)
		defer views.Delete(v.token)
		dispatch(v.token, SurfaceEvent{Kind: registerView, Handle: 9})
		if v.NativeView() != 9 {
			t.Fatal("missing platform view")
		}
		lost := SurfaceEvent{Kind: SurfaceDestroyed, Handle: 22}
		go func() {
			dispatch(v.token+1, lost)
			dispatch(v.token, lost)
			close(done)
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("destroy returned before detaching")
		default:
		}
		if got := <-entered; got != lost {
			t.Fatalf("unexpected event: %v", got)
		}
		close(release)
		<-done
		views.Delete(v.token)
		dispatch(v.token, lost)
		if len(entered) != 0 {
			t.Fatal("callback after unregister")
		}
	})
}

func TestCloudKitBridgeWire(t *testing.T) {
	ctx := t.Context()
	var methods []string
	b := cloudKitBridge{invoke: func(_ context.Context, method string, args, out any) error {
		methods = append(methods, method)
		const r = `{"recordName":"abc","recordType":"SyncCheckpoint","dataB64":"QQ==","assetB64":"Qg=="}`
		switch method {
		case "ckSaveRecord":
			raw, _ := json.Marshal(args)
			var v map[string]string
			if json.Unmarshal(raw, &v) != nil || v["dataB64"] != "QQ==" || v["assetB64"] != "Qg==" {
				t.Fatal(string(raw))
			}
		case "ckFetchRecord":
			return json.Unmarshal([]byte(r), out)
		case "ckListRecords":
			if !slices.Equal(args.(map[string][]string)["recordTypes"], []string{syncv2.RecordDevice, syncv2.RecordCheckpoint}) {
				t.Fatalf("expected a single manifest enumeration, got %v", args)
			}
			return json.Unmarshal([]byte("["+r+"]"), out)
		case "ckFetchChanges":
			return json.Unmarshal([]byte(`{"token":"opaque","more":true,"records":[`+r+`]}`), out)
		}
		return nil
	}}
	if err := b.Available(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := b.FetchRecord(ctx, "abc")
	if err != nil || string(r.Asset) != "B" || string(r.Data) != "A" {
		t.Fatalf("%+v %v", r, err)
	}
	if err = b.SaveRecord(ctx, r); err != nil {
		t.Fatal(err)
	}
	rows, err := b.ListRecords(ctx, syncv2.RecordDevice, syncv2.RecordCheckpoint)
	if err != nil || len(rows) != 1 || rows[0].RecordName != "abc" {
		t.Fatal(err)
	}
	page, err := b.FetchChanges(ctx, "", 100)
	if err != nil || len(page.Records) != 1 || !page.More || page.Token != "opaque" {
		t.Fatal(page, err)
	}
	off, err := b.Subscribe(ctx, func() {})
	if err != nil {
		t.Fatal(err)
	}
	off()
	if err = b.DeleteRecord(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if err = b.ResetZone(ctx); err != nil || len(methods) != 8 {
		t.Fatal(methods, err)
	}
	for code, want := range map[string]error{"CKNotFound": syncv2.ErrRecordNotFound, "CKExpired": syncv2.ErrTokenExpired, "CKConflict": syncv2.ErrRecordConflict, "CKUnavailable": syncv2.ErrICloudUnavailable} {
		b.invoke = func(context.Context, string, any, any) error { return &mygo.NativeError{Code: code} }
		if err = b.Available(ctx); !errors.Is(err, want) {
			t.Fatalf("%s mapped to %v", code, err)
		}
	}
}

func TestLANWakeupBridge(t *testing.T) {
	var calls []string
	var emit func(struct{})
	var subscribed bool
	var received int
	bridge := newLANWakeupBridge(func(_ context.Context, method string, args, out any) error {
		calls = append(calls, method)
		if subscribed != (method != "lanWakeupStop") {
			t.Fatalf("unexpected subscription state during %s", method)
		}
		if method == "lanWakeupStart" {
			data, err := json.Marshal(args)
			if err != nil || string(data) != `{"senderTag":"sender","vaultTag":"vault"}` {
				t.Fatalf("start payload %s: %v", data, err)
			}
		} else if args != nil {
			t.Fatalf("unexpected payload for %s", method)
		}
		return nil
	})
	bridge.subscribe = func(name string, fn func(struct{})) func() {
		if subscribed || name != "lan_wakeup" {
			t.Fatalf("unexpected subscription %q", name)
		}
		emit, subscribed = fn, true
		return func() {
			if !subscribed {
				t.Fatal("double unsubscribe")
			}
			subscribed = false
		}
	}
	start := func() error { return bridge.Start("vault", "sender", func() { received++ }) }
	if err := start(); err != nil {
		t.Fatal(err)
	}
	emit(struct{}{})
	if err := bridge.Nudge(); err != nil {
		t.Fatal(err)
	}
	stale := emit
	if err := start(); err != nil {
		t.Fatal(err)
	}
	stale(struct{}{})
	emit(struct{}{})
	bridge.Stop()
	bridge.Stop()
	emit(struct{}{})
	if err := bridge.Nudge(); err != nil {
		t.Fatal(err)
	}
	want := []string{"lanWakeupStart", "lanWakeupNudge", "lanWakeupStop", "lanWakeupStart", "lanWakeupStop"}
	if !slices.Equal(calls, want) || received != 2 || subscribed {
		t.Fatalf("calls %v, received %d, subscribed %t", calls, received, subscribed)
	}

	bridge.invoke = func(context.Context, string, any, any) error { return fs.ErrPermission }
	if err := start(); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	emit(struct{}{})
	if subscribed || received != 2 {
		t.Fatal("failed start left an active event listener")
	}
}

func TestLANWakeupBridgeSuspendedHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []string
		b := newLANWakeupBridge(func(ctx context.Context, method string, _, _ any) error {
			calls = append(calls, method)
			<-ctx.Done()
			return ctx.Err()
		})
		start := time.Now()
		if err := b.Start("vault", "sender", func() {}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		b.Stop()
		if time.Since(start) > 4*time.Second || !slices.Equal(calls, []string{"lanWakeupStart", "lanWakeupStop"}) {
			t.Fatalf("unexpected timeout cleanup %v after %v", calls, time.Since(start))
		}
	})
}
