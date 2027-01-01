// Package cloud supplies the brand-specific configuration for WebDAV source plugins.
package cloud

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type Drive struct {
	Kind       vfs.SourceKind
	Name       string
	DefaultURL string // Empty for servers assigned per account or instance.
	HelpURL    string
}

const (
	KoofrShared = "https://app.koofr.net/dav/"
	PCloudEU    = "https://ewebdav.pcloud.com/"
)

var drives = []Drive{
	{vfs.Source123Pan, "$t:welcome.sources.123panName", "https://webdav.123pan.cn/webdav/", "https://www.123pan.com/Open/?notoken=1"},
	{vfs.SourcePikPak, "PikPak", "https://dav.mypikpak.com/", "https://mypikpak.com/en-US/help-center/connected_apps/webdav/how_to"},
	{vfs.SourceJianguoyun, "$t:welcome.sources.jianguoyunName", "https://dav.jianguoyun.com/dav/", "https://help.jianguoyun.com/?p=2064"},
	{vfs.SourceNextcloud, "Nextcloud", "", "https://docs.nextcloud.com/server/stable/user_manual/en/files/access_webdav.html"},
	{vfs.SourceKoofr, "Koofr", "https://app.koofr.net/dav/Koofr/", "https://koofr.eu/help/koofr_with_webdav/how-to-set-up-the-web-dav-protocol-on-windows-11/"},
	{vfs.SourceInfiniCloud, "InfiniCLOUD", "", "https://infini-cloud.net/en/support_account_login-settings_apps.html"},
	{vfs.SourceYandexDisk, "Yandex Disk", "https://webdav.yandex.ru/", "https://yandex.com/support/yandex-360/customers/disk/web/en/webdav"},
	{vfs.SourcePCloud, "pCloud", "https://webdav.pcloud.com/", "https://help.pcloud.com/article/webdav"},
}

func Drives() []Drive { return slices.Clone(drives) }

func Lookup(kind vfs.SourceKind) (Drive, bool) {
	for _, d := range drives {
		if d.Kind == kind {
			return d, true
		}
	}
	return Drive{}, false
}

func (d Drive) DisplayName() string {
	if key, ok := strings.CutPrefix(d.Name, "$t:"); ok {
		return i18n.T(key)
	}
	return d.Name
}

func (d Drive) Help() string {
	if d.Kind == vfs.SourcePikPak && i18n.Locale() == "zh-Hans" {
		return strings.Replace(d.HelpURL, "/en-US/", "/zh-CN/", 1)
	}
	return d.HelpURL
}

func (d Drive) Server(raw string) (string, error) {
	invalid := errors.New(i18n.T("welcome.sourceForm.driveInvalidURL"))
	raw = strings.TrimSpace(raw)
	if d.DefaultURL != "" {
		// Even a restored config may only select a server declared by the plugin.
		if raw == "" {
			return d.DefaultURL, nil
		}
		server := strings.TrimRight(raw, "/") + "/"
		if server == d.DefaultURL || (d.Kind == vfs.SourceKoofr && server == KoofrShared) || (d.Kind == vfs.SourcePCloud && server == PCloudEU) {
			return server, nil
		}
		return "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	if _, err = vfs.CleanPath(u.Path); err != nil || strings.ContainsAny(u.Path, "\r\n") {
		return "", invalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", invalid
		}
	}
	switch d.Kind {
	case vfs.SourceInfiniCloud:
		host := strings.ToLower(u.Hostname())
		if (u.Port() != "" && u.Port() != "443") || !(strings.HasSuffix(host, ".teracloud.jp") || strings.HasSuffix(host, ".infini-cloud.net")) {
			return "", invalid
		}
	case vfs.SourceNextcloud:
		// A public share token must not be saved as a regular account endpoint.
		if strings.Contains(strings.ToLower(u.Path), "/public.php/") {
			return "", invalid
		}
	default:
		return "", invalid
	}
	return u.String(), nil
}

func (d Drive) Folder(raw string) (string, error) {
	clean, err := vfs.CleanPath(strings.TrimSpace(raw))
	if err != nil || strings.Contains(raw, "://") || strings.ContainsAny(raw, "\r\n") {
		return "", errors.New(i18n.T("welcome.sourceForm.driveInvalidFolder"))
	}
	return clean, nil
}

// Expose only the read interface so even read-write credentials cannot be used
// for metadata writeback, subtitle uploads or a sync destination.
type reader struct {
	vfs.Provider
	kind vfs.SourceKind
	name string
}

func (p *reader) Kind() vfs.SourceKind { return p.kind }
func (p *reader) Name() string         { return p.name }

// Report actionable errors during scans and ordinary browsing, retaining the
// protocol cause for callers that distinguish permissions from throttling.
type listingError struct {
	key   string
	cause error
}

func (e *listingError) Error() string { return i18n.T(e.key) }
func (e *listingError) Unwrap() error { return e.cause }

func (p *reader) List(ctx context.Context, dir string) ([]vfs.Entry, error) {
	entries, err := p.Provider.List(ctx, dir)
	var status interface{ HTTPStatusCode() int }
	switch {
	case errors.Is(err, fs.ErrPermission):
		return nil, &listingError{"welcome.sourceForm.driveUnauthorized", err}
	case errors.As(err, &status) && status.HTTPStatusCode() == http.StatusTooManyRequests:
		return nil, &listingError{"welcome.sourceForm.driveTooManyRequests", err}
	}
	return entries, err
}

func (d Drive) Open(ctx context.Context, id string, cfg vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	return d.open(ctx, id, cfg, auth, nil)
}

func (d Drive) open(ctx context.Context, id string, cfg vfs.SourceConfig, auth vfs.SourceCredentials, client *http.Client) (vfs.Provider, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	base, err := d.Server(cfg.URL)
	if err != nil {
		return nil, err
	}
	folder, err := d.Folder(cfg.ExportPath)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(auth.Username) == "" || auth.Password == "" {
		return nil, errors.New(i18n.T("welcome.sourceForm.driveCredentialsRequired"))
	}
	if folder != "" {
		// Folder names are literal text. Do not parse '#', '?' or '%' as URL syntax.
		path := url.URL{Path: folder}
		base = strings.TrimRight(base, "/") + "/" + path.EscapedPath() + "/"
	}
	dav, err := vfs.NewWebDAV(vfs.WebDAVConfig{ID: id, URL: base, Username: auth.Username, Password: auth.Password, Client: client})
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = d.DisplayName()
	}
	return &reader{Provider: dav, kind: d.Kind, name: name}, nil
}
