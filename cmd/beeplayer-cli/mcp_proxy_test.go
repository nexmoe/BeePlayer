package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/clicmd"
)

// TestMain runs the actual entry point in a subprocess, without the test
// runner writing banners or PASS to the MCP transport.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--mcp-proxy" {
		main()
		return
	}
	os.Exit(m.Run())
}

func proxyCommand(t *testing.T, host *acp.ToolProxyHost, token string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "--mcp-proxy", strconv.Itoa(host.Port()))
	cmd.Env = append(os.Environ(), "BEEPLAYER_MCP_PROXY_TOKEN="+token)
	return cmd
}

func startProxyHost(t *testing.T) *acp.ToolProxyHost {
	t.Helper()
	host := acp.NewToolProxyHost("media")
	if _, err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Stop)
	return host
}

func checkReply(t *testing.T, out *bufio.Reader, expected string) {
	t.Helper()
	line, err := out.ReadBytes('\n')
	if err != nil {
		t.Fatalf("waiting for %s: %v, %q", expected, err, line)
	}
	var got, want any
	if json.Unmarshal(line, &got) != nil || json.Unmarshal([]byte(expected), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("stdout %s, want %s", line, expected)
	}
}

func TestMCPProxy(t *testing.T) {
	t.Run("user lists and calls media tools then closes stdin", func(t *testing.T) {
		// Given a loopback host with a media tool and a real CLI subprocess.
		host := startProxyHost(t)
		host.RegisterTool(acp.Tool{Name: "frame", Description: "Get a frame", Execute: func(input any, _ ai.ToolExecutionOptions) (any, error) {
			switch input.(*jsjson.Object).GetString("at") {
			case "00:01":
				return map[string]any{"content": []any{
					map[string]string{"type": "text", "text": "00:01\nFrame"},
					map[string]string{"type": "image", "data": "QUJD", "mimeType": "image/png"},
				}, "isError": false}, nil
			case "end":
				return map[string]any{"content": []any{map[string]string{"type": "text", "text": "past end"}}, "isError": true}, nil
			default:
				return nil, errors.New("timestamp required")
			}
		}})
		cmd := proxyCommand(t, host, host.AuthToken())
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		out := bufio.NewReader(stdout)
		exchange := func(request, response string) {
			t.Helper()
			if _, err := fmt.Fprintln(in, request); err != nil {
				t.Fatal(err)
			}
			checkReply(t, out, response)
		}
		// When the client initializes, sends a notification and pings.
		exchange(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"beeplayer-mcp-proxy","version":"`+version+`"}}}`)
		exchange(`{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":"alive","method":"ping"}`, `{"jsonrpc":"2.0","id":"alive","result":{}}`)
		// Then only requests produce replies and calls preserve all blocks and errors.
		exchange("\n{", `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`)
		exchange(`{"method":"ping"}`, `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid request"}}`)
		exchange(`{"jsonrpc":"2.0","id":"bad","method":"tools/call","params":{"name":"frame","arguments":[]}}`,
			`{"jsonrpc":"2.0","id":"bad","error":{"code":-32602,"message":"Invalid tool parameters"}}`)
		exchange(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
			`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"frame","description":"Get a frame","inputSchema":{"type":"object","properties":{}}}]}}`)
		exchange(`{"jsonrpc":"2.0","id":"image","method":"tools/call","params":{"name":"frame","arguments":{"at":"00:01"}}}`,
			`{"jsonrpc":"2.0","id":"image","result":{"content":[{"type":"text","text":"00:01\nFrame"},{"type":"image","data":"QUJD","mimeType":"image/png"}],"isError":false}}`)
		exchange(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"frame","arguments":{"at":"end"}}}`,
			`{"jsonrpc":"2.0","id":4,"result":{"content":[{"type":"text","text":"past end"}],"isError":true}}`)
		exchange(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"frame"}}`,
			`{"jsonrpc":"2.0","id":5,"result":{"content":[{"type":"text","text":"Error: timestamp required"}],"isError":true}}`)
		host.RegisterTool(acp.Tool{Name: "seek"})
		exchange(`{"jsonrpc":"2.0","id":6,"method":"tools/list"}`,
			`{"jsonrpc":"2.0","id":6,"result":{"tools":[{"name":"frame","description":"Get a frame","inputSchema":{"type":"object","properties":{}}},{"name":"seek","description":"Tool: seek","inputSchema":{"type":"object","properties":{}}}]}}`)
		if err := in.Close(); err != nil {
			t.Fatal(err)
		}
		extra, err := io.ReadAll(out)
		if err != nil || len(extra) != 0 {
			t.Fatalf("unexpected stdout after EOF %q, error %v", extra, err)
		}
		if err := cmd.Wait(); err != nil || stderr.Len() != 0 {
			t.Fatalf("exit %v, stderr %q", err, &stderr)
		}
	})

	t.Run("user receives structured media results with annotations and resource links", func(t *testing.T) {
		// Given a tool returning a timestamp, preview and linked clip in a single result.
		host := startProxyHost(t)
		result := `{"_meta":{"io.modelcontextprotocol/related-task":{"taskId":"clip-1"}},"content":[
			{"type":"text","text":"00:01","annotations":{"audience":["user","assistant"],"priority":0.5,"lastModified":"2026-01-01T00:00:00Z"}},
			{"type":"image","mimeType":"image/png","data":"iVBORw==","_meta":{"frame":1}},
			{"type":"resource","resource":{"uri":"media://transcript","text":"Intro"}},
			{"type":"resource_link","name":"clip","uri":"media://clip","icons":[{"src":"media://icon","sizes":["32x32"]}]}
		],"structuredContent":{"at":1}}`
		value, err := jsjson.DecodeString(result)
		if err != nil {
			t.Fatal(err)
		}
		host.RegisterTool(acp.Tool{Name: "clip", Execute: func(any, ai.ToolExecutionOptions) (any, error) { return value, nil }})
		t.Setenv("BEEPLAYER_MCP_PROXY_TOKEN", host.AuthToken())
		// When the caller pipes a single request and closes stdin.
		in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"clip"}}` + "\n")
		var out, stderr bytes.Buffer
		code := clicmd.Run(t.Context(), []string{"--mcp-proxy", strconv.Itoa(host.Port())}, "", in, true, &out, &stderr)
		// Then the proxy sends the complete result as one response line before exiting.
		if code != 0 || stderr.Len() != 0 || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
			t.Fatalf("exit %d, stderr %q, stdout %q", code, &stderr, &out)
		}
		checkReply(t, bufio.NewReader(&out), `{"jsonrpc":"2.0","id":1,"result":`+result+`}`)
	})

	t.Run("user cannot access tools without a valid session token", func(t *testing.T) {
		// Given an active host and either a missing or an incorrect credential.
		host := startProxyHost(t)
		for _, token := range []string{"", strings.Repeat("b", 64)} {
			// When the CLI attempts to connect and list tools.
			t.Setenv("BEEPLAYER_MCP_PROXY_TOKEN", token)
			var stdout, stderr bytes.Buffer
			code := clicmd.Run(t.Context(), []string{"--mcp-proxy", strconv.Itoa(host.Port())}, "", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), true, &stdout, &stderr)
			// Then startup fails silently on stdout and diagnostics omit the credential.
			if code != 1 || stdout.Len() != 0 || stderr.Len() == 0 || (token != "" && strings.Contains(stderr.String(), token)) {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &stdout, &stderr)
			}
		}
	})

	t.Run("user gets a usage error for an invalid proxy port", func(t *testing.T) {
		// Given missing, invalid and extra arguments.
		for _, args := range [][]string{{}, {"0"}, {"-1"}, {"65536"}, {"abc"}, {"12", "media.mp4"}} {
			// When invoking the CLI.
			var stdout, stderr bytes.Buffer
			code := clicmd.Run(t.Context(), append([]string{"--mcp-proxy"}, args...), "", nil, false, &stdout, &stderr)
			// Then the command fails before attempting to open media or connect.
			if code != 64 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "<port>") {
				t.Fatalf("%q: exit %d, stdout %q, stderr %q", args, code, &stdout, &stderr)
			}
		}
	})

	t.Run("user can ping and disconnect while a media tool is waiting", func(t *testing.T) {
		// Given a media tool awaiting approval.
		host := startProxyHost(t)
		started, stopped := make(chan struct{}), make(chan struct{})
		host.RegisterTool(acp.Tool{Name: "clip", Execute: func(_ any, opts ai.ToolExecutionOptions) (any, error) {
			close(started)
			<-opts.Ctx.Done()
			close(stopped)
			return nil, opts.Ctx.Err()
		}})
		t.Setenv("BEEPLAYER_MCP_PROXY_TOKEN", host.AuthToken())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		in, send := io.Pipe()
		defer send.Close()
		out, write := io.Pipe()
		defer out.Close()
		done := make(chan int, 1)
		go func() {
			defer in.Close()
			defer write.Close()
			done <- clicmd.Run(ctx, []string{"--mcp-proxy", strconv.Itoa(host.Port())}, "", in, true, write, io.Discard)
		}()
		fmt.Fprintln(send, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"clip"}}`)
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("tool did not start")
		}
		// When the client pings, then closes stdin without waiting for approval.
		fmt.Fprintln(send, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
		checkReply(t, bufio.NewReader(out), `{"jsonrpc":"2.0","id":2,"result":{}}`)
		send.Close()
		// Then the proxy exits cleanly and the host cancels the tool.
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("exit %d", code)
			}
		case <-ctx.Done():
			t.Fatal("proxy did not exit")
		}
		select {
		case <-stopped:
		case <-ctx.Done():
			t.Fatal("tool still awaiting approval")
		}
	})

	if runtime.GOOS != "windows" {
		for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
			t.Run("user stops the proxy with "+sig.String()+" while stdin stays open", func(t *testing.T) {
				// Given a proxy with a live stdin pipe and a successful ping.
				host := startProxyHost(t)
				cmd := proxyCommand(t, host, host.AuthToken())
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				defer in.Close()
				stdout, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				fmt.Fprintln(in, `{"jsonrpc":"2.0","id":0,"method":"ping"}`)
				checkReply(t, bufio.NewReader(stdout), `{"jsonrpc":"2.0","id":0,"result":{}}`)
				// When the parent signals shutdown without closing stdin.
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				// Then the proxy exits successfully without waiting for more input.
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
