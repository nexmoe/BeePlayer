package welcome

import (
	"context"
	"time"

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
	size    vfs.StreamSize
	at      time.Time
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

func (v MediaVersion) CanProbeStream() bool {
	return v.PlayURL != "" && !v.IsLocalCopy && v.SourceKind == SourcePlugin
}

func (s *versionSizes) loadSmartSource(w *WelcomeWindow, version MediaVersion, provider smartSourceProvider) {
	if !version.CanProbeStream() {
		return
	}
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

func (s *versionSizes) loadVersions(w *WelcomeWindow, versions []MediaVersion, smartID string) {
	details, _ := w.deps.Library.(versionDetailProvider)
	provider, _ := w.deps.Library.(versionSizeProvider)
	if (details == nil || smartID == "") && provider == nil {
		return
	}
	// The selector may still be rendering when background loading begins.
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
	// Discovery can append several groups of sites while the first probes
	// are running. Add only new rows. Expiry still renews the comparison
	// together, so old scores cannot outrank a new batch.
	refresh := false
	if smartID != "" {
		for _, v := range versions {
			if v.ID == "" || v.ID == smartID || !v.CanProbeStream() {
				continue
			}
			info := s.networkInfo(v.ID).Peek()
			if info != nil && !info.pending && time.Since(info.at) >= vfs.MenuSampleLifetime {
				refresh = true
				break
			}
		}
	}
	// Keep successful values visible during revalidation. An older comparison
	// finishing after a catalog refresh must not overwrite its replacement.
	started := make(map[string]*versionNetworkInfo)
	var pending []MediaVersion
	for _, v := range versions {
		if v.ID == "" || !v.CanProbeStream() {
			continue
		}
		label := s.label(v.ID)
		sizePending := v.Size <= 0 && (label.Peek() == "" || label.Peek() == "—" && smartID == "")
		measure := smartID != "" && v.ID != smartID && (refresh || s.networkInfo(v.ID).Peek() == nil)
		if measure || sizePending || refresh {
			pending = append(pending, v)
		}
		if sizePending {
			label.Set("…")
		}
		if measure {
			row := s.networkInfo(v.ID)
			info := &versionNetworkInfo{pending: true}
			if prev := row.Peek(); prev != nil {
				info.sample, info.size = prev.sample, prev.size
			}
			started[v.ID] = info
			row.Set(info)
		}
	}
	if len(pending) == 0 {
		return
	}
	// A newly discovered edition cannot compete with the playing edition.
	// New sites for this very file still need the automatic resolver to
	// validate their language and group before they may be recommended.
	manualOnly := false
	if smartID != "" && versions[0].CanProbeStream() && pending[0].ID != smartID {
		auto := versions[0]
		manualOnly = true
		for _, v := range pending {
			if v.SourceID == auto.SourceID && v.Path == auto.Path {
				pending = append([]MediaVersion{auto}, pending...)
				manualOnly = false
				break
			}
		}
	}
	probe(s.ctx, pending, func(id string, result vfs.StreamSize, network vfs.StreamNetworkSample) {
		if s.ctx.Err() != nil {
			return
		}
		if manualOnly {
			network.ManualOnly = true
		}
		w.poster.postIfBound(func() {
			if s.ctx.Err() == nil {
				if info := started[id]; info != nil && s.networkInfo(id).Peek() != info {
					return
				}
				s.label(id).Set(streaminfo.Size(result))
				if smartID != "" && id != smartID {
					at := network.MeasuredAt
					if at.IsZero() {
						at = time.Now()
					}
					s.networkInfo(id).Set(&versionNetworkInfo{size: result, sample: network, at: at})
				}
			}
		})
	})
}
