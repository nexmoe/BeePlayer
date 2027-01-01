// Adapted from Alma turns/tokenlimit_local.go and turnprep/{compact,limits}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"crypto/sha256"
	"fmt"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
)

// Scope a learned ceiling to the actual endpoint too. Provider IDs may be
// reused after editing settings. Do not put a potentially private URL in a key.
func (t *turn) limitKey() string {
	return fmt.Sprintf("contextLimit:%x", sha256.Sum256([]byte(t.cfg.BaseURL+"\x00"+LimitKey(t.cfg.ID, t.cfg.ModelID))))
}

func (t *turn) applyObservedWindow() {
	key := t.limitKey()
	rows, err := t.s.Store.db.Query(t.ctx, "SELECT name,value FROM agent_options WHERE name IN (?,?)", key, key+":accepted")
	var rejected, accepted int
	if err == nil {
		for _, row := range rows.Values {
			n, _ := strconv.Atoi(readString(row[1]))
			if readString(row[0]) == key {
				if n >= opaqueRejectionMinTokens {
					rejected = n
				}
			} else {
				accepted = n
			}
		}
	}
	t.setWindow(rejected, accepted)
}

func (t *turn) setWindow(rejected, accepted int) {
	w := byok.Window(t.caps.ContextWindow, rejected, accepted)
	// Honor a smaller explicit window on local backends.
	if override := count(t.cfg.Caps.ContextWindow); override > 0 {
		w = min(w, override)
	}
	t.caps.ContextWindow = w
}

// Store the largest single successful request, never a sum over tool
// steps. Keep the existing SQLite rejection key readable across upgrades.
func (t *turn) recordAcceptance(u ai.Usage) {
	in := count(u.InputTokens)
	if t.cfg.Kind != ProviderBYOK || in <= 0 {
		return
	}
	total := int(computeTotalContextTokens(float64(in), float64(count(u.OutputTokens)), float64(count(u.InputTokenDetails.CacheReadTokens))))
	if total <= 1000 || total > 16000000 {
		return
	}
	_, _ = t.s.Store.db.Execute(t.ctx, `INSERT INTO agent_options(name,value) VALUES(?,?)
 ON CONFLICT(name) DO UPDATE SET value=excluded.value WHERE CAST(value AS INTEGER)<CAST(excluded.value AS INTEGER)`, t.limitKey()+":accepted", strconv.Itoa(total))
}

// An arbitrary 400 may be invalid credentials, malformed history, or a
// genuinely unsupported setting. Only learn from a large and opaque refusal.
func (t *turn) opaqueOverflow(api *provider.APICallError, request []ai.ModelMessage) bool {
	if api == nil || t.cfg.Kind == ProviderACPCLI {
		return false
	}
	if !isOpaqueRejection(&almaRetryError{Message: api.Message, StatusCode: api.StatusCode, ResponseBody: api.ResponseBody}) {
		return false
	}
	rejected, _ := estimateToolMessagesTokens(request, false)
	if rejected < opaqueRejectionMinTokens {
		return false
	}
	_, _ = t.s.Store.db.Execute(t.ctx, `INSERT INTO agent_options(name,value) VALUES(?,?)
 ON CONFLICT(name) DO UPDATE SET value=excluded.value WHERE CAST(value AS INTEGER)>CAST(excluded.value AS INTEGER)`, t.limitKey(), strconv.Itoa(rejected))
	t.applyObservedWindow()
	return true
}
