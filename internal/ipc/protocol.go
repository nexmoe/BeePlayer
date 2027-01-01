// Package ipc opens media and supports plugin development over a per-user endpoint.
package ipc

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"sync"
)

type OpenRequest struct {
	Files           []string          `json:"files"`
	MPVOptions      map[string]string `json:"mpvOptions,omitempty"`
	BigScreen       bool              `json:"bigScreen,omitempty"`
	SeparateWindows bool              `json:"separateWindows,omitempty"`
	MusicMode       bool              `json:"musicMode,omitempty"`
	PIP             bool              `json:"pip,omitempty"`
	KeepRunning     bool              `json:"keepRunning,omitempty"`
	Stdin           bool              `json:"stdin,omitempty"`
	CWD             string            `json:"cwd,omitempty"`
}

type OpenResponse struct {
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

type DevRequest struct {
	Method   string          `json:"method"`
	MCP      bool            `json:"mcp,omitempty"`
	PluginID string          `json:"pluginId,omitempty"`
	Params   json.RawMessage `json:"params,omitempty"`
	Follow   bool            `json:"follow,omitempty"`
}

type DevLogsParams struct {
	Instance string `json:"instance,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	Level    string `json:"level,omitempty"`
	Source   string `json:"source,omitempty"`
	TraceID  string `json:"traceId,omitempty"`
	Since    string `json:"since,omitempty"`
}

type DevReloadParams struct {
	WatchedDir string `json:"watchedDir,omitempty"`
	Mode       string `json:"mode,omitempty"` // "soft", "cold", or empty for automatic selection.
}

type DevEvalParams struct {
	Expr     string `json:"expr"`
	Instance string `json:"instance,omitempty"`
}

type DevSlotsParams struct {
	Window string `json:"window,omitempty"`
}

type DevUIInspectParams struct {
	SurfaceID string `json:"surfaceId"`
	Tree      bool   `json:"tree,omitempty"`
	State     bool   `json:"state,omitempty"`
}

type DevDispatchParams struct {
	SurfaceID string          `json:"surfaceId"`
	Action    string          `json:"action"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type DevOpenParams struct {
	Target string `json:"target"`
}

type DevScreenshotParams struct {
	Window string `json:"window"`
	Out    string `json:"out"`
}

type DevResponse struct {
	OK     bool            `json:"ok"`
	Code   string          `json:"code,omitempty"`
	Error  string          `json:"error,omitempty"`
	Hint   string          `json:"hint,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Stream bool            `json:"stream,omitempty"`
}

type DevEvent struct {
	Type  string          `json:"type,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	EOF   bool            `json:"eof,omitempty"`
	Error string          `json:"error,omitempty"`
}

// Messages are length-prefixed JSON. After the request, optional stdin frames
// contain raw bytes, with a zero-length frame marking EOF. A waiting client
// receives a second OpenResponse when the session closes. Dev requests use
// kind "dev" and get a DevResponse followed by DevEvents for streams.
type envelope struct {
	Token      string       `json:"token,omitempty"`
	Kind       string       `json:"kind,omitempty"`
	Request    *OpenRequest `json:"request,omitempty"`
	DevRequest *DevRequest  `json:"devRequest,omitempty"`
}

const (
	devKind       = "dev"
	maxMessage    = 1 << 20
	maxDevMessage = 4 << 20
	maxChunk      = 32 << 10
)

func readFrame(r io.Reader, limit uint32) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size > limit {
		return nil, fmt.Errorf("IPC frame exceeds %d bytes", limit)
	}
	data := make([]byte, size)
	_, err := io.ReadFull(r, data)
	return data, err
}

var ipcFramePool = sync.Pool{New: func() any {
	b := make([]byte, 0, 2048)
	return &b
}}

func writeFrame(w io.Writer, data []byte, limit uint32) error {
	if len(data) > int(limit) {
		return fmt.Errorf("IPC frame exceeds %d bytes", limit)
	}
	if len(data) <= 4092 {
		bp := ipcFramePool.Get().(*[]byte)
		buf := *bp
		need := 4 + len(data)
		if cap(buf) < need {
			buf = make([]byte, need)
		} else {
			buf = buf[:need]
		}
		binary.BigEndian.PutUint32(buf[:4], uint32(len(data)))
		copy(buf[4:], data)
		_, err := w.Write(buf)
		*bp = buf
		ipcFramePool.Put(bp)
		return err
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readMessage(r io.Reader, dst any) error {
	return readJSONFrame(r, dst, maxMessage)
}

func readJSONFrame(r io.Reader, dst any, limit uint32) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size > limit {
		return fmt.Errorf("IPC frame exceeds %d bytes", limit)
	}
	if size <= 4096 {
		bp := ipcFramePool.Get().(*[]byte)
		buf := *bp
		if cap(buf) < int(size) {
			buf = make([]byte, size)
		} else {
			buf = buf[:size]
		}
		_, err := io.ReadFull(r, buf)
		if err == nil {
			err = json.Unmarshal(buf, dst)
		}
		*bp = buf
		ipcFramePool.Put(bp)
		return err
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func writeMessage(w io.Writer, msg any) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return writeFrame(w, data, maxMessage)
}
