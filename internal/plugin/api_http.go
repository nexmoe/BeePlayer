package plugin

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/nexmoe/BeePlayer/internal/netutil"
)

func (i *PluginInstance) httpAPI() map[string]any {
	api := map[string]any{}
	api["xmlrpc"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		return i.xmlrpcAPI(moejs.Arg(a, 0).String())
	})
	for _, method := range []string{"get", "post", "put", "patch", "delete"} {
		method := strings.ToUpper(method)
		api[strings.ToLower(method)] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			target := moejs.Arg(args, 0).String()
			if !i.opts.Manifest.AllowsNetwork(target) {
				return moejs.Undefined(), i.networkDenied(target)
			}
			var options map[string]any
			if len(args) > 1 {
				v, err := i.rt.ToGo(args[1])
				if err != nil {
					return moejs.Undefined(), err
				}
				options, _ = v.(map[string]any)
			}
			p, settle := i.loop.NewPromise()
			i.workers.Add(1)
			go func() {
				defer i.workers.Done()
				result, err := i.httpRequest(method, target, options)
				settle(func(rt *moejs.Runtime) (moejs.Value, error) {
					if err != nil {
						return moejs.Undefined(), err
					}
					return rt.FromGo(result)
				})
			}()
			return p, nil
		})
	}
	api["download"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		target, dest := moejs.Arg(args, 0).String(), moejs.Arg(args, 1).String()
		if !i.opts.Manifest.AllowsNetwork(target) {
			return moejs.Undefined(), i.networkDenied(target)
		}
		if i.sandbox == nil || (!strings.HasPrefix(dest, "@data/") && !strings.HasPrefix(dest, "@tmp/")) {
			return moejs.Undefined(), fmt.Errorf("download destination not permitted")
		}
		if _, _, err := i.sandbox.path(dest); err != nil {
			return moejs.Undefined(), err
		}
		var opts map[string]any
		if len(args) > 2 {
			v, err := i.rt.ToGo(args[2])
			if err != nil {
				return moejs.Undefined(), err
			}
			opts, _ = v.(map[string]any)
		}
		// Never save an HTTP error response as the requested download.
		delete(opts, "allowHTTPError")
		method := "GET"
		if v, ok := opts["method"].(string); ok {
			method = strings.ToUpper(v)
		}
		switch method {
		case "GET", "POST", "PUT", "PATCH", "DELETE":
		default:
			return moejs.Undefined(), fmt.Errorf("invalid download method")
		}
		p, settle := i.loop.NewPromise()
		i.workers.Add(1)
		go func() {
			defer i.workers.Done()
			response, err := i.httpRequest(method, target, opts)
			if err == nil {
				err = i.ctx.Err()
			}
			if err == nil {
				err = i.sandbox.WriteFile(dest, []byte(response["text"].(string)), 0600)
			}
			settle(func(*moejs.Runtime) (moejs.Value, error) { return moejs.Undefined(), err })
		}()
		return p, nil
	})

	return api
}

