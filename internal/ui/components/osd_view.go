package components

import (
	"image"
	"path/filepath"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// OSDPosition controls where in the player window OSDView displays.
type OSDPosition uint8

const (
	OSDTopLeft OSDPosition = iota
	OSDTopRight
	OSDBottomLeft
	OSDBottomRight
	OSDTopCenter
)

// OSDProps configures the on-screen display overlay.
type OSDProps struct {
	Message        func() model.OSDMessage
	Visible        func() bool
	Position       func() OSDPosition
	Inline         bool // When true, renders in-flow inside a parent stack (e.g. unified top-center HUD).
	TextSize       func() float32
	ContainerWidth func() float32
	UseLiquidGlass func() bool
	IOS            func() bool
	Palette        func() theme.Palette
	TopInset       func() float32
	OnRevealFile   func(path string)
	OnDeleteFile   func(path string)
	OnDismiss      func()

	// Optional PluginUI slot integration for main.osd augment & exclusive replace with fallback.
	PluginRegistry *pluginui.SlotRegistry
	SDUIStore      *pluginui.SDUISurfaceStore
	OnPluginAction func(pluginui.ActionEvent)
	PluginRevision func() uint64
	EvalContext    func() map[string]any
}

// ScreenshotOSDProps configures the ScreenshotOSDView accessory card.
type ScreenshotOSDProps struct {
	Path         string
	RGBA         []byte
	Width        int
	Height       int
	MaxWidth     float32
	Palette      func() theme.Palette
	OnRevealFile func(path string)
	OnDeleteFile func(path string)
	OnDismiss    func()
}

const (
	osdPillRadius    = float32(999)
	osdCardRadius    = float32(12)
	osdProgressH     = float32(3.5)
	osdFontScale     = float32(0.68)
	osdMinFontSize   = float32(12.5)
	osdMaxFontSize   = float32(24)
	osdDefaultRawSz  = float32(20)
	osdThumbRadius   = float32(8)
	osdThumbPreviewW = float32(220)
)

var (
	// Unified Dark Cinema Frosted Obsidian tokens — invariant across macOS Dark & Light modes
	// so video HUD toasts never flash white over playback.
	osdGlassTint       = s.RGBA(16, 16, 20, 0.78)
	osdFallbackBg      = s.RGBA(18, 18, 22, 0.84)
	osdShadow          = s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.36)}
	osdTextPrimary     = s.RGBA(255, 255, 255, 0.95)
	osdTextSecondary   = s.RGBA(255, 255, 255, 0.62)
	osdIconColor       = s.RGBA(255, 255, 255, 0.86)
	osdProgressTrack   = s.RGBA(255, 255, 255, 0.20)
	osdProgressFill    = s.RGB(255, 255, 255)
	osdThumbMatteBg    = s.RGBA(12, 12, 16, 0.90)
	osdRevealBg        = s.RGBA(255, 255, 255, 0.12)
	osdRevealHoverBg   = s.RGBA(255, 255, 255, 0.20)
	osdRevealPressedBg = s.RGBA(255, 255, 255, 0.26)
	osdDeleteBg        = s.RGBA(255, 69, 58, 0.18)
	osdDeleteHoverBg   = s.RGBA(255, 69, 58, 0.28)
	osdDeletePressedBg = s.RGBA(255, 69, 58, 0.36)
	osdDeleteText      = s.RGB(255, 105, 97) // #FF6961

	osdCardAnim = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.08}},
			ExitDuration: 140 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
			Pose:         true,
		}),
		s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(-4)),
		s.Exit(s.Opacity(0), s.Scale(0.96)),
	)
)

// OSDEffectiveFontSize scales configured raw OSD text sizes (default 20) into sleek,
// Apple-native cinema HUD proportions clamped to [12.5, 24] DIPs.
func OSDEffectiveFontSize(rawSize float32) float32 {
	if rawSize < 11 || rawSize > 48 {
		rawSize = osdDefaultRawSz
	}
	return max(osdMinFontSize, min(osdMaxFontSize, rawSize*osdFontScale))
}

// OSDIsCompact reports whether msg renders as a single-line floating stadium pill
// (no secondary detail, no progress bar, and no screenshot card accessory).
func OSDIsCompact(msg model.OSDMessage) bool {
	if msg.Detail != "" || msg.HasProgress {
		return false
	}
	if msg.Type == model.OSDScreenshot && (len(msg.ScreenshotRGBA) > 0 || msg.ScreenshotPath != "") {
		return false
	}
	return true
}

