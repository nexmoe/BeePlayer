package ipc

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DevHandler handles an authenticated, authorized request. For a successful
// Follow request it can return a producer to run after the response is sent.
// Handlers may run concurrently and should stop when ctx is canceled. For
// plugin-scoped operations they must resolve targets within req.PluginID.
type DevHandler func(ctx context.Context, req DevRequest) (DevResponse, DevStreamHandler)

// DevStreamHandler produces events until it returns or ctx is canceled.
// Its return value is reported in the terminal event.
type DevStreamHandler func(ctx context.Context, stream *DevStreamWriter) error

// DevAuthPolicy controls access after session-token authentication. The zero
// value allows read-only requests. Callbacks may run concurrently.
type DevAuthPolicy struct {
	DevModeEnabled    bool
	MCPServerEnabled  func() bool
	IsDevLinkedPlugin func(pluginID string) bool
	AllowReadOnly     func(req DevRequest) bool
}

func (p DevAuthPolicy) authorize(req DevRequest) DevResponse {
	mcpEnabled := req.MCP && p.MCPServerEnabled != nil && p.MCPServerEnabled()
	if req.MCP && !mcpEnabled && req.Method != "dev_status" {
		return DevResponse{Code: "ERR_PERMISSION_MISSING", Error: "BeePlayer MCP server is disabled", Hint: "Enable the BeePlayer MCP Server in Settings → AI Assistant → MCP."}
	}
	if access := desktopMethodAccess(req.Method); access != nonDesktopMethod {
		if mcpEnabled && access == mcpDesktopMethod {
			return DevResponse{OK: true}
		}
		if !p.DevModeEnabled {
			return DevResponse{Code: "ERR_PERMISSION_MISSING", Error: "Desktop access requires Developer Mode", Hint: "Enable Developer Mode in Settings → Plugins on this computer."}
		}
		return DevResponse{OK: true}
	}
	switch req.Method {
	case "ps", "logs", "slots", "ui_inspect", "dev_status":
		if p.AllowReadOnly == nil || p.AllowReadOnly(req) {
			return DevResponse{OK: true}
		}
		return DevResponse{
			Code:  "ERR_PERMISSION_MISSING",
			Error: "the read-only Dev IPC request is disabled by policy",
			Hint:  "Check the read-only Dev IPC policy for this method and plugin.",
		}
	case "eval", "dispatch", "reload", "screenshot", "open":
		if p.DevModeEnabled ||
			(strings.TrimSpace(req.PluginID) != "" && p.IsDevLinkedPlugin != nil && p.IsDevLinkedPlugin(req.PluginID)) {
			return DevResponse{OK: true}
		}
		return DevResponse{
			Code:  "ERR_PERMISSION_MISSING",
			Error: "this Dev IPC method requires a development plugin or Developer Mode",
			Hint:  "Link the target plugin as .beeplugin-dev or enable Developer Mode in Settings → Plugins.",
		}
	default:
		return DevResponse{Code: "ERR_UNKNOWN_METHOD", Error: "unknown Dev IPC method"}
	}
}

// SetDevHandler registers or replaces the development handler. A nil handler
// disables dispatch. On Unix, the first registration publishes a private
// session token alongside the socket. Windows already publishes one at Listen.
// Set the policy before registration to apply it from the first request.
func (s *Server) SetDevHandler(h DevHandler) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	if h != nil && s.devToken == "" {
		token, release, err := publishDevToken(s.endpoint)
		if err != nil {
			return err
		}
		s.devToken, s.releaseDevToken = token, release
	}
	s.devHandler = h
	return nil
}

// SetDevAuthPolicy sets the policy for subsequent Dev IPC requests.
func (s *Server) SetDevAuthPolicy(policy DevAuthPolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devPolicy = policy
}

