// Ported from github.com/yetone/alma/server-go/ai (MIT License).

package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
)

// RunToolProxyRuntime serves MCP over newline-delimited JSON on stdin/stdout.
// It authenticates before accepting any requests, including initialize.
func RunToolProxyRuntime(ctx context.Context, port int, token, version string, stdin io.Reader, stdout io.Writer) error {
	if token == "" {
		return errors.New("missing " + ToolProxyTokenEnv)
	}
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(startup, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	host := NewConnection(conn, conn, nil, nil)
	if _, err := host.SendRequest(startup, "auth", jsjson.Obj("token", token)); err != nil {
		return fmt.Errorf("proxy authentication failed: %w", err)
	}
	cancel()

	// A signal must be able to interrupt a blocked stdin read. Stop forwarding
	// as soon as the host disappears, even if the agent still holds stdin.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	lines := make(chan string)
	var readErr error // published by closing lines
	go func(lines chan<- string) {
		defer close(lines)
		scanner := bufio.NewScanner(stdin)
		scanner.Buffer(nil, 16<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
		readErr = scanner.Err()
	}(lines)

	// One writer owns stdout. Host calls may finish out of order, so a tool
	// waiting for user approval does not prevent pings or other requests.
	encoder := json.NewEncoder(stdout)
	replies := make(chan *jsjson.Object)
	pending := 0
	for lines != nil || pending != 0 {
		select {
		case <-ctx.Done():
			return nil
		case <-host.Done():
			return ErrConnectionClosed
		case line, ok := <-lines:
			if !ok {
				lines = nil
				// Drain replies to piped requests without holding EOF open for
				// a stalled tool or a pending approval.
				if pending > 0 {
					timer := time.AfterFunc(time.Second, stop)
					defer timer.Stop()
				}
				continue
			}
			pending++
			go func() {
				reply := mcpResponse(ctx, host, version, line)
				select {
				case replies <- reply:
				case <-ctx.Done():
				}
			}()
		case reply := <-replies:
			pending--
			if reply != nil {
				if err := encoder.Encode(reply); err != nil {
					return err
				}
			}
		}
	}
	return readErr
}

func mcpResponse(ctx context.Context, host *Connection, version, line string) *jsjson.Object {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  *jsjson.Object  `json:"params"`
	}
	if !json.Valid([]byte(line)) {
		return proxyError(nil, -32700, "Parse error")
	}
	if json.Unmarshal([]byte(line), &req) != nil || req.JSONRPC != "2.0" || req.Method == "" {
		return proxyError(nil, -32600, "Invalid request")
	}
	id := req.ID
	if id == nil {
		// Notifications (including notifications/initialized) have no reply.
		return nil
	}

	switch req.Method {
	case "initialize":
		return proxyResponse(id, jsjson.Obj(
			"protocolVersion", "2024-11-05",
			"capabilities", jsjson.Obj("tools", jsjson.NewObject()),
			"serverInfo", jsjson.Obj("name", "beeplayer-mcp-proxy", "version", version),
		))
	case "ping":
		return proxyResponse(id, jsjson.NewObject())
	case "tools/list":
		tools, err := host.SendRequest(ctx, "getTools", nil)
		if err != nil {
			return proxyError(id, -32603, err.Error())
		}
		return proxyResponse(id, jsjson.Obj("tools", tools))
	case "tools/call":
		name := req.Params.GetString("name")
		args, ok := req.Params.Get("arguments")
		if !ok {
			args = jsjson.NewObject()
		}
		if _, valid := args.(*jsjson.Object); !valid || name == "" {
			return proxyError(id, -32602, "Invalid tool parameters")
		}
		result, err := host.SendRequest(ctx, "callHandler", jsjson.Obj("name", name, "args", args))
		if err != nil {
			var re *RequestError
			if errors.As(err, &re) && re.Code == -32601 {
				return proxyError(id, re.Code, "Not found")
			}
			result = jsjson.Obj("content", []any{jsjson.Obj("type", "text", "text", "Error: "+err.Error())}, "isError", true)
		}
		return proxyResponse(id, result)
	default:
		return proxyError(id, -32601, "Unknown")
	}
}
