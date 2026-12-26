package welcome

import (
	"context"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type sourceFormState struct {
	editingID       *ui.Signal[string]
	kind            *ui.Signal[string]
	name            *ui.Signal[string]
	localPath       *ui.Signal[string]
	endpoint        *ui.Signal[string]
	region          *ui.Signal[string]
	bucket          *ui.Signal[string]
	prefix          *ui.Signal[string]
	forcePathStyle  *ui.Signal[bool]
	accessKeyID     *ui.Signal[string]
	secretAccessKey *ui.Signal[string]
	publicBaseURL   *ui.Signal[string]
	host            *ui.Signal[string]
	port            *ui.Signal[string]
	share           *ui.Signal[string]
	exportPath      *ui.Signal[string]
	username        *ui.Signal[string]
	password        *ui.Signal[string]
	privateKeyPath  *ui.Signal[string]
	guest           *ui.Signal[bool]
	useTLS          *ui.Signal[bool]
	url             *ui.Signal[string]
	apiKey          *ui.Signal[string]
	userID          *ui.Signal[string]
	token           *ui.Signal[string]
	errMsg          *ui.Signal[string]
}

func newSourceFormState() *sourceFormState {
	return &sourceFormState{
		editingID:       ui.NewSignal(""),
		kind:            ui.NewSignal(string(SourceLocal)),
		name:            ui.NewSignal(""),
		localPath:       ui.NewSignal(""),
		endpoint:        ui.NewSignal(""),
		region:          ui.NewSignal("auto"),
		bucket:          ui.NewSignal(""),
		prefix:          ui.NewSignal(""),
		forcePathStyle:  ui.NewSignal(true),
		accessKeyID:     ui.NewSignal(""),
		secretAccessKey: ui.NewSignal(""),
		publicBaseURL:   ui.NewSignal(""),
		host:            ui.NewSignal(""),
		port:            ui.NewSignal(""),
		share:           ui.NewSignal(""),
		exportPath:      ui.NewSignal(""),
		username:        ui.NewSignal(""),
		password:        ui.NewSignal(""),
		privateKeyPath:  ui.NewSignal(""),
		guest:           ui.NewSignal(false),
		useTLS:          ui.NewSignal(false),
		url:             ui.NewSignal(""),
		apiKey:          ui.NewSignal(""),
		userID:          ui.NewSignal(""),
		token:           ui.NewSignal(""),
		errMsg:          ui.NewSignal(""),
	}
}

func (f *sourceFormState) resetForNew(kind SourceKind) {
	if kind == "" {
		kind = SourceLocal
	}
	f.editingID.Set("")
	f.kind.Set(string(kind))
	f.name.Set("")
	f.localPath.Set("")
	f.endpoint.Set("")
	f.region.Set("auto")
	f.bucket.Set("")
	f.prefix.Set("")
	f.forcePathStyle.Set(true)
	f.accessKeyID.Set("")
	f.secretAccessKey.Set("")
	f.publicBaseURL.Set("")
	f.host.Set("")
	f.port.Set("")
	f.share.Set("")
	f.exportPath.Set("")
	f.username.Set("")
	f.password.Set("")
	f.privateKeyPath.Set("")
	f.guest.Set(false)
	f.useTLS.Set(false)
	f.url.Set("")
	f.apiKey.Set("")
	f.userID.Set("")
	f.token.Set("")
	f.errMsg.Set("")
}

func (f *sourceFormState) loadFrom(src SourceItem) {
	c := src.Config
	kind := c.Kind
	if kind == "" {
		kind = src.Kind
	}
	f.resetForNew(kind)
	f.editingID.Set(src.ID)
	name := c.Name
	if name == "" {
		name = src.Name
	}
	f.name.Set(name)
	f.localPath.Set(c.LocalPath)
	if c.Endpoint != "" {
		f.endpoint.Set(c.Endpoint)
	} else if kind == SourceS3 {
		f.endpoint.Set(src.Endpoint)
	}
	if c.Region != "" {
		f.region.Set(c.Region)
	}
	f.bucket.Set(c.Bucket)
	f.prefix.Set(c.Prefix)
	f.forcePathStyle.Set(c.ForcePathStyle)
	f.accessKeyID.Set(c.AccessKeyID)
	f.secretAccessKey.Set(c.SecretAccessKey)
	f.publicBaseURL.Set(c.PublicBaseURL)
	f.host.Set(c.Host)
	f.port.Set(c.Port)
	f.share.Set(c.Share)
	f.exportPath.Set(c.ExportPath)
	f.username.Set(c.Username)
	f.password.Set(c.Password)
	f.privateKeyPath.Set(c.PrivateKeyPath)
	f.guest.Set(c.Guest)
	f.useTLS.Set(c.UseTLS)
	if c.URL != "" {
		f.url.Set(c.URL)
	} else if kind == SourceWebDAV || kind == SourceJellyfin || kind == SourceEmby || kind == SourcePlex {
		f.url.Set(src.Endpoint)
	}
	f.apiKey.Set(c.APIKey)
	f.userID.Set(c.UserID)
	f.token.Set(c.Token)
}

func (f *sourceFormState) toConfig() SourceConfig {
	kind := SourceKind(f.kind.Peek())
	region := strings.TrimSpace(f.region.Peek())
	if kind == SourceS3 && region == "" {
		region = "auto"
	}
	return SourceConfig{
		Name:            strings.TrimSpace(f.name.Peek()),
		Kind:            kind,
		LocalPath:       strings.TrimSpace(f.localPath.Peek()),
		Endpoint:        strings.TrimSpace(f.endpoint.Peek()),
		Region:          region,
		Bucket:          strings.TrimSpace(f.bucket.Peek()),
		Prefix:          strings.TrimSpace(f.prefix.Peek()),
		ForcePathStyle:  f.forcePathStyle.Peek(),
		AccessKeyID:     strings.TrimSpace(f.accessKeyID.Peek()),
		SecretAccessKey: f.secretAccessKey.Peek(),
		PublicBaseURL:   strings.TrimSpace(f.publicBaseURL.Peek()),
		Host:            strings.TrimSpace(f.host.Peek()),
		Port:            strings.TrimSpace(f.port.Peek()),
		Share:           strings.TrimSpace(f.share.Peek()),
		ExportPath:      strings.TrimSpace(f.exportPath.Peek()),
		Username:        strings.TrimSpace(f.username.Peek()),
		Password:        f.password.Peek(),
		PrivateKeyPath:  strings.TrimSpace(f.privateKeyPath.Peek()),
		Guest:           f.guest.Peek(),
		UseTLS:          f.useTLS.Peek(),
		URL:             strings.TrimSpace(f.url.Peek()),
		APIKey:          strings.TrimSpace(f.apiKey.Peek()),
		UserID:          strings.TrimSpace(f.userID.Peek()),
		Token:           strings.TrimSpace(f.token.Peek()),
	}
}

func (w *WelcomeWindow) openAddSourceModal() {
	w.sourceForm.resetForNew(SourceLocal)
	w.sourceModalOpen.Set(true)
}

func (w *WelcomeWindow) openEditSourceModal(src SourceItem) {
	w.sourceForm.loadFrom(src)
	w.sourceModalOpen.Set(true)
}

func (w *WelcomeWindow) submitSourceForm() {
	cfg := w.sourceForm.toConfig()
	if cfg.Name == "" {
		w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errNameRequired"))
		return
	}
	switch cfg.Kind {
	case SourceLocal:
		if cfg.LocalPath == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errPathRequired"))
			return
		}
	case SourceS3:
		if cfg.Endpoint == "" || cfg.Bucket == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errS3Required"))
			return
		}
	case SourceSMB:
		if cfg.Host == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errHostRequired"))
			return
		}
	case SourceNFS, SourceSFTP, SourceFTP:
		if cfg.Host == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errHostRequired"))
			return
		}
	case SourceWebDAV, SourceJellyfin, SourceEmby, SourcePlex:
		if cfg.URL == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errURLRequired"))
			return
		}
	}

	if w.deps.Sources == nil {
		w.sourceModalOpen.Set(false)
		return
	}

	editID := w.sourceForm.editingID.Peek()
	var (
		saved SourceItem
		err   error
	)
	if editID != "" {
		saved, err = w.deps.Sources.UpdateSource(editID, cfg)
	} else {
		saved, err = w.deps.Sources.AddSource(cfg)
	}
	if err != nil {
		w.sourceForm.errMsg.Set(err.Error())
		return
	}
	w.sourceModalOpen.Set(false)
	if saved.ID != "" {
		w.watchSourceScan(saved.ID)
	}
	w.Refresh()
	if saved.ID != "" {
		w.OpenSource(saved.ID)
	}
}

func cleanBrowserPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.Trim(p, "/")
	if p == "." {
		return ""
	}
	return p
}

func parentBrowserPath(p string) string {
	p = cleanBrowserPath(p)
	if p == "" {
		return ""
	}
	dir := path.Dir(p)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}

// BreadcrumbSegments splits a normalized POSIX browser path into cumulative segments.
func BreadcrumbSegments(dirPath string) []struct {
	Label string
	Path  string
} {
	clean := cleanBrowserPath(dirPath)
	if clean == "" {
		return nil
	}
	parts := strings.Split(clean, "/")
	out := make([]struct {
		Label string
		Path  string
	}, 0, len(parts))
	cur := ""
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		out = append(out, struct {
			Label string
			Path  string
		}{Label: seg, Path: cur})
	}
	return out
}

func (w *WelcomeWindow) openSourceDir(sourceID, dirPath string) {
	clean := cleanBrowserPath(dirPath)
	w.browserSourceID.Set(sourceID)
	w.browserPath.Set(clean)
	w.browserError.Set("")
	if w.deps.Sources == nil {
		w.browserEntries.Set(nil)
		return
	}
	w.browserLoading.Set(true)
	entries, err := w.deps.Sources.ListDir(context.Background(), sourceID, clean)
	w.browserLoading.Set(false)
	if err != nil {
		w.browserError.Set(err.Error())
		w.browserEntries.Set(nil)
		return
	}
	w.browserEntries.Set(entries)
}

