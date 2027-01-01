package plugin

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestWebSocketServer(t *testing.T) {
	t.Run("user plugin receives a websocket message and replies", func(t *testing.T) {
		// Given a plugin server with a message listener.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir()})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		_, e = i.Eval(`beeplayer.ws.createServer({port:0});beeplayer.ws.onMessage((id,msg)=>beeplayer.ws.sendText(id,msg.text() === null ? 'binary:'+Array.from(msg.data()).join(',') : 'echo:'+msg.text()));
		globalThis.states = [];
		beeplayer.ws.onStateUpdate(state => states.push(state));
		beeplayer.ws.onConnectionStateUpdate((_, state) => states.push(state));beeplayer.ws.startServer()`)
		if e != nil {
			t.Fatal(e)
		}
		address, e := i.WebSocketAddr()
		if e != nil {
			t.Fatal(e)
		}
		c, e := net.DialTimeout("tcp", address, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		// When a real client upgrades and sends a masked text frame.
		_, e = fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", address)
		if e != nil {
			t.Fatal(e)
		}
		r := bufio.NewReader(c)
		line, e := r.ReadString('\n')
		if e != nil || !strings.Contains(line, "101") {
			t.Fatalf("handshake %q %v", line, e)
		}
		for {
			line, e = r.ReadString('\n')
			if e != nil {
				t.Fatal(e)
			}
			if line == "\r\n" {
				break
			}
		}
		writeFrame := func(op byte, text string) {
			t.Helper()
			mask := []byte{1, 2, 3, 4}
			payload := []byte(text)
			frame := append([]byte{op, 0x80 | byte(len(payload))}, mask...)
			for n, b := range payload {
				frame = append(frame, b^mask[n%4])
			}
			if _, err := c.Write(frame); err != nil {
				t.Fatal(err)
			}
		}
		readFrame := func(op byte, want string) {
			t.Helper()
			var hdr [2]byte
			if _, err := io.ReadFull(r, hdr[:]); err != nil {
				t.Fatal(err)
			}
			if hdr[0] != op || int(hdr[1]) != len(want) {
				t.Fatalf("frame header %v for %q", hdr, want)
			}
			data := make([]byte, len(want))
			if _, err := io.ReadFull(r, data); err != nil || string(data) != want {
				t.Fatalf("frame %q %v, want %q", data, err, want)
			}
		}
		// Then fragmented text, an interleaved ping, and binary data use the same connection.
		writeFrame(0x01, "hel")
		writeFrame(0x89, "ping")
		readFrame(0x8a, "ping")
		writeFrame(0x80, "lo")
		readFrame(0x81, "echo:hello")
		writeFrame(0x82, "\x00\xff")
		readFrame(0x81, "binary:0,255")
		if got, err := i.Eval(`states.join(",")`); err != nil || got != "ready,ready" {
			t.Fatalf("server and connection states = %v, %v", got, err)
		}

		// Closing the plugin also closes an active client connection.
		if e = i.Close(); e != nil {
			t.Fatal(e)
		}
		if _, e = r.ReadByte(); e == nil {
			t.Fatal("connection survived plugin close")
		}
	})
}
