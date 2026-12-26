package ipc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Session.Done closes when playback ends. A nil Done denotes a session that
// does not require waiting.
type Session struct {
	ID   string
	Done <-chan struct{}
}

// Handler opens media and can consume stdin before or after returning. The
// reader is nil for requests without stdin. For asynchronous consumption, keep
// Session.Done open while the stream is needed and request KeepRunning on the
// client. The context tracks the connection and the app owns playback lifetime.
type Handler func(ctx context.Context, request OpenRequest, stdin io.Reader) (Session, error)

const handshakeTimeout = 5 * time.Second

// Server accepts media and plugin development requests until closed.
type Server struct {
	endpoint string
	listener net.Listener
	release  func()
	token    string
	handler  Handler
	ctx      context.Context
	cancel   context.CancelFunc

	mu              sync.Mutex
	conns           map[net.Conn]struct{}
	closed          bool
	devToken        string
	releaseDevToken func()
	devHandler      DevHandler
	devPolicy       DevAuthPolicy
}

// Listen starts a server. Pass an empty endpoint to use DefaultEndpoint.
// The handler may run concurrently for separate client requests.
func Listen(endpoint string, handler Handler) (*Server, error) {
	if handler == nil {
		return nil, errors.New("IPC needs an open request handler")
	}
	if endpoint == "" {
		var err error
		endpoint, err = DefaultEndpoint()
		if err != nil {
			return nil, err
		}
	}
	listener, token, release, err := listen(endpoint)
	if err != nil {
		return nil, fmt.Errorf("listen for BeePlayer: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		endpoint: endpoint, listener: listener, release: release, token: token, handler: handler,
		devToken: token,
		ctx:      ctx, cancel: cancel, conns: make(map[net.Conn]struct{}),
	}
	go s.accept()
	return s, nil
}

func (s *Server) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		go s.serve(conn)
	}
}

// Close stops accepting requests, disconnects clients and removes the endpoint.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.cancel()
	err := s.listener.Close()
	for conn := range s.conns {
		conn.Close()
	}
	if s.releaseDevToken != nil {
		s.releaseDevToken()
	}
	s.release()
	return err
}

func (s *Server) serve(conn net.Conn) {
	defer func() {
		conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	var msg envelope
	if err := readMessage(conn, &msg); err != nil {
		return
	}
	if msg.Kind == devKind {
		s.serveDev(conn, msg)
		return
	}
	if subtle.ConstantTimeCompare([]byte(msg.Token), []byte(s.token)) != 1 {
		respond(conn, OpenResponse{Error: "invalid IPC token"})
		return
	}
	if msg.Kind != "" && msg.Kind != "open" {
		respond(conn, OpenResponse{Error: "unknown IPC request kind"})
		return
	}
	conn.SetReadDeadline(time.Time{})

	var request OpenRequest
	if msg.Request != nil {
		request = *msg.Request
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	var stdin io.Reader
	if request.Stdin {
		reader, writer := io.Pipe()
		stdin = reader
		defer reader.Close()
		stop := context.AfterFunc(ctx, func() { reader.CloseWithError(ctx.Err()) })
		defer stop()
		go receiveInput(conn, writer, cancel)
	} else {
		go watchDisconnect(conn, cancel)
	}

	session, err := s.handler(ctx, request, stdin)
	if err != nil {
		respond(conn, OpenResponse{Error: err.Error()})
		return
	}
	response := OpenResponse{OK: true, SessionID: session.ID}
	if respond(conn, response) != nil || !request.KeepRunning {
		return
	}
	if session.Done != nil {
		select {
		case <-session.Done:
		case <-ctx.Done():
			return
		}
	}
	respond(conn, response)
}

func respond(conn net.Conn, response OpenResponse) error {
	conn.SetWriteDeadline(time.Now().Add(handshakeTimeout))
	return writeMessage(conn, response)
}

func receiveInput(conn net.Conn, writer *io.PipeWriter, cancel context.CancelFunc) {
	defer cancel()
	for {
		data, err := readFrame(conn, maxChunk)
		if err != nil || len(data) == 0 {
			writer.CloseWithError(err)
			if err == nil {
				watchDisconnect(conn, cancel)
			}
			return
		}
		if _, err := writer.Write(data); err != nil {
			return
		}
	}
}

func watchDisconnect(conn net.Conn, cancel context.CancelFunc) {
	var unexpected [1]byte
	conn.Read(unexpected[:])
	cancel()
}
