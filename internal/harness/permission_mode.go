// Permission tiers and parser from Alma server-go/internal/herdr/permission_mode.go.
// Copyright (c) 2025-2026 yetone. MIT license, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"io/fs"
	"strings"
)

const (
	PermissionModeAsk    = "ask"
	PermissionModeAuto   = "auto"
	PermissionModeBypass = "bypass"
)

// ParseObservedPermissionMode normalizes an observed pane permission mode to
// "ask", "auto", or "bypass", returning "" for anything else.
func ParseObservedPermissionMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PermissionModeAsk:
		return PermissionModeAsk
	case PermissionModeAuto:
		return PermissionModeAuto
	case PermissionModeBypass:
		return PermissionModeBypass
	default:
		return ""
	}
}

// Re-evaluate pending requests against the new mode, as in Alma toolapproval/mode.go.
func (s *Service) SetThreadPermissionMode(ctx context.Context, id, raw string) error {
	mode := ParseObservedPermissionMode(raw)
	if mode == "" {
		return fs.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Store.setThreadPermissionMode(ctx, id, mode); err != nil {
		return err
	}
	if active := s.active[id]; active != nil {
		active.mu.Lock()
		active.thread.PermissionMode = mode
		active.mu.Unlock()
	}
	if s.Approvals != nil && mode != PermissionModeAsk {
		for _, req := range s.Approvals.Pending(id) {

			if mode == PermissionModeBypass || req.AutoReview {
				_ = s.Approvals.Decide(req.ID, ApprovalDecision{Action: ApprovalAllow})
			}
		}
	}
	s.Events.publish(Event{Type: "thread.permission", ThreadID: id, Data: mode})
	return nil
}

func (t *turn) permissionMode() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.thread.PermissionMode
}

func (s *Service) DefaultPermissionModeState(ctx context.Context) (mode string, set bool, err error) {
	rows, err := s.Store.db.Query(ctx, "SELECT value FROM agent_options WHERE name='defaultPermissionMode'")
	if err != nil {
		return "", false, err
	}
	if len(rows.Values) == 0 {
		return PermissionModeAuto, false, nil
	}
	parsed := ParseObservedPermissionMode(readString(rows.Values[0][0]))
	if parsed == "" {
		return PermissionModeAuto, false, nil
	}
	return parsed, true, nil
}

func (s *Service) SetSyncedDefaultPermissionMode(ctx context.Context, raw string) error {
	mode := ParseObservedPermissionMode(raw)
	if mode == "" {
		return fs.ErrInvalid
	}
	_, err := s.Store.db.Execute(ctx, `INSERT INTO agent_options(name,value) VALUES('defaultPermissionMode',?)
		ON CONFLICT(name) DO UPDATE SET value=excluded.value`, mode)
	if err == nil {
		s.Events.publish(Event{Type: "agent.settings.updated", Data: "sync"})
	}
	return err
}
