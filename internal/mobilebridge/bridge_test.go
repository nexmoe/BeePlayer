package mobilebridge

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"testing"
	"testing/synctest"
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
		SetVolume(ctx, 0.5), SetBrightness(ctx, 0.4)} {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("expected unsupported, got %v", err)
		}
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
