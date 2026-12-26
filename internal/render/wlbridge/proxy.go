//go:build darwin || linux

package wlbridge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Proxy gives a private client its own upstream connection. IDs are preserved
// on that connection. In particular it cannot import a parent surface ID from
// a separate GTK connection.
type Proxy struct {
	Socket   string
	dir      string
	listener *net.UnixListener
	stop     chan struct{}
	done     chan struct{}
	once     sync.Once
}

// Listen accepts one private Wayland client. Both sockets and any queued FDs
// are released when either side disconnects or Close is called.
func Listen(runtimeDir, hostSocket string) (*Proxy, error) {
	dir, err := os.MkdirTemp(runtimeDir, "bee-wl-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "wl")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	p := &Proxy{Socket: path, dir: dir, listener: listener, stop: make(chan struct{}), done: make(chan struct{})}
	go p.serve(hostSocket)
	return p, nil
}

func (p *Proxy) Close() {
	p.once.Do(func() { close(p.stop); _ = p.listener.Close() })
	<-p.done
}

func (p *Proxy) serve(host string) {
	defer close(p.done)
	defer os.Remove(p.dir)
	defer p.listener.Close()
	client, err := p.listener.AcceptUnix()
	if err != nil {
		return
	}
	defer client.Close()
	_ = p.listener.Close()
	raw, err := net.DialTimeout("unix", host, time.Second)
	if err != nil {
		return
	}
	defer raw.Close()
	upstream := NewConn(raw.(*net.UnixConn))
	downstream := NewConn(client)
	state := newProxyState()
	done := make(chan struct{}, 2)
	go relay(upstream, downstream, state, true, done)
	go relay(downstream, upstream, state, false, done)
	completed := 0
	select {
	case <-p.stop:
	case <-done:
		completed++
	}
	_ = upstream.Close()
	_ = downstream.Close()
	for completed < 2 {
		<-done
		completed++
	}
}

func relay(dst, src *Conn, state *proxyState, requests bool, done chan<- struct{}) {
	defer func() { done <- struct{}{} }()
	for {
		m, err := src.ReadMessage(func(id uint32, op uint16) (int, error) { return state.fdCount(requests, id, op) })
		if err != nil {
			return
		}
		send, err := state.process(requests, m)
		if err == nil && send {
			err = dst.WriteMessage(m)
		}
		closeFDs(m.FDs)
		if err != nil {
			return
		}
	}
}

type proxyObject struct {
	iface                                  string
	nonempty, child, inputEmpty, committed bool
}

type proxyState struct {
	mu      sync.Mutex
	objects map[uint32]*proxyObject
	globals map[uint32]string
}

func newProxyState() *proxyState {
	return &proxyState{objects: map[uint32]*proxyObject{1: {iface: "wl_display"}}, globals: make(map[uint32]string)}
}

// Only these globals are forwarded. Limiting the protocol set lets the relay
// determine the exact number of SCM_RIGHTS entries from every signature.
var proxyGlobals = map[string]bool{
	"wl_compositor": true, "wl_subcompositor": true, "wl_shm": true, "wl_output": true,
	"zwp_linux_dmabuf_v1": true, "wp_color_manager_v1": true, "wp_viewporter": true,
	"xdg_wm_base": true,
}

func (s *proxyState) fdCount(request bool, id uint32, op uint16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.objects[id]
	if o == nil {
		return 0, fmt.Errorf("unknown Wayland object %d", id)
	}
	switch o.iface {
	case "wl_shm":
		if request && op == 0 {
			return 1, nil
		}
	case "zwp_linux_buffer_params_v1":
		if request && op == 1 {
			return 1, nil
		}
	case "zwp_linux_dmabuf_feedback_v1":
		if !request && op == 1 {
			return 1, nil
		}
	case "wp_image_description_creator_icc_v1":
		if request && op == 1 {
			return 1, nil
		}
	case "wp_image_description_info_v1":
		if !request && op == 1 {
			return 1, nil
		}
	}
	return 0, nil
}

func word(b []byte, offset int) uint32 {
	if offset < 0 || len(b) < offset+4 {
		return 0
	}
	return binary.NativeEndian.Uint32(b[offset:])
}

func appendWLString(b []byte, value string) []byte {
	b = append(b, words(uint32(len(value)+1))...)
	b = append(b, value...)
	b = append(b, 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func wlString(b []byte, offset int) (string, int) {
	n := int(word(b, offset))
	start := offset + 4
	if n <= 0 || start > len(b) || n > len(b)-start || b[start+n-1] != 0 {
		return "", 0
	}
	return string(b[start : start+n-1]), start + (n+3)&^3
}

func (s *proxyState) process(request bool, m Message) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.objects[m.ObjectID]
	if o == nil {
		return false, errors.New("unknown Wayland object")
	}
	a := word(m.Payload, 0)
	create := func(id uint32, iface string) (bool, error) {
		if id == 0 || s.objects[id] != nil {
			return false, fmt.Errorf("invalid new Wayland %s ID %d", iface, id)
		}
		s.objects[id] = &proxyObject{iface: iface}
		return true, nil
	}
	if !request {
		switch o.iface {
		case "wl_display":
			if m.Opcode == 1 {
				delete(s.objects, a)
			}
		case "wl_registry":
			if m.Opcode == 0 {
				iface, _ := wlString(m.Payload, 4)
				if !proxyGlobals[iface] {
					return false, nil
				}
				s.globals[a] = iface
			} else if m.Opcode == 1 {
				if _, ok := s.globals[a]; !ok {
					return false, nil
				}
				delete(s.globals, a)
			}
		case "zwp_linux_buffer_params_v1":
			if m.Opcode == 0 {
				return create(a, "wl_buffer")
			}
		}
		return true, nil
	}
	switch o.iface {
	case "wl_display":
		switch m.Opcode {
		case 0:
			return create(a, "wl_callback")
		case 1:
			return create(a, "wl_registry")
		}
	case "wl_registry":
		if m.Opcode == 0 {
			iface, end := wlString(m.Payload, 4)
			if iface == "" || s.globals[a] != iface {
				return false, errors.New("invalid Wayland global binding")
			}
			return create(word(m.Payload, end+4), iface)
		}
	case "wl_compositor":
		switch m.Opcode {
		case 0:
			return create(a, "wl_surface")
		case 1:
			return create(a, "wl_region")
		}
	case "wl_region":
		// Conservatively treat any add as nonempty. A client can replace it
		// with a newly created empty region to make a video surface inert.
		if m.Opcode == 1 {
			o.nonempty = true
		}
	case "wl_subcompositor":
		if m.Opcode == 1 {
			child, parent := s.objects[word(m.Payload, 4)], s.objects[word(m.Payload, 8)]
			if child == nil || parent == nil || child.iface != "wl_surface" || parent.iface != "wl_surface" || child.committed || child == parent {
				return false, errors.New("invalid Wayland subsurface parent or child")
			}
			child.child = true
			return create(a, "wl_subsurface")
		}
	case "wl_surface":
		switch m.Opcode {
		case 3:
			return create(a, "wl_callback")
		case 5:
			region := s.objects[a]
			o.inputEmpty = region != nil && region.iface == "wl_region" && !region.nonempty
		case 6:
			if o.child && !o.inputEmpty {
				return false, errors.New("Wayland video subsurface requires an empty input region")
			}
			o.committed = true
		}
	case "wl_shm":
		if m.Opcode == 0 {
			return create(a, "wl_shm_pool")
		}
	case "wl_shm_pool":
		if m.Opcode == 0 {
			return create(a, "wl_buffer")
		}
	case "zwp_linux_dmabuf_v1":
		switch m.Opcode {
		case 1:
			return create(a, "zwp_linux_buffer_params_v1")
		case 2, 3:
			return create(a, "zwp_linux_dmabuf_feedback_v1")
		}
	case "zwp_linux_buffer_params_v1":
		if m.Opcode == 3 {
			return create(a, "wl_buffer")
		}
	case "wp_viewporter":
		if m.Opcode == 1 {
			return create(a, "wp_viewport")
		}
	case "xdg_wm_base":
		switch m.Opcode {
		case 1:
			return create(a, "xdg_positioner")
		case 2:
			return create(a, "xdg_surface")
		}
	case "xdg_surface":
		switch m.Opcode {
		case 1:
			return create(a, "xdg_toplevel")
		case 2:
			return create(a, "xdg_popup")
		}
	case "wp_color_manager_v1":
		switch m.Opcode {
		case 1:
			return create(a, "wp_color_management_output_v1")
		case 2:
			return create(a, "wp_color_management_surface_v1")
		case 3:
			return create(a, "wp_color_management_surface_feedback_v1")
		case 4:
			return create(a, "wp_image_description_creator_icc_v1")
		case 5:
			return create(a, "wp_image_description_creator_params_v1")
		case 6:
			return create(a, "wp_image_description_v1")
		}
	case "wp_color_management_output_v1":
		if m.Opcode == 1 {
			return create(a, "wp_image_description_v1")
		}
	case "wp_color_management_surface_feedback_v1":
		if m.Opcode == 1 || m.Opcode == 2 {
			return create(a, "wp_image_description_v1")
		}
	case "wp_image_description_creator_icc_v1", "wp_image_description_creator_params_v1":
		if m.Opcode == 0 {
			return create(a, "wp_image_description_v1")
		}
	case "wp_image_description_v1":
		if m.Opcode == 1 {
			return create(a, "wp_image_description_info_v1")
		}
	}
	return true, nil
}

func words(values ...uint32) []byte {
	out := make([]byte, len(values)*4)
	for i, v := range values {
		binary.NativeEndian.PutUint32(out[i*4:], v)
	}
	return out
}

// ProbeGlobals reads the compositor registry through a separate short-lived
// Wayland connection. The parent surface capability is supplied by the host.
func ProbeGlobals(socket string) (Capabilities, error) {
	raw, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return Capabilities{}, err
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(time.Second))
	c := NewConn(raw.(*net.UnixConn))
	defer c.Close()
	for _, m := range []Message{{ObjectID: 1, Opcode: 1, Payload: words(2)}, {ObjectID: 1, Opcode: 0, Payload: words(3)}} {
		if err := c.WriteMessage(m); err != nil {
			return Capabilities{}, err
		}
	}
	var caps Capabilities
	var colorGlobal uint32
	for {
		m, err := c.ReadMessage(func(uint32, uint16) (int, error) { return 0, nil })
		if err != nil {
			return Capabilities{}, err
		}
		switch {
		case m.ObjectID == 3 && m.Opcode == 0:
			if colorGlobal == 0 {
				return caps, nil
			}
			err := probeColorCapabilities(c, colorGlobal, &caps)
			return caps, err
		case m.ObjectID == 1 && m.Opcode == 0:
			return Capabilities{}, errors.New("Wayland registry error")
		case m.ObjectID == 2 && m.Opcode == 0:
			iface, end := wlString(m.Payload, 4)
			version := word(m.Payload, end)
			switch iface {
			case "wl_compositor":
				caps.CompositorVersion = version
			case "wl_subcompositor":
				caps.SubcompositorVersion = version
			case "zwp_linux_dmabuf_v1":
				caps.DMABufVersion = version
			case "wp_color_manager_v1":
				caps.ColorManagerVersion = version
				colorGlobal = word(m.Payload, 0)
			}
		}
	}
}

func probeColorCapabilities(c *Conn, global uint32, caps *Capabilities) error {
	bind := append(appendWLString(words(global), "wp_color_manager_v1"), words(1, 4)...)
	if err := c.WriteMessage(Message{ObjectID: 2, Opcode: 0, Payload: bind}); err != nil {
		return err
	}
	parametric, mastering := false, false
	for {
		m, err := c.ReadMessage(func(uint32, uint16) (int, error) { return 0, nil })
		if err != nil {
			return err
		}
		if m.ObjectID == 1 && m.Opcode == 0 {
			return errors.New("Wayland color manager binding failed")
		}
		if m.ObjectID != 4 {
			continue
		}
		value := word(m.Payload, 0)
		switch m.Opcode {
		case 1:
			parametric = parametric || value == 1
			mastering = mastering || value == 5
		case 2:
			caps.PQ = caps.PQ || value == 11
		case 3:
			caps.BT2020 = caps.BT2020 || value == 6
		case 4:
			caps.MasteringLuminance = parametric && mastering
			return nil
		}
	}
}
