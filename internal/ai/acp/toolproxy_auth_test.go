package acp

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
)

func TestToolProxyAuth(t *testing.T) {
	t.Run("user keeps media tools private from unauthenticated local connections", func(t *testing.T) {
		// Given a host with a tool visible to authenticated clients.
		host := NewToolProxyHost("media")
		host.RegisterTool(Tool{Name: "frame"})
		if _, err := host.Start(); err != nil {
			t.Fatal(err)
		}
		defer host.Stop()
		// When a client skips authentication or presents an invalid token.
		for _, request := range []string{
			`{"jsonrpc":"2.0","id":1,"method":"getTools"}`,
			`{"jsonrpc":"2.0","id":1,"method":"callHandler","params":{"name":"frame"}}`,
			`{"jsonrpc":"2.0","id":1,"method":"auth","params":{}}`,
			`{"jsonrpc":"2.0","id":1,"method":"auth","params":{"token":"invalid"}}`,
		} {
			c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(host.Port()), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := fmt.Fprintln(c, request); err != nil {
				t.Fatal(err)
			}
			// Then the only reply is an authentication error, followed by disconnect.
			br := bufio.NewReader(c)
			line, err := br.ReadString('\n')
			if err != nil || line != `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Authentication required"}}`+"\n" {
				t.Fatalf("%s gave %q, %v", request, line, err)
			}
			if _, err := br.ReadByte(); err != io.EOF {
				t.Fatalf("expected connection close, got %v", err)
			}
		}
	})

	t.Run("user gets a fresh secret only when starting another session", func(t *testing.T) {
		// Given a custom CLI location and automatic credentials.
		host := NewToolProxyHost("media")
		host.ServerConfig = BeePlayerCLIProxyServer("/Bee Player/cli", "")
		defer host.Stop()
		if host.AuthToken() != "" {
			t.Fatal("stopped host exposed a token")
		}
		cfg, err := host.Start()
		if err != nil {
			t.Fatal(err)
		}
		token := host.AuthToken()
		secret, err := hex.DecodeString(token)
		if err != nil || len(secret) != 32 {
			t.Fatal("expected a 32-byte hex credential")
		}
		// When requesting the MCP config repeatedly within the same session.
		again, err := host.Start()
		if err != nil {
			t.Fatal(err)
		}
		// Then only the child environment contains the stable credential.
		want := fmt.Sprintf(`{"name":"media","command":"/Bee Player/cli","args":["--mcp-proxy","%d"],"env":[{"name":"BEEPLAYER_MCP_PROXY_TOKEN","value":"%s"}]}`, host.Port(), token)
		for _, config := range []*jsjson.Object{cfg, again, host.GetServerConfig()} {
			if jsjson.MarshalString(config) != want {
				t.Fatal("incorrect CLI or credential in the session config")
			}
		}
		host.Stop()
		if host.Port() != 0 || host.AuthToken() != "" {
			t.Fatal("stopped host retained a port or token")
		}
		if _, err := host.Start(); err != nil {
			t.Fatal(err)
		}
		if host.AuthToken() == "" || host.AuthToken() == token {
			t.Fatal("restarted host needs a new credential")
		}
		if err := RunToolProxyRuntime(t.Context(), host.Port(), token, "test", strings.NewReader(""), io.Discard); err == nil {
			t.Fatal("the old credential still grants access")
		}
	})

	t.Run("user connects using a preconfigured session token", func(t *testing.T) {
		// Given a caller that supplies the credential in the MCP server config.
		host := NewToolProxyHost("media")
		host.ServerConfig = BeePlayerCLIProxyServer("beeplayer-cli", "session-secret")
		if _, err := host.Start(); err != nil {
			t.Fatal(err)
		}
		defer host.Stop()
		// When the proxy receives a ping followed immediately by EOF.
		in := strings.NewReader(`{"jsonrpc":"2.0","id":1234567890123456789,"method":"ping"}` + "\n")
		var out strings.Builder
		err := RunToolProxyRuntime(t.Context(), host.Port(), "session-secret", "test", in, &out)
		// Then the reply is delivered with the exact numeric request ID.
		if err != nil || out.String() != `{"jsonrpc":"2.0","id":1234567890123456789,"result":{}}`+"\n" {
			t.Fatalf("reply %q, error %v", out.String(), err)
		}
	})
}
