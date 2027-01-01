package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os/exec"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

var (
	ErrBusy     = errors.New("thread already has an active run")
	ErrClosed   = errors.New("agent service closed")
	ErrDenied   = errors.New("tool execution denied")
	errWatchdog = errors.New("model stream timed out")
)

// Alma turns/runner.go toTurnErrorAsIs: an ACP -32603 often carries its
// only actionable information in data.details. Never serialize the data
// object, which can also contain request headers and model input.
func generationErrorText(err error) string {
	var rpc *acp.RequestError
	if errors.As(err, &rpc) {
		return rpc.Detail()
	}
	return err.Error()
}

var diagnosticSecret = regexp.MustCompile(`(?i)(\b(?:bearer|basic)\s+|\b(?:api[_-]?key|access[_-]?token|authorization|password|token)["']?\s*[:=]\s*["']?)(?:bearer\s+|basic\s+)?[^\s"'&,;]+`)

var errorStackLine = regexp.MustCompile(`(?i)^(at\s|file://|node:|requestBody:|responseBody:|url:|headers:)`)

// SanitizeDiagnostic follows Alma's uxExtractJSONError and a1SanitizeLegacyError.
// Run it before storing new errors and again when reading older diagnostics.
func SanitizeDiagnostic(text string) string {
	if i := strings.IndexByte(text, '{'); i >= 0 {
		// Preserve only the explanation, not a request or response dump.
		var obj map[string]any
		prefix := strings.TrimSpace(strings.TrimRight(text[:i], ":- "))
		if json.NewDecoder(strings.NewReader(text[i:])).Decode(&obj) == nil {
			inner, _ := obj["error"].(map[string]any)
			for _, v := range []any{inner["message"], obj["message"], obj["error"], inner["type"]} {
				if msg, ok := v.(string); ok && strings.TrimSpace(msg) != "" {
					prefix = msg
					break
				}
			}
		}
		text = prefix
	}
	var lines []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if errorStackLine.MatchString(line) {
			break
		}
		if key := strings.ToLower(line); line != "" && !seen[key] {
			lines = append(lines, line)
			seen[key] = true
		}
	}
	text = diagnosticSecret.ReplaceAllString(strings.Join(lines, "\n"), "${1}[REDACTED]")
	if r := []rune(text); len(r) > 4096 {
		return string(r[:4095]) + "…"
	}
	return text
}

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
	var rpc *acp.RequestError
	msg := strings.ToLower(generationErrorText(err))
	if api != nil {
		msg += " " + strings.ToLower(api.ResponseBody)
	}
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, errReasoningLoop):
		return "reasoning_loop"
	case errors.Is(err, errOutputLength):
		return "output_length"
	case errors.Is(err, errContentFilter):
		return "content_filter"
	case errors.Is(err, errCutOff):
		return "tool_input_cutoff"
	case errors.Is(err, errUnfinished):
		return "incomplete_reply"
	case errors.Is(err, errRepeatedCall):
		return "repeated_tool_call"
	case errors.Is(err, errEmptyStream):
		return "empty_stream"

	case errors.Is(err, errWatchdog) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout() || status == 408 || has("timed out", "timeout"):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "aborted"
	case status == 401 || status == 403 || has("api key", "api_key", "unauthorized", "authentication", "invalid token", "not logged in"):
		return "auth_error"
	case status == 429 || has("rate limit", "rate_limit", "resource_exhausted"):
		return "rate_limit"
	case isTokenLimitText(msg) || isTokenLimitErr(err) || has("context_length", "context length", "maximum context"):
		return "context_length"
	case status == 404 || has("model_not_found", "model not found", "unknown model"):
		return "model_not_found"
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) || has("executable file", "unknown cli", "unknown acp provider", "install the native", "not installed", "no acp", "adapter unavailable"):
		return "cli_not_found"
	case errors.Is(err, ErrDenied) || has("tool"):
		return "tool_error"
	case errors.As(err, &rpc):
		return "acp_error"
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