func (s *Server) serveDev(conn net.Conn, msg envelope) {
	s.mu.Lock()
	token, handler, policy := s.devToken, s.devHandler, s.devPolicy
	s.mu.Unlock()
	if token == "" || subtle.ConstantTimeCompare([]byte(msg.Token), []byte(token)) != 1 {
		respondDev(conn, DevResponse{Code: "ERR_INVALID_TOKEN", Error: "invalid IPC token"})
		return
	}
	if handler == nil {
		respondDev(conn, DevResponse{Code: "ERR_DEV_UNAVAILABLE", Error: "Dev IPC handler is unavailable"})
		return
	}
	if msg.DevRequest == nil || msg.Request != nil {
		respondDev(conn, DevResponse{Code: "ERR_INVALID_REQUEST", Error: "expected only a devRequest payload"})
		return
	}
	req := *msg.DevRequest
	if decision := policy.authorize(req); !decision.OK {
		respondDev(conn, decision)
		return
	}
	if req.Method == "screenshot" {
		var params DevScreenshotParams
		if json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.Out) == "" {
			respondDev(conn, DevResponse{
				Code:  "ERR_INVALID_REQUEST",
				Error: "screenshot requires a non-empty output path",
				Hint:  "Set the screenshot output path with --out.",
			})
			return
		}
	}

	conn.SetReadDeadline(time.Time{})
	ctx, cancel := context.WithCancel(s.ctx)
	disconnected := make(chan struct{})
	go func() {
		defer close(disconnected)
		watchDisconnect(conn, cancel)
	}()
	defer func() {
		cancel()
		conn.Close()
		<-disconnected
	}()

	response, produce := handler(ctx, req)
	response.Stream = req.Follow && response.OK && produce != nil
	if ctx.Err() != nil || respondDev(conn, response) != nil || !response.Stream {
		return
	}
	stream := &DevStreamWriter{ctx: ctx, cancel: cancel, conn: conn}
	stream.finish(produce(ctx, stream))
}

// DevStreamWriter sends event frames. Send is safe for concurrent use and
// returns an error if the stream is closed or the event cannot be sent.
type DevStreamWriter struct {
	ctx    context.Context
	cancel context.CancelFunc
	conn   net.Conn
	mu     sync.Mutex
	closed bool
}

// Send writes one event. The bridge sends the EOF frame when the producer exits.
func (w *DevStreamWriter) Send(event DevEvent) error {
	if event.EOF {
		return errors.New("Dev IPC EOF is reserved for stream completion")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return io.ErrClosedPipe
	}
	return w.write(event)
}

func (w *DevStreamWriter) finish(producerErr error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	event := DevEvent{EOF: true}
	if producerErr != nil {
		event.Error = producerErr.Error()
	}
	if errors.Is(w.write(event), errDevFrameTooLarge) {
		w.write(DevEvent{EOF: true, Error: "Dev IPC stream error exceeds the frame size limit"})
	}
}

func (w *DevStreamWriter) write(event DevEvent) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	data, err := marshalDevMessage(event)
	if err != nil {
		return err
	}
	if err := writeDevFrame(w.conn, data); err != nil {
		err = contextError(w.ctx, err)
		w.cancel()
		return err
	}
	return nil
}

var errDevFrameTooLarge = fmt.Errorf("IPC frame exceeds %d bytes", maxDevMessage)

func marshalDevMessage(msg any) ([]byte, error) {
	data, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	if len(data) > maxDevMessage {
		return nil, errDevFrameTooLarge
	}
	return data, nil
}

func respondDev(conn net.Conn, response DevResponse) error {
	data, err := marshalDevMessage(response)
	if err != nil {
		failure := DevResponse{Code: "ERR_INTERNAL", Error: "could not encode Dev IPC response"}
		if errors.Is(err, errDevFrameTooLarge) {
			failure = DevResponse{Code: "ERR_FRAME_TOO_LARGE", Error: err.Error()}
		}
		// The fallback contains only short strings.
		data, _ := json.Marshal(failure)
		return errors.Join(err, writeDevFrame(conn, data))
	}
	return writeDevFrame(conn, data)
}

func writeDevFrame(conn net.Conn, data []byte) error {
	conn.SetWriteDeadline(time.Now().Add(handshakeTimeout))
	return writeFrame(conn, data, maxDevMessage)
}

func devTokenPath(endpoint string) string {
	if filepath.Base(endpoint) == "beeplayer.sock" {
		return filepath.Join(filepath.Dir(endpoint), ".ipc-token")
	}
	return endpoint + ".ipc-token"
}

func publishDevToken(endpoint string) (string, func(), error) {
	path := devTokenPath(endpoint)
	file, err := os.CreateTemp(filepath.Dir(path), ".ipc-token-")
	if err != nil {
		return "", nil, fmt.Errorf("create Dev IPC token: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	var secret [32]byte
	rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	if _, err := file.WriteString(token); err != nil {
		return "", nil, fmt.Errorf("write Dev IPC token: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", nil, fmt.Errorf("close Dev IPC token: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return "", nil, fmt.Errorf("publish Dev IPC token: %w", err)
	}
	return token, func() { os.Remove(path) }, nil
}

func readDevToken(endpoint string) (string, error) {
	file, err := os.Open(devTokenPath(endpoint))
	if err != nil {
		return "", fmt.Errorf("open Dev IPC token: %w", err)
	}
	defer file.Close()
	token, err := io.ReadAll(io.LimitReader(file, 65))
	if err != nil {
		return "", fmt.Errorf("read Dev IPC token: %w", err)
	}
	if len(token) != 64 {
		return "", errors.New("invalid Dev IPC token file")
	}
	return string(token), nil
}
