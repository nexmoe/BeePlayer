// Package nas provides the read-only SMB presets for home NAS devices.
package nas

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const DefaultPort = "445"

func DisplayName(kind vfs.SourceKind) string {
	return i18n.T("welcome.sources." + string(kind) + "Name")
}

// ShareConfig deliberately whitelists the public fields. A saved subscription
// must always have a share, so a typo cannot trigger a scan of every volume.
func ShareConfig(cfg vfs.SourceConfig, preview bool) (vfs.SourceConfig, error) {
	if !cfg.Kind.IsNASShare() {
		return vfs.SourceConfig{}, fs.ErrInvalid
	}
	host, port := strings.TrimSpace(cfg.Host), strings.TrimSpace(cfg.Port)
	invalid := errors.New(i18n.T("welcome.sourceForm.nasInvalidHost"))
	if host == "" || strings.ContainsAny(host, "/\\@?# \x00\r\n\t") {
		return vfs.SourceConfig{}, invalid
	}
	if strings.ContainsAny(host, ":[]") {
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
		if ip, err := netip.ParseAddr(host); err != nil || !ip.Is6() {
			return vfs.SourceConfig{}, invalid
		}
	}
	if port == "" {
		port = DefaultPort
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return vfs.SourceConfig{}, invalid
	}
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = DisplayName(cfg.Kind)
	}
	result := vfs.SourceConfig{Kind: cfg.Kind, Name: name, Host: host, Port: strconv.Itoa(int(n)), BrowseOnly: cfg.BrowseOnly}
	if preview {
		return result, nil
	}
	share := strings.TrimSpace(cfg.Share)
	root, err := vfs.CleanPath(strings.TrimSpace(cfg.ExportPath))
	if err != nil || !vfs.ValidNASShare(share) || strings.ContainsAny(root, ":\r\n") {
		return vfs.SourceConfig{}, errors.New(i18n.T("welcome.sourceForm.nasInvalidFolder"))
	}
	result.Share, result.ExportPath = share, root
	return result, nil
}

// Embedding only Provider prevents the SMB writer from being exposed to
// subtitle uploads, metadata writeback and sync.
type shareReader struct {
	vfs.Provider
	kind vfs.SourceKind
	name string
}

func (r *shareReader) Kind() vfs.SourceKind { return r.kind }
func (r *shareReader) Name() string         { return r.name }

func OpenShare(ctx context.Context, id string, cfg vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	return open(ctx, id, cfg, auth, false)
}

func Preview(cfg vfs.SourceConfig) (vfs.Provider, error) {
	return open(context.Background(), "nas-preview", cfg, vfs.SourceCredentials{Username: cfg.Username, Password: cfg.Password}, true)
}

func open(ctx context.Context, id string, cfg vfs.SourceConfig, auth vfs.SourceCredentials, preview bool) (vfs.Provider, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := ShareConfig(cfg, preview)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(auth.Username) == "" || auth.Password == "" {
		return nil, errors.New(i18n.T("welcome.sourceForm.nasCredentials"))
	}
	smb, err := vfs.NewSMB(vfs.SMBConfig{ID: id, Address: net.JoinHostPort(c.Host, c.Port), Share: c.Share, Root: c.ExportPath, Username: auth.Username, Password: auth.Password})
	if err != nil {
		return nil, err
	}
	return &shareReader{Provider: smb, kind: c.Kind, name: c.Name}, nil
}
