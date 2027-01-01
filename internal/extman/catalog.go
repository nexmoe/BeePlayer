// Package extman installs BeePlayer extension bundles and runs optional tools
// as independent processes.
package extman

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const DefaultCatalogURL = "https://github.com/nexmoe/BeePlayer/releases/latest/download/catalog.json"

const (
	YTDLP     = "beeplayer.ext.ytdlp"
	HDRScopes = "beeplayer.ext.hdr-scopes"
)

//go:embed catalog.json
var snapshot []byte

type Descriptor struct {
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	ABI      int      `json:"abi"`
	Platform string   `json:"platform"`
	Size     int64    `json:"size"`
	SHA256   string   `json:"sha256"`
	URL      string   `json:"url"`
	Mirrors  []string `json:"mirrors"`
	MinApp   string   `json:"minApp"`
}

func (d Descriptor) Published() bool { return d.Size > 0 && d.SHA256 != "" }

type Catalog struct {
	Extensions []Descriptor `json:"extensions"`
}

const maxCatalogBytes = 2 << 20
const maxBundleBytes = 1 << 30

func validID(s string) bool {
	if len(s) < 3 || len(s) > 128 || !strings.Contains(s, ".") {
		return false
	}
	for part := range strings.SplitSeq(s, ".") {
		if part == "" || part[0] < 'a' || part[0] > 'z' || strings.HasSuffix(part, "-") {
			return false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func fetchURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("invalid extension URL")
	}
	return u, nil
}

func (d Descriptor) validate() error {
	if !validID(d.ID) || !parseVersion(d.Version).valid || !parseVersion(d.MinApp).valid || d.ABI < 1 {
		return fs.ErrInvalid
	}
	switch d.Platform {
	case "darwin-arm64", "darwin-amd64", "windows-amd64", "linux-amd64", "any":
	default:
		return fs.ErrInvalid
	}
	if d.Size == 0 && d.SHA256 == "" && d.URL == "" && len(d.Mirrors) == 0 {
		return nil
	}
	hash, err := hex.DecodeString(d.SHA256)
	if err != nil || len(hash) != 32 || d.Size <= 0 || d.Size > maxBundleBytes {
		return errors.New("extension requires a valid size and SHA-256")
	}
	for _, raw := range append([]string{d.URL}, d.Mirrors...) {
		if raw != "" {
			if _, err := fetchURL(raw); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseCatalog(data []byte) (Catalog, error) {
	var catalog Catalog
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&catalog); err != nil {
		return Catalog{}, errors.New("invalid extension catalog JSON")
	}
	if decoder.Decode(new(any)) != io.EOF || len(catalog.Extensions) == 0 {
		return Catalog{}, errors.New("empty or invalid extension catalog")
	}
	seen := make(map[string]bool)
	for _, d := range catalog.Extensions {
		if err := d.validate(); err != nil {
			return Catalog{}, err
		}
		key := d.ID + "\x00" + d.Platform + "\x00" + d.Version + "\x00" + strconv.Itoa(d.ABI)
		if seen[key] {
			return Catalog{}, errors.New("duplicate extension catalog entry")
		}
		seen[key] = true
	}
	return catalog, nil
}

func BuiltinCatalog() Catalog {
	if platform.IsMobile() {
		return Catalog{}
	}
	catalog, err := parseCatalog(snapshot)
	if err != nil {
		panic(err)
	}
	return catalog
}

func extensionClient(client *http.Client) *http.Client {
	if client == nil {
		client = netutil.NewClient(0)
	}
	copy := *client
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many extension redirects")
		}
		if _, err := fetchURL(req.URL.String()); err != nil {
			return err
		}
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("extension redirect downgraded HTTPS")
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	return &copy
}

func fetch(ctx context.Context, client *http.Client, raw string, headers http.Header) (*http.Response, error) {
	u, err := fetchURL(raw)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	resp, err := client.Do(req)
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return resp, err
}

// FetchCatalog returns the embedded snapshot and a diagnostic when the
// release catalog is unavailable or invalid.
func FetchCatalog(ctx context.Context, raw string, client *http.Client) (Catalog, error) {
	if platform.IsMobile() {
		return Catalog{}, nil
	}
	if raw == "" {
		raw = DefaultCatalogURL
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := fetch(ctx, extensionClient(client), raw, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return BuiltinCatalog(), err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return BuiltinCatalog(), fmt.Errorf("extension catalog HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
	if err != nil {
		return BuiltinCatalog(), err
	}
	if len(data) > maxCatalogBytes {
		return BuiltinCatalog(), errors.New("extension catalog exceeds size limit")
	}
	catalog, err := parseCatalog(data)
	if err != nil {
		return BuiltinCatalog(), err
	}
	for _, descriptor := range BuiltinCatalog().Extensions {
		found := false
		for _, upstream := range catalog.Extensions {
			if upstream.ID == descriptor.ID {
				found = true
				break
			}
		}
		if !found {
			catalog.Extensions = append(catalog.Extensions, descriptor)
		}
	}
	return catalog, nil
}

func CurrentPlatform() string { return runtime.GOOS + "-" + runtime.GOARCH }

var ErrNoCompatibleRelease = errors.New("no compatible extension release")

func (c Catalog) Select(id, platform, appVersion string, abi int) (Descriptor, error) {
	app := parseVersion(appVersion)
	if !app.valid {
		return Descriptor{}, fs.ErrInvalid
	}
	var best Descriptor
	for _, d := range c.Extensions {
		if d.ID != id || !d.Published() || d.validate() != nil || d.ABI != abi ||
			(d.Platform != platform && d.Platform != "any") || compareVersion(app, parseVersion(d.MinApp)) < 0 {
			continue
		}
		cmp := compareVersion(parseVersion(d.Version), parseVersion(best.Version))
		if best.ID == "" || cmp > 0 || cmp == 0 && d.Platform == platform {
			best = d
		}
	}
	if best.ID == "" {
		return Descriptor{}, ErrNoCompatibleRelease
	}
	return best, nil
}

type version struct {
	numbers [3]uint64
	pre     []string
	valid   bool
}

func parseVersion(raw string) version {
	var out version
	raw = strings.TrimPrefix(raw, "v")
	base, build, hasBuild := strings.Cut(raw, "+")
	if hasBuild && !validVersionWords(build) {
		return out
	}
	core, pre, hasPre := strings.Cut(base, "-")
	if hasPre {
		if !validVersionWords(pre) {
			return out
		}
		out.pre = strings.Split(pre, ".")
	}
	parts := strings.Split(core, ".")
	if len(parts) > 3 {
		return out
	}
	for i, part := range parts {
		for _, r := range part {
			if r < '0' || r > '9' {
				return out
			}
		}
		number, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return out
		}
		out.numbers[i] = number
	}
	out.valid = true
	return out
}

func validVersionWords(s string) bool {
	for piece := range strings.SplitSeq(s, ".") {
		if piece == "" {
			return false
		}
		for _, r := range piece {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-') {
				return false
			}
		}
	}
	return true
}

func compareVersion(a, b version) int {
	for i, n := range a.numbers {
		if n < b.numbers[i] {
			return -1
		}
		if n > b.numbers[i] {
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) > 0:
		return 1
	case len(b.pre) == 0 && len(a.pre) > 0:
		return -1
	}
	for i := 0; i < min(len(a.pre), len(b.pre)); i++ {
		x, y := a.pre[i], b.pre[i]
		if x == y {
			continue
		}
		n, xerr := strconv.ParseUint(x, 10, 64)
		m, yerr := strconv.ParseUint(y, 10, 64)
		switch {
		case xerr == nil && yerr == nil:
			if n < m {
				return -1
			}
			if n > m {
				return 1
			}
		case xerr == nil:
			return -1
		case yerr == nil:
			return 1
		default:
			return strings.Compare(x, y)
		}
	}
	return len(a.pre) - len(b.pre)
}
