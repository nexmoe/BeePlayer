//go:build darwin || linux

package wlbridge

import (
	"net"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func socketPair(t *testing.T) (*Conn, *Conn) {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	var conns [2]*Conn
	for i, fd := range pair {
		f := os.NewFile(uintptr(fd), "wayland-test")
		c, err := net.FileConn(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = NewConn(c.(*net.UnixConn))
		t.Cleanup(func() { _ = conns[i].Close() })
	}
	return conns[0], conns[1]
}

func TestWaylandStreamPassesFDs(t *testing.T) {
	sender, receiver := socketPair(t)
	var pipe [2]int
	if err := unix.Pipe(pipe[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pipe[0])
	defer unix.Close(pipe[1])
	if err := sender.WriteMessage(Message{ObjectID: 1, Opcode: 4}); err != nil {
		t.Fatal(err)
	}
	if err := sender.WriteMessage(Message{ObjectID: 5, Opcode: 7, Payload: []byte{1, 2, 3, 4}, FDs: []int{pipe[1]}}); err != nil {
		t.Fatal(err)
	}
	resolve := func(object uint32, opcode uint16) (int, error) {
		if object == 5 && opcode == 7 {
			return 1, nil
		}
		return 0, nil
	}
	first, err := receiver.ReadMessage(resolve)
	if err != nil || first.ObjectID != 1 || len(first.FDs) != 0 {
		t.Fatalf("first message %+v: %v", first, err)
	}
	second, err := receiver.ReadMessage(resolve)
	if err != nil || second.ObjectID != 5 || len(second.FDs) != 1 {
		t.Fatalf("second message %+v: %v", second, err)
	}
	defer unix.Close(second.FDs[0])
	if _, err := unix.Write(second.FDs[0], []byte("x")); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := unix.Read(pipe[0], b[:]); err != nil || b[0] != 'x' {
		t.Fatalf("pipe = %q %v", b, err)
	}
}

func TestDescriptorCanPrecedeItsMessage(t *testing.T) {
	sender, receiver := socketPair(t)
	var pipe [2]int
	if err := unix.Pipe(pipe[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pipe[0])
	defer unix.Close(pipe[1])
	// Wayland descriptors are a parallel FIFO and may accompany earlier bytes.
	if err := sender.WriteMessage(Message{ObjectID: 1, FDs: []int{pipe[1]}}); err != nil {
		t.Fatal(err)
	}
	if err := sender.WriteMessage(Message{ObjectID: 2}); err != nil {
		t.Fatal(err)
	}
	resolve := func(object uint32, _ uint16) (int, error) {
		if object == 2 {
			return 1, nil
		}
		return 0, nil
	}
	first, err := receiver.ReadMessage(resolve)
	if err != nil || len(first.FDs) != 0 {
		t.Fatalf("first message %+v: %v", first, err)
	}
	second, err := receiver.ReadMessage(resolve)
	if err != nil || len(second.FDs) != 1 {
		t.Fatalf("second message %+v: %v", second, err)
	}
	_ = unix.Close(second.FDs[0])
}
