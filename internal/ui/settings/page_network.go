package settings

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

// NetworkPageState tracks live on-demand yt-dlp status and download progress.
type NetworkPageState struct {
	w           *SettingsWindow
	status      *ui.Signal[subtitle.YTDLPStatus]
	downloading *ui.Signal[bool]
	progress    *ui.Signal[string]
	errorMsg    *ui.Signal[string]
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
	return &NetworkPageState{
		w:           w,
		status:      ui.NewSignal(st),
		downloading: ui.NewSignal(false),
		progress:    ui.NewSignal(""),
		errorMsg:    ui.NewSignal(""),
	}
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
