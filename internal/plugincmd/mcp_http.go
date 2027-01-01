package plugincmd

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
)

const mcpHTTPPath = "/mcp"

// MCPHTTPServer serves the shared tool catalog over stateless Streamable HTTP.
type MCPHTTPServer struct {
	Port     int
	server   *http.Server
	listener net.Listener
}

func ListenMCPHTTP(port int, token, cwd, version string, client ipc.Client) (*MCPHTTPServer, error) {
	if token == "" {
		return nil, errors.New("MCP authentication token is required")
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	c := &cli{cwd: cwd, client: client, mcp: true, mcpVersion: version}
	host := listener.Addr().String()
	s := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      6 * time.Minute, // Allow the longest source scan timeout.
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c.serveMCPHTTP(w, r, host, token)
		}),
	}
	go func() { _ = s.Serve(listener) }()
	return &MCPHTTPServer{Port: listener.Addr().(*net.TCPAddr).Port, server: s, listener: listener}, nil
}

func (s *MCPHTTPServer) URL() string {
	return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port)) + mcpHTTPPath
}

func (s *MCPHTTPServer) Close() error {
	err := s.server.Close()
	// Also cover shutdown before the serving goroutine registers the listener.
	if closeErr := s.listener.Close(); !errors.Is(closeErr, net.ErrClosed) {
		err = errors.Join(err, closeErr)
	}
	return err
}

func (c *cli) serveMCPHTTP(w http.ResponseWriter, r *http.Request, host, token string) {
	w.Header().Set("Cache-Control", "no-store")
	origins := r.Header.Values("Origin")
	if r.Host != host || len(origins) > 1 || len(origins) == 1 && origins[0] != "http://"+host {
		http.Error(w, "MCP origin forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Path != mcpHTTPPath {
		http.NotFound(w, r)
		return
	}
	scheme, credential, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(credential), []byte(token)) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="BeePlayer"`)
		http.Error(w, "MCP authorization required", http.StatusUnauthorized)
		return
	}
	if version := r.Header.Get("MCP-Protocol-Version"); version != "" && !supportsStreamableMCPVersion(version) {
		http.Error(w, "Unsupported MCP protocol version", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodPost {
		// This endpoint replies with JSON on POST and has no server-initiated stream or sessions.
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	if !acceptsMCPJSON(r.Header.Values("Accept")) {
		http.Error(w, "MCP responses use application/json", http.StatusNotAcceptable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "MCP request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Could not read MCP request", http.StatusBadRequest)
		}
		return
	}
	c.respondMCPHTTP(r.Context(), w, body)
}

func supportsStreamableMCPVersion(version string) bool {
	switch version {
	case "2025-03-26", "2025-06-18", "2025-11-25":
		return true
	default:
		return false
	}
}

func acceptsMCPJSON(headers []string) bool {
	if len(headers) == 0 {
		return true
	}
	for _, header := range headers {
		for mediaRange := range strings.SplitSeq(header, ",") {
			mediaType, params, err := mime.ParseMediaType(mediaRange)
			if err != nil {
				continue
			}
			if quality, exists := params["q"]; exists {
				q, err := strconv.ParseFloat(quality, 64)
				if err != nil || !(q > 0 && q <= 1) {
					continue
				}
			}
			switch mediaType {
			case "application/json", "application/*", "*/*":
				return true
			}
		}
	}
	return false
}

func (c *cli) respondMCPHTTP(ctx context.Context, w http.ResponseWriter, body []byte) {
	var req rpcRequest
	status := http.StatusOK
	var response object
	switch {
	case !json.Valid(body):
		status = http.StatusBadRequest
		response = rpcResponse(nil, nil, -32700, "Parse error")
	case json.Unmarshal(body, &req) != nil || req.Version != "2.0" || req.Method == "":
		status = http.StatusBadRequest
		response = rpcResponse(nil, nil, -32600, "Invalid Request")
	case req.ID == nil:
		w.WriteHeader(http.StatusAccepted)
		return
	default:
		result, code, msg := c.rpc(ctx, req, true)
		response = rpcResponse(req.ID, result, code, msg)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}
