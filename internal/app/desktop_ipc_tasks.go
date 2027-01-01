package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type desktopScanJob struct {
	sourceID, root, state string
	started, finished     time.Time
	cancel                context.CancelFunc
	result                library.ScanResult
	err                   error
}

func (a *Application) startDesktopScan(ctx context.Context, p ipc.DesktopParams) (any, error) {
	if clean, err := vfs.CleanPath(p.Path); err != nil || clean != p.Path || p.SourceID == "" {
		return nil, fs.ErrInvalid
	}
	source, err := a.LibraryDB.GetSource(ctx, p.SourceID)
	if err != nil {
		return nil, err
	}
	if provider, ok := a.VFSRegistry.Get(p.SourceID); ok && !vfs.ScanAllowed(provider) ||
		!source.ScanEnabled && source.Kind != string(vfs.SourcePlugin) {
		return nil, errors.New("ERR_UNSUPPORTED: the source does not support scanning")
	}
	life, done, err := a.startMediaWork()
	if err != nil {
		return nil, err
	}
	jobCtx, cancel := context.WithCancel(life)
	m := &a.media
	m.sourceMu.Lock()
	if m.mcpScans == nil {
		m.mcpScans = make(map[string]*desktopScanJob)
	}
	var oldestID string
	var oldest time.Time
	for id, scan := range m.mcpScans {
		if scan.state == "running" && scan.sourceID == p.SourceID && scan.root == p.Path {
			m.sourceMu.Unlock()
			cancel()
			done()
			return desktopRow{"scanId": id, "state": "running", "sourceId": p.SourceID}, nil
		}
		if !scan.finished.IsZero() && (oldestID == "" || scan.finished.Before(oldest)) {
			oldestID, oldest = id, scan.finished
		}
	}
	if len(m.mcpScans) >= 128 {
		if oldestID == "" {
			m.sourceMu.Unlock()
			cancel()
			done()
			return nil, errors.New("ERR_BUSY: too many scans in progress")
		}
		delete(m.mcpScans, oldestID)
	}
	id := rand.Text()
	job := &desktopScanJob{sourceID: p.SourceID, root: p.Path, state: "running", started: time.Now(), cancel: cancel}
	m.mcpScans[id] = job
	m.sourceMu.Unlock()
	go func() {
		defer done()
		defer cancel()
		res, err := a.scanSourcePath(jobCtx, p.SourceID, p.Path)
		m.sourceMu.Lock()
		defer m.sourceMu.Unlock()
		job.finished, job.result, job.err = time.Now(), res, err
		switch {
		case errors.Is(err, context.Canceled):
			job.state = "cancelled"
		case err != nil:
			job.state = "failed"
		default:
			job.state = "completed"
		}
	}()
	return desktopRow{"scanId": id, "state": "running", "sourceId": p.SourceID}, nil
}

func (a *Application) desktopScanStatus(method string, raw json.RawMessage) (any, error) {
	var p struct{ ScanID string }
	if err := json.Unmarshal(raw, &p); err != nil || p.ScanID == "" {
		return nil, fs.ErrInvalid
	}
	m := &a.media
	m.sourceMu.Lock()
	defer m.sourceMu.Unlock()
	scan := m.mcpScans[p.ScanID]
	if scan == nil {
		return nil, fs.ErrNotExist
	}
	if method == "source_scan_cancel" && scan.state == "running" {
		scan.state = "cancelling"
		scan.cancel()
	}
	row := desktopRow{"scanId": p.ScanID, "sourceId": scan.sourceID, "state": scan.state, "startedAt": scan.started}
	progress := scan.result.ScanProgress
	if scan.finished.IsZero() {
		if active := m.scans[scan.sourceID]; active != nil && active.root == scan.root {
			progress = m.scanProgress[scan.sourceID]
		}
	} else {
		row["finishedAt"] = scan.finished
		row["scrapeFailed"] = scan.result.ScrapeErr != nil
		if scan.state == "failed" {
			status := desktopDevResponse("source_scan", nil, scan.err)
			row["code"] = status.Code
			row["hint"] = firstNonempty(status.Hint, "Check the source connection, scan permissions, or another scan running on the same source.")
		}
	}
	row["progress"] = desktopRow{"phase": progress.Phase, "visited": progress.Visited, "updated": progress.Updated,
		"skipped": progress.Skipped, "directories": progress.Directories, "scrapeDone": progress.ScrapeDone, "scrapeTotal": progress.ScrapeTotal}
	return row, nil
}

func desktopDownloadRow(d library.Download) desktopRow {
	row := desktopRow{"downloadId": d.ID, "sourceId": d.SourceID, "state": d.State, "doneBytes": d.DoneBytes, "totalBytes": d.TotalBytes}
	if d.ParentID != "" {
		row["parentId"] = d.ParentID
	}
	if d.Error != "" {
		switch d.Error {
		case "remote transfer interrupted", "download failed before transfer completed":
			row["error"] = d.Error
		default:
			row["error"] = "The transfer failed."
		}
		row["hint"] = "Check the source connection or local storage, then retry the task."
	}
	return row
}
