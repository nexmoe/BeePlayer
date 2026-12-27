package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type syncSourceOption struct {
	ID    string
	Label string
}

// SyncPageState tracks writable Cloud Sync target sources and live sync status.
type SyncPageState struct {
	w           *SettingsWindow
	syncSources *ui.Signal[[]syncSourceOption]
	syncing     *ui.Signal[bool]
	syncStatus  *ui.Signal[string]
	syncIsErr   *ui.Signal[bool]
}

func newSyncPageState(w *SettingsWindow) *SyncPageState {
	ss := &SyncPageState{
		w:           w,
		syncSources: ui.NewSignalFunc([]syncSourceOption{}, nil),
		syncing:     ui.NewSignal(false),
		syncStatus:  ui.NewSignal(""),
		syncIsErr:   ui.NewSignal(false),
	}
	ss.RefreshSyncSources()
	return ss
}

// RefreshSyncSources enumerates all writable VFS sources (R2/S3, WebDAV, SMB, Local) suitable for Cloud Sync.
func (ss *SyncPageState) RefreshSyncSources() []syncSourceOption {
	names := make(map[string]string)
	if ss.w.deps.Library != nil && ss.w.deps.Library.DB != nil {
		if rows, err := ss.w.deps.Library.DB.ListSources(context.Background()); err == nil {
			for _, r := range rows {
				if strings.TrimSpace(r.Name) != "" {
					names[r.ID] = strings.TrimSpace(r.Name)
				}
			}
		}
	}

	var opts []syncSourceOption
	if ss.w.deps.VFSRegistry != nil {
		for _, p := range ss.w.deps.VFSRegistry.List() {
			if _, ok := p.(vfs.WritableProvider); !ok {
				continue
			}
			id := p.ID()
			if id == "" || id == "beeplayer.offline" {
				continue
			}
			name := names[id]
			if name == "" {
				if named, ok := p.(interface{ Name() string }); ok && strings.TrimSpace(named.Name()) != "" {
					name = strings.TrimSpace(named.Name())
				} else {
					name = id
				}
			}
			label := fmt.Sprintf("%s (%s)", name, strings.ToUpper(string(p.Kind())))
			opts = append(opts, syncSourceOption{ID: id, Label: label})
		}
	}
	slices.SortFunc(opts, func(a, b syncSourceOption) int {
		if cmp := strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})
	ss.syncSources.Set(opts)
	return opts
}

// SyncNow triggers an immediate cloud sync snapshot round-trip and records inline status feedback.
func (ss *SyncPageState) SyncNow(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := ss.w.deps.Config
	sourceID := strings.TrimSpace(cfg.String(config.KeyCloudSyncSourceID))
	snapshotPath := strings.TrimSpace(cfg.String(config.KeyCloudSyncPath))
	if snapshotPath == "" {
		snapshotPath = "/beeplayer-sync/snapshot.json"
	}

	var err error
	switch {
	case ss.w.deps.OnCloudSync != nil:
		err = ss.w.deps.OnCloudSync(ctx)
	case ss.w.deps.CloudSync != nil:
		if sourceID == "" {
			err = errors.New(i18n.T("settings.network.cloudSyncSelectSourceFirst"))
		} else {
			err = ss.w.deps.CloudSync.Sync(ctx, sourceID, snapshotPath)
		}
	default:
		err = errors.New(i18n.T("settings.network.cloudSyncUnavailable"))
	}
	if err != nil {
		ss.syncIsErr.Set(true)
		ss.syncStatus.Set(i18n.Tf("settings.network.cloudSyncFailed", map[string]any{"err": err.Error()}))
		return err
	}
	ss.syncIsErr.Set(false)
	ss.syncStatus.Set(i18n.Tf("settings.network.cloudSyncDone", map[string]any{"time": time.Now().Format("15:04:05")}))
	return nil
}

func (w *SettingsWindow) buildSyncSections() []*Section {
	cfg := w.deps.Config

	return []*Section{
		{
			ID:    sectionID(PageLibrary, "Cloud Sync"),
			Title: i18n.T("settings.network.sec.cloudSync"),
			Items: []*Item{
				SwitchRow(cfg, config.KeyCloudSyncEnabled,
					i18n.T("settings.network.cloudSyncEnable"),
					i18n.T("settings.network.cloudSyncEnableDesc"),
					"cloud sync", "sync", "r2", "s3", "webdav", "smb", "progress",
				).WithIcon("sync"),
				w.cloudSyncSourceRow(),
				StringRow(cfg, config.KeyCloudSyncPath,
					i18n.T("settings.network.cloudSyncPath"),
					i18n.T("settings.network.cloudSyncPathDesc"),
					"/beeplayer-sync/snapshot.json",
					"cloud sync", "snapshot", "path",
				).WithIcon("folder"),

				CardBreak(),

				InlineRow(
					i18n.T("settings.sync.scopeTitle"),
					i18n.T("settings.sync.scopeDesc"),
					func(rc *renderCtx) {
						ui.Badge(i18n.T("settings.sync.scopeBadge")).Style(kubaiBadgeStyle(rc.sc, "positive"))
					},
					"cloud sync", "privacy", "keychain", "secrets", "progress", "favorites",
				).WithIcon("info"),
				InlineRow(
					i18n.T("settings.network.cloudSyncNowTitle"),
					i18n.T("settings.network.cloudSyncNowDesc"),
					func(rc *renderCtx) { w.renderCloudSyncNowControl(rc) },
					"cloud sync", "sync now", "backup", "restore",
				).WithIcon("rotate-cw"),
			},
		},
	}
}