func (i *PluginInstance) httpRequest(method, target string, opts map[string]any) (out map[string]any, err error) {
	start := time.Now()
	status, size := 0, 0
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	v2 := i.opts.Manifest.BeePlayerAPIVersion >= BeePlayerAPIVersionV2
	defaultTimeoutMs := i.httpClient.Timeout.Milliseconds()
	timeoutMs := defaultTimeoutMs
	// moejs exports integral JS numbers as int64.
	if ms, ok := opts["timeoutMs"].(int64); v2 && ok && ms > 0 && ms < timeoutMs {
		timeoutMs = ms
	}
	diagnostic := httpDiagnostic{stage: "connect", route: netutil.Route{ProxyMode: "direct"}}
	stage := ""
	// Paths, headers and query values can contain private playlist credentials.
	defer func() {
		level := "debug"
		msg := fmt.Sprintf("%s %s · %d", method, u.Host, status)
		fields := map[string]any{"host": u.Host, "method": method, "status": status, "bytes": size, "timeoutMs": timeoutMs}
		failure := diagnostic.record(fields, stage, status, err)
		if err != nil {
			level = "error"
			msg += " (" + failure + ")"
		}
		i.diagnose(DiagRecord{Source: "network", Level: level, Msg: msg, DurationMs: float64(time.Since(start).Microseconds()) / 1000, Fields: fields})
	}()
	if params, ok := opts["params"].(map[string]any); ok {
		q := u.Query()
		for k, v := range params {
			q.Set(k, fmt.Sprint(v))
		}
		u.RawQuery = q.Encode()
	}
	var body io.Reader
	if data, ok := opts["data"]; ok {
		b, e := json.Marshal(data)
		if e != nil {
			return nil, e
		}
		body = bytes.NewReader(b)
	}
	ctx := i.ctx
	if timeoutMs < defaultTimeoutMs {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
		defer cancel()
	}
	ctx = diagnostic.withContext(ctx)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if headers, ok := opts["headers"].(map[string]any); ok {
		for k, v := range headers {
			req.Header.Set(k, fmt.Sprint(v))
		}
	}

	resp, err := i.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	stage = "body"
	const maxResponse = 16 << 20
	read := func(r io.Reader) ([]byte, error) {
		data, e := io.ReadAll(io.LimitReader(r, maxResponse+1))
		size = len(data)
		if len(data) > maxResponse {
			return nil, errHTTPResponseTooLarge
		}
		return data, e
	}
	data, err := read(resp.Body)
	if err != nil {
		return nil, err
	}
	if v2 && strings.EqualFold(resp.Header.Get("Content-Encoding"), "deflate") {
		// Some XML feeds (notably Bilibili) use raw DEFLATE instead of
		// the HTTP zlib wrapper. Bound both the wire and the decoded body.
		stream, e := zlib.NewReader(bytes.NewReader(data))
		if e == zlib.ErrHeader {
			stream = flate.NewReader(bytes.NewReader(data))
		} else if e != nil {
			return nil, e
		}
		defer stream.Close()
		data, err = read(stream)
		if err != nil {
			return nil, err
		}
	}
	var decoded any
	_ = json.Unmarshal(data, &decoded)
	result := map[string]any{"statusCode": resp.StatusCode, "reason": resp.Status, "text": string(data), "data": decoded}
	// Optional on v2 so existing callbacks keep their response shape and
	// rejection behavior. Never log headers or keep a shared cookie jar.
	if v2 && opts["includeHeaders"] == true {
		headers := make(map[string]any, len(resp.Header))
		for k, values := range resp.Header {
			headers[k] = strings.Join(values, "\n")
		}
		result["headers"] = headers
	}
	if (resp.StatusCode < 200 || resp.StatusCode >= 300) && !(v2 && opts["allowHTTPError"] == true) {
		stage = "headers"
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	stage = "done"
	return result, nil
}

func (i *PluginInstance) newHTTPClient() *http.Client {
	return &http.Client{
		Transport: netutil.NewTransport(),
		Timeout:   30 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 || !i.opts.Manifest.AllowsNetwork(r.URL.String()) {
				return httpRedirectError{i.networkDenied(r.URL.String())}
			}
			if i.opts.Manifest.BeePlayerAPIVersion >= BeePlayerAPIVersion &&
				(r.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(r.URL.Host, via[0].URL.Host)) {
				if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
					return httpRedirectError{fmt.Errorf("redirect downgraded HTTPS")}
				}
				clear(r.Header)
			}
			return nil
		},
	}
}

func (i *PluginInstance) networkDenied(target string) error {
	if e := i.checkPermission(PermissionNetwork); e != nil {
		return e
	}
	u, _ := url.Parse(target)
	host := ""
	if u != nil {
		host = u.Hostname()
	}
	e := PermissionError(fmt.Sprintf("%s: network request not permitted for %q", ERR_DOMAIN_NOT_ALLOWED, host))
	i.diagnose(DiagRecord{Source: "network", Level: "error", Code: ERR_DOMAIN_NOT_ALLOWED, Msg: e.Error(), Fields: map[string]any{"allowedDomains": i.opts.Manifest.AllowedDomains}})
	return e
}
