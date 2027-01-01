package tvcontrol

import (
	"container/list"
	"sync"
)

const defaultFocusCapacity = 128

type focusEntry struct {
	scope string
	key   string
}

// FocusMemory stores one focus key per scope and evicts the least recently used
// scope at capacity. Its zero value uses the default capacity of 128 scopes.
type FocusMemory struct {
	mu       sync.Mutex
	capacity int
	order    list.List
	scopes   map[string]*list.Element
}

func NewFocusMemory(capacity int) *FocusMemory {
	return &FocusMemory{capacity: capacity}
}

func (m *FocusMemory) Remember(scope, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scopes == nil {
		m.scopes = make(map[string]*list.Element)
		if m.capacity <= 0 {
			m.capacity = defaultFocusCapacity
		}
	}
	entry := focusEntry{scope: scope, key: key}
	if element := m.scopes[scope]; element != nil {
		element.Value = entry
		m.order.MoveToFront(element)
		return
	}
	m.scopes[scope] = m.order.PushFront(entry)
	if len(m.scopes) > m.capacity {
		oldest := m.order.Back()
		delete(m.scopes, oldest.Value.(focusEntry).scope)
		m.order.Remove(oldest)
	}
}

func (m *FocusMemory) Restore(scope string) (key string, found bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if element := m.scopes[scope]; element != nil {
		m.order.MoveToFront(element)
		return element.Value.(focusEntry).key, true
	}
	return "", false
}

func (m *FocusMemory) Clear(scope string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if element := m.scopes[scope]; element != nil {
		m.order.Remove(element)
		delete(m.scopes, scope)
	}
}
