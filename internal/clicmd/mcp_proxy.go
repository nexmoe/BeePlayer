package clicmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
)

// runMCPProxy reserves stdout for JSON-RPC, even on startup failures.
func runMCPProxy(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var rawPort string
	if len(args) == 1 {
		rawPort = args[0]
	}
	port, err := strconv.ParseUint(rawPort, 10, 16)
	if err != nil || port == 0 {
		fmt.Fprintln(stderr, "Usage: beeplayer-cli --mcp-proxy <port>")
		return 64
	}
	token := os.Getenv(acp.ToolProxyTokenEnv)
	if err := acp.RunToolProxyRuntime(ctx, int(port), token, Version, stdin, stdout); err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, "beeplayer-mcp-proxy:", err)
		return 1
	}
	return 0
}