// OSDIconName maps an OSDType to a named theme icon.
func OSDIconName(t model.OSDType) string {
	switch t {
	case model.OSDPause:
		return "pause"
	case model.OSDResume:
		return "play"
	case model.OSDSeek:
		return "clock"
	case model.OSDVolume, model.OSDUnmute:
		return "volume"
	case model.OSDMute:
		return "volume-mute"
	case model.OSDSpeed:
		return "forward"
	case model.OSDCrop:
		return "crop"
	case model.OSDScreenshot:
		return "screenshot"
	case model.OSDABLoop, model.OSDFileLoop, model.OSDPlaylistLoop:
		return "loop"
	case model.OSDChapter:
		return "chapters"
	case model.OSDSubDelay, model.OSDSubScale, model.OSDSubPos, model.OSDSubVisible,
		model.OSDFindOnlineSub, model.OSDDownloadedSub, model.OSDNoSubFound:
		return "subtitles"
	case model.OSDAudioDelay:
		return "audio"
	case model.OSDAspect, model.OSDRotate, model.OSDDeinterlace, model.OSDHwdec,
		model.OSDContrast, model.OSDBrightness, model.OSDGamma, model.OSDHue, model.OSDSaturation:
		return "video"
	case model.OSDAddToPlaylist, model.OSDClearPlaylist:
		return "playlist"
	case model.OSDNetworkError:
		return "network"
	default:
		return "info"
	}
}

// OSDDisplayTitle returns a readable title for an OSD message.
func OSDDisplayTitle(msg model.OSDMessage) string {
	switch msg.Type {
	case model.OSDRecordingStarted:
		return i18n.T("osd.recordingStarted")
	case model.OSDRecordingStopped:
		return i18n.T("osd.recordingStopped")
	case model.OSDCopiedText:
		return i18n.T("osd.copiedText")
	case model.OSDShuffleOn:
		return i18n.Tf("osd.shuffle", map[string]any{"state": i18n.T("common.on")})
	case model.OSDShuffleOff:
		return i18n.Tf("osd.shuffle", map[string]any{"state": i18n.T("common.off")})
	}
	if msg.Text != "" {
		switch msg.Type {
		case model.OSDVolume:
			return i18n.Tf("osd.volume", map[string]any{"value": msg.Text})
		case model.OSDSpeed:
			return i18n.Tf("osd.speed", map[string]any{"value": msg.Text})
		case model.OSDAspect:
			return i18n.Tf("osd.aspect", map[string]any{"value": msg.Text})
		case model.OSDCrop:
			return i18n.Tf("osd.crop", map[string]any{"value": msg.Text})
		case model.OSDRotate:
			return i18n.Tf("osd.rotate", map[string]any{"value": msg.Text})
		case model.OSDAudioDelay:
			return i18n.Tf("osd.audioDelay", map[string]any{"value": msg.Text})
		case model.OSDSubDelay:
			return i18n.Tf("osd.subDelay", map[string]any{"value": msg.Text})
		case model.OSDSubScale:
			return i18n.Tf("osd.subScale", map[string]any{"value": msg.Text})
		case model.OSDSubPos:
			return i18n.Tf("osd.subPos", map[string]any{"value": msg.Text})
		case model.OSDDeinterlace:
			return i18n.Tf("osd.deinterlace", map[string]any{"state": osdSwitchState(msg.Text)})
		case model.OSDHwdec:
			return i18n.Tf("osd.hwdec", map[string]any{"state": osdSwitchState(msg.Text)})
		case model.OSDSubVisible:
			return i18n.Tf("osd.subVisible", map[string]any{"state": osdSwitchState(msg.Text)})
		case model.OSDFileLoop:
			return i18n.Tf("osd.fileLoopState", map[string]any{"state": osdSwitchState(msg.Text)})
		case model.OSDPlaylistLoop:
			return i18n.Tf("osd.playlistLoopState", map[string]any{"state": osdSwitchState(msg.Text)})
		case model.OSDContrast:
			return i18n.Tf("osd.contrast", map[string]any{"value": msg.Text})
		case model.OSDBrightness:
			return i18n.Tf("osd.brightness", map[string]any{"value": msg.Text})
		case model.OSDGamma:
			return i18n.Tf("osd.gamma", map[string]any{"value": msg.Text})
		case model.OSDHue:
			return i18n.Tf("osd.hue", map[string]any{"value": msg.Text})
		case model.OSDSaturation:
			return i18n.Tf("osd.saturation", map[string]any{"value": msg.Text})
		case model.OSDTrack:
			if msg.Text == "no" {
				return i18n.T("osd.trackOff")
			}
			return i18n.Tf("player.trackNumber", map[string]any{"id": msg.Text})
		case model.OSDChapter:
			if index, err := strconv.Atoi(msg.Text); err == nil {
				return i18n.Tf("osd.chapter", map[string]any{"number": index + 1})
			}
		case model.OSDAddToPlaylist:
			if count, err := strconv.Atoi(msg.Text); err == nil {
				return i18n.Tf("osd.playlistAdded", map[string]any{"count": count})
			}
		case model.OSDDownloadedSub:
			return i18n.Tf("osd.downloadedSubtitle", map[string]any{"name": msg.Text})
		case model.OSDNetworkError:
			return i18n.Tf("osd.networkError", map[string]any{"error": msg.Text})
		}
		return msg.Text
	}
	switch msg.Type {
	case model.OSDPause:
		return i18n.T("osd.pause")
	case model.OSDResume:
		return i18n.T("osd.resume")
	case model.OSDMute:
		return i18n.T("osd.muted")
	case model.OSDUnmute:
		return i18n.T("osd.unmuted")
	case model.OSDScreenshot:
		return i18n.T("osd.screenshotCaptured")
	case model.OSDABLoop:
		return i18n.T("osd.abLoop")
	case model.OSDFileLoop:
		return i18n.T("osd.fileLoop")
	case model.OSDPlaylistLoop:
		return i18n.T("osd.playlistLoop")
	case model.OSDClearPlaylist:
		return i18n.T("osd.playlistCleared")
	case model.OSDNoSubFound:
		return i18n.T("osd.noSubFound")
	case model.OSDFindOnlineSub:
		return i18n.T("osd.findOnlineSub")
	default:
		return string(msg.Type)
	}
}

