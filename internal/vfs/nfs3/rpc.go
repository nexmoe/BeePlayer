package nfs3

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const maxRecord = 4 << 20

var nextXID atomic.Uint32

func readRecord(r io.Reader) ([]byte, error) {
	var data []byte
	for fragments := 0; fragments < 1024; fragments++ {
		var marker [4]byte
		if _, err := io.ReadFull(r, marker[:]); err != nil {
			return nil, err
		}
		word := binary.BigEndian.Uint32(marker[:])
		size := int(word & 0x7fffffff)
		if size > maxRecord-len(data) {
			return nil, errors.New("oversized RPC record")
		}
		from := len(data)
		data = append(data, make([]byte, size)...)
		if _, err := io.ReadFull(r, data[from:]); err != nil {
			return nil, err
		}
		if word&0x80000000 != 0 {
			return data, nil
		}
	}
	return nil, errors.New("too many RPC fragments")
}

func writeRecord(w io.Writer, data []byte) error {
	if len(data) > maxRecord {
		return errors.New("oversized RPC record")
	}
	buffer := binary.BigEndian.AppendUint32(make([]byte, 0, len(data)+4), uint32(len(data))|0x80000000)
	buffer = append(buffer, data...)
	for len(buffer) > 0 {
		n, err := w.Write(buffer)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		buffer = buffer[n:]
	}
	return nil
}

type authSys struct {
	host     string
	uid, gid uint32
	groups   []uint32
}

func (a *authSys) encode(xid uint32) encoder {
	var x encoder
	x.u32(xid)
	x.text(a.host)
	x.u32(a.uid)
	x.u32(a.gid)
	x.u32(uint32(len(a.groups)))
	for _, g := range a.groups {
		x.u32(g)
	}
	return x
}

func rpcMessage(xid, program, version, proc uint32, auth *authSys, args encoder) encoder {
	var call encoder
	for _, word := range []uint32{xid, 0, 2, program, version, proc} {
		call.u32(word)
	}
	if auth == nil {
		call.u32(0)
		call.opaque(nil)
	} else {
		call.u32(1)
		call.opaque(auth.encode(xid))
	}
	call.u32(0)
	call.opaque(nil)
	return append(call, args...)
}

func rpcReply(xid uint32, data []byte) (*decoder, error) {
	x := &decoder{data: data}
	if x.u32() != xid || x.u32() != 1 {
		return nil, errors.New("incorrect RPC response header")
	}
	switch x.u32() {
	case 0:
		x.u32() // verifier flavor
		x.opaque(400)
		status := x.u32()
		if x.err != nil {
			return nil, x.err
		}
		if status != 0 {
			return nil, fmt.Errorf("RPC accept status %d", status)
		}
		return x, nil
	case 1:
		return nil, fmt.Errorf("RPC rejected request, status %d", x.u32())
	default:
		return nil, errors.New("invalid RPC reply status")
	}
}

type rpcClient struct {
	address string
	gate    chan struct{}
	mu      sync.Mutex
	conn    net.Conn
	closed  bool
}

func newRPC(address string) *rpcClient {
	return &rpcClient{address: address, gate: make(chan struct{}, 1)}
}

func (r *rpcClient) connection(ctx context.Context) (net.Conn, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, net.ErrClosed
	}
	conn := r.conn
	r.mu.Unlock()
	if conn != nil {
		return conn, nil
	}
	conn, err := netutil.DirectDialer().DialContext(ctx, "tcp", r.address)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		conn.Close()
		return nil, net.ErrClosed
	}
	r.conn = conn
	return conn, nil
}

func (r *rpcClient) discard(conn net.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn == conn {
		conn.Close()
		r.conn = nil
	}
}

func (r *rpcClient) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.conn != nil {
		err := r.conn.Close()
		r.conn = nil
		return err
	}
	return nil
}

func (r *rpcClient) call(ctx context.Context, program, version, proc uint32, auth *authSys, args encoder) (*decoder, error) {
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	xid := nextXID.Add(1)
	message := rpcMessage(xid, program, version, proc, auth, args)
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var conn net.Conn
		conn, err = r.connection(ctx)
		if err != nil {
			return nil, err
		}
		deadline := time.Now().Add(30 * time.Second)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		conn.SetDeadline(deadline)
		stop := context.AfterFunc(ctx, func() { r.discard(conn) })
		var data []byte
		err = writeRecord(conn, message)
		if err == nil {
			data, err = readRecord(conn)
		}
		stop()
		if err == nil {
			return rpcReply(xid, data)
		}
		r.discard(conn)
	}
	return nil, err
}
