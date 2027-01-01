// Package sourceplugin registers the native source plugins shipped in BeePlayer.
package sourceplugin

import (
	"context"
	"embed"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/catalog/streaming"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/playback"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cloud"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/nas"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"github.com/nexmoe/BeePlayer/internal/vfs/nfs3"
)

func NativeSources(cfg *config.Store, dataDir string) []plugin.NativeSource {
	server := func(kind vfs.SourceKind) plugin.OpenNativeSource {
		return func(ctx context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
			opts := vfs.JellyfinConfig{ID: id, URL: c.URL, Token: token(auth), UserID: c.UserID,
				MaxBitrateMbps: cfg.Int(config.KeyMediaServerMaxBitrateMbps)}
			switch kind {
			case vfs.SourceEmby:
				opts.VideoCodecs = mediaVideoCodecs(ctx, cfg)
				return vfs.NewEmby(opts)
			case vfs.SourceFnOS, vfs.SourceUGREEN, vfs.SourceZSpace:
				device, err := os.ReadFile(filepath.Join(dataDir, "sync-device"))
				if err != nil {
					return nil, err
				}
				opts.DeviceID = strings.TrimSpace(string(device))
				if kind.IsNASMedia() {
					return vfs.NewNASMedia(opts, kind)
				}
				return vfs.NewFnOS(opts)
			default:
				opts.VideoCodecs = mediaVideoCodecs(ctx, cfg)
				return vfs.NewJellyfin(opts)
			}
		}
	}
	sources := []plugin.NativeSource{
		builtin(vfs.SourceLocal, "$t:welcome.sources.preset.localTitle", openLocal),
		builtin(vfs.SourceS3, "R2 / S3", openS3),
		builtin(vfs.SourceSMB, "SMB", openSMB),
		builtin(vfs.SourceWebDAV, "WebDAV", openWebDAV),
		builtin(vfs.SourceNFS, "NFS", openNFS),
		builtin(vfs.SourceSFTP, "SFTP", sftp(dataDir)),
		builtin(vfs.SourceFTP, "FTP", openFTP),
	}
	for _, spec := range storeSources {
		kind := spec.kind
		var open plugin.OpenNativeSource
		switch {
		case kind == vfs.SourcePlex:
			open = func(ctx context.Context, id string, c vfs.SourceConfig, auth vfs.SourceCredentials) (vfs.Provider, error) {
				return vfs.NewPlex(vfs.PlexConfig{ID: id, URL: c.URL, Token: token(auth), VideoCodecs: mediaVideoCodecs(ctx, cfg)})
			}
		case kind.IsMediaServer():
			open = server(kind)
		case kind.IsNASShare():
			open = nas.OpenShare
		case kind.IsStreaming():
			open = func(_ context.Context, id string, c vfs.SourceConfig, _ vfs.SourceCredentials) (vfs.Provider, error) {
				c.Kind = kind
				return streaming.New(id, c)
			}
		case kind.IsWebDAVDrive():
			drive, _ := cloud.Lookup(kind)
			open = drive.Open
		}
		sources = append(sources, installable(kind, spec.name, open))
	}
	return sources
}

//go:embed icons/*.png
var sourceIcons embed.FS

func native(kind vfs.SourceKind, name string, open plugin.OpenNativeSource) plugin.NativeSource {
	return plugin.NativeSource{
		Kind: kind, Open: open,
		Manifest: plugin.Manifest{Identifier: "io.beeplayer.source." + string(kind), Category: string(plugin.SourceCategory(kind)), Name: name, Description: "$t:settings.plugin.builtinSource." + string(kind),
			Version: "1.0.0", Author: plugin.Author{Name: "BeePlayer"}},
	}
}

func builtin(kind vfs.SourceKind, name string, open plugin.OpenNativeSource) plugin.NativeSource {
	src := native(kind, name, open)
	src.Manifest.Icon = "icons/" + string(kind) + ".png"
	src.IconFS = sourceIcons
	return src
}

func installable(kind vfs.SourceKind, name string, open plugin.OpenNativeSource) plugin.NativeSource {
	// The installable package supplies its own Info.json and artwork.
	source := native(kind, name, open)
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

// Keep software-capable desktops in server order. A failed capability
// query must not remove codecs. Explicit user whitelists take precedence.
func mediaVideoCodecs(ctx context.Context, cfg *config.Store) vfs.VideoCodecs {
	if cfg == nil {
		return nil
	}
	mode := config.HardwareDecoderOption(cfg.Int(config.KeyHardwareDecoder)).String()
	var whitelist string
	if cfg.Bool(config.KeyEnableAdvancedSettings) {
		var pairs [][]string
		if cfg.JSON(config.KeyUserOptions, &pairs) == nil {
			for _, pair := range pairs {
				if len(pair) < 2 {
					continue
				}
				switch pair[0] {
				case "hwdec":
					mode = pair[1]
				case "hwdec-codecs":
					whitelist = pair[1]
				}
			}
		}
	}
	if mode == "no" {
		return nil
	}
	codecs := vfs.VideoCodecs{}
	if platform.IsMobile() {
		if caps, err := platform.NewHardwareProbe().Probe(ctx); err == nil {
			for _, cap := range caps {
				if cap.Supported {
					codecs[cap.Codec] = playback.Yes
				} else {
					codecs[cap.Codec] = playback.No
				}
			}
		}
	}
	// The user can constrain what we advertise, but cannot manufacture a
	// capability that neither decoder nor driver reported.
	if whitelist != "" {
		allowed := map[string]bool{}
		for _, key := range strings.Split(whitelist, ",") {
			allowed[strings.TrimSpace(key)] = true
		}
		if !allowed["all"] {
			for _, name := range []string{"h264", "hevc", "av1", "vp9", "prores"} {
				if !allowed[name] {
					codecs[name] = playback.No
				}
			}
		}
	}
	return codecs
}

func token(auth vfs.SourceCredentials) string {
	if auth.Token != "" {
		return auth.Token
	}
	return auth.APIKey
}
