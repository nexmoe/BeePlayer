package acpcli

import (
	"bytes"
	"encoding/json"
	"os"
)

func (r *SubagentTranscriptReader) Located() bool { return r.file != "" }

// FinishedSince inspects only the final complete Claude transcript entry.
func (r *SubagentTranscriptReader) FinishedSince(offset *int64) bool {
	if r.file == "" || r.offset == 0 || r.offset == *offset {
		return false
	}
	f, err := os.Open(r.file)
	if err != nil {
		return false
	}
	defer f.Close()
	start := max(int64(0), r.offset-256*1024)
	data := make([]byte, r.offset-start)
	if _, err := f.ReadAt(data, start); err != nil {
		return false
	}
	*offset = r.offset
	data = bytes.TrimSpace(data)
	var row struct {
		Type    string
		Message struct {
			Stop string `json:"stop_reason"`
		}
	}
	return json.Unmarshal(data[bytes.LastIndexByte(data, '\n')+1:], &row) == nil && row.Type == "assistant" && row.Message.Stop == "end_turn"
}
