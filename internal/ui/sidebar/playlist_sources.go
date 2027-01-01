package sidebar

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type playlistSourcePlayer interface {
	PlaybackSources() (choices []player.SourceChoice, selected, active string, switching bool)
	ProbePlaybackSources(context.Context, uint64, player.SourceReport, func(id, label string)) bool
	SwitchPlaybackSource(id string) error
	OSD(string) error
}

// Keep the search field mounted while the current file and its routes change.
// A position tick must not close an open menu or resolve sources again.
func renderPlaylistSourceSlot(core playlistSourcePlayer, snap *ui.Signal[player.Snapshot], height float32, folder func()) {
	revision := ui.NewMemo(func() uint64 { return snap.Get().SourceRevision })
	ui.Dynamic(func() {
		rev := revision.Get()
		choices, pinned, active, switching := core.PlaybackSources()
		if len(choices) < 2 {
			folder()
			return
		}

		options := make([]string, 1, len(choices)+1) // Empty ID restores automatic selection.
		labels := map[string]string{"": streaminfo.Smart()}
		if pinned == "" && active != "" {
			labels[""] += " · " + active
		}
		for _, choice := range choices {
			options = append(options, choice.ID)
			labels[choice.ID] = choice.Label
		}
		selected := ui.NewSignal(pinned)
		busy := ui.NewSignal(switching)
		title := i18n.T("sidebar.switchSource")
		name := func(id string) string {
			if switching {
				return i18n.T("sidebar.sourceSwitching")
			}
			return labels[id]
		}
		colors := func() studio.Colors { return studio.DarkColors }
		sortedOptions, selectOpts := playlistSourceDetails(core, rev, options, colors)
		studio.SelectNamed(selected, sortedOptions, name, colors, selectOpts...).
			Label(title).
			Tooltip(title+" · "+labels[pinned]).
			Style(s.Height(height), s.MinHeight(height), s.Radius(sidebarControlRadius), s.Padding(0, 11), s.MaxWidth(s.Percent(50)), s.MinWidth(0), s.NoShrink(true)).
			Disabled(busy).
			OnChange(func() {
				id := selected.Peek()
				if busy.Peek() || id == pinned {
					return
				}
				busy.Set(true)
				if err := core.SwitchPlaybackSource(id); err != nil {
					selected.Set(pinned)
					busy.Set(false)
					_ = core.OSD(i18n.T("sidebar.sourceSwitchFailed"))
				}
			})
	})
}

// The selector owns the measurements, not its transient popup. Closing the
// sidebar or changing episodes disposes this scope, including queued results.
func playlistSourceDetails(core playlistSourcePlayer, revision uint64, options []string, colors func() studio.Colors) (func() []string, []studio.SelectOpt) {
	view := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	type measurement struct {
		metadata string
		size     model.StreamSize
		network  model.StreamNetworkSample
		pending  bool
	}
	rows := make(map[string]*ui.Signal[measurement], len(options))
	for _, id := range options {
		if id != "" {
			rows[id] = ui.NewSignal(measurement{metadata: "…", pending: true})
		}
	}
	sortedOptions := func() []string {
		return streaminfo.SortBySmartScore(
			options,
			func(id string) bool { return id == "" },
			func(id string) streaminfo.SourceRankInput {
				if row := rows[id]; row != nil {
					m := row.Get()
					return streaminfo.SourceRankInput{
						Size:    m.size,
						Sample:  m.network,
						Pending: m.pending,
					}
				}
				return streaminfo.SourceRankInput{}
			},
		)
	}
	// nil denotes a pending recommendation. Empty fields denote no match.
	recommended := ui.NewSignal[*player.SourceChoice](nil)
	post := func(fn func()) {
		if ctx.Err() != nil {
			return
		}
		view.Post(func() {
			if ctx.Err() == nil {
				fn()
			}
		})
	}
	report := func(id string, size model.StreamSize, sample model.StreamNetworkSample) {
		post(func() {
			if row := rows[id]; row != nil {
				row.Set(measurement{metadata: streaminfo.Size(size), size: size, network: sample})
			}
		})
	}
	recommend := func(id, label string) {
		post(func() {
			if rows[id] == nil || label == "" {
				recommended.Set(&player.SourceChoice{})
				return
			}
			recommended.Set(&player.SourceChoice{ID: id, Label: label})
		})
	}
	started := false
	load := func() {
		if started || ctx.Err() != nil {
			return
		}
		started = true
		if !core.ProbePlaybackSources(ctx, revision, report, recommend) {
			recommend("", "")
			for id := range rows {
				report(id, model.StreamSize{}, model.StreamNetworkSample{})
			}
		}
	}
	return sortedOptions, []studio.SelectOpt{
		studio.WithSelectMenuMinWidth(340),
		studio.WithSelectMenuDetail(load, nil),
		studio.WithSelectMenuRow(func(id, label string) {
			if id == "" {
				streaminfo.SmartRow(streaminfo.Smart(), func() string {
					choice := recommended.Get()
					if choice == nil {
						return streaminfo.Testing()
					}
					if choice.Label == "" {
						return i18n.T("playbackSource.noRecommendation")
					}
					return i18n.Tf("playbackSource.recommendation", map[string]any{"source": choice.Label})
				}, colors)
				return
			}
			row := rows[id]
			streaminfo.SourceRow(label, func() string { return row.Get().metadata }, func() bool {
				choice := recommended.Get()
				return choice != nil && choice.ID == id
			}, colors)
			streaminfo.SourceNetwork(func() (model.StreamNetworkSample, bool) {
				m := row.Get()
				return m.network, m.pending
			}, colors)
		}),
	}
}
