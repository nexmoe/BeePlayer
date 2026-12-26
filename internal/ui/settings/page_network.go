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
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type syncSourceOption struct {
	ID    string
	Label string
}

// NetworkPageState tracks live on-demand yt-dlp status, TMDB secrets, and Cloud Sync state.
type NetworkPageState struct {
	w           *SettingsWindow
	status      *ui.Signal[subtitle.YTDLPStatus]
	downloading *ui.Signal[bool]
	progress    *ui.Signal[string]
	errorMsg    *ui.Signal[string]

	tmdbKey    *ui.Signal[string]
	tmdbStatus *ui.Signal[string]
	tmdbIsErr  *ui.Signal[bool]

	syncSources *ui.Signal[[]syncSourceOption]
	syncing     *ui.Signal[bool]
	syncStatus  *ui.Signal[string]
	syncIsErr   *ui.Signal[bool]
}

func newNetworkPageState(w *SettingsWindow) *NetworkPageState {
	st := subtitle.YTDLPStatus{ManagedByPlugin: w.hasYTDLPlugin()}
	if w.deps.YTDLP != nil {
		resolved := w.deps.YTDLP.Resolve()
		st.Installed = resolved != ""
		st.Path = resolved
		if w.deps.YTDLP.ManagedByPlugin {
			st.ManagedByPlugin = true
		}
	}
	initTMDB := ""
	if w.deps.Secrets != nil {
		if b, err := w.deps.Secrets.Get(config.TMDBAPIKeySecret); err == nil {
			initTMDB = strings.TrimSpace(string(b))
		}
	}
	ns := &NetworkPageState{
		w:           w,
		status:      ui.NewSignal(st),
		downloading: ui.NewSignal(false),
		progress:    ui.NewSignal(""),
		errorMsg:    ui.NewSignal(""),
		tmdbKey:     ui.NewSignal(initTMDB),
		tmdbStatus:  ui.NewSignal(""),
		tmdbIsErr:   ui.NewSignal(false),
		syncSources: ui.NewSignalFunc([]syncSourceOption{}, nil),
		syncing:     ui.NewSignal(false),
		syncStatus:  ui.NewSignal(""),
		syncIsErr:   ui.NewSignal(false),
	}
	ns.RefreshSyncSources()
	return ns
}

// SaveTMDBAPIKey persists or deletes the TMDB API key strictly via SecretsStore (never plaintext config).
func (ns *NetworkPageState) SaveTMDBAPIKey(raw string) error {
	trimmed := strings.TrimSpace(raw)
	secrets := ns.w.deps.Secrets
	if secrets == nil {
		err := errors.New("secrets store unavailable")
		ns.tmdbIsErr.Set(true)
		ns.tmdbStatus.Set(err.Error())
		return err
	}
	var err error
	if trimmed == "" {
		err = secrets.Delete(config.TMDBAPIKeySecret)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			err = nil
		}
	} else {
		err = secrets.Set(config.TMDBAPIKeySecret, []byte(trimmed))
	}
	if err != nil {
		ns.tmdbIsErr.Set(true)
		ns.tmdbStatus.Set(i18n.Tf("settings.network.tmdbSaveErr", map[string]any{"err": err.Error()}))
		return err
	}
	ns.tmdbKey.Set(trimmed)
	ns.tmdbIsErr.Set(false)
	if trimmed == "" {
		ns.tmdbStatus.Set(i18n.T("settings.network.tmdbCleared"))
	} else {
		ns.tmdbStatus.Set(i18n.T("settings.network.tmdbSaved"))
	}
	if ns.w.deps.OnTMDBKeyChanged != nil {
		ns.w.deps.OnTMDBKeyChanged()
	}
	return nil
}

// ClearTMDBAPIKey removes the TMDB API key from the OS credential store.
func (ns *NetworkPageState) ClearTMDBAPIKey() error {
	return ns.SaveTMDBAPIKey("")
}

