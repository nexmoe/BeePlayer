// Adapted from Alma server-go/internal/turns/tokenlimit_local.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"regexp"
	"strings"
)

var tokenLimitPatterns = []string{
	"context length exceeded",
	"context_length_exceeded",
	"maximum context length",
	"max_context_length",
	"exceeds the context window",
	"exceeds the available context",
	"context window",
	"token limit",
	"tokens exceed",
	"too many tokens",
	"input is too long",
	"input_too_long",
	"prompt is too long",
	"exceeds the model",
	"reduce the length",
	"reduce your prompt",
	"request too large",
	"request_too_large",
	"content_too_large",
	"exceeds max length",
	"已超过该模型",
	"超过上下文",
	"上下文超限",
}

var tokenLimitRegexps = []*regexp.Regexp{
	regexp.MustCompile(`exceeds\s+(?:the\s+)?max(?:imum)?\s+(?:context\s+)?length`),
}

func isTokenLimitText(s string) bool {
	lower := strings.ToLower(s)
	for _, p := range tokenLimitPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	for _, re := range tokenLimitRegexps {
		if re.MatchString(lower) {
			return true
		}
	}
	return false
}
