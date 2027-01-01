package cast

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// Surface: Cast V2 TLS transport with an isolated Default Media Receiver.
// Physical TVs cannot be assumed in CI. The receiver negotiates a transport,
// tracks its own session, and rejects commands for the wrong media.
func TestChromecast(t *testing.T) {
	t.Run("user casts from the current position and controls the same media session", func(t *testing.T) {
		// Given a receiver that requires a launch and a matching session ID.
		server := httptest.NewTLSServer(nil)
		cfg := server.TLS.Clone()
		server.Close()
		ln, err := tls.Listen("tcp4", "127.0.0.1:0", cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		done := make(chan error, 1)
		go func() {
			c, err := ln.Accept()
			if err != nil {
				done <- err
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(6 * time.Second))
			done <- serveCast(c)
		}()
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		d := &chromecast{screen: screen{addr: netip.MustParseAddrPort(ln.Addr().String())}}
		defer d.Close()
		// When sending a video and changing the playback state remotely.
		err = d.Load(ctx, Media{URL: "https://example.org/file.mp4", MIME: "video/mp4", Position: 17})
		if err != nil {
			t.Fatal(err)
		}
		// Then the media position survives pause, seek and resume until stopped.
		for _, tc := range []struct {
			action, state string
			pos           int
		}{{"status", "playing", 17}, {"pause", "paused", 17}, {"seek", "paused", 33}, {"resume", "playing", 33}, {"stop", "stopped", 0}} {
			v, err := d.Control(ctx, tc.action, tc.pos)
			if err != nil || v.State != tc.state || v.Position != tc.pos {
				t.Fatalf("%s: %+v, %v", tc.action, v, err)
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func serveCast(c net.Conn) error {
	state := "IDLE"
	var position float64
	for {
		f, err := readCast(c)
		if err != nil {
			return err
		}
		var p struct {
			Type, AppID               string
			RequestID, MediaSessionID int
			Media                     struct{ ContentID string }
			CurrentTime               float64
		}
		if err := json.Unmarshal(f.payload, &p); err != nil {
			return err
		}
		send := func(body map[string]any) error {
			body["requestId"] = p.RequestID
			return writeCast(c, f.destination, f.source, f.namespace, body)
		}
		switch p.Type {
		case "CONNECT", "PONG":
			continue
		case "PING":
			if err := send(map[string]any{"type": "PONG"}); err != nil {
				return err
			}
			continue
		case "LAUNCH":
			if p.AppID != "CC1AD845" || f.destination != "receiver-0" {
				return fmt.Errorf("invalid launch")
			}
			apps := []any{map[string]any{"appId": p.AppID, "transportId": "app-1"}}
			if err := send(map[string]any{"type": "RECEIVER_STATUS", "status": map[string]any{"applications": apps}}); err != nil {
				return err
			}
			continue
		case "LOAD":
			if f.destination != "app-1" || p.Media.ContentID != "https://example.org/file.mp4" {
				return fmt.Errorf("invalid load")
			}
			state, position = "PLAYING", p.CurrentTime
		default:
			if p.MediaSessionID != 42 {
				return fmt.Errorf("invalid session")
			}
			switch p.Type {
			case "PLAY":
				state = "PLAYING"
			case "PAUSE":
				state = "PAUSED"
			case "SEEK":
				position = p.CurrentTime
			case "STOP":
				state = "IDLE"
			case "GET_STATUS":
			default:
				return fmt.Errorf("unknown message %s", p.Type)
			}
		}
		rows := []any{}
		if state != "IDLE" {
			rows = append(rows, map[string]any{"mediaSessionId": 42, "currentTime": position, "playerState": state})
		}
		if err := send(map[string]any{"type": "MEDIA_STATUS", "status": rows}); err != nil {
			return err
		}
		if state == "IDLE" {
			return nil
		}
	}
}
