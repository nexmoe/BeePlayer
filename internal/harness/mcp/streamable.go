// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type remote struct {
	*connection
	cfg     ServerConfig
	client  *http.Client
	oauth   TokenProvider
	session atomic.Value
}

func noRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}

func (r *remote) do(ctx context.Context, method, url string, id int64, b []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(b))
		if err != nil {
			return nil, errors.New("invalid MCP endpoint")
		}
		for k, v := range r.cfg.Headers {
			req.Header.Set(k, v)
		}
		if r.cfg.authorization != "" {
			req.Header.Set("Authorization", r.cfg.authorization)
		}
		if b != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		if method == "GET" {
			req.Header.Set("Accept", "text/event-stream")
		}
		if s, ok := r.session.Load().(string); ok {
			req.Header.Set("Mcp-Session-Id", s)
		}
		if v, ok := r.version.Load().(string); ok {
			req.Header.Set("Mcp-Protocol-Version", v)
		}
		if r.cfg.OAuth {
			token, e := r.oauth.AccessToken(ctx, r.cfg.URL, attempt > 0)
			if e != nil || token == "" {
				return nil, errors.New("MCP authorization required")
			}
			req.Header.Set("Authorization", "Bearer "+token)
			// Bind the credential to this RPC. Concurrent calls may rotate it.
			r.mu.Lock()
			if pending := r.waiting[id]; pending != nil {
				pending.bearer = token
			}
			r.mu.Unlock()
		}
		resp, err := r.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("MCP HTTP request failed")
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}
		resp.Body.Close()
		if resp.StatusCode != 401 || !r.cfg.OAuth || attempt != 0 {
			return nil, fmt.Errorf("MCP HTTP status %d", resp.StatusCode)
		}
	}
}

func (r *remote) streamable(ctx context.Context, id int64, b []byte) error {
	resp, err := r.do(ctx, "POST", r.cfg.URL, id, b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		r.session.Store(s)
	}
	if id == 0 {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		err = readEvents(resp.Body, func(event string, b []byte) bool {
			return (event == "" || event == "message") && r.receive(b) == id
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMessage+1))
	if err != nil {
		return err
	}
	if len(data) > maxMessage || r.receive(data) != id {
		return errors.New("invalid MCP response")
	}
	return nil
}

func (r *remote) endSession() {
	if r.session.Load() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if resp, err := r.do(ctx, "DELETE", r.cfg.URL, 0, nil); err == nil {
		resp.Body.Close()
	}
}
