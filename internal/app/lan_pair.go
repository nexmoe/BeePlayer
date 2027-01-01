package app

import (
	"context"
	"io"
	"io/fs"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func (a *Application) lanPairCallbacks() tvcontrol.LANPairCallbacks {
	return tvcontrol.LANPairCallbacks{
		AddSource: a.addPairedSource,
		Cast:      a.castPairedURL,
		DiagnosticLogs: func(ctx context.Context) (io.ReadCloser, error) {
			var buf strings.Builder
			for _, entry := range logger.Default().Entries() {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				buf.WriteString(logger.Redact(entry.Format()))
				buf.WriteByte('\n')
			}
			return io.NopCloser(strings.NewReader(buf.String())), nil
		},
	}
}

// Pairing requests run on HTTP goroutines. Keep the ordinary VFS save path
// (including credential separation, provider registration and scanning).
func (a *Application) addPairedSource(ctx context.Context, src tvcontrol.MediaSource) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	u, err := url.Parse(src.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fs.ErrInvalid
	}
	cfg := welcome.SourceConfig{
		Kind: welcome.SourceKind(src.Protocol),
		Name: firstNonempty(strings.TrimSpace(src.Name), u.Hostname()),
	}
	if src.Protocol != tvcontrol.SourceSMB && u.Scheme != "https" && u.Scheme != "http" {
		return fs.ErrInvalid
	}
	switch src.Protocol {
	case tvcontrol.SourceSMB:
		if u.Scheme != "smb" {
			return fs.ErrInvalid
		}
		cfg.Host, cfg.Port = u.Hostname(), u.Port()
		cfg.Share, cfg.ExportPath, _ = strings.Cut(strings.Trim(u.Path, "/"), "/")
		cfg.Username, cfg.Password, cfg.Guest = src.Username, src.Password, src.Username == ""
	case tvcontrol.SourceS3:
		cfg.Endpoint, cfg.Bucket, cfg.Region = src.URL, src.Bucket, src.Region
		cfg.ForcePathStyle = net.ParseIP(u.Hostname()) != nil || u.Hostname() == "localhost"
		cfg.AccessKeyID, cfg.SecretAccessKey, cfg.SessionToken = src.Username, src.Password, src.Token
	case tvcontrol.SourceWebDAV:
		cfg.URL, cfg.Username, cfg.Password, cfg.Token = src.URL, src.Username, src.Password, src.Token
	case tvcontrol.SourcePlex:
		cfg.URL, cfg.Token = src.URL, src.Token
	case tvcontrol.SourceEmby, tvcontrol.SourceJellyfin:
		cfg.URL = src.URL
		if src.Token != "" {
			cfg.UserID, cfg.Token = src.Username, src.Token
		} else {
			auth, err := a.AuthenticateJellyfinSource(ctx, cfg.Kind, src.URL, src.Username, src.Password)
			if err != nil {
				return err
			}
			cfg.UserID, cfg.Token = auth.UserID, auth.AccessToken
		}
	default:
		return fs.ErrInvalid
	}
	if _, err := a.AddVFSSource(ctx, cfg); err != nil {
		return err
	}
	if a.SettingsWindow != nil {
		a.SettingsWindow.RefreshMediaViews()
	}
	return nil
}

func (a *Application) castPairedURL(ctx context.Context, raw string) error {
	// Restrict openRequest to network media. It also handles local files,
	// plugin packages and deep links when invoked by the desktop.
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return fs.ErrInvalid
	}
	switch u.Scheme {
	case "http", "https", "rtsp", "rtsps", "rtmp", "rtmps":
	default:
		return fs.ErrInvalid
	}
	open := func() {
		if err = ctx.Err(); err != nil {
			return
		}
		if a.closing.Load() {
			err = fs.ErrClosed
			return
		}
		_, err = a.openRequest(ipc.OpenRequest{Files: []string{raw}})
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(open)
	} else {
		open()
	}
	return err
}
