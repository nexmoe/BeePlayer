package welcome

import (
	"errors"
	"io/fs"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Snapshot the exact selection before leaving the UI thread. A stale pin must
// not silently enqueue a different edition, episode or provider.
type detailDownload struct {
	raw, source, name, title string
}

func (w *WelcomeWindow) selectedDownload(d *MediaDetail, ep *Episode, code string) (detailDownload, bool) {
	if w.deps.Downloads == nil || d.Live || ep == nil && d.Kind == MediaSeries {
		return detailDownload{}, false
	}
	req := detailDownload{d.PlayURL, d.SourceID, d.RemotePath, d.Title}
	kind := d.SourceKind
	var v MediaVersion
	if ep != nil {
		if w.episodeRoute.Peek() == "" && (ep.IsOffline || ep.IsDownloading) {
			return detailDownload{}, false
		}
		req = detailDownload{ep.PlayURL, ep.SourceID, ep.RemotePath, strings.TrimSpace(d.Title + " " + code)}
		kind = ep.SourceKind
		if route := w.episodeRoute.Peek(); route != "" {
			var ok bool
			v, ok = episodeRouteVersion(ep, route)
			if !ok {
				return detailDownload{}, false
			}
		}
	} else if id := w.detailVersion.Peek(); id != "" {
		for _, version := range d.Versions {
			if version.ID == id {
				v = version
				break
			}
		}
		if v.PlayURL == "" {
			return detailDownload{}, false
		}
	} else if len(d.ExternalTargets) > 0 {
		v = automaticMovieVersion(d)
		if v.PlayURL == "" || d.platformSource(v.SourceID) {
			return detailDownload{}, false
		}
	}
	if v.PlayURL != "" {
		req.raw, req.source, req.name = v.PlayURL, v.SourceID, v.Path
		kind = v.SourceKind
	}
	if v.IsLocalCopy || v.IsDownloading || kind == SourceLocal || req.source == "" || req.name == "" {
		return detailDownload{}, false
	}
	switch strings.ToLower(path.Ext(req.name)) {
	case ".m3u8", ".m3u", ".mpd", ".strm", ".pls":
		return detailDownload{}, false
	}
	if _, ok := w.deps.Downloads.(MediaDownloadProvider); !ok && (catalogMediaID(d.ID) || strings.Contains(req.raw, "catalog=")) {
		return detailDownload{}, false
	}
	return req, true
}

// Probe only the selected movie when the menu opens. Episode lists may be
// thousands of rows long, so their routes are checked on explicit selection.
func (w *WelcomeWindow) renderDownloadChoice(m *studio.MenuBuilder, req detailDownload) {
	provider, probe := w.deps.Downloads.(MediaDownloadProvider)
	initial := 1
	if probe {
		initial = 0
	}
	can := ui.NewSignal(initial)
	if probe {
		ctx, cancel := w.catalogQueryContext()
		ui.OnCleanup(cancel)
		go func() {
			enabled := provider.CanDownload(ctx, req.raw, req.source, req.name)
			if ctx.Err() != nil {
				return
			}
			w.poster.postIfBound(func() {
				if ctx.Err() != nil {
					return
				}
				if enabled {
					can.Set(1)
				} else {
					can.Set(-1)
				}
			})
		}()
	}
	ui.Dynamic(func() {
		if status := can.Get(); status != 1 {
			key := "welcome.detail.checkDownload"
			if status < 0 {
				key = "welcome.detail.noDownload"
			}
			m.Item(i18n.T(key), false, func() {}).Disabled(true)
			return
		}
		label := i18n.T("welcome.detail.download")
		m.Item(label, false, func() { w.enqueueDetailDownload(req) }, func() {
			welcomeLineIcon("download", 14.5, 1.75, studio.MutedIconColor)
			ui.Text(label).Role(ui.RoleNone).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true), s.TextAlign(s.Start))
		})
	})
}

func (w *WelcomeWindow) enqueueDetailDownload(req detailDownload) {
	downloads := w.deps.Downloads
	if downloads == nil || w.pendingDownloads[req] {
		return
	}
	if w.pendingDownloads == nil {
		w.pendingDownloads = make(map[detailDownload]bool)
	}
	w.pendingDownloads[req] = true
	ctx, cancel := w.catalogQueryContext()
	c := currentUIContextSafe()
	toast := studio.ShowInfoToast(c, i18n.T("welcome.detail.checkDownload"))
	go func() {
		defer cancel()
		var err error
		if media, ok := downloads.(MediaDownloadProvider); ok {
			err = media.EnqueueMedia(ctx, req.raw, req.source, req.name, req.title)
		} else {
			err = downloads.Enqueue(req.source, req.name, req.title)
		}
		w.poster.postIfBound(func() {
			delete(w.pendingDownloads, req)
			studio.DismissToast(c, toast)
			if err != nil {
				key := "welcome.detail.downloadFailed"
				if errors.Is(err, fs.ErrInvalid) || errors.Is(err, errors.ErrUnsupported) {
					key = "welcome.detail.noDownload"
				}
				studio.ShowErrorToast(c, i18n.T(key))
				return
			}
			studio.ShowToast(c, studio.ToastOptions{Tone: studio.ToastSuccess, Title: i18n.T("welcome.detail.downloadQueued"), Description: req.title, ActionLabel: i18n.T("welcome.detail.viewDownloads"), OnAction: func() { w.SelectNav(NavDownloads) }})
			w.Refresh()
		})
	}()
}
