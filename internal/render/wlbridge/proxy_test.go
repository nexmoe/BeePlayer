//go:build darwin || linux

package wlbridge

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestProxyRelaysVideoSubsurfaceAndDMABuf(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bee-wl-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dir) })
	path := filepath.Join(dir, "host")
	hostListener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hostListener.Close() })
	_ = hostListener.SetDeadline(time.Now().Add(5 * time.Second))
	proxy, err := Listen(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	downRaw, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: proxy.Socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	_ = downRaw.SetDeadline(time.Now().Add(5 * time.Second))
	upRaw, err := hostListener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	_ = upRaw.SetDeadline(time.Now().Add(5 * time.Second))
	client, host := NewConn(downRaw), NewConn(upRaw)
	t.Cleanup(func() { _ = client.Close(); _ = host.Close() })

	send := func(src, dst *Conn, m Message) Message {
		t.Helper()
		if err := src.WriteMessage(m); err != nil {
			t.Fatal(err)
		}
		got, err := dst.ReadMessage(func(uint32, uint16) (int, error) { return len(m.FDs), nil })
		if err != nil || got.ObjectID != m.ObjectID || got.Opcode != m.Opcode || string(got.Payload) != string(m.Payload) {
			t.Fatalf("relay sent %+v, got %+v, %v", m, got, err)
		}
		return got
	}
	request := func(id uint32, op uint16, args ...uint32) {
		t.Helper()
		send(client, host, Message{ObjectID: id, Opcode: op, Payload: words(args...)})
	}
	request(1, 1, 2)
	for i, iface := range []string{"wl_compositor", "wl_subcompositor", "zwp_linux_dmabuf_v1", "wp_color_manager_v1"} {
		id := uint32(i) + 3
		global := append(append(words(id), appendWLString(nil, iface)...), words(1)...)
		send(host, client, Message{ObjectID: 2, Payload: global})
		bind := append(append(words(id), appendWLString(nil, iface)...), words(1, id)...)
		send(client, host, Message{ObjectID: 2, Payload: bind})
	}
	request(3, 0, 7) // parent
	request(3, 0, 8) // video surface
	request(4, 1, 9, 8, 7)
	request(9, 3)     // set_desync
	request(3, 1, 10) // empty input region
	request(8, 5, 10)
	request(6, 2, 11, 8)     // obtain wp_color_management_surface_v1
	request(6, 5, 12)        // parametric image description
	request(12, 1, 11)       // set named transfer function
	request(12, 3, 6)        // set named primaries
	request(12, 7, 50, 1000) // mastering luminance
	request(12, 0, 13)
	request(11, 1, 13, 0)
	request(5, 1, 14) // linux-dmabuf params
	var pipe [2]int
	if err := unix.Pipe(pipe[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pipe[0])
	defer unix.Close(pipe[1])
	fdMessage := send(client, host, Message{ObjectID: 14, Opcode: 1, Payload: words(0, 0, 256, 0, 0), FDs: []int{pipe[1]}})
	defer closeFDs(fdMessage.FDs)
	if _, err := unix.Write(fdMessage.FDs[0], []byte("v")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1)
	if _, err := unix.Read(pipe[0], b); err != nil || b[0] != 'v' {
		t.Fatalf("relayed descriptor read %q: %v", b, err)
	}
	request(14, 3, 15, 64, 64, 0x34325258, 0)
	request(8, 1, 15, 0, 0)
	request(8, 6)
	send(host, client, Message{ObjectID: 15, Opcode: 0}) // buffer release
	request(8, 5, 0)                                     // reset to full input region
	if err := client.WriteMessage(Message{ObjectID: 8, Opcode: 6}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.ReadMessage(func(uint32, uint16) (int, error) { return 0, nil }); err == nil {
		t.Fatal("forwarded a video commit with a nonempty input region")
	}
}

func TestProbeGlobalsReadsColorCapabilities(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bee-wl-probe-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "host")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_ = listener.SetDeadline(time.Now().Add(3 * time.Second))
	server := make(chan error, 1)
	go func() {
		raw, err := listener.AcceptUnix()
		if err != nil {
			server <- err
			return
		}
		_ = raw.SetDeadline(time.Now().Add(3 * time.Second))
		c := NewConn(raw)
		defer c.Close()
		noFD := func(uint32, uint16) (int, error) { return 0, nil }
		for range 2 {
			if _, err := c.ReadMessage(noFD); err != nil {
				server <- err
				return
			}
		}
		for i, name := range []string{"wl_compositor", "wl_subcompositor", "zwp_linux_dmabuf_v1", "wp_color_manager_v1"} {
			p := append(appendWLString(words(uint32(i+5)), name), words(4)...)
			if err := c.WriteMessage(Message{ObjectID: 2, Payload: p}); err != nil {
				server <- err
				return
			}
		}
		if err := c.WriteMessage(Message{ObjectID: 3, Payload: words(1)}); err != nil {
			server <- err
			return
		}
		if _, err := c.ReadMessage(noFD); err != nil {
			server <- err
			return
		}
		for _, msg := range []Message{
			{ObjectID: 4, Opcode: 1, Payload: words(1)}, {ObjectID: 4, Opcode: 1, Payload: words(5)},
			{ObjectID: 4, Opcode: 2, Payload: words(11)}, {ObjectID: 4, Opcode: 3, Payload: words(6)},
			{ObjectID: 4, Opcode: 4},
		} {
			if err := c.WriteMessage(msg); err != nil {
				server <- err
				return
			}
		}
		server <- nil
	}()
	caps, err := ProbeGlobals(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-server; err != nil {
		t.Fatal(err)
	}
	if caps.HDR() == nil {
		t.Fatal("accepted a parent from a different connection")
	}
	caps.ParentSurfaceAvailable = true
	if err := caps.HDR(); err != nil {
		t.Fatalf("HDR capabilities %+v: %v", caps, err)
	}
}
