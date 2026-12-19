// Package ipc sends open requests to a running BeePlayer over a per-user endpoint.
package ipc

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

type OpenRequest struct {
	Files           []string          `json:"files"`
	MPVOptions      map[string]string `json:"mpvOptions,omitempty"`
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

// Messages are length-prefixed JSON. After the request, optional stdin frames
// contain raw bytes, with a zero-length frame marking EOF. A waiting client
// receives a second OpenResponse when the session closes.
type envelope struct {
	Token   string      `json:"token,omitempty"`
	Request OpenRequest `json:"request"`
}

const (
	maxMessage = 1 << 20
	maxChunk   = 32 << 10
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

func writeFrame(w io.Writer, data []byte, limit uint32) error {
	if len(data) > int(limit) {
		return fmt.Errorf("IPC frame exceeds %d bytes", limit)
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	_, err := w.Write(data)
	return err
}

func readMessage(r io.Reader, dst any) error {
	data, err := readFrame(r, maxMessage)
	if err != nil {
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
