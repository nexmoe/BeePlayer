package welcome

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type versionSizeProvider interface {
	ProbeVersionSizes(context.Context, []MediaVersion, func(string, vfs.StreamSize))
}

type versionDetailProvider interface {
	ProbeVersionDetails(context.Context, []MediaVersion, func(string, vfs.StreamSize, vfs.StreamNetworkSample))
}

type smartSourceProvider interface {
	PreviewSmartSource(context.Context, MediaVersion, func(string))
}

type versionNetworkInfo struct {
	pending bool
	sample  vfs.StreamNetworkSample
}

type smartSourceInfo struct {
	pending bool
	label   string
}

// Keep results through metadata refreshes and repeated menu opens, but never
// across detail pages. Signed URLs and request headers stay out of the UI.
type versionSizes struct {
	ctx     context.Context
	labels  map[string]*ui.Signal[string]
	network map[string]*ui.Signal[*versionNetworkInfo]
	smart   map[string]*ui.Signal[*smartSourceInfo]
}

func newVersionSizes(parent context.Context) *versionSizes {
	ctx, cancel := context.WithCancel(parent)
	ui.OnCleanup(cancel)
	return &versionSizes{ctx: ctx, labels: make(map[string]*ui.Signal[string]), network: make(map[string]*ui.Signal[*versionNetworkInfo]), smart: make(map[string]*ui.Signal[*smartSourceInfo])}
}

func (s *versionSizes) label(id string) *ui.Signal[string] {
	if s.labels[id] == nil {
		s.labels[id] = ui.NewSignal("")
	}
	return s.labels[id]
}

func (s *versionSizes) networkInfo(id string) *ui.Signal[*versionNetworkInfo] {
	if s.network[id] == nil {
		s.network[id] = ui.NewSignal[*versionNetworkInfo](nil)
	}
	return s.network[id]
}

func (s *versionSizes) smartInfo(id string) *ui.Signal[*smartSourceInfo] {
	if s.smart[id] == nil {
		s.smart[id] = ui.NewSignal[*smartSourceInfo](nil)
	}
	return s.smart[id]
}

func (s *versionSizes) loadSmartSource(w *WelcomeWindow, version MediaVersion, provider smartSourceProvider) {
	w.poster.postIfBound(func() {
		info := s.smartInfo(version.ID)
		if s.ctx.Err() != nil || info.Peek() != nil {
			return
		}
		info.Set(&smartSourceInfo{pending: true})
		provider.PreviewSmartSource(s.ctx, version, func(label string) {
			w.poster.postIfBound(func() {
				if s.ctx.Err() == nil {
					info.Set(&smartSourceInfo{label: label})
				}
			})
		})
	})
}

func (s *versionSizes) load(w *WelcomeWindow, det *MediaDetail) {
	if !det.Live {
		s.loadVersions(w, det.Versions, "")
	}
}

func (s *versionSizes) loadVersions(w *WelcomeWindow, versions []MediaVersion, smartID string) {
	details, _ := w.deps.Library.(versionDetailProvider)
	provider, _ := w.deps.Library.(versionSizeProvider)
	if (details == nil || smartID == "") && provider == nil {
		return
	}
	// The popup is being constructed. Publish progress only after the current
	// render, when both the menu column and the detail footer are mounted.
	w.poster.postIfBound(func() {
		if s.ctx.Err() != nil {
			return
		}
		if details != nil && smartID != "" {
			s.probe(w, versions, smartID, details.ProbeVersionDetails)
		} else {
			s.probe(w, versions, "", func(ctx context.Context, pending []MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
				provider.ProbeVersionSizes(ctx, pending, func(id string, size vfs.StreamSize) {
					report(id, size, vfs.StreamNetworkSample{})
				})
			})
		}
	})
}

func (s *versionSizes) probe(w *WelcomeWindow, versions []MediaVersion, smartID string,
	probe func(context.Context, []MediaVersion, func(string, vfs.StreamSize, vfs.StreamNetworkSample)),
) {
	var pending []MediaVersion
	for _, v := range versions {
		if v.ID == "" || v.PlayURL == "" || v.IsLocalCopy || v.SourceKind != SourcePlugin {
			continue
		}
		label := s.label(v.ID)
		sizePending := v.Size <= 0 && (label.Peek() == "" || label.Peek() == "—")
		networkPending := smartID != "" && v.ID != smartID && s.networkInfo(v.ID).Peek() == nil
		if sizePending || networkPending {
			pending = append(pending, v)
		}
		if sizePending {
			label.Set("…")
		}
		if networkPending {
			s.networkInfo(v.ID).Set(&versionNetworkInfo{pending: true})
		}
	}
	if len(pending) == 0 {
		return
	}
	probe(s.ctx, pending, func(id string, result vfs.StreamSize, network vfs.StreamNetworkSample) {
		if s.ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if s.ctx.Err() == nil {
				s.label(id).Set(streaminfo.Size(result))
				if smartID != "" && id != smartID {
					s.networkInfo(id).Set(&versionNetworkInfo{sample: network})
				}
			}
		})
	})
}