// RefreshSyncSources enumerates all writable VFS sources (R2/S3, WebDAV, SMB, Local) suitable for Cloud Sync.
func (ns *NetworkPageState) RefreshSyncSources() []syncSourceOption {
	names := make(map[string]string)
	if ns.w.deps.Library != nil && ns.w.deps.Library.DB != nil {
		if rows, err := ns.w.deps.Library.DB.ListSources(context.Background()); err == nil {
			for _, r := range rows {
				if strings.TrimSpace(r.Name) != "" {
					names[r.ID] = strings.TrimSpace(r.Name)
				}
			}
		}
	}

	var opts []syncSourceOption
	if ns.w.deps.VFSRegistry != nil {
		for _, p := range ns.w.deps.VFSRegistry.List() {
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
	ns.syncSources.Set(opts)
	return opts
}

// SyncNow triggers an immediate cloud sync snapshot round-trip and records inline status feedback.
func (ns *NetworkPageState) SyncNow(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := ns.w.deps.Config
	sourceID := strings.TrimSpace(cfg.String(config.KeyCloudSyncSourceID))
	snapshotPath := strings.TrimSpace(cfg.String(config.KeyCloudSyncPath))
	if snapshotPath == "" {
		snapshotPath = "/beeplayer-sync/snapshot.json"
	}

	var err error
	switch {
	case ns.w.deps.OnCloudSync != nil:
		err = ns.w.deps.OnCloudSync(ctx)
	case ns.w.deps.CloudSync != nil:
		if sourceID == "" {
			err = errors.New(i18n.T("settings.network.cloudSyncSelectSourceFirst"))
		} else {
			err = ns.w.deps.CloudSync.Sync(ctx, sourceID, snapshotPath)
		}
	default:
		err = errors.New(i18n.T("settings.network.cloudSyncUnavailable"))
	}
	if err != nil {
		ns.syncIsErr.Set(true)
		ns.syncStatus.Set(i18n.Tf("settings.network.cloudSyncFailed", map[string]any{"err": err.Error()}))
		return err
	}
	ns.syncIsErr.Set(false)
	ns.syncStatus.Set(i18n.Tf("settings.network.cloudSyncDone", map[string]any{"time": time.Now().Format("15:04:05")}))
	return nil
}

func (w *SettingsWindow) hasYTDLPlugin() bool {
	if w.deps.YTDLP != nil && w.deps.YTDLP.ManagedByPlugin {
		return true
	}
	if w.deps.Plugins == nil {
		return false
	}
	for _, p := range w.deps.Plugins.Plugins() {
		if p.Enabled && p.Manifest.Identifier == subtitle.YTDLPPluginID {
			return true
		}
	}
	return false
}

// RefreshStatus probes the yt-dlp binary version and plugin ownership.
func (ns *NetworkPageState) RefreshStatus() subtitle.YTDLPStatus {
	managed := ns.w.hasYTDLPlugin()
	if ns.w.deps.YTDLP == nil {
		st := subtitle.YTDLPStatus{ManagedByPlugin: managed}
		ns.status.Set(st)
		return st
	}
	ns.w.deps.YTDLP.ManagedByPlugin = managed
	ns.w.deps.YTDLP.SearchPath = ns.w.deps.Config.String(config.KeyYtdlSearchPath)
	st := ns.w.deps.YTDLP.Status()
	ns.status.Set(st)
	return st
}

func (w *SettingsWindow) buildPageNetwork() *Page {
	cfg := w.deps.Config
	ns := w.networkState

	ytdlDisabled := func() bool {
		return ns.status.Get().ManagedByPlugin
	}

	return &Page{
		ID:              PageNetwork,
		Title:           i18n.T("settings.network.title"),
		Icon:            "network",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageNetwork, "Cache"),
				Title: i18n.T("settings.network.sec.cache"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableCache,
						i18n.T("settings.network.enableCache"),
						i18n.T("settings.network.enableCacheDesc"),
						"cache", "buffer", "stream",
					).WithIcon("hard-drive"),
					IntRow(cfg, config.KeyDefaultCacheSize,
						i18n.T("settings.network.maxCache"),
						i18n.T("settings.network.maxCacheDesc"),
						0, 4194304, "KiB",
						"cache", "size", "memory",
					),
					IntRow(cfg, config.KeySecPrefech,
						i18n.T("settings.network.secPrefetch"),
						i18n.T("settings.network.secPrefetchDesc"),
						0, 86400, "s",
						"prefetch", "read-ahead", "cache",
					),
					SwitchRow(cfg, config.KeyCachePauseInitial,
						i18n.T("settings.network.cachePauseInitial"),
						"",
						"cache", "pause",
					),
					FloatRow(cfg, config.KeyCachePauseWait,
						i18n.T("settings.network.cachePauseWait"),
						i18n.T("settings.network.cachePauseWaitDesc"),
						0, 120, 0.5, "s",
						"cache", "wait",
					),
					SwitchRow(cfg, config.KeyShowBufferingThrobber,
						i18n.T("settings.network.bufferingIndicator"),
						"",
						"buffering", "spinner",
					),
					SwitchRow(cfg, config.KeyShowSeekingThrobber,
						i18n.T("settings.network.seekingIndicator"),
						"",
						"seeking", "spinner",
					),
				},
			},
			{
				ID:    sectionID(PageNetwork, "Network"),
				Title: i18n.T("settings.network.sec.network"),
				Items: []*Item{
					StringRow(cfg, config.KeyHttpProxy,
						i18n.T("settings.network.httpProxy"),
						i18n.T("settings.network.httpProxyDesc"),
						"http://127.0.0.1:7890",
						"proxy", "http",
					).WithIcon("server"),
					InlineRow(
						i18n.T("settings.network.lanProxyBypass"),
						i18n.T("settings.network.lanProxyBypassDesc"),
						func(rc *renderCtx) {
							ui.Badge(i18n.T("settings.network.lanProxyBypassBadge")).Style(kubaiBadgeStyle(rc.sc, "positive"))
						},
						"proxy", "lan", "rfc1918", "nas", "minio", "bypass", "local",
					).WithIcon("info"),
					StringRow(cfg, config.KeyUserAgent,
						i18n.T("settings.network.userAgent"),
						i18n.T("settings.network.userAgentDesc"),
						i18n.T("common.default"),
						"user agent", "http",
					).WithIcon("network"),
					SelectRow(cfg, config.KeyTransportRTSPThrough,
						i18n.T("settings.network.rtsp"),
						"",
						[]SelectOption{
							IntOpt(config.RTSPTransportationLavf, config.RTSPTransportationLavf.Label()),
							IntOpt(config.RTSPTransportationTcp, config.RTSPTransportationTcp.Label()),
							IntOpt(config.RTSPTransportationUdp, config.RTSPTransportationUdp.Label()),
							IntOpt(config.RTSPTransportationHttp, config.RTSPTransportationHttp.Label()),
						},
						"rtsp", "tcp", "udp", "http",
					).WithIcon("wifi"),
				},
			},
			{
				ID:    sectionID(PageNetwork, "Metadata Scraping"),
				Title: i18n.T("settings.network.sec.metadata"),
				Items: []*Item{
					CustomRow(
						i18n.T("settings.network.tmdbApiKey"),
						i18n.T("settings.network.tmdbApiKeyDesc"),
						func(rc *renderCtx) { w.renderTMDBKeyControl(rc) },
						"tmdb", "api key", "metadata", "scraper", "poster", "secrets", "keychain",
					).WithIcon("sparkles"),
					StringRow(cfg, config.KeyTmdbMirrorURL,
						i18n.T("settings.network.tmdbMirror"),
						i18n.T("settings.network.tmdbMirrorDesc"),
						"https://api.themoviedb.org/3",
						"tmdb", "mirror", "proxy", "metadata", "scraper",
					).WithIcon("globe"),
				},
			},
			{
				ID:    sectionID(PageNetwork, "Cloud Sync"),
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
					InlineRow(
						i18n.T("settings.network.cloudSyncNowTitle"),
						i18n.T("settings.network.cloudSyncNowDesc"),
						func(rc *renderCtx) { w.renderCloudSyncNowControl(rc) },
						"cloud sync", "sync now", "backup", "restore",
					).WithIcon("rotate-cw"),
				},
			},
			{
				ID:    sectionID(PageNetwork, "yt-dlp (On-Demand)"),
				Title: i18n.T("settings.network.sec.ytdlp"),
				Items: []*Item{
					CustomRow(i18n.T("settings.network.ytdlpStatus"),
						i18n.T("settings.network.ytdlpStatusDesc"),
						func(rc *renderCtx) { w.renderYTDLPStatusCard(rc) },
						"yt-dlp", "youtube-dl", "download", "update", "online", "online media", "plugin",
					).WithIcon("download"),
					&Item{
						Title:       i18n.T("settings.network.ytdlpEnable"),
						Description: i18n.T("settings.network.ytdlpEnableDesc"),
						Keywords:    []string{"yt-dlp", "ytdl", "enable"},
						PrefKey:     config.KeyYtdlEnabled,
						Render: func(rc *renderCtx) {
							sub := *rc
							sub.disabled = ytdlDisabled
							SwitchRow(cfg, config.KeyYtdlEnabled,
								i18n.T("settings.network.ytdlpEnable"),
								i18n.T("settings.network.ytdlpEnableDesc"),
							).Render(&sub)
						},
					},
					&Item{
						Title:       i18n.T("settings.network.ytdlpPath"),
						Description: i18n.T("settings.network.ytdlpPathDesc"),
						Keywords:    []string{"yt-dlp", "path", "search"},
						PrefKey:     config.KeyYtdlSearchPath,
						Render: func(rc *renderCtx) {
							sub := *rc
							sub.disabled = ytdlDisabled
							StringRow(cfg, config.KeyYtdlSearchPath,
								i18n.T("settings.network.ytdlpPath"),
								i18n.T("settings.network.ytdlpPathDesc"),
								"/usr/local/bin",
							).Render(&sub)
						},
					},
					&Item{
						Title:       i18n.T("settings.network.ytdlpRaw"),
						Description: i18n.T("settings.network.ytdlpRawDesc"),
						Keywords:    []string{"yt-dlp", "raw", "options", "cookies"},
						PrefKey:     config.KeyYtdlRawOptions,
						Render: func(rc *renderCtx) {
							sub := *rc
							sub.disabled = ytdlDisabled
							StringRow(cfg, config.KeyYtdlRawOptions,
								i18n.T("settings.network.ytdlpRaw"),
								i18n.T("settings.network.ytdlpRawDesc"),
								"cookies-from-browser=chrome",
							).Render(&sub)
						},
					},
				},
			},
		},
	}
}

