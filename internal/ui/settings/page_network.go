package settings

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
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
		Title:           "Network",
		Icon:            "network",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageNetwork, "Cache"),
				Title: "Cache",
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableCache,
						"Enable cache",
						"Buffer network streams in memory to prevent playback stalls.",
						"cache", "buffer", "stream",
					).WithIcon("hard-drive"),
					IntRow(cfg, config.KeyDefaultCacheSize,
						"Maximum cache size",
						"Memory budget for stream caching (mpv demuxer-max-bytes).",
						0, 4194304, "KiB",
						"cache", "size", "memory",
					),
					IntRow(cfg, config.KeySecPrefech,
						"Seconds to prefetch",
						"Read-ahead duration cached ahead of current playback position.",
						0, 86400, "s",
						"prefetch", "read-ahead", "cache",
					),
					SwitchRow(cfg, config.KeyCachePauseInitial,
						"Pause initially until cache fills",
						"",
						"cache", "pause",
					),
					FloatRow(cfg, config.KeyCachePauseWait,
						"Cache pause wait",
						"Seconds of media to buffer before resuming after a stall.",
						0, 120, 0.5, "s",
						"cache", "wait",
					),
					SwitchRow(cfg, config.KeyShowBufferingThrobber,
						"Show buffering indicator",
						"",
						"buffering", "spinner",
					),
					SwitchRow(cfg, config.KeyShowSeekingThrobber,
						"Show seeking indicator",
						"",
						"seeking", "spinner",
					),
				},
			},
			{
				ID:    sectionID(PageNetwork, "Network"),
				Title: "Network",
				Items: []*Item{
					StringRow(cfg, config.KeyHttpProxy,
						"HTTP proxy",
						"Proxy URL for network streams (e.g. http://127.0.0.1:7890).",
						"http://127.0.0.1:7890",
						"proxy", "http",
					).WithIcon("server"),
					StringRow(cfg, config.KeyUserAgent,
						"User agent",
						"Custom HTTP User-Agent header sent for remote streams.",
						"Default",
						"user agent", "http",
					).WithIcon("network"),
					SelectRow(cfg, config.KeyTransportRTSPThrough,
						"Transport RTSP stream through",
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
				Title: "yt-dlp (On-Demand)",
				Items: []*Item{
					CustomRow("yt-dlp Status",
						"yt-dlp is optional and downloaded on demand for online video URLs.",
						func(rc *renderCtx) { w.renderYTDLPStatusCard(rc) },
						"yt-dlp", "youtube-dl", "download", "update", "online", "io.iina.ytdl",
					).WithIcon("download"),
					&Item{
						Title:       "Enable built-in yt-dlp hook",
						Description: "Use yt-dlp to resolve web media URLs when io.iina.ytdl plugin is not active.",
						Keywords:    []string{"yt-dlp", "ytdl", "enable"},
						PrefKey:     config.KeyYtdlEnabled,
						Render: func(rc *renderCtx) {
							sub := *rc
							sub.disabled = ytdlDisabled
							SwitchRow(cfg, config.KeyYtdlEnabled,
								"Enable built-in yt-dlp hook",
								"Use yt-dlp to resolve web media URLs when io.iina.ytdl plugin is not active.",
							).Render(&sub)
						},
					},
					&Item{
						Title:       "Custom yt-dlp search path",
						Description: "Optional directory or executable path checked before BeePlayer's managed binary and PATH.",
						Keywords:    []string{"yt-dlp", "path", "search"},
						PrefKey:     config.KeyYtdlSearchPath,
						Render: func(rc *renderCtx) {
							sub := *rc
							sub.disabled = ytdlDisabled
							StringRow(cfg, config.KeyYtdlSearchPath,
								"Custom yt-dlp search path",
								"Optional directory or executable path checked before BeePlayer's managed binary and PATH.",
								"/usr/local/bin",
							).Render(&sub)
						},
					},
					&Item{
						Title:       "Raw yt-dlp options",
						Description: "Comma-separated key=value pairs forwarded to mpv's ytdl-raw-options.",
						Keywords:    []string{"yt-dlp", "raw", "options", "cookies"},
						PrefKey:     config.KeyYtdlRawOptions,
						Render: func(rc *renderCtx) {
							sub := *rc
							sub.disabled = ytdlDisabled
							StringRow(cfg, config.KeyYtdlRawOptions,
								"Raw yt-dlp options",
								"Comma-separated key=value pairs forwarded to mpv's ytdl-raw-options.",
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
				ui.Text("Online Media plugin (io.iina.ytdl) is active. Built-in yt-dlp settings are disabled to avoid conflicts.").Style(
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
					return "Managed by Plugin"
				case st.Installed && st.Version != "":
					return "Installed (" + st.Version + ")"
				case st.Installed:
					return "Installed"
				default:
					return "Not Installed"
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
					return "Handled by io.iina.ytdl"
				}
				return "Not bundled by default; click Download to install on demand."
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.SingleLine(true), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textSecondary)
			}))

			ui.Button("Check").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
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
					return "Downloading…"
				}
				if ns.status.Get().Installed {
					return "Update yt-dlp"
				}
				return "Download yt-dlp"
			}).Style(kubaiPrimaryBtnStyle(rc.sc)).Disabled(func() bool {
				return ns.downloading.Get() || ns.status.Get().ManagedByPlugin || w.deps.YTDLP == nil
			}).OnClick(func() {
				if w.deps.YTDLP == nil {
					return
				}
				ns.downloading.Set(true)
				ns.errorMsg.Set("")
				ns.progress.Set("Starting download…")
				go func() {
					path, err := w.deps.YTDLP.DownloadLatest(context.Background(), "", func(done, total int64) {
						msg := fmt.Sprintf("Downloaded %.1f MB", float64(done)/(1024*1024))
						if total > 0 {
							msg = fmt.Sprintf("Downloading… %.0f%% (%.1f / %.1f MB)",
								float64(done)*100/float64(total),
								float64(done)/(1024*1024),
								float64(total)/(1024*1024),
							)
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
						ns.progress.Set("yt-dlp ready: " + path)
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
