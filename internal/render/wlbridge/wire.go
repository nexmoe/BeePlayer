// Package wlbridge contains the wire and object bookkeeping used by the
// Wayland video bridge. A Wayland object ID is meaningful only on the
// connection on which it was created.
package wlbridge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

const HeaderSize = 8
const maxMessageSize = 65532 // maximum aligned value representable by uint16

// Message is a single Wayland wire message. The recipient owns any received
// file descriptors; a sender retains ownership of descriptors it transmits.
type Message struct {
	ObjectID uint32
	Opcode   uint16
	Payload  []byte
	FDs      []int
}

func (m Message) marshal() ([]byte, error) {
	size := HeaderSize + len(m.Payload)
	if m.ObjectID == 0 || size > maxMessageSize || size%4 != 0 {
		return nil, errors.New("invalid Wayland object ID or message size")
	}
	data := make([]byte, size)
	binary.NativeEndian.PutUint32(data, m.ObjectID)
	binary.NativeEndian.PutUint32(data[4:], uint32(size)<<16|uint32(m.Opcode))
	copy(data[HeaderSize:], m.Payload)
	return data, nil
}

func parseHeader(data []byte) (id uint32, opcode uint16, size int, err error) {
	if len(data) != HeaderSize {
		return 0, 0, 0, errors.New("invalid Wayland header length")
	}
	id = binary.NativeEndian.Uint32(data)
	word := binary.NativeEndian.Uint32(data[4:])
	opcode, size = uint16(word), int(word>>16)
	if id == 0 || size < HeaderSize || size > maxMessageSize || size%4 != 0 {
		return 0, 0, 0, errors.New("invalid Wayland message header")
	}
	return id, opcode, size, nil
}

// ObjectMap tracks one-to-one IDs for the two sides of a proxy. It refuses
// duplicate IDs, so reuse is possible only after the old object is removed.
type ObjectMap struct {
	mu               sync.RWMutex
	forward, reverse map[uint32]uint32
}

func (m *ObjectMap) Bind(client, upstream uint32) error {
	if client == 0 || upstream == 0 {
		return errors.New("Wayland object ID zero is invalid")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forward == nil {
		m.forward = make(map[uint32]uint32)
		m.reverse = make(map[uint32]uint32)
	}
	if _, ok := m.forward[client]; ok {
		return fmt.Errorf("client object %d already bound", client)
	}
	if _, ok := m.reverse[upstream]; ok {
		return fmt.Errorf("upstream object %d already bound", upstream)
	}
	m.forward[client], m.reverse[upstream] = upstream, client
	return nil
}

func (m *ObjectMap) Upstream(client uint32) (uint32, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.forward[client]
	return v, ok
}

func (m *ObjectMap) Client(upstream uint32) (uint32, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.reverse[upstream]
	return v, ok
}

func (m *ObjectMap) Remove(client uint32) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	upstream, ok := m.forward[client]
	if ok {
		delete(m.forward, client)
		delete(m.reverse, upstream)
	}
	return ok
}
