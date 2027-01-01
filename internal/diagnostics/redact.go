package diagnostics

import (
	"encoding/json"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

// Redact shares the same policy as event fields and the on-disk logger.
func Redact(s string) string { return logger.Redact(s) }

// Redact before re-encoding to keep the state line valid JSON, including
// when a provider returns nested maps, typed structs or escaped strings.
func marshalState(state map[string]any) ([]byte, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return json.Marshal(redactState(value))
}

func redactState(v any) any {
	switch x := v.(type) {
	case string:
		return Redact(x)
	case []any:
		for i, item := range x {
			x[i] = redactState(item)
		}
	case map[string]any:
		for key, val := range x {
			if logger.IsSecretKey(key) {
				x[key] = "[REDACTED]"
			} else {
				x[key] = redactState(val)
			}
		}
	}
	return v
}
