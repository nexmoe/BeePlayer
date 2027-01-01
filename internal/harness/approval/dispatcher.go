// Adapted from Alma server-go/internal/toolapproval and userquestion.
// Copyright (c) 2025-2026 yetone. MIT license, see ../modelcaps/LICENSE.alma.

// Package approval dispatches in-process tool approvals and interactive cards.
package approval

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	harness "github.com/nexmoe/BeePlayer/internal/harness/shared"
)

// GrantStore is the persistent thread-scoped approval catalog. A missing
// grant returns fs.ErrNotExist.
type GrantStore interface {
	GetToolGrant(ctx context.Context, threadID, key string) (harness.ToolGrant, error)
	PutToolGrant(ctx context.Context, grant harness.ToolGrant) error
}

// Dispatcher tracks concurrent tool approvals. Set callbacks before starting
// requests. OnPending should return promptly and may call Decide.
type Dispatcher struct {
	grants    GrantStore
	pending   pendingRequests[harness.ApprovalRequest, harness.ApprovalDecision]
	OnPending func(harness.ApprovalRequest)
	// OnWaiting starts a reminder only if a manual decision is still needed.
	// Its cleanup runs on every exit, including cancellation and grant errors.
	OnWaiting func(requestID string) func()
}

// NewDispatcher constructs a dispatcher with an optional persistent grant store.
func NewDispatcher(grants GrantStore) *Dispatcher {
	return &Dispatcher{grants: grants}
}

// Request waits for an explicit decision or applies an existing Allow grant.
// Only the exact thread and policy key supplied by the caller are matched.
func (d *Dispatcher) Request(ctx context.Context, req harness.ApprovalRequest) (harness.ApprovalDecision, error) {
	if err := ctx.Err(); err != nil {
		return harness.ApprovalDecision{}, err
	}
	if req.ThreadID == "" {
		return harness.ApprovalDecision{}, fs.ErrInvalid
	}
	if req.ID == "" {
		req.ID = rand.Text()
	}
	if d.grants != nil && req.GrantKey != "" {
		grant, err := d.grants.GetToolGrant(ctx, req.ThreadID, req.GrantKey)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return harness.ApprovalDecision{}, err
		}
		if err := ctx.Err(); err != nil {
			return harness.ApprovalDecision{}, err
		}
		if err == nil && grant.Action == harness.ApprovalAllow {
			return harness.ApprovalDecision{RequestID: req.ID, Action: harness.ApprovalAllow}, nil
		}
	}
	req.CreatedAt = time.Now().UTC()
	req, err := snapshot(req)
	if err != nil {
		return harness.ApprovalDecision{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	entry, err := d.pending.add(ctx, req.ID, req.ThreadID, req)
	if err != nil {
		return harness.ApprovalDecision{}, err
	}
	if d.OnPending != nil {
		d.OnPending(copySnapshot(req))
	}
	if d.OnWaiting != nil && ctx.Err() == nil && d.pending.find(req.ID) == entry {
		if stop := d.OnWaiting(req.ID); stop != nil {
			defer stop()
		}
	}
	return d.pending.wait(entry)
}

// Decide resolves a pending approval. An unsuccessful grant write surfaces to
// both participants as an error and does not authorize tool execution.
func (d *Dispatcher) Decide(reqID string, decision harness.ApprovalDecision) error {
	switch decision.Action {
	case harness.ApprovalDeny:
		decision.Remember = false
	case harness.ApprovalAllow:
	default:
		return fs.ErrInvalid
	}
	entry := d.pending.find(reqID)
	if entry == nil {
		return fs.ErrNotExist
	}
	req := entry.request
	if decision.Remember && (d.grants == nil || req.GrantKey == "") {
		return fmt.Errorf("approval: remembering this request requires a grant store and policy key: %w", fs.ErrInvalid)
	}
	if !d.pending.claim(entry) {
		return fs.ErrNotExist
	}
	decision.RequestID = reqID
	decision.Reason = strings.TrimSpace(decision.Reason)
	err := entry.ctx.Err()
	if err == nil && decision.Remember {
		err = d.grants.PutToolGrant(entry.ctx, harness.ToolGrant{
			ThreadID: req.ThreadID, GrantKey: req.GrantKey, Action: harness.ApprovalAllow,
		})
	}
	if err != nil {
		entry.done <- outcome[harness.ApprovalDecision]{err: err}
		return err
	}
	entry.done <- outcome[harness.ApprovalDecision]{value: decision}
	return nil
}

// Pending lists the thread's waiting requests in arrival order. Empty threadID
// lists every request.
func (d *Dispatcher) Pending(threadID string) []harness.ApprovalRequest {
	return d.pending.list(threadID)
}

// PendingCount avoids copying tool inputs just to render a badge.
func (d *Dispatcher) PendingCount() int {
	d.pending.mu.Lock()
	defer d.pending.mu.Unlock()
	return len(d.pending.items)
}

// CancelThread unblocks requests still waiting for a decision in the thread.
func (d *Dispatcher) CancelThread(threadID string) {
	d.pending.cancelThread(threadID)
}

type outcome[T any] struct {
	value T
	err   error
}

type pendingEntry[Req, Resp any] struct {
	id       string
	threadID string
	seq      uint64
	ctx      context.Context
	request  Req
	done     chan outcome[Resp]
}

type pendingRequests[Req, Resp any] struct {
	mu    sync.Mutex
	seq   uint64
	items map[string]*pendingEntry[Req, Resp]
}

func (p *pendingRequests[Req, Resp]) add(ctx context.Context, id, threadID string, req Req) (*pendingEntry[Req, Resp], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.items[id] != nil {
		return nil, fmt.Errorf("request %q: %w", id, fs.ErrExist)
	}
	if p.items == nil {
		p.items = make(map[string]*pendingEntry[Req, Resp])
	}
	p.seq++
	entry := &pendingEntry[Req, Resp]{id: id, threadID: threadID, seq: p.seq, ctx: ctx, request: req, done: make(chan outcome[Resp], 1)}
	p.items[id] = entry
	return entry, nil
}

func (p *pendingRequests[Req, Resp]) find(id string) *pendingEntry[Req, Resp] {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.items[id]
}

// claim gives a decision or cancellation exclusive ownership of the reply.
func (p *pendingRequests[Req, Resp]) claim(entry *pendingEntry[Req, Resp]) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.items[entry.id] != entry {
		return false
	}
	delete(p.items, entry.id)
	return true
}