func (w *WelcomeWindow) findSource(sourceID string) (SourceItem, bool) {
	for _, src := range w.sources() {
		if src.ID == sourceID {
			return src, true
		}
	}
	return SourceItem{}, false
}

func (w *WelcomeWindow) renderSourceBrowserView(_ context.Context, sourceID string, colors func() studio.Colors) {
	scroll := w.scrollFor(SourceNavID(sourceID))
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Source Browser "+sourceID).
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(14),
		).Children(func() {
		// Top bar: source missing card OR breadcrumb + management bar
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			src, ok := w.findSource(sourceID)
			if !ok {
				studio.StudioCard("Source Missing Card", colors, s.Of(s.Padding(36, 20), s.Align(s.Center), s.Gap(8)), func() {
					ui.Text(i18n.T("welcome.browser.notFound")).Style(
						s.FontSize(13.5),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				return
			}

			// Source metadata + breadcrumb + management bar
			studio.StudioCard("Browser Breadcrumb Bar", colors, s.Padding(10, studio.CardPadX), func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
					// Breadcrumb trail
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Start), s.Gap(4)).Children(func() {
						ui.ButtonBase().
							Label("Breadcrumb Root "+src.Name).
							OnClick(func() { w.openSourceDir(src.ID, "") }).
							Style(
								s.Padding(3, 8, 3, 0),
								s.Radius(6),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(6),
								s.Cursor(s.CursorPointer),
								ui.Animate(studio.RowTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									return s.Of(
										s.TextColor(sc.TextPrimary),
										s.Hover(s.Background(sc.HoverBg)),
									)
								}),
							).Children(func() {
							sourceLayeredIcon(src.Kind, 16, nil)
							ui.Text(src.Name).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true), s.TextAlign(s.Start))
						})

						for _, seg := range BreadcrumbSegments(w.browserPath.Get()) {
							target := seg.Path
							lbl := seg.Label
							welcomeLineIcon("chevron-right", 12, 1.7, studio.SubtleIconColor)
							ui.ButtonBase().
								Label("Breadcrumb "+lbl).
								OnClick(func() { w.openSourceDir(src.ID, target) }).
								Style(
									s.Padding(3, 7),
									s.Radius(6),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										sc := colors()
										return s.Of(
											s.TextColor(sc.TextSecondary),
											s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
										)
									}),
								).Children(func() {
								ui.Text(lbl).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true), s.TextAlign(s.Start))
							})
						}
					})

					// Source actions: Edit & Remove
					ui.ButtonBase().
						Label(i18n.T("welcome.sources.editBtn")).
						OnClick(func() { w.openEditSourceModal(src) }).
						Style(studio.SecondaryBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.sources.editBtn")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
						})
					ui.ButtonBase().
						Label(i18n.T("welcome.sources.removeBtn")).
						OnClick(func() {
							if w.deps.Sources != nil {
								_ = w.deps.Sources.RemoveSource(src.ID)
							}
							w.SelectNav(NavHome)
							w.Refresh()
						}).
						Style(studio.DangerBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.sources.removeBtn")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
						})
				})
			})
		})

		// Live per-source scanning / scraping progress banner (stays mounted across ticks)
		w.renderProgressBannerSlot("Browser Scan Progress Banner", func() (string, ScanProgressView, bool) {
			src, ok := w.findSource(sourceID)
			if !ok || src.Status != SourceScanning {
				return "", ScanProgressView{}, false
			}
			return "", effectiveScanProgress(src), true
		}, colors)

		// Per-source scan error banner with Retry Scan action
		w.renderSourceErrorBannerSlot(sourceID, colors)

		// Per-source scan completion confirmation banner (auto-dismisses after ~5s)
		w.renderScanDoneBannerSlot(sourceID, colors)

		// TMDB setup hint banner (when source is not scanning and movie/TV items await metadata)
		w.renderTMDBSetupHintSlot("Browser TMDB Setup Hint", func() bool {
			src, ok := w.findSource(sourceID)
			return ok && src.Status != SourceScanning
		}, colors)

		// Directory listing card
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			src, ok := w.findSource(sourceID)
			if !ok {
				return
			}

			if errStr := w.browserError.Get(); errStr != "" {
				studio.StudioCard("Browser Error Card", colors, s.Padding(16, studio.CardPadX), func() {
					ui.Text(errStr).Style(
						s.Width(s.Fill),
						s.FontSize(12.5),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
					)
				})
				return
			}

			entries := w.browserEntries.Get()
			if len(entries) == 0 {
				studio.StudioCard("Browser Empty Card", colors, s.Of(s.Padding(40, 20), s.Align(s.Center), s.Gap(8)), func() {
					welcomeLineIcon("folder", 26, 1.5, studio.SubtleIconColor)
					ui.Text(i18n.T("welcome.browser.emptyDir")).Style(
						s.FontSize(13.5),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				return
			}

			// File list table card with Name / Type / Size / Date columns
			studio.StudioCard("Browser Entries Card", colors, s.Attr{}, func() {
				// Column header row
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, studio.CardPadX),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Gap(12),
					s.Dynamic(func() s.Attr {
						return s.Background(colors().TileSurface)
					}),
				).Children(func() {
					ui.Text(i18n.T("welcome.browser.colName")).
						Role(ui.RoleNone).
						Label("Browser Col Name").
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					ui.Text(i18n.T("welcome.browser.colType")).Style(
						s.Width(76),
						s.NoShrink(true),
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
					ui.Text(i18n.T("welcome.browser.colSize")).Style(
						s.Width(74),
						s.NoShrink(true),
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
					ui.Text(i18n.T("welcome.browser.colDate")).Style(
						s.Width(96),
						s.NoShrink(true),
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
					ui.Box().Style(s.Width(32), s.NoShrink(true))
				})

				for _, entry := range entries {
					e := entry
					w.cardDivider(colors)
					w.renderBrowserEntryRow(src, e, colors)
				}
			})
		})
	})
}

