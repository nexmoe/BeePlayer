package player

import (
	"errors"
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// RecordKind selects the folder and output container for mpv stream recording.
type RecordKind string

const (
	RecordVideo  RecordKind = "video"
	RecordAudio  RecordKind = "audio"
	RecordStream RecordKind = "stream"
	RecordLive   RecordKind = "live"
)

// StartRecording directs mpv to record data read from the current media.
func (c *Core) StartRecording(kind RecordKind) (string, error) {
	if kind == "" {
		return "", errors.New("empty recording kind")
	}
	_, path, err := c.changeRecording(kind, false)
	return path, err
}

// StopRecording clears the output property and returns the recording's path.
// An inactive recorder returns an empty path.
func (c *Core) StopRecording() (string, error) {
	_, path, err := c.changeRecording("", false)
	return path, err
}

// ToggleRecording returns whether recording is active and the affected path.
func (c *Core) ToggleRecording(kind RecordKind) (bool, string, error) {
	return c.changeRecording(kind, true)
}

func (c *Core) changeRecording(kind RecordKind, toggle bool) (bool, string, error) {
	c.recordingMu.Lock()
	if toggle && c.recordingPath != "" {
		kind = ""
	}
	var path string
	var err error
	if kind == "" && (!toggle || c.recordingPath != "") {
		path, err = c.stopRecording()
	} else {
		path, err = c.startRecording(kind)
	}
	active := c.recordingPath != ""
	var notify func()
	if err == nil && path != "" {
		notify = c.Info.update(func(s *Snapshot) { s.RecordingKind = kind })
	}
	c.recordingMu.Unlock()
	if notify != nil {
		notify()
		if active {
			c.osd(model.OSDRecordingStarted, i18n.T("osd.recordingStarted"))
		} else {
			c.osd(model.OSDRecordingStopped, i18n.T("osd.recordingStopped"))
		}
	}
	return active, path, err
}

func (c *Core) RecordingKind() RecordKind { return c.Info.Snapshot().RecordingKind }
func (c *Core) IsRecording() bool         { return c.RecordingKind() != "" }

// RecordingPath returns the active recording path or an empty string.
func (c *Core) RecordingPath() string {
	c.recordingMu.Lock()
	defer c.recordingMu.Unlock()
	return c.recordingPath
}

// startRecording requires recordingMu.
func (c *Core) startRecording(kind RecordKind) (string, error) {
	if err := c.requireMPV(); err != nil {
		return "", err
	}
	if c.recordingPath != "" {
		return "", errors.New("a recording is already active")
	}
	var storage config.StorageFolderKind
	var ext string
	switch kind {
	case RecordVideo:
		storage, ext = config.StorageRecordVideo, ".mkv"
	case RecordAudio:
		storage, ext = config.StorageRecordAudio, ".mka"
	case RecordStream:
		storage, ext = config.StorageRecordStream, ".ts"
	case RecordLive:
		storage, ext = config.StorageRecordLive, ".ts"
	default:
		return "", fmt.Errorf("unknown recording kind %q", kind)
	}
	snap := c.Info.Snapshot()
	if snap.CurrentURL == "" || (snap.State != model.StatePlaying && snap.State != model.StatePaused) {
		return "", errors.New("no media is ready to record")
	}
	dir, err := filepath.Abs(config.ResolveCaptureFolder(c.deps.Config, storage, snap.CurrentURL))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	name := mediaFilename(snap.CurrentURL)
	if suffix := filepath.Ext(name); suffix != name {
		name = strings.TrimSuffix(name, suffix)
	}
	stem := safeCaptureName(name, "recording") + "-" + time.Now().Format("20060102-150405")
	for sequence := 1; ; sequence++ {
		name := stem
		if sequence > 1 {
			name = fmt.Sprintf("%s-%d", stem, sequence)
		}
		path := filepath.Join(dir, name+ext)
		err := reserveCaptureFile(path)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := c.MPV.SetString("stream-record", path); err != nil {
			_ = os.Remove(path)
			return "", fmt.Errorf("start recording: %w", err)
		}
		c.recordingPath = path
		return path, nil
	}
}

// stopRecording requires recordingMu.
func (c *Core) stopRecording() (string, error) {
	path := c.recordingPath
	if path == "" {
		return "", nil
	}
	if err := c.MPV.SetString("stream-record", ""); err != nil {
		return path, fmt.Errorf("stop recording: %w", err)
	}
	c.recordingPath = ""
	return path, nil
}
