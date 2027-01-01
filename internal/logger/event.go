package logger

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type Field struct {
	Key   string
	Value any
}

const secretName = `(?:[\w.-]*[._-])?(?:api[-_]?key|(?:access|refresh|auth|id)?[-_]?token|(?:client[-_]?)?secret|password|passwd|pwd|authorization)`
const masked = "[REDACTED]"

var (
	userInfo     = regexp.MustCompile(`(//)[^/\s?#]*@`)
	sensitiveKey = regexp.MustCompile(`(?i)^` + secretName + `$`)
	credentials  = regexp.MustCompile(`(?i)(\b` + secretName + `["']?\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?(?:"(?:[^"\\]|\\.)*"|'[^']*'|[^\s&;,#"']+)`)
	bearer       = regexp.MustCompile(`(?i)(\bbearer\s+)[^\s&;,#"']+`)
)

// Redact is shared by persisted logs, event fields and diagnostic exports.
func Redact(s string) string {
	if strings.Contains(s, "@") {
		s = userInfo.ReplaceAllString(s, "${1}")
	}
	if strings.ContainsAny(s, ":=") && credentials.MatchString(s) {
		s = credentials.ReplaceAllString(s, "${1}"+masked)
	}
	if bearer.MatchString(s) {
		s = bearer.ReplaceAllString(s, "${1}"+masked)
	}
	return s
}

func appendValue(b *strings.Builder, v string) {
	if v == "" || strings.ContainsAny(v, "\"\\") || strings.IndexFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		b.WriteString(strconv.Quote(v))
	} else {
		b.WriteString(v)
	}
}

func (l *Logger) LogEvent(sub Subsystem, level Level, event string, fields ...Field) {
	l.mu.RLock()
	ok := l.sessionEvents || (l.enabled && level >= l.minLevel)
	l.mu.RUnlock()
	if !ok {
		return
	}
	var b strings.Builder
	b.WriteString("event=")
	appendValue(&b, Redact(event))
	for _, f := range fields {
		b.WriteByte(' ')
		key := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
				return r
			}
			return '_'
		}, strings.TrimSpace(f.Key))
		b.WriteString(key)
		b.WriteByte('=')
		if sensitiveKey.MatchString(key) {
			b.WriteString(masked)
			continue
		}
		appendValue(&b, Redact(fmt.Sprint(f.Value)))
	}
	l.record(sub, level, b.String(), true)
}

func Event(sub Subsystem, level Level, event string, fields ...Field) {
	defaultLogger.LogEvent(sub, level, event, fields...)
}

// IsSecretKey identifies fields whose entire value must be suppressed.
func IsSecretKey(key string) bool { return sensitiveKey.MatchString(strings.TrimSpace(key)) }
