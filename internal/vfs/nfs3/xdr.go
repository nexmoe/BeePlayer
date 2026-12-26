// Package nfs3 implements the read-only NFSv3 and MOUNTv3 procedures BeePlayer uses.
package nfs3

import (
	"encoding/binary"
	"errors"
)

type encoder []byte

func (x *encoder) u32(v uint32) { *x = binary.BigEndian.AppendUint32(*x, v) }
func (x *encoder) u64(v uint64) { *x = binary.BigEndian.AppendUint64(*x, v) }
func (x *encoder) fixed(b []byte) {
	*x = append(*x, b...)
	*x = append(*x, make([]byte, (-len(b))&3)...)
}
func (x *encoder) opaque(b []byte) { x.u32(uint32(len(b))); x.fixed(b) }
func (x *encoder) text(s string)   { x.opaque([]byte(s)) }

type decoder struct {
	data []byte
	err  error
}

var errXDR = errors.New("invalid XDR data")

func (x *decoder) take(n int) []byte {
	if x.err != nil {
		return nil
	}
	if n < 0 || n > len(x.data) {
		x.err = errXDR
		return nil
	}
	b := x.data[:n]
	x.data = x.data[n:]
	return b
}

func (x *decoder) u32() uint32 {
	if b := x.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (x *decoder) u64() uint64 {
	if b := x.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

func (x *decoder) boolean() bool {
	n := x.u32()
	if n > 1 {
		x.err = errXDR
	}
	return n == 1
}

func (x *decoder) fixed(n int) []byte {
	b := x.take(n)
	x.take((-n) & 3)
	return b
}

func (x *decoder) opaque(max uint32) []byte {
	n := x.u32()
	if n > max {
		x.err = errXDR
		return nil
	}
	return x.fixed(int(n))
}

func (x *decoder) text(max uint32) string { return string(x.opaque(max)) }