func (w *WelcomeWindow) renderSourceErrorBannerSlot(sourceID string, colors func() studio.Colors) {
	ui.Show(func() bool {
		_ = w.dataRev.Get()
		src, ok := w.findSource(sourceID)
		return ok && src.Status == SourceError && strings.TrimSpace(src.LastError) != ""
	}, func() {
		ui.Column().
			Role(ui.RoleNone).
			Label("Browser Source Error Banner").
			Style(
				s.Width(s.Fill),
				s.Radius(12),
				s.BorderWidth(studio.CardBorderWidth),
				s.Padding(10, studio.CardPadX),
				ui.Animate(studio.OverlayTransition),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Danger.Alpha(0.08)),
						s.BorderColor(sc.Danger.Alpha(0.28)),
					)
				}),
			).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(10)).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(6),
						s.Height(6),
						s.Radius(3),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.Background(colors().Danger) }),
					)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
					ui.Text(i18n.T("welcome.sources.errorTitle")).Style(
						s.FontSize(12.5),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
					)
					ui.Text(func() string {
						_ = w.dataRev.Get()
						src, ok := w.findSource(sourceID)
						if !ok {
							return ""
						}
						return strings.TrimSpace(src.LastError)
					}).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				ui.ButtonBase().
					Label(i18n.T("welcome.action.retryScan")).
					OnClick(func() { w.triggerRescanSource(sourceID) }).
					Style(
						studio.SecondaryBtnStyle(colors),
						s.Height(26),
						s.MinHeight(26),
						s.Padding(0, 10),
						s.Gap(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					welcomeLineIcon("refresh", 12, 1.75, studio.MutedIconColor)
					ui.Text(i18n.T("welcome.action.retryScan")).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
				})
			})
		})
	})
}