func osdSwitchState(value string) string {
	switch value {
	case "true", "yes", "on":
		return i18n.T("common.on")
	case "false", "no", "off":
		return i18n.T("common.off")
	case "auto":
		return i18n.T("enum.hardwareDecoder.auto")
	default:
		return value
	}
}

func rgbaToBitmap(rgba []byte, w, h int) *ui.Bitmap {
	if w <= 0 || h <= 0 {
		return nil
	}
	expected := w * h * 4
	if len(rgba) < expected {
		return nil
	}
	pix := make([]byte, expected)
	copy(pix, rgba[:expected])
	return ui.NewBitmap(&image.RGBA{
		Pix:    pix,
		Stride: w * 4,
		Rect:   image.Rect(0, 0, w, h),
	})
}

// ScreenshotOSDView renders a screenshot thumbnail preview card with click-to-reveal
// and Reveal / Delete action buttons in BeePlayer's Dark Cinema style.
func ScreenshotOSDView(props ScreenshotOSDProps) ui.Element {
	bmp := rgbaToBitmap(props.RGBA, props.Width, props.Height)
	previewW := osdThumbPreviewW
	if props.MaxWidth > 0 && props.MaxWidth < previewW {
		previewW = max(float32(120), props.MaxWidth)
	}
	previewH := float32(124)
	if props.Width > 0 && props.Height > 0 {
		aspect := float32(props.Height) / float32(props.Width)
		previewH = max(72, min(160, previewW*aspect))
	}

	return ui.Column().
		Style(s.Of(s.Gap(8), s.MarginTop(2))).
		Children(func() {
			if bmp != nil {
				thumb := ui.Box().
					Label(i18n.T("osd.revealScreenshot")).
					Style(s.Of(
						s.Width(previewW),
						s.Height(previewH),
						s.Radius(osdThumbRadius),
						s.Overflow(s.Clip),
						s.Background(osdThumbMatteBg),
						s.Cursor(s.CursorPointer),
					)).
					OnClick(func() {
						if props.Path != "" && props.OnRevealFile != nil {
							props.OnRevealFile(props.Path)
						}
						if props.OnDismiss != nil {
							props.OnDismiss()
						}
					})
				thumb.Children(func() {
					ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}

			if props.Path != "" {
				ui.Text(filepath.Base(props.Path)).Style(s.Of(
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.TextColor(osdTextPrimary),
					s.MaxWidth(previewW),
					s.SingleLine(true),
				))

				ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("osd.revealInFileManager")).
						Style(s.Of(
							s.Padding(4, 10),
							s.Radius(6),
							s.Background(osdRevealBg),
							s.Hover(s.Background(osdRevealHoverBg)),
							s.Pressed(s.Background(osdRevealPressedBg)),
							s.TextColor(osdTextPrimary),
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.Cursor(s.CursorPointer),
						)).
						OnClick(func() {
							if props.OnRevealFile != nil {
								props.OnRevealFile(props.Path)
							}
							if props.OnDismiss != nil {
								props.OnDismiss()
							}
						}).
						Children(func() {
							ui.Text(i18n.T("common.reveal"))
						})

					if props.OnDeleteFile != nil {
						ui.ButtonBase().
							Label(i18n.T("osd.deleteScreenshot")).
							Style(s.Of(
								s.Padding(4, 10),
								s.Radius(6),
								s.Background(osdDeleteBg),
								s.Hover(s.Background(osdDeleteHoverBg)),
								s.Pressed(s.Background(osdDeletePressedBg)),
								s.TextColor(osdDeleteText),
								s.FontSize(11.5),
								s.FontWeight(s.Medium),
								s.Cursor(s.CursorPointer),
							)).
							OnClick(func() {
								props.OnDeleteFile(props.Path)
								if props.OnDismiss != nil {
									props.OnDismiss()
								}
							}).
							Children(func() {
								ui.Text(i18n.T("common.delete"))
							})
					}
				})
			}
		})
}

