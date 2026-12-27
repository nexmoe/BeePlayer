package plugin

import (
	"bytes"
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
	// Paths, headers and query values can contain private playlist credentials.
	defer func() {
		level := "debug"
		if err != nil {
			level = "error"
		}
		i.diagnose(DiagRecord{Source: "network", Level: level, Msg: fmt.Sprintf("%s %s · %d", method, u.Host, status), DurationMs: float64(time.Since(start).Microseconds()) / 1000,
			Fields: map[string]any{"host": u.Host, "method": method, "status": status, "bytes": size}})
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
	req, err := http.NewRequestWithContext(i.ctx, method, u.String(), body)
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
	const maxResponse = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	size = len(data)
	if len(data) > maxResponse {
		return nil, fmt.Errorf("response too large")
	}
	var decoded any
	_ = json.Unmarshal(data, &decoded)
	result := map[string]any{"statusCode": resp.StatusCode, "reason": resp.Status, "text": string(data), "data": decoded}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	return result, nil
}

func (i *PluginInstance) newHTTPClient() *http.Client {
	return &http.Client{
		Transport: netutil.NewTransport(),
		Timeout:   30 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 || !i.opts.Manifest.AllowsNetwork(r.URL.String()) {
				return i.networkDenied(r.URL.String())
			}
			if i.opts.Manifest.BeePlayerAPIVersion >= BeePlayerAPIVersion &&
				(r.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(r.URL.Host, via[0].URL.Host)) {
				if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
					return fmt.Errorf("redirect downgraded HTTPS")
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
	e := fmt.Errorf("%s: network request not permitted for %q", ERR_DOMAIN_NOT_ALLOWED, host)
	i.diagnose(DiagRecord{Source: "network", Level: "error", Code: ERR_DOMAIN_NOT_ALLOWED, Msg: e.Error(), Fields: map[string]any{"allowedDomains": i.opts.Manifest.AllowedDomains}})
	return e
}
