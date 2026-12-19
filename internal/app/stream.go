package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
)

// inputStream exposes a single IPC stream to mpv via a private loopback URL.
type inputStream struct {
	server   *http.Server
	listener net.Listener
	once     sync.Once
	url      string
}

func newInputStream(input io.Reader) (*inputStream, error) {
	if input == nil {
		return nil, errors.New("stdin requested without a reader")
	}
	var secret [16]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	path := "/" + hex.EncodeToString(secret[:])
	var use sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		served := false
		use.Do(func() { served = true })
		if !served {
			http.Error(w, "stream already consumed", http.StatusGone)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		if flush, ok := w.(http.Flusher); ok {
			flush.Flush()
		}
		_, _ = io.Copy(w, input)
	})
	s := &inputStream{listener: listener, server: &http.Server{Handler: handler}, url: fmt.Sprintf("http://%s%s", listener.Addr(), path)}
	go func() { _ = s.server.Serve(listener) }()
	return s, nil
}
func (s *inputStream) Close() { s.once.Do(func() { _ = s.server.Close(); _ = s.listener.Close() }) }
