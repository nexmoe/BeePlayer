// Package sourceplugin registers the native source plugins shipped in BeePlayer.
package sourceplugin

import (
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"github.com/nexmoe/BeePlayer/internal/vfs/nfs3"
)

func NativeSources(cfg *config.Store, dataDir string) []plugin.NativeSource {
	server := func(kind vfs.SourceKind) plugin.OpenNativeSource {
		return func(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
			opts := vfs.JellyfinConfig{ID: id, URL: c.URL, Token: token(auth), UserID: c.UserID,
				MaxBitrateMbps: cfg.Int(config.KeyMediaServerMaxBitrateMbps)}
			switch kind {
			case vfs.SourceEmby:
				return vfs.NewEmby(opts)
			case vfs.SourceFnOS:
				device, err := os.ReadFile(filepath.Join(dataDir, "sync-device"))
				if err != nil {
					return nil, err
				}
				opts.DeviceID = strings.TrimSpace(string(device))
				return vfs.NewFnOS(opts)
			default:
				return vfs.NewJellyfin(opts)
			}
		}
	}
	return []plugin.NativeSource{
		builtin(vfs.SourceLocal, "$t:welcome.sources.preset.localTitle", openLocal),
		builtin(vfs.SourceS3, "R2 / S3", openS3),
		builtin(vfs.SourceSMB, "SMB", openSMB),
		builtin(vfs.SourceWebDAV, "WebDAV", openWebDAV),
		builtin(vfs.SourceNFS, "NFS", openNFS),
		builtin(vfs.SourceSFTP, "SFTP", sftp(dataDir)),
		builtin(vfs.SourceFTP, "FTP", openFTP),
		installable(vfs.SourceJellyfin, "Jellyfin", server(vfs.SourceJellyfin)),
		installable(vfs.SourceEmby, "Emby", server(vfs.SourceEmby)),
		installable(vfs.SourcePlex, "Plex", openPlex),
		installable(vfs.SourceFnOS, "$t:welcome.sources.fnosName", server(vfs.SourceFnOS)),
	}
}

func builtin(kind vfs.SourceKind, name string, open plugin.OpenNativeSource) plugin.NativeSource {
	return plugin.NativeSource{
		Kind: kind, Open: open,
		Manifest: plugin.Manifest{Identifier: "io.beeplayer.source." + string(kind), Category: string(plugin.CategorySource), Name: name, Description: "$t:settings.plugin.builtinSource." + string(kind),
			Version: "1.0.0", Author: plugin.Author{Name: "BeePlayer"}},
	}
}

func installable(kind vfs.SourceKind, name string, open plugin.OpenNativeSource) plugin.NativeSource {
	source := builtin(kind, name, open)
	source.Installable = true
	return source
}

func openLocal(_ context.Context, id string, c vfs.SourceConfig, _ vfs.SourceCredentials) (vfs.Provider, error) {
	return vfs.NewLocal(id, c.LocalPath)
}

func openS3(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	return vfs.NewS3(vfs.S3Config{ID: id, Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, Prefix: c.Prefix,
		ForcePathStyle: c.ForcePathStyle, PublicBaseURL: c.PublicBaseURL,
		AccessKeyID: auth.AccessKeyID, SecretAccessKey: auth.SecretAccessKey, SessionToken: auth.SessionToken})
}

func hostPort(c vfs.SourceConfig) (string, uint16, error) {
	if strings.ContainsAny(c.Host, "/\\@?# \x00") {
		return "", 0, fs.ErrInvalid
	}
	if c.Port == "" {
		return c.Host, 0, nil
	}
	port, err := strconv.ParseUint(c.Port, 10, 16)
	if err != nil || port == 0 {
		return "", 0, fs.ErrInvalid
	}
	return net.JoinHostPort(strings.Trim(c.Host, "[]"), c.Port), uint16(port), nil
}

func openSMB(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	address, _, err := hostPort(c)
	if err != nil {
		return nil, err
	}
	return vfs.NewSMB(vfs.SMBConfig{ID: id, Address: address, Share: c.Share, Root: c.ExportPath,
		Username: auth.Username, Password: auth.Password, Guest: c.Guest})
}

func openWebDAV(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	return vfs.NewWebDAV(vfs.WebDAVConfig{ID: id, URL: c.URL, Username: auth.Username,
		Password: auth.Password, BearerToken: token(auth)})
}

func openNFS(ctx context.Context, id string, c vfs.SourceConfig, _ vfs.SourceCredentials) (vfs.Provider, error) {
	_, port, err := hostPort(c)
	if err != nil {
		return nil, err
	}
	return vfs.NewNFS(ctx, id, nfs3.Config{Host: strings.Trim(c.Host, "[]"), Export: c.ExportPath, NFSPort: port})
}

func sftp(dataDir string) plugin.OpenNativeSource {
	return func(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
		address, _, err := hostPort(c)
		if err != nil {
			return nil, err
		}
		known := c.KnownHostsPath
		if known == "" {
			if platform.IsMobile() {
				known = filepath.Join(dataDir, "ssh_known_hosts")
			} else {
				home, err := os.UserHomeDir()
				if err != nil {
					return nil, err
				}
				known = filepath.Join(home, ".ssh", "known_hosts")
			}
		}
		return vfs.NewSFTP(vfs.SFTPConfig{ID: id, Address: address, Root: c.ExportPath, Username: auth.Username,
			Password: auth.Password, Passphrase: auth.Passphrase, PrivateKey: auth.PrivateKey, KnownHosts: []string{known}})
	}
}

func openFTP(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	address, _, err := hostPort(c)
	if err != nil {
		return nil, err
	}
	return vfs.NewFTP(vfs.FTPConfig{ID: id, Address: address, Root: c.ExportPath,
		Username: auth.Username, Password: auth.Password, ExplicitTLS: c.UseTLS})
}

func openPlex(_ context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
	return vfs.NewPlex(vfs.PlexConfig{ID: id, URL: c.URL, Token: token(auth)})
}

func token(auth vfs.SourceCredentials) string {
	if auth.Token != "" {
		return auth.Token
	}
	return auth.APIKey
}