func (w *SettingsWindow) renderYTDLPStatusCard(rc *renderCtx) {
	ns := w.networkState
	dispatch := uiDispatcher()

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Warning banner when io.iina.ytdl plugin is active
		ui.Show(func() bool { return ns.status.Get().ManagedByPlugin }, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(10, 12),
				s.Radius(10),
				s.BorderWidth(1),
				s.Gap(8),
				s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(
						s.Background(sc.brand.Alpha(0.10)),
						s.BorderColor(sc.brand.Alpha(0.32)),
					)
				}),
			).Children(func() {
				kubaiLineIconView("info", 15, 1.75, func(dark bool) s.Color { return kubaiBlue })
				ui.Text(i18n.T("settings.network.ytdlpPluginBanner")).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
			})
		})

		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Radius(10),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
			ui.Badge(func() string {
				st := ns.status.Get()
				switch {
				case st.ManagedByPlugin:
					return i18n.T("settings.network.ytdlpManagedByPlugin")
				case st.Installed && st.Version != "":
					return i18n.Tf("settings.network.ytdlpInstalledVer", map[string]any{"version": st.Version})
				case st.Installed:
					return i18n.T("common.installed")
				default:
					return i18n.T("common.notInstalled")
				}
			}).Style(
				s.Height(22),
				s.Padding(0, 8),
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					st := ns.status.Get()
					switch {
					case st.ManagedByPlugin:
						return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
					case st.Installed:
						return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
					default:
						return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
					}
				}),
			)

			ui.Text(func() string {
				st := ns.status.Get()
				if st.Path != "" {
					return st.Path
				}
				if st.ManagedByPlugin {
					return i18n.T("settings.network.ytdlpHandledBy")
				}
				return i18n.T("settings.network.ytdlpNotBundled")
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.SingleLine(true), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textSecondary)
			}))

			ui.Button(i18n.T("common.check")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				go func() {
					managed := w.hasYTDLPlugin()
					if w.deps.YTDLP == nil {
						dispatch(func() { ns.status.Set(subtitle.YTDLPStatus{ManagedByPlugin: managed}) })
						return
					}
					w.deps.YTDLP.ManagedByPlugin = managed
					w.deps.YTDLP.SearchPath = w.deps.Config.String(config.KeyYtdlSearchPath)
					st := w.deps.YTDLP.Status()
					dispatch(func() {
						ns.status.Set(st)
						ns.errorMsg.Set("")
					})
				}()
			}).Disabled(ns.downloading)

			ui.PrimaryButton(func() string {
				if ns.downloading.Get() {
					return i18n.T("win.subChooser.downloading")
				}
				if ns.status.Get().Installed {
					return i18n.T("settings.network.ytdlpUpdate")
				}
				return i18n.T("settings.network.ytdlpDownload")
			}).Style(kubaiPrimaryBtnStyle(rc.sc)).Disabled(func() bool {
				return ns.downloading.Get() || ns.status.Get().ManagedByPlugin || w.deps.YTDLP == nil
			}).OnClick(func() {
				if w.deps.YTDLP == nil {
					return
				}
				ns.downloading.Set(true)
				ns.errorMsg.Set("")
				ns.progress.Set(i18n.T("settings.network.ytdlpStarting"))
				go func() {
					path, err := w.deps.YTDLP.DownloadLatest(context.Background(), "", func(done, total int64) {
						msg := i18n.Tf("settings.network.ytdlpDownloadedMB", map[string]any{
							"mb": fmt.Sprintf("%.1f", float64(done)/(1024*1024)),
						})
						if total > 0 {
							msg = i18n.Tf("settings.network.ytdlpDownloadingPct", map[string]any{
								"pct":   fmt.Sprintf("%.0f", float64(done)*100/float64(total)),
								"done":  fmt.Sprintf("%.1f", float64(done)/(1024*1024)),
								"total": fmt.Sprintf("%.1f", float64(total)/(1024*1024)),
							})
						}
						dispatch(func() { ns.progress.Set(msg) })
					})
					if err != nil {
						dispatch(func() {
							ns.downloading.Set(false)
							ns.progress.Set("")
							ns.errorMsg.Set(err.Error())
						})
						return
					}
					st := w.deps.YTDLP.Status()
					if st.Path == "" {
						st.Installed = true
						st.Path = path
					}
					dispatch(func() {
						ns.downloading.Set(false)
						ns.progress.Set(i18n.Tf("settings.network.ytdlpReady", map[string]any{"path": path}))
						ns.status.Set(st)
					})
				}()
			})
		})

		ui.Show(func() bool { return ns.progress.Get() != "" }, func() {
			ui.Text(ns.progress).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().brand)
			}))
		})
		ui.Show(func() bool { return ns.errorMsg.Get() != "" }, func() {
			ui.Text(ns.errorMsg).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().danger)
			}))
		})
	})
}

