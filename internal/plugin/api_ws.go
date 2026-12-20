package plugin

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MoeForge/moejs"
)

const maxWSMessage = 16 << 20

type wsConn struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
}

func (c *wsConn) write(op byte, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(payload) > maxWSMessage {
		return errors.New("websocket message too large")
	}
	header := []byte{0x80 | op}
	switch {
	case len(payload) < 126:
		header = append(header, byte(len(payload)))
	case len(payload) <= 65535:
		header = append(header, 126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 127)
		b := make([]byte, 8)
		binary.BigEndian.PutUint64(b, uint64(len(payload)))
		header = append(header, b...)
	}
	if _, e := c.conn.Write(header); e != nil {
		return e
	}
	_, e := c.conn.Write(payload)
	return e
}

type pluginWSServer struct {
	instance *PluginInstance
	port     int
	host     string
	mu       sync.Mutex
	listener net.Listener
	server   *http.Server
	conns    map[string]*wsConn
	next     uint64
	closing  bool
	wg       sync.WaitGroup
}

func hasToken(value, token string) bool {
	for _, v := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(v), token) {
			return true
		}
	}
	return false
}
func (s *pluginWSServer) start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil || s.closing {
		return errors.New("websocket server already started or closed")
	}
	var config net.ListenConfig
	l, e := config.Listen(s.instance.ctx, "tcp", net.JoinHostPort(s.host, strconv.Itoa(s.port)))
	if e != nil {
		return e
	}
	s.listener = l
	s.server = &http.Server{Handler: http.HandlerFunc(s.accept), ReadHeaderTimeout: 5 * time.Second}
	s.wg.Add(1)
	go func() { defer s.wg.Done(); _ = s.server.Serve(l) }()
	s.instance.wsEmit("state", "ready")
	return nil
}
func (s *pluginWSServer) accept(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || !hasToken(r.Header.Get("Connection"), "upgrade") || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "bad websocket request", 400)
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	raw, e := base64.StdEncoding.DecodeString(key)
	if e != nil || len(raw) != 16 {
		http.Error(w, "bad websocket key", 400)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "upgrade unavailable", 500)
		return
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		http.Error(w, "server closed", 503)
		return
	}
	s.wg.Add(1)
	s.next++
	id := strconv.FormatUint(s.next, 10)
	s.mu.Unlock()
	defer s.wg.Done()
	conn, rw, e := hj.Hijack()
	if e != nil {
		return
	}
	defer conn.Close()
	c := &wsConn{conn: conn, reader: rw.Reader}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.conns[id] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, id)
		s.mu.Unlock()
		s.instance.wsEmit("connectionState", id, "cancelled")
	}()
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	_, e = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
	if e != nil {
		return
	}
	if e = rw.Flush(); e != nil {
		return
	}

	s.instance.wsEmit("newConnection", id, map[string]any{"path": r.RemoteAddr})
	s.instance.wsEmit("connectionState", id, "ready")
	var fragment []byte
	var kind byte
	for {
		fin, op, data, err := c.read()
		if err != nil {
			return
		}
		switch op {
		case 8:
			_ = c.write(8, data)
			return
		case 9:
			if c.write(10, data) != nil {
				return
			}
			continue
		case 10:
			continue
		case 1, 2:
			if kind != 0 {
				return
			}
			kind = op
			fragment = data
		case 0:
			if kind == 0 {
				return
			}
			fragment = append(fragment, data...)
		default:
			return
		}
		if len(fragment) > maxWSMessage {
			return
		}
		if fin {
			if kind == 1 && !utf8.Valid(fragment) {
				return
			}
			s.instance.wsMessage(id, append([]byte(nil), fragment...), kind == 1)
			fragment = nil
			kind = 0
		}
	}
}
func (c *wsConn) read() (bool, byte, []byte, error) {
	var h [2]byte
	if _, e := io.ReadFull(c.reader, h[:]); e != nil {
		return false, 0, nil, e
	}
	fin := h[0]&0x80 != 0
	op := h[0] & 0x0f
	if h[0]&0x70 != 0 || h[1]&0x80 == 0 {
		return false, 0, nil, errors.New("invalid websocket frame")
	}
	length := uint64(h[1] & 0x7f)
	if length == 126 {
		var b [2]byte
		if _, e := io.ReadFull(c.reader, b[:]); e != nil {
			return false, 0, nil, e
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
		if length < 126 {
			return false, 0, nil, errors.New("invalid frame length")
		}
	} else if length == 127 {
		var b [8]byte
		if _, e := io.ReadFull(c.reader, b[:]); e != nil {
			return false, 0, nil, e
		}
		length = binary.BigEndian.Uint64(b[:])
		if length < 65536 || length>>63 != 0 {
			return false, 0, nil, errors.New("invalid frame length")
		}
	}
	if length > maxWSMessage || (op >= 8 && (!fin || length > 125)) {
		return false, 0, nil, errors.New("websocket frame too large")
	}
	var mask [4]byte
	if _, e := io.ReadFull(c.reader, mask[:]); e != nil {
		return false, 0, nil, e
	}
	data := make([]byte, int(length))
	if _, e := io.ReadFull(c.reader, data); e != nil {
		return false, 0, nil, e
	}
	for n := range data {
		data[n] ^= mask[n%4]
	}
	return fin, op, data, nil
}
func (s *pluginWSServer) stop() {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	server := s.server
	conns := make([]*wsConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
	for _, c := range conns {
		_ = c.conn.Close()
	}
	s.wg.Wait()
}
func (s *pluginWSServer) send(id, text string) (string, error) {
	s.mu.Lock()
	c := s.conns[id]
	s.mu.Unlock()
	if c == nil {
		return "no_connection", nil
	}
	if e := c.write(1, []byte(text)); e != nil {
		return "", e
	}
	return "success", nil
}
func (i *PluginInstance) wsEmit(name string, args ...any) {
	i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		fn, ok := i.wsHandlers[name]
		if !ok {
			return
		}
		vals := make([]moejs.Value, len(args))
		for n, a := range args {
			v, e := rt.FromGo(a)
			if e != nil {
				i.log("error", e.Error())
				return
			}
			vals[n] = v
		}
		if _, e := rt.CallFunction(fn, moejs.Undefined(), vals...); e != nil {
			i.log("error", e.Error())
		}
	})
}
func (i *PluginInstance) wsMessage(id string, data []byte, text bool) {
	i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		fn, ok := i.wsHandlers["message"]
		if !ok {
			return
		}
		msg, e := rt.FromGo(map[string]any{"text": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			if !text {
				return moejs.Null(), nil
			}
			return moejs.String(string(data)), nil
		}), "data": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			b, e := rt.FromGo(append([]byte(nil), data...))
			if e != nil {
				return moejs.Undefined(), e
			}
			script, e := moejs.CompileScript("<ws-data>", `(b=>new Uint8Array(b))`)
			if e != nil {
				return moejs.Undefined(), e
			}
			f, e := rt.RunScript(script)
			if e != nil {
				return moejs.Undefined(), e
			}
			return rt.CallFunction(f, moejs.Undefined(), b)
		})})
		if e == nil {
			_, e = rt.CallFunction(fn, moejs.Undefined(), moejs.String(id), msg)
		}
		if e != nil {
			i.log("error", e.Error())
		}
	})
}
func (i *PluginInstance) wsAPI() map[string]any {
	api := map[string]any{}
	for method, event := range map[string]string{"onStateUpdate": "state", "onMessage": "message", "onNewConnection": "newConnection", "onConnectionStateUpdate": "connectionState"} {
		event := event
		api[method] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			v := moejs.Arg(a, 0)
			if v.IsNull() || v.IsUndefined() {
				delete(i.wsHandlers, event)
				return moejs.Undefined(), nil
			}
			if !v.IsObject() || !v.AsObject().IsCallable() {
				return moejs.Undefined(), errors.New("handler must be callable")
			}
			i.wsHandlers[event] = v
			return moejs.Undefined(), nil
		})
	}
	api["createServer"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		v, e := i.rt.ToGo(moejs.Arg(a, 0))
		if e != nil {
			return moejs.Undefined(), e
		}
		m, ok := v.(map[string]any)
		if !ok {
			return moejs.Undefined(), errors.New("server options required")
		}
		port, ok := m["port"].(int64)
		if !ok || port < 0 || port > 65535 {
			return moejs.Undefined(), errors.New("invalid server port")
		}
		host := "127.0.0.1"
		if raw, exists := m["host"]; exists {
			if !i.opts.Manifest.HasPermission(PermissionNetwork) {
				return moejs.Undefined(), errors.New("explicit WebSocket host requires network-request permission")
			}
			host, ok = raw.(string)
			if !ok || strings.TrimSpace(host) == "" {
				return moejs.Undefined(), errors.New("invalid server host")
			}
		}
		if i.wsServer != nil {
			i.wsServer.stop()
		}
		i.wsServer = &pluginWSServer{instance: i, port: int(port), host: host, conns: map[string]*wsConn{}}
		return moejs.Undefined(), nil
	})
	api["startServer"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		if i.wsServer == nil {
			return moejs.Undefined(), errors.New("server not created")
		}
		return moejs.Undefined(), i.wsServer.start()
	})
	api["sendText"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		server := i.wsServer
		if server == nil {
			return moejs.Undefined(), errors.New("server not created")
		}
		id, text := moejs.Arg(a, 0).String(), moejs.Arg(a, 1).String()
		p, settle := i.loop.NewPromise()
		i.workers.Add(1)
		go func() {
			defer i.workers.Done()
			v, e := server.send(id, text)
			settle(func(*moejs.Runtime) (moejs.Value, error) { return moejs.String(v), e })
		}()
		return p, nil
	})
	return api
}
func (i *PluginInstance) WebSocketAddr() (string, error) {
	type result struct {
		s string
		e error
	}
	done := make(chan result, 1)
	if !i.loop.RunOnLoop(func(*moejs.Runtime) {
		if i.wsServer == nil {
			done <- result{e: errors.New("server not created")}
			return
		}
		i.wsServer.mu.Lock()
		defer i.wsServer.mu.Unlock()
		if i.wsServer.listener == nil {
			done <- result{e: errors.New("server not started")}
			return
		}
		done <- result{s: i.wsServer.listener.Addr().String()}
	}) {
		return "", errors.New("plugin closed")
	}
	select {
	case r := <-done:
		return r.s, r.e
	case <-i.closed:
		return "", errors.New("plugin closed")
	}
}
