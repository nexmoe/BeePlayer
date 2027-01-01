package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

// These are the fields the imported retry policy reads from Alma's turn
// types. Transport errors enter through BeePlayer's SDK and ACP adapter.
type almaRetryError struct {
	Name, Code      string
	Message         string            `json:"message,omitempty"`
	ResponseBody    string            `json:"responseBody,omitempty"`
	StatusCode      int               `json:"statusCode,omitempty"`
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`
	LastError       *almaRetryError   `json:"lastError,omitempty"`
	Cause           *almaRetryError   `json:"cause,omitempty"`
	OriginalError   *almaRetryError   `json:"originalError,omitempty"`
	Value           json.RawMessage   `json:"-"`
}

type almaRetryState struct {
	Attempt, Failures int
}

// Some ACP peers spell the quota code with a space in their error details.
var plainQuotaCode = regexp.MustCompile(`(?i)insufficient quota`)

func streamRetryDelay(err error, message string, api *provider.APICallError, streak int, now time.Time) (time.Duration, bool) {
	if err == nil || errors.Is(err, context.Canceled) {
		return 0, false
	}
	failure := almaRetryError{Message: plainQuotaCode.ReplaceAllString(message, "insufficient_quota")}
	if api != nil {
		failure.StatusCode = api.StatusCode
		failure.ResponseHeaders = api.ResponseHeaders
		failure.ResponseBody = plainQuotaCode.ReplaceAllString(api.ResponseBody, "insufficient_quota")
	}
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		failure.Code = "ECONNREFUSED"
	case errors.As(err, &dns) && dns.IsNotFound:
		failure.Code = "ENOTFOUND"
	case errors.Is(err, errWatchdog), errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		failure.Cause = &almaRetryError{Code: "UND_ERR_SOCKET"}
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		failure.Code = "ERR_STREAM_PREMATURE_CLOSE"
	case api != nil && api.IsRetryable, strings.Contains(strings.ToLower(message), "stream disconnected"):
		failure.Code = "UND_ERR_SOCKET"
	}
	if ok, after := isRetryableTurnErrorAt(&failure, now); ok {
		delay := retryDelayMs(almaRetryState{Attempt: streak}, after)
		return time.Duration(delay * float64(time.Millisecond)), true
	}
	return 0, false
}