func (p *pendingRequests[Req, Resp]) wait(entry *pendingEntry[Req, Resp]) (Resp, error) {
	select {
	case result := <-entry.done:
		return result.value, result.err
	case <-entry.ctx.Done():
		if p.claim(entry) {
			var zero Resp
			return zero, entry.ctx.Err()
		}
		result := <-entry.done
		return result.value, result.err
	}
}

func (p *pendingRequests[Req, Resp]) list(threadID string) []Req {
	p.mu.Lock()
	entries := make([]*pendingEntry[Req, Resp], 0, len(p.items))
	for _, entry := range p.items {
		if threadID == "" || entry.threadID == threadID {
			entries = append(entries, entry)
		}
	}
	p.mu.Unlock()
	slices.SortFunc(entries, func(a, b *pendingEntry[Req, Resp]) int {
		switch {
		case a.seq < b.seq:
			return -1
		case a.seq > b.seq:
			return 1
		default:
			return 0
		}
	})
	out := make([]Req, 0, len(entries))
	for _, entry := range entries {
		out = append(out, copySnapshot(entry.request))
	}
	return out
}

func (p *pendingRequests[Req, Resp]) cancelThread(threadID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, entry := range p.items {
		if entry.threadID == threadID {
			delete(p.items, id)
			entry.done <- outcome[Resp]{err: context.Canceled}
		}
	}
}

func snapshot[T any](value T) (T, error) {
	var copy T
	data, err := json.Marshal(value)
	if err == nil {
		decoder := json.NewDecoder(strings.NewReader(string(data)))
		decoder.UseNumber()
		err = decoder.Decode(&copy)
	}
	return copy, err
}

func copySnapshot[T any](value T) T {
	// Pending stores validated, JSON-normalized values.
	copy, _ := snapshot(value)
	return copy
}
