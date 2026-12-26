// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func readEvents(body io.Reader, handle func(string, []byte) bool) error {
	s := bufio.NewScanner(body)
	s.Buffer(nil, maxMessage)
	var event string
	var data []byte
	for s.Scan() {
		line := s.Text()
		if line == "" {
			if len(data) > 0 && handle(event, data[:len(data)-1]) {
				return nil
			}
			event, data = "", nil
			continue
		}
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimPrefix(v, " ")
		switch k {
		case "event":
			event = v
		case "data":
			if len(data)+len(v) > maxMessage {
				return errors.New("MCP event too large")
			}
			data = append(append(data, v...), '\n')
		}
	}
	if err := s.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

// The GET lives until disconnect. Only waiting for the endpoint is part of
// startup. Never forward authorization to an origin named by an SSE peer.
func (r *remote) legacy(ctx context.Context) error {
	type endpoint struct {
		url string
		err error
	}
	ready := make(chan endpoint, 1)
	r.work.Go(func() {
		defer r.cancel()
		resp, err := r.do(r.ctx, "GET", r.cfg.URL, 0, nil)
		if err != nil {
			ready <- endpoint{err: err}
			return
		}
		defer resp.Body.Close()
		announced := false
		err = readEvents(resp.Body, func(event string, b []byte) bool {
			if event == "endpoint" && !announced {
				announced = true
				base := resp.Request.URL
				u, err := url.Parse(string(b))
				if err == nil {
					u = base.ResolveReference(u)
				}
				if err != nil || u.User != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
					ready <- endpoint{err: errors.New("unsafe MCP endpoint")}
					return true
				}
				ready <- endpoint{url: u.String()}
			} else if event == "message" || event == "" {
				r.receive(b)
			}
			return false
		})
		if !announced {
			ready <- endpoint{err: err}
		}
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case e := <-ready:
		if e.err != nil {
			return e.err
		}
		r.send = func(ctx context.Context, id int64, b []byte) error {
			resp, err := r.do(ctx, http.MethodPost, e.url, id, b)
			if err != nil {
				return err
			}
			resp.Body.Close()
			return nil
		}
		return nil
	}
}