func (w *SettingsWindow) cloudSyncSourceRow() *Item {
	cfg := w.deps.Config
	ss := w.syncState
	title := i18n.T("settings.network.cloudSyncSource")
	desc := i18n.T("settings.network.cloudSyncSourceDesc")

	it := &Item{
		Title:       title,
		Description: desc,
		Icon:        "server",
		Keywords:    []string{"cloud sync", "source", "r2", "s3", "webdav", "smb", "local", "refresh"},
		PrefKey:     config.KeyCloudSyncSourceID,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, config.KeyCloudSyncSourceID,
			func() string { return cfg.String(config.KeyCloudSyncSourceID) },
			func(v string) { _ = cfg.Set(config.KeyCloudSyncSourceID, v) },
		)

		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			renderRowShell(rc, it.Icon, title, desc, config.KeyCloudSyncSourceID, func() {
				ui.Dynamic(func() {
					sources := ss.syncSources.Get()
					cur := sig.Get()
					values := make([]string, 0, len(sources)+2)
					labels := make(map[string]string, len(sources)+2)

					values = append(values, "")
					if len(sources) == 0 {
						labels[""] = i18n.T("settings.network.cloudSyncNoWritableSources")
					} else {
						labels[""] = i18n.T("common.none")
					}

					foundCur := cur == ""
					for _, src := range sources {
						values = append(values, src.ID)
						labels[src.ID] = src.Label
						if src.ID == cur {
							foundCur = true
						}
					}
					if !foundCur {
						values = append(values, cur)
						labels[cur] = cur
					}

					sel := ui.SelectNamed(sig, values, func(v string) string {
						if lbl, ok := labels[v]; ok {
							return lbl
						}
						return v
					}).Label(title)
					if rc.isCompact() {
						sel.Style(s.Grow(1), s.MinWidth(0), kubaiSelectStyle(rc.sc))
					} else {
						sel.Style(s.MinWidth(196), s.MaxWidth(260), kubaiSelectStyle(rc.sc))
					}
					if rc.disabled != nil {
						sel.Disabled(rc.disabled)
					}
				})

				ui.ButtonBase().
					Label(i18n.T("settings.sync.refreshSources")).
					Tooltip(i18n.T("settings.sync.refreshSources")).
					OnClick(func() { ss.RefreshSyncSources() }).
					Style(
						kubaiSecondaryBtnStyle(rc.sc),
						s.Width(30),
						s.MinWidth(30),
						s.Padding(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					kubaiLineIconView("rotate-cw", 14, 1.75, kubaiMutedIconColor)
				})
			})

			ui.Show(func() bool { return len(ss.syncSources.Get()) == 0 }, func() {
				leftPad := rc.nestedLeftInset()
				if rc.isCompact() {
					leftPad = settingsCardPadX
				}
				hintRowStyle := []s.Attr{
					s.Width(s.Fill),
					s.Padding(0, settingsCardPadX, 12, leftPad),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(10),
				}
				if rc.isCompact() {
					hintRowStyle = append(hintRowStyle, s.Wrap(true))
				}
				ui.Row().
					Label("Cloud Sync Empty Sources Hint").
					Style(hintRowStyle...).Children(func() {
					ui.Text(i18n.T("settings.sync.noSourcesHint")).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(11.5),
						s.LineHeight(1.4),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
					ui.Button(i18n.T("settings.library.manageSources")).
						Label(i18n.T("settings.library.manageSources")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5), s.NoShrink(true)).
						OnClick(func() { w.openWelcomeSources() })
				})
			})
		})
	}
	return it
}

func (w *SettingsWindow) renderCloudSyncNowControl(rc *renderCtx) {
	ss := w.syncState
	dispatch := uiDispatcher()

	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Show(func() bool { return ss.syncStatus.Get() != "" }, func() {
			ui.Text(ss.syncStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if ss.syncIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})

		ui.PrimaryButton(func() string {
			if ss.syncing.Get() {
				return i18n.T("settings.network.cloudSyncing")
			}
			return i18n.T("settings.network.cloudSyncNowBtn")
		}).
			Label(i18n.T("settings.network.cloudSyncNowBtn")).
			Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
			Disabled(func() bool {
				return ss.syncing.Get() || (w.deps.CloudSync == nil && w.deps.OnCloudSync == nil)
			}).
			OnClick(func() {
				if ss.syncing.Peek() {
					return
				}
				ss.syncing.Set(true)
				ss.syncIsErr.Set(false)
				ss.syncStatus.Set(i18n.T("settings.network.cloudSyncing"))
				if !mygo.App.IsReady() {
					_ = ss.SyncNow(context.Background())
					ss.syncing.Set(false)
					return
				}
				go func() {
					_ = ss.SyncNow(context.Background())
					dispatch(func() { ss.syncing.Set(false) })
				}()
			})
	})
}