func (w *WelcomeWindow) renderScanDoneBannerSlot(sourceID string, colors func() studio.Colors) {
	ui.Show(func() bool {
		_ = w.dataRev.Get()
		src, ok := w.findSource(sourceID)
		if !ok || src.Status != SourceOnline {
			return false
		}
		_, hasNotice := w.scanDoneFor(sourceID)
		return hasNotice
	}, func() {
		ui.Row().
			Role(ui.RoleNone).
			Label("Browser Scan Done Banner").
			Style(
				s.Width(s.Fill),
				s.Radius(12),
				s.BorderWidth(studio.CardBorderWidth),
				s.Padding(10, studio.CardPadX),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(8),
				ui.Animate(studio.OverlayTransition),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Positive.Alpha(0.09)),
						s.BorderColor(sc.Positive.Alpha(0.28)),
					)
				}),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(6),
					s.Height(6),
					s.Radius(3),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr { return s.Background(colors().Positive) }),
				)
			ui.Text(func() string {
				_ = w.dataRev.Get()
				notice, ok := w.scanDoneFor(sourceID)
				if !ok {
					return ""
				}
				if notice.itemCount > 0 {
					return i18n.Tf("welcome.progress.scanDoneCount", map[string]any{"count": notice.itemCount})
				}
				return i18n.T("welcome.progress.scanDone")
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			ui.ButtonBase().
				Label(i18n.T("welcome.quickOpen.dismiss")).
				Tooltip(i18n.T("welcome.quickOpen.dismiss")).
				OnClick(func() { w.dismissScanDone(sourceID) }).
				Style(
					s.Width(22),
					s.Height(22),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
				).Children(func() {
				welcomeLineIcon("x", 12, 1.75, studio.SubtleIconColor)
			})
		})
	})
}

