package subtitle

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

var defaultSubtitleClient = netutil.NewClient(30 * time.Second)

const maxSubtitleResponse = 32 << 20

// HTTPError describes an upstream HTTP failure. RetryAfter is set when the
// service supplies a valid Retry-After header.
type HTTPError struct {
	Status        int
	RetryAfter    time.Duration
	ServiceStatus int
	Message       string
}

func (e *HTTPError) Error() string {
	message := fmt.Sprintf("subtitle service returned HTTP %d", e.Status)
	if reason := http.StatusText(e.Status); reason != "" {
		message += " (" + reason + ")"
	}
	if e.RetryAfter > 0 {
		message += fmt.Sprintf(", retry in %s", e.RetryAfter.Round(time.Second))
	}
	if e.Message != "" {
		message += " — " + e.Message
	}
	return message
}

func clientOrDefault(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return defaultSubtitleClient
}

func requestJSON(ctx context.Context, client *http.Client, method, endpoint string, body io.Reader, headers http.Header, output any) error {
	data, err := requestBytes(ctx, client, method, endpoint, body, headers)
	if err != nil || output == nil {
		return err
	}
	if err := json.Unmarshal(data, output); err != nil {
		return fmt.Errorf("decode subtitle service response: %w", err)
	}
	return nil
}

func requestBytes(ctx context.Context, client *http.Client, method, endpoint string, body io.Reader, headers http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	if !validHTTPURL(req.URL) {
		return nil, errors.New("invalid subtitle service URL")
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	c := *clientOrDefault(client)
	redirect := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !validHTTPURL(req.URL) {
			return errors.New("invalid subtitle service redirect")
		}
		if headers.Get("Authorization") != "" || headers.Get("Api-Key") != "" || headers.Get("X-Api-Key") != "" || via[0].URL.Query().Has("api_key") {
			if req.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return errors.New("subtitle API redirected credentials to a different origin")
			}
		}
		if redirect != nil {
			return redirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("too many subtitle service redirects")
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, subtitleNetworkError(err)
	}
	defer resp.Body.Close()
	var reader io.Reader = resp.Body
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gzipReader, err := gzip.NewReader(reader)
		if err != nil {
			return nil, fmt.Errorf("decode gzip response: %w", subtitleNetworkError(err))
		}
		defer gzipReader.Close()
		reader = gzipReader
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		serviceErr := &HTTPError{Status: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
		var body struct {
			Status  int    `json:"status"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if data, err := io.ReadAll(io.LimitReader(reader, 4096)); err == nil && json.Unmarshal(data, &body) == nil {
			serviceErr.ServiceStatus = body.Status
			message := strings.Join(strings.Fields(body.Message), " ")
			if message == "" {
				message = strings.Join(strings.Fields(body.Error), " ")
			}
			if len(message) <= 240 {
				serviceErr.Message = message
			}
		}
		return nil, serviceErr
	}
	return readSubtitleBytes(reader)
}

func subtitleNetworkError(err error) error {
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return fmt.Errorf("subtitle service request timed out: %w", err)
	}
	return err
}

func readSubtitleBytes(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxSubtitleResponse+1))
	if err != nil {
		return nil, subtitleNetworkError(err)
	}
	if len(data) > maxSubtitleResponse {
		return nil, errors.New("subtitle response exceeds size limit")
	}
	return data, nil
}

func validHTTPURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func retryAfter(value string) time.Duration {
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(date))
	}
	return 0
}

func formBody(form url.Values) io.Reader { return strings.NewReader(form.Encode()) }

func jsonBody(value any) io.Reader {
	// Request DTOs below contain only strings and integers.
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return bytes.NewReader(data)
}

func resolveLink(base, link string) (string, error) {
	if strings.TrimSpace(link) == "" {
		return "", errors.New("subtitle service returned an empty download link")
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	resolved, err := u.Parse(link)
	if err != nil || !validHTTPURL(resolved) {
		return "", errors.New("subtitle service returned an invalid download link")
	}
	return resolved.String(), nil
}

func downloadFiles(ctx context.Context, client *http.Client, base string, files []RemoteFile, delay time.Duration) ([]DownloadedFile, error) {
	if len(files) == 0 {
		return nil, errors.New("subtitle result has no files")
	}
	result := make([]DownloadedFile, 0, len(files))
	var total int
	for _, file := range files {
		link, err := resolveLink(base, file.URL)
		if err != nil {
			return nil, err
		}
		data, err := requestBytes(ctx, client, http.MethodGet, link, nil, nil)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errors.New("subtitle file is empty")
		}
		name := safeFileName(file.Name)
		if name == "" {
			resolved, _ := url.Parse(link)
			name = safeFileName(path.Base(resolved.Path))
		}
		if name == "" {
			name = "subtitle"
		}
		// Some providers return compressed subtitle files as binary downloads
		// with no Content-Encoding header.
		if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
			gz, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil, fmt.Errorf("open compressed subtitle: %w", err)
			}
			data, err = readSubtitleBytes(gz)
			_ = gz.Close()
			if err != nil {
				return nil, fmt.Errorf("read compressed subtitle: %w", err)
			}
			if len(data) == 0 {
				return nil, errors.New("subtitle file is empty")
			}
			if strings.EqualFold(filepath.Ext(name), ".gz") && len(name) > 3 {
				name = name[:len(name)-3]
			}
		}
		total += len(data)
		if total > maxSubtitleResponse {
			return nil, errors.New("subtitle files exceed size limit")
		}
		result = append(result, DownloadedFile{Name: name, Data: data, Delay: delay})
	}
	return result, nil
}

func safeFileName(name string) string {
	name = strings.TrimSpace(path.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 32 || strings.ContainsRune("<>:\"|?*", r):
			return '_'
		default:
			return r
		}
	}, name)
	if name == "." || name == ".." || name == "/" {
		return ""
	}
	name = strings.TrimRight(name, ". ")
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" ||
		(len(base) == 4 && (base[:3] == "COM" || base[:3] == "LPT") && base[3] >= '0' && base[3] <= '9') {
		return "_" + name
	}
	return name
}

// DownloadTo downloads a candidate and keeps its files together in a unique
// directory under destDir. An empty destDir uses the system temporary directory.
// The caller owns the returned files after a successful download.
func DownloadTo(ctx context.Context, provider Provider, candidate Candidate, destDir string) ([]string, error) {
	files, err := provider.Download(ctx, candidate)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("subtitle result has no files")
	}
	if destDir != "" {
		if err := os.MkdirAll(destDir, 0700); err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp(destDir, "beeplayer-subtitles-")
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
		}
	}()
	used := make(map[string]bool, len(files))
	paths := make([]string, 0, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(file.Data) == 0 {
			return nil, errors.New("subtitle file is empty")
		}
		name := safeFileName(file.Name)
		if name == "" {
			name = "subtitle"
		}
		ext := filepath.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		for suffix := 2; used[strings.ToLower(name)]; suffix++ {
			name = fmt.Sprintf("%s-%d%s", stem, suffix, ext)
		}
		used[strings.ToLower(name)] = true
		destination := filepath.Join(dir, name)
		if err := os.WriteFile(destination, file.Data, 0600); err != nil {
			return nil, err
		}
		paths = append(paths, destination)
	}
	success = true
	return paths, nil
}
