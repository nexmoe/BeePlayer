package download

import (
	"context"
	"errors"
	"io/fs"

	"github.com/nexmoe/BeePlayer/internal/library"
)

func (m *Manager) Pause(ctx context.Context, id string) error {
	return m.controlTasks(ctx, id, StatePaused)
}

func (m *Manager) Resume(ctx context.Context, id string) error {
	return m.controlTasks(ctx, id, StateQueued)
}

func (m *Manager) Cancel(ctx context.Context, id string) error {
	return m.controlTasks(ctx, id, StateCancelled)
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	return m.controlTasks(ctx, id, "")
}

func (m *Manager) controlTasks(ctx context.Context, id, state string) error {
	m.control.Lock()
	defer m.control.Unlock()
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return fs.ErrClosed
	}
	children, err := m.db.ListDownloadChildren(ctx, id)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	ids := make([]string, 0, len(children)+1)
	for _, child := range children {
		ids = append(ids, child.ID)
	}
	ids = append(ids, id)
	var stopped []<-chan struct{}
	for _, id := range ids {
		m.blocked[id] = true
		if work := m.active[id]; work != nil && state != StateQueued {
			work.cancel()
			stopped = append(stopped, work.done)
		}
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		for _, id := range ids {
			delete(m.blocked, id)
		}
		m.mu.Unlock()
		m.signal()
	}()
	for _, done := range stopped {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, id := range ids {
		task, err := m.db.GetDownload(ctx, id)
		if err != nil {
			return err
		}
		if state == "" {
			if err := m.removeFiles(ctx, task, true); err != nil {
				return err
			}
			if err := m.db.RemoveDownloadCopy(ctx, id, copyID(id)); err != nil {
				return err
			}
			continue
		}
		if task.State == StateCompleted || task.State == StateRunning {
			continue
		}
		if state == StateCancelled {
			if err := m.removeFiles(ctx, task, false); err != nil {
				return err
			}
			task.DoneBytes = 0
		}
		task.State, task.Error = state, ""
		if err := m.db.PutDownload(ctx, task); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) removeFiles(ctx context.Context, task library.Download, completed bool) error {
	stage, metadata, err := stagePaths(task.ID)
	if err != nil {
		return err
	}
	paths := []string{stage, metadata}
	if completed && task.State == StateCompleted {
		local, err := m.relative(task.LocalPath)
		if err != nil {
			return err
		}
		valid, err := verifyCompleted(ctx, task)
		if err != nil {
			return err
		}
		if valid {
			paths = append(paths, local)
		}
	}
	root, err := m.openRoot(false)
	if err != nil || root == nil {
		return err
	}
	for _, name := range paths {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
