package ipc

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIPC(t *testing.T) {
	t.Run("user opens media and streams stdin to a running app", func(t *testing.T) {
		// Given a running app listening on a private local endpoint.
		endpoint := testEndpoint(t)
		media := strings.Repeat("media\x00bytes", 5000)
		req := OpenRequest{Files: []string{"/music/example.ogg"}, MPVOptions: map[string]string{"volume": "30"},
			SeparateWindows: true, MusicMode: true, Stdin: true, CWD: "/music"}
		srv, err := Listen(endpoint, func(_ context.Context, got OpenRequest, stdin io.Reader) (Session, error) {
			if !reflect.DeepEqual(got, req) {
				return Session{}, errors.New("wrong media request")
			}
			data, err := io.ReadAll(stdin)
			if err != nil || string(data) != media {
				return Session{}, errors.New("wrong stdin")
			}
			return Session{ID: "player-1"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()

		// When the CLI sends an open request and its input.
		res, err := (Client{Endpoint: endpoint}).Open(t.Context(), req, strings.NewReader(media))
		// Then the running app acknowledges the session.
		if err != nil || res != (OpenResponse{OK: true, SessionID: "player-1"}) {
			t.Fatalf("response = %+v, %v", res, err)
		}
	})

	for _, cancel := range []bool{false, true} {
		name := "user waits until the playback session closes"
		if cancel {
			name = "user cancels the CLI wait and leaves the app available"
		}
		t.Run(name, func(t *testing.T) {
			// Given an active playback session with a controlled lifetime.
			endpoint := testEndpoint(t)
			opened := make(chan struct{})
			done := make(chan struct{})
			disconnected := make(chan struct{})
			srv, err := Listen(endpoint, func(ctx context.Context, req OpenRequest, _ io.Reader) (Session, error) {
				if req.KeepRunning {
					close(opened)
					context.AfterFunc(ctx, func() { close(disconnected) })
					return Session{ID: "playing", Done: done}, nil
				}
				return Session{ID: "another"}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			wait, cancelWait := context.WithCancel(ctx)
			defer cancelWait()
			client := Client{Endpoint: endpoint}
			result := make(chan error, 1)
			go func() {
				_, err := client.Open(wait, OpenRequest{KeepRunning: true}, nil)
				result <- err
			}()
			select {
			case <-opened:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			select {
			case err := <-result:
				t.Fatalf("returned while session was open: %v", err)
			default:
			}
			// When the session ends or the user cancels their wait.
			if cancel {
				cancelWait()
			} else {
				close(done)
			}
			// Then the CLI exits with the expected result and the server remains reachable.
			err = <-result
			if (!cancel && err != nil) || (cancel && !errors.Is(err, context.Canceled)) {
				t.Fatalf("wait result: %v", err)
			}
			select {
			case <-disconnected:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if res, err := client.Open(ctx, OpenRequest{}, nil); err != nil || res.SessionID != "another" {
				t.Fatalf("follow-up response = %+v, %v", res, err)
			}
		})
	}
}

func testEndpoint(t *testing.T) string {
	t.Helper()
	// macOS limits Unix socket paths to 103 bytes.
	if runtime.GOOS == "windows" {
		return filepath.Join(t.TempDir(), "ipc.json")
	}
	dir, err := os.MkdirTemp("/tmp", "bee-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "ipc")
}

func TestDefaultEndpointsAllowReleaseAndDev(t *testing.T) {
	root := filepath.Dir(testEndpoint(t))
	t.Setenv("XDG_RUNTIME_DIR", root)
	t.Setenv("LOCALAPPDATA", root)
	profiles := []struct {
		env, id, unixDir, windowsDir, testMode string
	}{
		{"", "release", "beeplayer", "BeePlayer", ""},
		{"development", "dev", "beeplayer-dev", "BeePlayer Dev", ""},
		{"development", "test", "beeplayer-test", "BeePlayer Test", "1"},
	}
	for _, profile := range profiles {
		t.Setenv("MYGO_ENV", profile.env)
		t.Setenv("BEEPLAYER_DESKTOP_TEST", profile.testMode)
		want := filepath.Join(root, profile.unixDir, "beeplayer.sock")
		if runtime.GOOS == "windows" {
			want = filepath.Join(root, profile.windowsDir, "ipc.json")
		}
		if got, err := DefaultEndpoint(); err != nil || got != want {
			t.Fatalf("%s endpoint = %q, %v, want %q", profile.id, got, err, want)
		}
		server, err := Listen("", func(context.Context, OpenRequest, io.Reader) (Session, error) {
			return Session{ID: profile.id}, nil
		})
		if err != nil {
			t.Fatalf("start %s server: %v", profile.id, err)
		}
		t.Cleanup(func() { server.Close() })
	}
	for _, profile := range profiles {
		t.Setenv("MYGO_ENV", profile.env)
		t.Setenv("BEEPLAYER_DESKTOP_TEST", profile.testMode)
		response, err := (Client{}).Open(t.Context(), OpenRequest{Files: []string{"https://example.com/video.mp4"}}, nil)
		if err != nil || !response.OK || response.SessionID != profile.id {
			t.Fatalf("%s client got %+v, %v", profile.id, response, err)
		}
	}
}

func TestServerLifecycle(t *testing.T) {
	t.Run("user can reopen IPC after closing the first app", func(t *testing.T) {
		// Given a running server protecting its endpoint.
		endpoint := testEndpoint(t)
		handler := func(_ context.Context, req OpenRequest, _ io.Reader) (Session, error) {
			if req.PIP && req.MusicMode {
				return Session{}, errors.New("incompatible playback modes")
			}
			return Session{ID: "ready"}, nil
		}
		first, err := Listen(endpoint, handler)
		if err != nil {
			t.Fatal(err)
		}
		defer first.Close()
		// When another server tries to register and a client sends invalid modes.
		if second, err := Listen(endpoint, handler); err == nil {
			second.Close()
			t.Fatal("a second server acquired the first app's endpoint")
		}
		client := Client{Endpoint: endpoint}
		res, err := client.Open(t.Context(), OpenRequest{PIP: true, MusicMode: true}, nil)
		// Then the original server still responds and returns the app's error.
		if err == nil || errors.Is(err, ErrUnavailable) || res.OK || res.Error != "incompatible playback modes" {
			t.Fatalf("response = %+v, %v", res, err)
		}
		// When the app closes, the user can restart it at the same endpoint.
		if err := first.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Open(t.Context(), OpenRequest{}, nil); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("closed app: %v", err)
		}
		restarted, err := Listen(endpoint, handler)
		if err != nil {
			t.Fatal(err)
		}
		defer restarted.Close()
		// Then new requests reach the restarted app.
		if res, err := client.Open(t.Context(), OpenRequest{}, nil); err != nil || res.SessionID != "ready" {
			t.Fatalf("restarted response = %+v, %v", res, err)
		}
	})
}
