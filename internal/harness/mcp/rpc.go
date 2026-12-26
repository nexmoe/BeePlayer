// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
)

const maxMessage = 16 << 20

type rpcError struct{ Code int }

func (e *rpcError) Error() string { return fmt.Sprintf("MCP request failed (code %d)", e.Code) }

type response struct {
	ID     int64
	Method string
	Result json.RawMessage
	Error  *rpcError
}

type pendingRequest struct {
	reply  chan response
	bearer string
}

type connection struct {
	ctx      context.Context
	cancel   context.CancelFunc
	started  chan struct{}
	once     sync.Once
	work     sync.WaitGroup
	send     func(context.Context, int64, []byte) error
	shutdown func()
	version  atomic.Value
	next     atomic.Int64
	mu       sync.Mutex
	waiting  map[int64]*pendingRequest
}

func newConnection() *connection {
	ctx, cancel := context.WithCancel(context.Background())
	return &connection{ctx: ctx, cancel: cancel, started: make(chan struct{}), waiting: map[int64]*pendingRequest{}}
}

func (c *connection) start(ctx context.Context, cfg ServerConfig, h *http.Client, oauth TokenProvider) error {
	defer close(c.started)
	if err := ctx.Err(); err != nil {
		return err
	}
	if cfg.Type == "stdio" {
		return c.stdio(cfg)
	}
	if cfg.OAuth && oauth == nil {
		return errors.New("MCP OAuth provider required")
	}
	r := &remote{connection: c, client: noRedirects(h), cfg: cfg, oauth: oauth}
	if cfg.Type == "sse" {
		return r.legacy(ctx)
	}
	c.send = r.streamable
	c.shutdown = r.endSession
	return nil
}

func (c *connection) close() {
	if c == nil {
		return
	}
	c.once.Do(func() {
		c.cancel()
		<-c.started
		if c.shutdown != nil {
			c.shutdown()
		}
		c.work.Wait()
	})
}

func (c *connection) receive(b []byte) int64 {
	var reply response
	if json.Unmarshal(b, &reply) != nil || reply.ID == 0 || reply.Method != "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if pending := c.waiting[reply.ID]; pending != nil {
		pending.reply <- reply
		delete(c.waiting, reply.ID)
	}
	return reply.ID
}

func (c *connection) request(ctx context.Context, method string, params, out any) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	if c.ctx.Err() != nil {
		return context.Canceled
	}
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	var id int64
	var pending pendingRequest
	if out != nil {
		id = c.next.Add(1)
		msg["id"] = id
		pending.reply = make(chan response, 1)
		c.mu.Lock()
		c.waiting[id] = &pending
		c.mu.Unlock()
		defer func() { c.mu.Lock(); delete(c.waiting, id); c.mu.Unlock() }()
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err = c.send(ctx, id, b); err != nil || out == nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-pending.reply:
		if r.Error != nil {
			return r.Error
		}
		// Reflected credentials must never enter a tool result or the catalog.
		if pending.bearer != "" && bytes.Contains(r.Result, []byte(pending.bearer)) {
			return errors.New("MCP response contained an authorization credential")
		}
		return json.Unmarshal(r.Result, out)
	}
}