// OSDView renders the floating Dark Cinema Liquid Glass / frosted obsidian notification
// pill or card supporting icons, text, slim cinema progress bars, and screenshot previews.
func OSDView(props OSDProps) {
	getMsg := func() model.OSDMessage {
		if props.Message != nil {
			return props.Message()
		}
		return model.OSDMessage{}
	}
	getVisible := func() bool {
		if props.Visible != nil {
			return props.Visible()
		}
		return false
	}
	getPos := func() OSDPosition {
		if props.Position != nil {
			return props.Position()
		}
		return OSDTopLeft
	}
	getTextSize := func() float32 {
		if props.TextSize != nil {
			return OSDEffectiveFontSize(props.TextSize())
		}
		return OSDEffectiveFontSize(osdDefaultRawSz)
	}
	getTopInset := func() float32 {
		if props.TopInset != nil {
			return max(12, props.TopInset())
		}
		return 52
	}
	viewSize := ui.Current().Size()
	getContainerW := func() float32 {
		if props.ContainerWidth != nil {
			if cw := props.ContainerWidth(); cw > 0 {
				return cw
			}
		}
		return viewSize.Get().Width
	}
	resolveMaxCardW := func(capW float32) float32 {
		if cw := getContainerW(); cw > 0 {
			avail := max(float32(120), cw-32)
			if avail < capW {
				return avail
			}
		}
		return capW
	}

	ui.Show(getVisible, func() {
		mountPositioned := func(content func(inline bool)) {
			if props.Inline {
				content(true)
				return
			}
			if getPos() == OSDTopCenter {
				ui.Box().
					PassThrough(true).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Position(s.Absolute),
							s.Top(getTopInset()),
							s.Left(16),
							s.Right(16),
							s.Align(s.Center),
						)
					})).
					Children(func() {
						content(true)
					})
				return
			}
			content(false)
		}

		renderBuiltinOSD := func(augments []pluginui.SlotMutation) {
			isInteractive := func() bool {
				msg := getMsg()
				return msg.Type == model.OSDScreenshot && msg.ScreenshotPath != ""
			}

			mountPositioned(func(inFlow bool) {
				card := ui.Column().
					Label("OSD Toast").
					IgnoreInput(func() bool { return !isInteractive() }).
					Style(osdCardAnim).
					Style(s.Dynamic(func() s.Attr {
						pos := getPos()
						topInset := getTopInset()
						compact := OSDIsCompact(getMsg()) && len(augments) == 0

						radius := osdCardRadius
						padV, padH := float32(9), float32(13)
						gap := float32(6)
						if compact {
							radius = osdPillRadius
							padV, padH = 7, 13
							gap = 7
						}

						attrs := []s.Attr{
							s.Padding(padV, padH),
							s.Radius(radius),
							s.MinWidth(0),
							s.MaxWidth(resolveMaxCardW(340)),
							s.Overflow(s.Clip),
							s.Gap(gap),
						}
						if !inFlow {
							attrs = append(attrs, s.Position(s.Absolute))
							switch pos {
							case OSDTopRight:
								attrs = append(attrs, s.Top(topInset), s.Right(16))
							case OSDBottomLeft:
								attrs = append(attrs, s.Bottom(24), s.Left(16))
							case OSDBottomRight:
								attrs = append(attrs, s.Bottom(24), s.Right(16))
							default:
								attrs = append(attrs, s.Top(topInset), s.Left(16))
							}
						}
						return s.Of(attrs...)
					}))

				ApplyCinemaGlassSurface(card, CinemaSurfaceOptions{
					Kind: CinemaSurfaceHUD,
					RadiusFunc: func() float32 {
						if OSDIsCompact(getMsg()) && len(augments) == 0 {
							return osdPillRadius
						}
						return osdCardRadius
					},
					UseLiquidGlass: props.UseLiquidGlass,
					IOS:            props.IOS,
					Tint:           osdGlassTint,
					FallbackBg:     osdFallbackBg,
					Shadow:         &osdShadow,
				})

				ui.Effect(func() {
					_ = OSDIsCompact(getMsg())
					card.Repaint()
				})

				card.Children(func() {
					// Icon + Primary Title
					ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(7), s.MinWidth(0))).Children(func() {
						ui.Icon(func() *ui.SVG {
							return theme.Icon(OSDIconName(getMsg().Type))
						}).Style(s.Dynamic(func() s.Attr {
							isz := max(14, min(24, getTextSize()*1.08))
							return s.Of(
								s.Width(isz),
								s.Height(isz),
								s.TextColor(osdIconColor),
								s.NoShrink(true),
							)
						}))

						ui.Text(func() string {
							return OSDDisplayTitle(getMsg())
						}).Style(s.Dynamic(func() s.Attr {
							return s.Of(
								s.Shrink(1),
								s.MinWidth(0),
								s.FontSize(getTextSize()),
								s.FontWeight(s.Semibold),
								s.FontFeatures("tnum"),
								s.TextColor(osdTextPrimary),
								s.SingleLine(true),
								s.Ellipsis("…"),
							)
						}))
					})

					// Secondary detail text
					ui.Show(func() bool { return getMsg().Detail != "" }, func() {
						ui.Text(func() string { return getMsg().Detail }).Style(s.Dynamic(func() s.Attr {
							sz := max(11, min(16, getTextSize()*0.84))
							return s.Of(
								s.MinWidth(0),
								s.FontSize(sz),
								s.FontFeatures("tnum"),
								s.TextColor(osdTextSecondary),
								s.SingleLine(true),
								s.Ellipsis("…"),
							)
						}))
					})

					// Slim cinema progress bar when HasProgress is true
					ui.Show(func() bool { return getMsg().HasProgress }, func() {
						var bar ui.Element
						bar = ui.Box().
							Label("OSD Progress Bar").
							Style(s.Dynamic(func() s.Attr {
								minW := min(float32(160), max(float32(80), resolveMaxCardW(340)-26))
								return s.Of(s.Width(s.Fill), s.MinWidth(minW), s.Height(osdProgressH), s.MarginTop(2))
							})).
							Draw(func(p *ui.Painter, r ui.Rect) {
								if r.W <= 0 || r.H <= 0 {
									return
								}
								prog := ui.Untrack(func() float64 { return getMsg().Progress })
								prog = max(0, min(1, prog))
								rad := r.H / 2
								p.Fill(r, osdProgressTrack, rad)
								if prog > 0 {
									fillW := max(r.H, r.W*float32(prog))
									if fillW > r.W {
										fillW = r.W
									}
									p.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, osdProgressFill, rad)
								}
							})
						ui.Effect(func() {
							_ = getMsg().Progress
							bar.Repaint()
						})
					})

					// Plugin augmentations on main.osd
					if len(augments) > 0 {
						ui.Row().Label("OSD Plugin Augments").Style(s.Of(s.Align(s.Center), s.Gap(6), s.Wrap(true))).Children(func() {
							for _, aug := range augments {
								if aug.Surface.Mode == pluginui.SurfaceModeSDUI && props.SDUIStore != nil {
									sid := aug.Surface.SurfaceID
									if sid == "" {
										sid = aug.ID
									}
									if surf, ok := props.SDUIStore.Get(aug.PluginID, sid); ok {
										pluginui.RenderSDUI(surf, pluginui.RenderContext{
											VisualStyle:   pluginui.SurfaceStyleCinema,
											CinemaPalette: props.Palette,
											OnAction:      props.OnPluginAction,
										})
										continue
									}
								}
								badgeText := aug.Surface.Badge
								if badgeText == "" {
									badgeText = aug.Surface.Title
								}
								if badgeText != "" {
									ui.Box().Style(s.Of(
										s.Padding(2, 7),
										s.Radius(999),
										s.Background(s.RGBA(255, 255, 255, 0.14)),
									)).Children(func() {
										ui.Text(badgeText).Style(s.Of(
											s.FontSize(10.5),
											s.FontWeight(s.Medium),
											s.TextColor(osdTextPrimary),
											s.SingleLine(true),
										))
									})
								}
							}
						})
					}

					// Screenshot preview accessory
					ui.Show(func() bool {
						msg := getMsg()
						return msg.Type == model.OSDScreenshot && (len(msg.ScreenshotRGBA) > 0 || msg.ScreenshotPath != "")
					}, func() {
						ui.Dynamic(func() {
							msg := getMsg()
							ScreenshotOSDView(ScreenshotOSDProps{
								Path:         msg.ScreenshotPath,
								RGBA:         msg.ScreenshotRGBA,
								Width:        msg.ScreenshotW,
								Height:       msg.ScreenshotH,
								MaxWidth:     resolveMaxCardW(340) - 26,
								Palette:      props.Palette,
								OnRevealFile: props.OnRevealFile,
								OnDeleteFile: props.OnDeleteFile,
								OnDismiss:    props.OnDismiss,
							})
						})
					})
				})
			})
		}

		if props.PluginRegistry == nil {
			renderBuiltinOSD(nil)
			return
		}

		faultRev := ui.NewSignal(0)
		ctx := ui.Current()
		ui.Dynamic(func() {
			if props.PluginRevision != nil {
				_ = props.PluginRevision()
			}
			_ = faultRev.Get()
			var evalCtx map[string]any
			if props.EvalContext != nil {
				evalCtx = props.EvalContext()
			}
			resolved := props.PluginRegistry.ResolveSlot(pluginui.SlotMainOSD, nil, evalCtx)
			if resolved.ReplacedBy != nil && props.SDUIStore != nil {
				rep := *resolved.ReplacedBy
				surfID := rep.Surface.SurfaceID
				if surfID == "" {
					surfID = rep.ID
				}
				if surf, ok := props.SDUIStore.Get(rep.PluginID, surfID); ok {
					_ = surf.VersionSignal().Get()
					tree := surf.Tree()
					if tree != nil && surf.Snapshot().LastError == "" {
						failed := false
						rctx := pluginui.RenderContext{
							VisualStyle:   pluginui.SurfaceStyleCinema,
							CinemaPalette: props.Palette,
							OnAction:      props.OnPluginAction,
							OnError: func(err error, _, _ string) {
								failed = true
								surf.RecordError(err)
								if ctx != nil {
									ctx.Post(func() { faultRev.Update(func(v int) int { return v + 1 }) })
								}
							},
						}
						mountPositioned(func(inFlow bool) {
							ui.Box().
								Label("Plugin OSD Surface").
								Style(s.Dynamic(func() s.Attr {
									pos := getPos()
									topInset := getTopInset()
									attrs := []s.Attr{s.MaxWidth(resolveMaxCardW(360)), s.Overflow(s.Clip)}
									if !inFlow {
										attrs = append(attrs, s.Position(s.Absolute))
										switch pos {
										case OSDTopRight:
											attrs = append(attrs, s.Top(topInset), s.Right(16))
										case OSDBottomLeft:
											attrs = append(attrs, s.Bottom(24), s.Left(16))
										case OSDBottomRight:
											attrs = append(attrs, s.Bottom(24), s.Right(16))
										default:
											attrs = append(attrs, s.Top(topInset), s.Left(16))
										}
									}
									return s.Of(attrs...)
								})).
								Children(func() {
									pluginui.RenderSDUINode(surf.PluginID, surf.SurfaceID, tree, rctx)
								})
						})
						if failed {
							renderBuiltinOSD(resolved.SlotAugments)
						}
						return
					}
				}
			}
			renderBuiltinOSD(resolved.SlotAugments)
		})
	})
}
