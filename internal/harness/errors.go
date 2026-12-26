package harness

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os/exec"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

var (
	ErrBusy     = errors.New("thread already has an active run")
	ErrClosed   = errors.New("agent service closed")
	ErrDenied   = errors.New("tool execution denied")
	errWatchdog = errors.New("model stream timed out")
)

func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var api *provider.APICallError
	var network net.Error
	status := 0
	if errors.As(err, &api) {
		status = api.StatusCode
	}
	msg := strings.ToLower(err.Error())
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, errWatchdog) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout() || status == 408 || has("timed out", "timeout"):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "aborted"
	case status == 401 || status == 403 || has("api key", "api_key", "unauthorized", "authentication", "invalid token", "not logged in"):
		return "auth_error"
	case status == 429 || has("rate limit", "rate_limit", "resource_exhausted"):
		return "rate_limit"
	case has("context_length", "context length", "context window", "too many tokens", "prompt is too long", "maximum context"):
		return "context_length"
	case status == 404 || has("model_not_found", "model not found", "unknown model"):
		return "model_not_found"
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) || has("executable file", "unknown cli", "unknown acp provider", "install the native", "not installed", "no acp", "adapter unavailable"):
		return "cli_not_found"
	case errors.Is(err, ErrDenied) || has("tool"):
		return "tool_error"
	default:
		return "network_error"
	}
}

// Do not wrap the original API error. Its body and headers can include keys.
func safeError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	if err == context.Canceled || err == context.DeadlineExceeded || err == fs.ErrNotExist {
		return err
	}
	return errors.New(RedactSecrets(err.Error(), secrets))
}