func (w *WelcomeWindow) renderBrowserEntryRow(src SourceItem, e BrowserEntry, colors func() studio.Colors) {
	icon := "video"
	typeLabel := i18n.T("welcome.browser.kindFile")
	if e.IsDir {
		icon = "folder"
		typeLabel = i18n.T("welcome.browser.kindFolder")
	} else {
		switch e.MediaKind {
		case MediaVideo, MediaMovie, MediaSeries:
			icon = "video"
			typeLabel = i18n.T("welcome.browser.kindVideo")
		case MediaAudio:
			icon = "music"
			typeLabel = i18n.T("welcome.browser.kindAudio")
		case MediaSubtitle:
			icon = "subtitles"
			typeLabel = i18n.T("welcome.browser.kindSubtitle")
		}
	}

	dateStr := "—"
	if !e.ModTime.IsZero() {
		dateStr = e.ModTime.Format("2006-01-02")
	}

	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(42),
		s.Padding(6, studio.CardPadX),
		s.Align(s.Center),
		s.Gap(12),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(colors().HoverBg))
		}),
	).Children(func() {
		ui.ButtonBase().
			Label(e.Name).
			OnClick(func() {
				if e.IsDir {
					w.openSourceDir(src.ID, e.Path)
					return
				}
				if e.PlayURL != "" {
					w.playURL(e.PlayURL)
				} else {
					w.playURL(e.Path)
				}
			}).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(studio.CardIconGap),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Browser Row Icon " + e.Name).
				Style(
					s.Width(studio.CardIconBoxSize),
					s.Height(studio.CardIconBoxSize),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				welcomeLineIcon(icon, 16, 1.65, studio.MutedIconColor)
			})
			ui.Text(e.Name).
				Role(ui.RoleNone).
				Label("Browser Row Name " + e.Name).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
			if e.IsOffline {
				ui.Badge(i18n.T("welcome.badge.offline")).Style(studio.BadgeStyle(colors, "positive"), s.Height(18), s.FontSize(10))
			} else if e.IsDownloading {
				ui.Badge(i18n.T("welcome.badge.downloading")).Style(studio.BadgeStyle(colors, "brand"), s.Height(18), s.FontSize(10))
			}
		})

		ui.Text(typeLabel).Style(
			s.Width(76),
			s.NoShrink(true),
			s.FontSize(11.5),
			s.SingleLine(true),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
		)
		sizeStr := "—"
		if !e.IsDir {
			sizeStr = formatBytes(e.Size)
		}
		ui.Text(sizeStr).Style(
			s.Width(74),
			s.NoShrink(true),
			s.FontSize(11.5),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
		)
		ui.Text(dateStr).Style(
			s.Width(96),
			s.NoShrink(true),
			s.FontSize(11.5),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
		)

		ui.Box().Style(s.Width(32), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			if !e.IsDir && src.Kind != SourceLocal && w.deps.Downloads != nil {
				switch {
				case e.IsOffline:
					ui.ButtonBase().
						Label(i18n.T("welcome.downloads.stateCompleted")+" "+e.Name).
						Tooltip(i18n.T("welcome.downloads.stateCompleted")).
						OnClick(func() { w.SelectNav(NavDownloads) }).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
						).Children(func() {
						welcomeLineIcon("check", 14, 2.0, detailPositiveIconColor)
					})
				case e.IsDownloading:
					ui.ButtonBase().
						Label(i18n.T("welcome.badge.downloading")+" "+e.Name).
						Tooltip(i18n.T("welcome.badge.downloading")).
						OnClick(func() { w.SelectNav(NavDownloads) }).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
						).Children(func() {
						welcomeLineIcon("download", 14, 1.85, detailBrandIconColor)
					})
				default:
					ui.ButtonBase().
						Label(i18n.T("welcome.browser.download")+" "+e.Name).
						Tooltip(i18n.T("welcome.browser.download")).
						OnClick(func() {
							_ = w.deps.Downloads.Enqueue(src.ID, e.Path, e.Name)
							w.Refresh()
						}).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
						).Children(func() {
						welcomeLineIcon("download", 14, 1.75, studio.MutedIconColor)
					})
				}
			}
		})
	})
}

