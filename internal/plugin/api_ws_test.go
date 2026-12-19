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
		_, e = i.Eval(`iina.ws.createServer({port:0});iina.ws.onMessage((id,msg)=>iina.ws.sendText(id,'echo:'+msg.text()));iina.ws.startServer()`)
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
		mask := []byte{1, 2, 3, 4}
		payload := []byte("hello")
		frame := []byte{0x81, 0x80 | byte(len(payload))}
		frame = append(frame, mask...)
		for n, b := range payload {
			frame = append(frame, b^mask[n%4])
		}
		if _, e = c.Write(frame); e != nil {
			t.Fatal(e)
		}
		// Then the peer receives the reply frame.
		hdr := make([]byte, 2)
		if _, e = io.ReadFull(r, hdr); e != nil {
			t.Fatal(e)
		}
		if hdr[0] != 0x81 || hdr[1] != 10 {
			t.Fatalf("frame header %v", hdr)
		}
		data := make([]byte, 10)
		if _, e = io.ReadFull(r, data); e != nil || string(data) != "echo:hello" {
			t.Fatalf("frame %q %v", data, e)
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