func (w *SettingsWindow) renderTMDBKeyControl(rc *renderCtx) {
	ns := w.networkState

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.TextInput(ns.tmdbKey).
				Password(true).
				Placeholder(i18n.T("settings.network.tmdbApiKeyPlaceholder")).
				Label(i18n.T("settings.network.tmdbApiKey")).
				Style(s.Grow(1), s.MinWidth(0), kubaiInputStyle(rc.sc))

			ui.Button(i18n.T("common.save")).
				Label(i18n.T("settings.network.saveTmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = ns.SaveTMDBAPIKey(ns.tmdbKey.Peek())
				})

			ui.Button(i18n.T("common.clear")).
				Label(i18n.T("settings.network.clearTmdbApiKey")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = ns.ClearTMDBAPIKey()
				})
		})

		ui.Show(func() bool { return ns.tmdbStatus.Get() != "" }, func() {
			ui.Text(ns.tmdbStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if ns.tmdbIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})
	})
}

func (w *SettingsWindow) cloudSyncSourceRow() *Item {
	cfg := w.deps.Config
	ns := w.networkState
	title := i18n.T("settings.network.cloudSyncSource")
	desc := i18n.T("settings.network.cloudSyncSourceDesc")
	it := InlineRow(title, desc, func(rc *renderCtx) {
		sig := bindPref(cfg, config.KeyCloudSyncSourceID,
			func() string { return cfg.String(config.KeyCloudSyncSourceID) },
			func(v string) { _ = cfg.Set(config.KeyCloudSyncSourceID, v) },
		)

		ui.Dynamic(func() {
			sources := ns.syncSources.Get()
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
			}).Label(title).Style(s.MinWidth(196), s.MaxWidth(260), kubaiSelectStyle(rc.sc))
			if rc.disabled != nil {
				sel.Disabled(rc.disabled)
			}
		})
	}, "cloud sync", "source", "r2", "s3", "webdav", "smb", "local").WithIcon("server")
	it.PrefKey = config.KeyCloudSyncSourceID
	return it
}

func (w *SettingsWindow) renderCloudSyncNowControl(rc *renderCtx) {
	ns := w.networkState
	dispatch := uiDispatcher()

	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Show(func() bool { return ns.syncStatus.Get() != "" }, func() {
			ui.Text(ns.syncStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if ns.syncIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})

		ui.PrimaryButton(func() string {
			if ns.syncing.Get() {
				return i18n.T("settings.network.cloudSyncing")
			}
			return i18n.T("settings.network.cloudSyncNowBtn")
		}).
			Label(i18n.T("settings.network.cloudSyncNowBtn")).
			Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
			Disabled(func() bool {
				return ns.syncing.Get() || (w.deps.CloudSync == nil && w.deps.OnCloudSync == nil)
			}).
			OnClick(func() {
				if ns.syncing.Peek() {
					return
				}
				ns.syncing.Set(true)
				ns.syncIsErr.Set(false)
				ns.syncStatus.Set(i18n.T("settings.network.cloudSyncing"))
				if !mygo.App.IsReady() {
					_ = ns.SyncNow(context.Background())
					ns.syncing.Set(false)
					return
				}
				go func() {
					_ = ns.SyncNow(context.Background())
					dispatch(func() { ns.syncing.Set(false) })
				}()
			})
	})
}