func (w *WelcomeWindow) renderSourceModal(colors func() studio.Colors) {
	f := w.sourceForm
	studio.Dialog(w.sourceModalOpen, colors, func(panel ui.Element) {
		panel.Label("Add Source Sheet").Style(
			s.Width(540),
			s.MaxHeight(600),
		)
		// Modal Header
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(16, 20),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(10),
				s.BorderWidth(0, 0, 1, 0),
				s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
			).Children(func() {
				ui.Text(func() string {
					if f.editingID.Get() != "" {
						return i18n.T("welcome.sourceForm.editTitle")
					}
					return i18n.T("welcome.sourceForm.addTitle")
				}).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(15),
					s.FontWeight(s.Semibold),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.ButtonBase().
					Label(i18n.T("welcome.sourceForm.close")).
					OnClick(func() { w.sourceModalOpen.Set(false) }).
					Style(
						s.Width(26),
						s.Height(26),
						s.Radius(7),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
					).Children(func() {
					welcomeLineIcon("x", 14, 1.8, studio.MutedIconColor)
				})
			})

			// Scrollable Form Body
			ui.ScrollView().Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Padding(16, 20),
				s.Gap(12),
			).Children(func() {
				// Source Protocol / Type selector pills (wrapping grid)
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(6)).Children(func() {
					ui.Text(i18n.T("welcome.sourceForm.typeLabel")).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
					ui.Box().Style(
						s.Width(s.Fill),
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(92))),
						s.GapX(6),
						s.GapY(6),
					).Children(func() {
						for _, k := range AllConfigurableSourceKinds {
							kind := k
							label := sourceKindBadgeLabel(kind)
							ui.ButtonBase().
								Label("Source Type "+label).
								OnClick(func() {
									f.kind.Set(string(kind))
									f.errMsg.Set("")
									if kind == SourceS3 && strings.TrimSpace(f.region.Peek()) == "" {
										f.region.Set("auto")
									}
								}).
								Style(studio.PillBtnStyle(colors, func() bool { return f.kind.Get() == string(kind) }), s.Width(s.Fill)).
								Children(func() {
									ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
								})
						}
					})
				})

				// Display Name
				w.formInputRow(i18n.T("welcome.sourceForm.nameLabel"), i18n.T("welcome.sourceForm.namePlaceholder"), f.name, false, colors)

				// Protocol-specific fields
				ui.Dynamic(func() {
					switch SourceKind(f.kind.Get()) {
					case SourceLocal:
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(4)).Children(func() {
							ui.Text(i18n.T("welcome.sourceForm.localPath")).Style(
								s.Width(s.Fill),
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
							ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
								ui.TextInput(f.localPath).
									Label(i18n.T("welcome.sourceForm.localPath")).
									Placeholder("/Volumes/Media/Movies").
									Style(s.Grow(1), s.MinWidth(0), studio.InputStyle(colors))
								if w.deps.Actions.ChooseFolder != nil {
									ui.ButtonBase().
										Label(i18n.T("common.choose")).
										OnClick(func() {
											if p, ok := w.deps.Actions.ChooseFolder(); ok && p != "" {
												f.localPath.Set(p)
											}
										}).
										Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
										Children(func() {
											ui.Text(i18n.T("common.choose")).Style(s.FontSize(12))
										})
								}
							})
						})

					case SourceS3:
						w.formInputRow(i18n.T("welcome.sourceForm.s3Endpoint"), "https://<account>.r2.cloudflarestorage.com", f.endpoint, false, colors)
						ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.s3Bucket"), "my-media-bucket", f.bucket, false, colors)
							})
							ui.Column().Style(s.Width(130), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.s3Region"), "auto", f.region, false, colors)
							})
						})
						w.formInputRow(i18n.T("welcome.sourceForm.s3Prefix"), "movies/", f.prefix, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.s3AccessKey"), "Access Key ID", f.accessKeyID, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.s3SecretKey"), "Secret Access Key", f.secretAccessKey, true, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.s3PublicURL"), "https://cdn.example.com", f.publicBaseURL, false, colors)
						w.formSwitchRow(i18n.T("welcome.sourceForm.s3PathStyle"), f.forcePathStyle, colors)

					case SourceSMB:
						ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.host"), "192.168.1.10", f.host, false, colors)
							})
							ui.Column().Style(s.Width(100), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.port"), "445", f.port, false, colors)
							})
						})
						w.formInputRow(i18n.T("welcome.sourceForm.smbShare"), "Media", f.share, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.username"), "user", f.username, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
						w.formSwitchRow(i18n.T("welcome.sourceForm.smbGuest"), f.guest, colors)

					case SourceWebDAV:
						w.formInputRow(i18n.T("welcome.sourceForm.url"), "https://nas.local/dav", f.url, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.username"), "user", f.username, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)

					case SourceNFS:
						w.formInputRow(i18n.T("welcome.sourceForm.host"), "192.168.1.10", f.host, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.nfsExport"), "/export/media", f.exportPath, false, colors)

					case SourceSFTP:
						ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.host"), "files.example.com", f.host, false, colors)
							})
							ui.Column().Style(s.Width(100), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.port"), "22", f.port, false, colors)
							})
						})
						w.formInputRow(i18n.T("welcome.sourceForm.username"), "user", f.username, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.sftpKeyPath"), "~/.ssh/id_ed25519", f.privateKeyPath, false, colors)

					case SourceFTP:
						ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.host"), "ftp.example.com", f.host, false, colors)
							})
							ui.Column().Style(s.Width(100), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
								w.formInputRow(i18n.T("welcome.sourceForm.port"), "21", f.port, false, colors)
							})
						})
						w.formInputRow(i18n.T("welcome.sourceForm.username"), "anonymous", f.username, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
						w.formSwitchRow(i18n.T("welcome.sourceForm.ftpTLS"), f.useTLS, colors)

					case SourceJellyfin, SourceEmby:
						w.formInputRow(i18n.T("welcome.sourceForm.serverURL"), "https://media.example.com", f.url, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.userID"), "", f.userID, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.apiKey"), "API Key", f.apiKey, true, colors)

					case SourcePlex:
						w.formInputRow(i18n.T("welcome.sourceForm.serverURL"), "https://plex.example.com:32400", f.url, false, colors)
						w.formInputRow(i18n.T("welcome.sourceForm.plexToken"), "X-Plex-Token", f.token, true, colors)
					}
				})

				ui.Show(func() bool { return f.errMsg.Get() != "" }, func() {
					ui.Text(f.errMsg.Get).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
					)
				})
			})

			// Modal Footer Actions
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(12, 20),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Gap(8),
				s.BorderWidth(1, 0, 0, 0),
				s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
			).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("common.cancel")).
					OnClick(func() { w.sourceModalOpen.Set(false) }).
					Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("common.cancel")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
					})
				ui.ButtonBase().
					Label(i18n.T("welcome.sourceForm.save")).
					OnClick(func() { w.submitSourceForm() }).
					Style(studio.PrimaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.sourceForm.save")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
					})
			})
	})
}

func (w *WelcomeWindow) formInputRow(label, placeholder string, sig *ui.Signal[string], secret bool, colors func() studio.Colors) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(4)).Children(func() {
		ui.Text(label).Style(
			s.Width(s.Fill),
			s.FontSize(12),
			s.FontWeight(s.Medium),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
		)
		inp := ui.TextInput(sig).Placeholder(placeholder)
		if secret {
			inp.Password(true)
		}
		inp.Label(label).Style(s.Width(s.Fill), studio.InputStyle(colors))
	})
}

func (w *WelcomeWindow) formSwitchRow(label string, sig *ui.Signal[bool], colors func() studio.Colors) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(12), s.Padding(4, 0)).Children(func() {
		ui.Text(label).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.FontSize(12.5),
			s.FontWeight(s.Medium),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
		)
		ui.Switch(sig, "").Label(label)
	})
}
