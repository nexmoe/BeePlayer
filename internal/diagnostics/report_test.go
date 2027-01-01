package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

func TestUserDiagnosticReport(t *testing.T) {
	t.Run("user can share runtime and playback details with credentials removed", func(t *testing.T) {
		// Given both URL and header credentials in a recent message.
		raw := "https://name:pass@server/path?api_key=key123&token=token123&secret=secret123\nAuthorization: Bearer hidden1\nBearer hidden2\nX-API-Key: hidden3\npassword=\"private value\""
		entries := []logger.Entry{{Message: raw}}
		// When exporting a report.
		r := BuildReport("v1", "abc", t.TempDir(), []PlayerSnapshot{{ID: 3, Render: FramePacerSnapshot{TotalFrames: 9}}}, entries)
		data, err := json.Marshal(r)
		// Then the runtime, render snapshot and host remain useful and secrets stay private.
		if err != nil || r.Runtime.Goroutines == 0 || r.Players[0].Render.TotalFrames != 9 || !strings.Contains(r.Summary(), "v1") || !strings.Contains(string(data), "server/path") || entries[0].Message != raw {
			t.Fatal(string(data), err)
		}
		for _, s := range []string{"name:pass", "key123", "token123", "secret123", "hidden1", "hidden2", "hidden3", "private value"} {
			if strings.Contains(string(data), s) || strings.Contains(Redact(raw), s) {
				t.Fatal(s, string(data))
			}
		}
	})
}
