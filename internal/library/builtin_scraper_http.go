package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const builtinScraperUserAgent = "BeePlayer/0.2 (+https://beeplayer.org)"

var builtinScraperTransport = netutil.DirectTransport()

var errEmptyMetadataResponse = errors.New("empty metadata API response")

type builtinScraperAPI struct {
	base   *url.URL
	client *http.Client
}

func newBuiltinScraperAPI(baseURL, defaultURL string, client *http.Client) (builtinScraperAPI, error) {
	base, err := metadataURL(firstText(strings.TrimSpace(baseURL), defaultURL))
	if err != nil {
		return builtinScraperAPI{}, err
	}
	var configured http.Client
	if client != nil {
		configured = *client
	}
	if configured.Transport == nil {
		configured.Transport = builtinScraperTransport
	}
	if configured.Timeout <= 0 {
		configured.Timeout = 15 * time.Second
	}
	configured.Jar = nil
	checkRedirect := configured.CheckRedirect
	configured.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.User != nil || req.URL.Scheme != base.Scheme || !strings.EqualFold(req.URL.Host, base.Host) {
			return fs.ErrPermission
		}
		if checkRedirect != nil {
			return checkRedirect(req, via)
		}
		return nil
	}
	return builtinScraperAPI{base: base, client: &configured}, nil
}

type scraperHTTPStatus int

func (status scraperHTTPStatus) Error() string {
	return fmt.Sprintf("metadata API returned HTTP %d", status)
}

func (api builtinScraperAPI) get(ctx context.Context, route string, query url.Values, result any) error {
	return api.request(ctx, http.MethodGet, route, query, nil, result)
}

func (api builtinScraperAPI) request(ctx context.Context, method, route string, query url.Values, body io.Reader, result any) error {
	u := api.base.JoinPath(route)
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return fs.ErrInvalid
	}
	req.Header.Set("User-Agent", builtinScraperUserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := api.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return errors.New("metadata HTTP request failed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fs.ErrNotExist
	case http.StatusNoContent:
		return errEmptyMetadataResponse
	case http.StatusOK:
	default:
		return scraperHTTPStatus(resp.StatusCode)
	}

	const maxResult = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResult+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return errors.New("metadata API response could not be read")
	}
	if len(data) > maxResult {
		return errors.New("metadata API response exceeds size limit")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return errEmptyMetadataResponse
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New("invalid metadata API response")
	}
	return nil
}

func metadataID(raw string) (string, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return "", fs.ErrInvalid
	}
	return strconv.FormatInt(id, 10), nil
}

func metadataYear(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, _ := strconv.Atoi(date[:4])
	return max(0, year)
}
