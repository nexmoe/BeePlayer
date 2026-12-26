//go:build darwin || linux

package wlbridge

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"

	"golang.org/x/sys/unix"
)

// Conn reads and writes complete Wayland messages over a Unix stream. It
// retains received descriptors until a complete message has been decoded.
type Conn struct {
	conn            *net.UnixConn
	readMu, writeMu sync.Mutex
	pending         []byte
	pendingFDs      []int
}

func NewConn(c *net.UnixConn) *Conn { return &Conn{conn: c} }

func closeFDs(fds []int) {
	for _, fd := range fds {
		_ = unix.Close(fd)
	}
}

func (c *Conn) readMore() error {
	buf := make([]byte, 65536)
	oob := make([]byte, unix.CmsgSpace(4*256))
	n, oobn, flags, _, err := c.conn.ReadMsgUnix(buf, oob)
	if oobn > 0 {
		messages, parseErr := unix.ParseSocketControlMessage(oob[:oobn])
		if parseErr != nil {
			return parseErr
		}
		for _, message := range messages {
			if message.Header.Level != unix.SOL_SOCKET || message.Header.Type != unix.SCM_RIGHTS {
				continue
			}
			received, e := unix.ParseUnixRights(&message)
			if e != nil {
				return e
			}
			for _, fd := range received {
				unix.CloseOnExec(fd)
			}
			c.pendingFDs = append(c.pendingFDs, received...)
		}
	}
	if flags&unix.MSG_CTRUNC != 0 {
		return errors.New("truncated Wayland ancillary data")
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return io.ErrUnexpectedEOF
	}
	c.pending = append(c.pending, buf[:n]...)
	if len(c.pending) > 1<<20 || len(c.pendingFDs) > 256 {
		return errors.New("Wayland input buffer limit exceeded")
	}
	return nil
}

// ReadMessage resolves the number of descriptors from the protocol signature
// for this object and opcode. Ancillary descriptors can precede or follow
// message bytes on a stream and must be queued independently.
func (c *Conn) ReadMessage(fdCount func(object uint32, opcode uint16) (int, error)) (_ Message, err error) {
	if c == nil || c.conn == nil {
		return Message{}, errors.New("nil Wayland connection")
	}
	if fdCount == nil {
		return Message{}, errors.New("missing Wayland signature resolver")
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	defer func() {
		if err != nil {
			closeFDs(c.pendingFDs)
			c.pendingFDs = nil
			c.pending = nil
			_ = c.conn.Close()
		}
	}()
	for len(c.pending) < HeaderSize {
		if err = c.readMore(); err != nil {
			return Message{}, err
		}
	}
	id, opcode, size, err := parseHeader(c.pending[:HeaderSize])
	if err != nil {
		return Message{}, err
	}
	count, err := fdCount(id, opcode)
	if err != nil {
		return Message{}, err
	}
	if count < 0 || count > 256 {
		return Message{}, errors.New("invalid Wayland descriptor count")
	}
	for len(c.pending) < size || len(c.pendingFDs) < count {
		if err = c.readMore(); err != nil {
			return Message{}, err
		}
	}
	payload := append([]byte(nil), c.pending[HeaderSize:size]...)
	fds := append([]int(nil), c.pendingFDs[:count]...)
	c.pending = c.pending[size:]
	c.pendingFDs = c.pendingFDs[count:]
	return Message{ObjectID: id, Opcode: opcode, Payload: payload, FDs: fds}, nil
}

// Close also closes any received descriptors that have not been returned.
func (c *Conn) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.readMu.Lock()
	closeFDs(c.pendingFDs)
	c.pendingFDs = nil
	c.pending = nil
	c.readMu.Unlock()
	return err
}

func (c *Conn) WriteMessage(m Message) error {
	if c == nil || c.conn == nil {
		return errors.New("nil Wayland connection")
	}
	data, err := m.marshal()
	if err != nil {
		return err
	}
	if len(m.FDs) > 256 {
		return errors.New("too many Wayland file descriptors")
	}
	for _, fd := range m.FDs {
		if fd < 0 {
			return fmt.Errorf("invalid file descriptor %d", fd)
		}
	}
	var oob []byte
	if len(m.FDs) > 0 {
		oob = unix.UnixRights(m.FDs...)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	n, oobn, err := c.conn.WriteMsgUnix(data, oob, nil)
	if err != nil {
		return err
	}
	if len(oob) > 0 && oobn != len(oob) {
		return errors.New("short Wayland ancillary write")
	}
	for n < len(data) {
		written, e := c.conn.Write(data[n:])
		if e != nil {
			return e
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		n += written
	}
	return nil
}
