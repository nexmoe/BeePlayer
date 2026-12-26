package miniplayer

import (
	"bytes"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	DefaultWidth      = 320
	BaseHeight        = 92
	VideoHeight       = 220
	VolumeStripHeight = 38
	PlaylistHeight    = 260

	miniIconStrokeWidth = 1.75
)

// Unified Dark Cinema surface tokens matching MainWindow, Popovers, and Right Sidebar.
// Music Mode stays sleek dark obsidian in both macOS Light Mode and Dark Mode.
var (
	miniWindowBg           = s.RGB(20, 20, 22)           // #141416
	miniMediaStageBg       = s.RGB(0, 0, 0)              // #000000
	miniDeckBg             = s.RGB(20, 20, 22)           // #141416
	miniVolumeStripBg      = s.RGB(24, 24, 27)           // #18181B
	miniPlaylistBg         = s.RGB(18, 18, 20)           // #121214
	miniHairline           = s.RGBA(255, 255, 255, 0.08) // 1px subtle divider
	miniTextPrimary        = s.RGBA(255, 255, 255, 0.94)
	miniTextTitle          = s.RGBA(255, 255, 255, 0.92)
	miniTextSecondary      = s.RGBA(255, 255, 255, 0.58)
	miniTextArtist         = s.RGBA(255, 255, 255, 0.52)
	miniTextTime           = s.RGBA(255, 255, 255, 0.55)
	miniTextDot            = s.RGBA(255, 255, 255, 0.30)
	miniIconRest           = s.RGBA(255, 255, 255, 0.78)
	miniIconBright         = s.RGBA(255, 255, 255, 0.96)
	miniAccent             = theme.BrandBlue // #5393FF Kubai Brand Blue
	miniOverlayPillBg      = s.RGBA(16, 16, 18, 0.72)
	miniOverlayPillBorder  = s.RGBA(255, 255, 255, 0.16)
	miniOverlayPillHoverBg = s.RGBA(16, 16, 18, 0.86)
	miniPinActiveBg        = theme.BrandBlue.Alpha(0.22)
	miniPinActiveBorder    = theme.BrandBlue.Alpha(0.48)
	miniPlayBtnBg          = s.RGBA(255, 255, 255, 0.13)
	miniPlayBtnHoverBg     = s.RGBA(255, 255, 255, 0.22)
	miniPlayBtnPressBg     = s.RGBA(255, 255, 255, 0.28)
	miniPlayBtnBorder      = s.RGBA(255, 255, 255, 0.10)
	miniToggleActiveBg     = s.RGBA(255, 255, 255, 0.12)
	miniHoverWash          = s.RGBA(255, 255, 255, 0.10)
	miniPressWash          = s.RGBA(255, 255, 255, 0.16)
	miniTrackBg            = s.RGBA(255, 255, 255, 0.20)
	miniTrackFill          = s.RGB(255, 255, 255)

	miniOverlayFadeTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true},
		Opacity:   true,
	}
	miniBtnTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
		Opacity:   true,
	}
	miniOverlayTopScrim = ui.LinearGradient{
		From:  s.RGBA(0, 0, 0, 0.48),
		To:    s.RGBA(0, 0, 0, 0),
		Angle: 180,
	}

	miniIconMu    sync.RWMutex
	miniIconCache = map[string]*ui.SVG{}
	miniIconCtors = map[string]func() *line.Icon{
		"close":       line.X,
		"expand":      line.Maximize,
		"pin":         line.Pin,
		"play":        line.Play,
		"pause":       line.Pause,
		"prev":        line.SkipBack,
		"next":        line.SkipForward,
		"volume":      line.Volume2,
		"volume-low":  line.Volume1,
		"volume-mute": line.VolumeX,
		"video":       line.Film,
		"playlist":    line.Playlist,
		"music":       line.Music,
	}
)

func miniIcon(name string) *ui.SVG {
	miniIconMu.RLock()
	if svg, ok := miniIconCache[name]; ok {
		miniIconMu.RUnlock()
		return svg
	}
	miniIconMu.RUnlock()

	ctor, ok := miniIconCtors[name]
	if !ok {
		return theme.Icon(name)
	}
	parsed := ctor().SVG(line.Options{
		Variant:     line.Outline,
		StrokeWidth: miniIconStrokeWidth,
	}, false)

	miniIconMu.Lock()
	miniIconCache[name] = parsed
	miniIconMu.Unlock()
	return parsed
}

func miniVolumeIconName(vol float64, muted bool) string {
	if muted || vol <= 0 {
		return "volume-mute"
	}
	if vol < 50 {
		return "volume-low"
	}
	return "volume"
}

func formatMiniTime(sec float64, includeHours bool) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
		sec = 0
	}
	total := int64(math.Floor(sec))
	h := total / 3600
	m := (total % 3600) / 60
	sc := total % 60
	if includeHours || h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sc)
	}
	return fmt.Sprintf("%d:%02d", m, sc)
}

// MiniPlayerWindow implements BeePlayer's Dark Cinema Music Mode mini-player window.
// It shares the exact *ui.VideoPlayer from player.Core for zero-interruption transitions.
type MiniPlayerWindow struct {
	core    *player.Core
	cfg     *config.Store
	actions beeui.AppActions

	mu  sync.Mutex
	win *mygo.Window

	// Reactive UI state signals.
	snap              *ui.Signal[player.Snapshot]
	isVideoVisible    *ui.Signal[bool]
	isPlaylistVisible *ui.Signal[bool]
	isHovered         *ui.Signal[bool]
	showVolumeBar     *ui.Signal[bool]
	showRemainingTime *ui.Signal[bool]
	alwaysOnTop       *ui.Signal[bool]
	themePref         *ui.Signal[config.Theme]
	useLiquidGlass    *ui.Signal[bool]

	// Cached decoded album artwork bitmap.
	artBytes   []byte
	artworkSig *ui.Signal[ui.ImageSource]

	// Each signal keeps its latest update until the mounted view can apply it.
	postMu  sync.Mutex
	postCtx *ui.Context
	pending map[any]func()

	// Optional PluginUI subsystems (safe when nil).
	pluginUIMu     sync.RWMutex
	pluginReg      *pluginui.SlotRegistry
	pluginSDUI     *pluginui.SDUISurfaceStore
	onPluginAction func(pluginui.ActionEvent)
	pluginRegUnsub func()
	pluginUISig    *ui.Signal[uint64]
	pluginRegRev   *ui.Signal[uint64]

	cleanups []func()
	closed   bool
}

// New constructs a MiniPlayerWindow controller for core.
func New(core *player.Core, cfg *config.Store, actions beeui.AppActions) *MiniPlayerWindow {
	var initial player.Snapshot
	if core != nil && core.Info != nil {
		initial = core.Info.Snapshot()
	}
	videoVisible, playlistVisible := true, false
	remainingTime, alwaysOnTop := false, false
	themePref, liquidGlass := config.ThemeDark, true
	if cfg != nil {
		videoVisible = cfg.Bool(config.KeyMusicModeShowAlbumArt)
		playlistVisible = cfg.Bool(config.KeyMusicModeShowPlaylist)
		remainingTime = cfg.Bool(config.KeyShowRemainingTime)
		alwaysOnTop = cfg.Bool(config.KeyAlwaysFloatOnTop)
		themePref = config.Theme(cfg.Int(config.KeyThemeMaterial))
		liquidGlass = cfg.Bool(config.KeyUseLiquidGlassOSC)
	}

	m := &MiniPlayerWindow{
		core:              core,
		cfg:               cfg,
		actions:           actions,
		snap:              ui.NewSignalFunc(initial, nil),
		isVideoVisible:    ui.NewSignal(videoVisible),
		isPlaylistVisible: ui.NewSignal(playlistVisible),
		isHovered:         ui.NewSignal(false),
		showVolumeBar:     ui.NewSignal(false),
		showRemainingTime: ui.NewSignal(remainingTime),
		alwaysOnTop:       ui.NewSignal(alwaysOnTop),
		themePref:         ui.NewSignal(themePref),
		useLiquidGlass:    ui.NewSignal(liquidGlass),
		artBytes:          initial.Artwork,
		artworkSig:        ui.NewSignal(decodeArtwork(initial.Artwork)),
		pluginUISig:       ui.NewSignal[uint64](0),
		pluginRegRev:      ui.NewSignal[uint64](0),
	}

	if cfg != nil {
		sub := func(key config.Key, signal any, fn func()) {
			off := cfg.Subscribe(key, func(config.Key, any) { m.dispatch(signal, fn) })
			m.cleanups = append(m.cleanups, off)
		}
		sub(config.KeyThemeMaterial, m.themePref, func() {
			m.themePref.Set(config.Theme(cfg.Int(config.KeyThemeMaterial)))
		})
		sub(config.KeyUseLiquidGlassOSC, m.useLiquidGlass, func() {
			m.useLiquidGlass.Set(cfg.Bool(config.KeyUseLiquidGlassOSC))
		})
		sub(config.KeyAlwaysFloatOnTop, m.alwaysOnTop, func() {
			v := cfg.Bool(config.KeyAlwaysFloatOnTop)
			m.alwaysOnTop.Set(v)
			m.applyAlwaysOnTop(v)
		})
	}

	if core != nil && core.Info != nil {
		refresh := func() {
			m.dispatch(m.snap, func() {
				next := core.Info.Snapshot()
				m.snap.Set(next)
				if !bytes.Equal(m.artBytes, next.Artwork) {
					m.artBytes = next.Artwork
					m.artworkSig.Set(decodeArtwork(next.Artwork))
				}
			})
		}
		m.cleanups = append(m.cleanups, core.Info.OnChange(refresh))
		refresh()
	}

	return m
}

func (m *MiniPlayerWindow) dispatch(signal any, fn func()) {
	m.postMu.Lock()
	schedule := len(m.pending) == 0
	if m.pending == nil {
		m.pending = make(map[any]func())
	}
	m.pending[signal] = fn
	ctx := m.postCtx
	m.postMu.Unlock()
	if schedule && ctx != nil {
		ctx.Post(func() { m.applyPending(ctx) })
	}
}

func (m *MiniPlayerWindow) applyPending(ctx *ui.Context) {
	m.postMu.Lock()
	if m.postCtx != ctx {
		m.postMu.Unlock()
		return
	}
	pending := m.pending
	m.pending = nil
	m.postMu.Unlock()
	for _, fn := range pending {
		fn()
	}
}

func decodeArtwork(raw []byte) ui.ImageSource {
	if len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}

// TargetHeight computes the desired window height based on visible video, volume, and playlist drawers.
func (m *MiniPlayerWindow) TargetHeight() int {
	h := BaseHeight
	if m.isVideoVisible.Peek() {
		h += VideoHeight
	}
	if m.showVolumeBar.Peek() {
		h += VolumeStripHeight
	}
	if m.isPlaylistVisible.Peek() {
		h += PlaylistHeight
	}
	return h
}

func (m *MiniPlayerWindow) activeVideoAspect() float64 {
	sn := m.snap.Peek()
	if sn.IsAudioOnly == model.MediaIsAudio {
		return 0
	}
	if vw, vh := sn.VideoDisplaySize(); vw > 0 && vh > 0 {
		return float64(vw) / float64(vh)
	}
	if sn.VideoAspect > 0 && !math.IsNaN(sn.VideoAspect) && !math.IsInf(sn.VideoAspect, 0) {
		return sn.VideoAspect
	}
	return 0
}

func (m *MiniPlayerWindow) targetHeightForWidth(width int) int {
	h := BaseHeight
	if m.showVolumeBar.Peek() {
		h += VolumeStripHeight
	}
	videoVisible := m.isVideoVisible.Peek()
	playlistVisible := m.isPlaylistVisible.Peek()
	if videoVisible && !playlistVisible {
		videoH := VideoHeight
		if aspect := m.activeVideoAspect(); aspect > 0 && width > 0 {
			videoH = int(math.Round(float64(width) / aspect))
			if videoH < 160 {
				videoH = 160
			} else if videoH > 420 {
				videoH = 420
			}
		}
		h += videoH
		return h
	}
	if videoVisible {
		h += VideoHeight
	}
	if playlistVisible {
		h += PlaylistHeight
	}
	return h
}

// Show creates (if needed) and focuses the MiniPlayer window.
func (m *MiniPlayerWindow) Show() *mygo.Window {
	m.mu.Lock()
	if m.win != nil && !m.win.IsDestroyed() {
		w := m.win
		m.mu.Unlock()
		w.Show()
		w.Focus()
		return w
	}
	h := m.targetHeightForWidth(DefaultWidth)
	onTop := m.alwaysOnTop.Peek()
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:             i18n.T("mini.windowTitle"),
		Width:             DefaultWidth,
		Height:            h,
		MinWidth:          DefaultWidth,
		MinHeight:         BaseHeight,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		AlwaysOnTop:       onTop,
		CornerRadius:      14,
		StateKey:          "beeplayer.miniplayer",
		Content:           ui.View(m.View),
	})
	m.win = w
	m.mu.Unlock()

	m.syncWindowHeight()

	if m.core != nil && m.core.Info != nil {
		m.core.Info.Update(func(sn *player.Snapshot) { sn.InMiniPlayer = true })
	}

	w.OnClosed(func() {
		m.mu.Lock()
		if m.win == w {
			m.win = nil
		}
		m.mu.Unlock()
		if m.core != nil && m.core.Info != nil {
			m.core.Info.Update(func(sn *player.Snapshot) { sn.InMiniPlayer = false })
		}
	})
	return w
}

// SetPluginUI attaches optional PluginUI subsystems to MiniPlayerWindow.
// Safe when any or all arguments are nil.
func (m *MiniPlayerWindow) SetPluginUI(
	reg *pluginui.SlotRegistry,
	sdui *pluginui.SDUISurfaceStore,
	onAction func(pluginui.ActionEvent),
) {
	m.pluginUIMu.Lock()
	oldUnsub := m.pluginRegUnsub
	m.pluginRegUnsub = nil
	m.pluginReg = reg
	m.pluginSDUI = sdui
	m.onPluginAction = onAction
	if reg != nil {
		m.pluginRegUnsub = reg.Subscribe(func() {
			rev := reg.Revision()
			m.dispatch(m.pluginRegRev, func() {
				m.pluginRegRev.Set(rev)
			})
		})
	}
	m.pluginUIMu.Unlock()

	if oldUnsub != nil {
		oldUnsub()
	}

	var initRev uint64
	if reg != nil {
		initRev = reg.Revision()
	}
	m.dispatch(m.pluginUISig, func() {
		m.pluginRegRev.Set(initRev)
		m.pluginUISig.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (m *MiniPlayerWindow) pluginUIDeps() (*pluginui.SlotRegistry, *pluginui.SDUISurfaceStore, func(pluginui.ActionEvent)) {
	m.pluginUIMu.RLock()
	defer m.pluginUIMu.RUnlock()
	return m.pluginReg, m.pluginSDUI, m.onPluginAction
}

func (m *MiniPlayerWindow) dispatchPluginAction(mut pluginui.SlotMutation, slotID string) {
	_, _, onAction := m.pluginUIDeps()
	if onAction == nil {
		return
	}
	action := mut.Surface.Action
	if action == "" {
		action = mut.ID
	}
	onAction(pluginui.ActionEvent{
		PluginID:  mut.PluginID,
		SurfaceID: mut.Surface.SurfaceID,
		Action:    action,
		Payload: map[string]any{
			"slot":       slotID,
			"mutationId": mut.ID,
		},
	})
}

func resolveMiniPluginIcon(name string) *ui.SVG {
	name = strings.TrimSpace(name)
	if name == "" {
		return theme.Icon("plugins")
	}
	if _, ok := miniIconCtors[name]; ok {
		return miniIcon(name)
	}
	if theme.HasIcon(name) {
		return theme.Icon(name)
	}
	return theme.Icon("plugins")
}

// Close closes the MiniPlayer window and cleans up subscriptions.
func (m *MiniPlayerWindow) Close() {
	m.pluginUIMu.Lock()
	unsub := m.pluginRegUnsub
	m.pluginRegUnsub = nil
	m.pluginUIMu.Unlock()
	if unsub != nil {
		unsub()
	}

	m.mu.Lock()
	w := m.win
	m.win = nil
	if !m.closed {
		m.closed = true
		for _, off := range m.cleanups {
			if off != nil {
				off()
			}
		}
		m.cleanups = nil
	}
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
	}
}

// Window returns the underlying *mygo.Window if currently open.
func (m *MiniPlayerWindow) Window() *mygo.Window {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.win
}

// IsOpen reports whether the MiniPlayer window is currently created and alive.
func (m *MiniPlayerWindow) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.win != nil && !m.win.IsDestroyed()
}

// UpdateTitle updates the native MiniPlayer window title to match the active locale.
func (m *MiniPlayerWindow) UpdateTitle() {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.SetTitle(i18n.T("mini.windowTitle"))
	}
}

// IsVideoVisible reports whether the video/album artwork area is visible.
func (m *MiniPlayerWindow) IsVideoVisible() bool { return m.isVideoVisible.Peek() }

// SetVideoVisible toggles the video/album artwork section and persists preference.
func (m *MiniPlayerWindow) SetVideoVisible(visible bool) {
	m.isVideoVisible.Set(visible)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyMusicModeShowAlbumArt, visible)
	}
	m.syncWindowHeight()
}

// ToggleVideo flips video/artwork visibility.
func (m *MiniPlayerWindow) ToggleVideo() {
	m.SetVideoVisible(!m.isVideoVisible.Peek())
}

// IsPlaylistVisible reports whether the expandable playlist drawer is open.
func (m *MiniPlayerWindow) IsPlaylistVisible() bool { return m.isPlaylistVisible.Peek() }

// SetPlaylistVisible toggles the expandable playlist drawer and persists preference.
func (m *MiniPlayerWindow) SetPlaylistVisible(visible bool) {
	m.isPlaylistVisible.Set(visible)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyMusicModeShowPlaylist, visible)
	}
	m.syncWindowHeight()
}

// TogglePlaylist flips playlist drawer visibility.
func (m *MiniPlayerWindow) TogglePlaylist() {
	m.SetPlaylistVisible(!m.isPlaylistVisible.Peek())
}

// IsHovered reports whether pointer hover controls are currently shown.
func (m *MiniPlayerWindow) IsHovered() bool { return m.isHovered.Peek() }

// SetHovered updates hover state (useful for UI tests and external triggers).
func (m *MiniPlayerWindow) SetHovered(hovered bool) { m.isHovered.Set(hovered) }

// IsAlwaysOnTop reports whether the MiniPlayer floats above other windows.
func (m *MiniPlayerWindow) IsAlwaysOnTop() bool { return m.alwaysOnTop.Peek() }

// ToggleAlwaysOnTop toggles floating always-on-top mode.
func (m *MiniPlayerWindow) ToggleAlwaysOnTop() {
	next := !m.alwaysOnTop.Peek()
	m.alwaysOnTop.Set(next)
	m.applyAlwaysOnTop(next)
}

// ToggleRemainingTime toggles between total duration and remaining time on the right label.
func (m *MiniPlayerWindow) ToggleRemainingTime() {
	next := !m.showRemainingTime.Peek()
	m.showRemainingTime.Set(next)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyShowRemainingTime, next)
	}
}

func (m *MiniPlayerWindow) applyAlwaysOnTop(onTop bool) {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.SetAlwaysOnTop(onTop)
	}
}

func (m *MiniPlayerWindow) syncWindowHeight() {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		b := w.Bounds()
		width := b.Width
		if width < DefaultWidth {
			width = DefaultWidth
		}
		w.SetSize(width, m.targetHeightForWidth(width))
	}
}

func (m *MiniPlayerWindow) displayTitle(sn player.Snapshot) string {
	if strings.TrimSpace(sn.MediaTitle) != "" {
		return sn.MediaTitle
	}
	if strings.TrimSpace(sn.Title) != "" {
		return sn.Title
	}
	if sn.CurrentURL != "" {
		return filepath.Base(sn.CurrentURL)
	}
	return i18n.T("mini.noMediaPlaying")
}

func (m *MiniPlayerWindow) displaySubtitle(sn player.Snapshot) string {
	artist := strings.TrimSpace(sn.Artist)
	album := strings.TrimSpace(sn.Album)
	switch {
	case artist != "" && album != "":
		return artist + " — " + album
	case artist != "":
		return artist
	case album != "":
		return album
	default:
		return ""
	}
}

func (m *MiniPlayerWindow) returnToMainWindow() {
	if m.actions.ToggleMusicMode != nil {
		m.actions.ToggleMusicMode(m.core)
	}
}

// View builds the native MyGo view hierarchy for MiniPlayerWindow.
func (m *MiniPlayerWindow) View() {
	if ctx := ui.Current(); ctx != nil {
		m.postMu.Lock()
		m.postCtx = ctx
		hasPending := len(m.pending) != 0
		m.postMu.Unlock()
		if hasPending {
			ctx.Post(func() { m.applyPending(ctx) })
		}
		ui.OnCleanup(func() {
			m.postMu.Lock()
			if m.postCtx == ctx {
				m.postCtx = nil
			}
			m.postMu.Unlock()
		})
	}

	ui.Column().
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(miniWindowBg),
			s.TextColor(miniTextPrimary),
			s.Align(s.Stretch),
		)).
		OnHover(func(in bool) {
			m.isHovered.Set(in)
		}).
		Children(func() {
			// 1. Toggleable Video / Album Artwork Stage
			ui.Show(m.isVideoVisible.Get, func() {
				m.renderMediaVisualArea()
			})

			// 2. Dark Cinema Control Deck (~92px)
			m.renderControlBar()

			// 2b. Optional expandable plugin content strip (miniplayer.strip: e.g., synced lyrics / visualizer)
			m.renderPluginStrip()

			// 3. Inline Dark Cinema Volume Strip (toggled by volume icon)
			ui.Show(m.showVolumeBar.Get, func() {
				m.renderVolumeStrip()
			})

			// 4. Expandable Dark Cinema Playlist Drawer reusing sidebar.RenderPlaylistPanel
			ui.Show(m.isPlaylistVisible.Get, func() {
				ui.Column().
					Label("MiniPlayer Playlist Drawer").
					Style(s.Of(
						s.Grow(1),
						s.MinHeight(120),
						s.Width(s.Fill),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(miniHairline),
						s.Background(miniPlaylistBg),
					)).
					Children(func() {
						sidebar.RenderPlaylistPanel(m.core, m.cfg, m.actions, m.snap, true)
					})
			})
		})
}

func (m *MiniPlayerWindow) renderMediaVisualArea() {
	ui.Box().
		Label("MiniPlayer Media Stage").
		DragWindow().
		Style(s.Of(
			s.Width(s.Fill),
			s.Background(miniMediaStageBg),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
		)).
		Style(s.Dynamic(func() s.Attr {
			if m.isPlaylistVisible.Get() {
				return s.Of(s.Height(VideoHeight), s.NoShrink(true))
			}
			return s.Of(s.Grow(1), s.MinHeight(120))
		})).
		Children(func() {
			ui.Dynamic(func() {
				sn := m.snap.Get()
				art := m.artworkSig.Get()
				// Reuse exact same core.VideoPlayer() when video stream is present!
				if m.core != nil && sn.IsAudioOnly != model.MediaIsAudio && (sn.VideoWidth > 0 || len(sn.VideoTracks) > 0 || art == nil) {
					if vp := m.core.VideoPlayer(); vp != nil {
						ui.Video(vp).
							Fit(ui.Contain).
							Label("MiniPlayer Video").
							Style(s.Width(s.Fill), s.Height(s.Fill))
						return
					}
				}
				if art != nil {
					ui.Image(m.artworkSig).
						Fit(ui.Cover).
						Label(i18n.T("mini.albumArtwork")).
						Style(s.Width(s.Fill), s.Height(s.Fill))
					return
				}
				// Subtle dark cinema music fallback icon
				ui.Column().
					Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
					Children(func() {
						ui.Icon(miniIcon("music")).Style(
							s.Width(48),
							s.Height(48),
							s.TextColor(s.RGBA(255, 255, 255, 0.24)),
						)
					})
			})

			// Top Hover-Only Overlay Bar (0 opacity & non-interactive at rest; 44px dark gradient scrim on hover)
			overlayHidden := func() bool { return !m.isHovered.Get() }
			ui.Box().
				PassThrough(true).
				IgnoreInput(overlayHidden).
				AccessHidden(overlayHidden).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Right(0),
					s.Height(44),
					ui.Animate(miniOverlayFadeTransition),
					s.Dynamic(func() s.Attr {
						if m.isHovered.Get() {
							return s.Opacity(1)
						}
						return s.Opacity(0)
					}),
				).
				Children(func() {
					// 44px subtle dark top gradient scrim
					ui.Box().
						IgnoreInput(true).
						Style(
							s.Position(s.Absolute),
							s.Top(0),
							s.Left(0),
							s.Right(0),
							s.Height(44),
							ui.GradientFill(miniOverlayTopScrim),
						)

					// Top-Left: Close + Back to Full Player · Top-Right: Float on Top (Pin)
					ui.Row().
						PassThrough(true).
						Style(s.Of(
							s.Position(s.Absolute),
							s.Top(9),
							s.Left(10),
							s.Right(10),
							s.Align(s.Center),
							s.Gap(6),
						)).
						Children(func() {
							m.overlayCircleButton("close", 12, i18n.T("mini.close"), nil, func() {
								m.Close()
							})
							m.overlayCircleButton("expand", 13, i18n.T("mini.returnToMain"), nil, m.returnToMainWindow)
							ui.Box().PassThrough(true).Style(s.Grow(1))
							m.overlayCircleButton("pin", 13, i18n.T("mini.toggleAlwaysOnTop"), m.alwaysOnTop.Get, m.ToggleAlwaysOnTop)
						})
				})

			// Plugin artwork overlays & badges (miniplayer.artwork.overlay)
			m.renderArtworkPluginOverlay()
		})
}

func (m *MiniPlayerWindow) renderArtworkPluginOverlay() {
	ui.Dynamic(func() {
		_ = m.pluginUISig.Get()
		_ = m.pluginRegRev.Get()
		reg, sduiStore, onAction := m.pluginUIDeps()
		if reg == nil {
			return
		}
		resolved := reg.ResolveSlot(pluginui.SlotMiniPlayerArtworkOverlay, nil, nil)
		var muts []pluginui.SlotMutation
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				muts = append(muts, *it.Mutation)
			}
		}
		muts = append(muts, resolved.SlotAugments...)
		if len(muts) == 0 {
			return
		}

		ui.Row().
			Label("MiniPlayer Artwork Plugin Overlay").
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Left(8),
				s.Right(8),
				s.Bottom(8),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(6),
				s.Wrap(true),
			)).
			Children(func() {
				for _, raw := range muts {
					mut := raw
					if mut.Surface.Mode == pluginui.SurfaceModeSDUI && sduiStore != nil {
						sid := mut.Surface.SurfaceID
						if sid == "" {
							sid = mut.ID
						}
						if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
							pluginui.RenderSDUI(surf, pluginui.RenderContext{
								VisualStyle: pluginui.SurfaceStyleCinema,
								OnAction:    onAction,
							})
							continue
						}
					}
					badge := strings.TrimSpace(mut.Surface.Badge)
					if badge == "" {
						badge = strings.TrimSpace(mut.Surface.Title)
					}
					if badge == "" {
						continue
					}
					ui.Box().
						Style(s.Of(
							s.Padding(2, 7),
							s.Radius(999),
							s.Background(miniOverlayPillBg),
							s.BorderWidth(0.5),
							s.BorderColor(miniOverlayPillBorder),
						)).
						Children(func() {
							ui.Text(badge).Style(s.Of(
								s.FontSize(10.5),
								s.FontWeight(s.Semibold),
								s.TextColor(miniTextPrimary),
								s.SingleLine(true),
							))
						})
				}
			})
	})
}

func (m *MiniPlayerWindow) renderPluginStrip() {
	ui.Dynamic(func() {
		_ = m.pluginUISig.Get()
		_ = m.pluginRegRev.Get()
		reg, sduiStore, onAction := m.pluginUIDeps()
		if reg == nil {
			return
		}
		resolved := reg.ResolveSlot(pluginui.SlotMiniPlayerStrip, nil, nil)
		var muts []pluginui.SlotMutation
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				muts = append(muts, *it.Mutation)
			}
		}
		muts = append(muts, resolved.SlotAugments...)
		if len(muts) == 0 {
			return
		}

		ui.Column().
			Label("MiniPlayer Plugin Strip").
			Style(s.Of(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(6, 12),
				s.Gap(4),
				s.Background(miniVolumeStripBg),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(miniHairline),
			)).
			Children(func() {
				for _, raw := range muts {
					mut := raw
					if mut.Surface.Mode == pluginui.SurfaceModeSDUI && sduiStore != nil {
						sid := mut.Surface.SurfaceID
						if sid == "" {
							sid = mut.ID
						}
						if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
							pluginui.RenderSDUI(surf, pluginui.RenderContext{
								VisualStyle: pluginui.SurfaceStyleCinema,
								OnAction:    onAction,
							})
							continue
						}
					}
					text := strings.TrimSpace(mut.Surface.Title)
					if text == "" {
						text = strings.TrimSpace(mut.Surface.Subtitle)
					}
					if text != "" {
						ui.Text(text).Style(s.Of(
							s.FontSize(11.5),
							s.TextColor(miniTextSecondary),
							s.SingleLine(true),
						))
					}
				}
			})
	})
}

func (m *MiniPlayerWindow) overlayCircleButton(iconName string, iconSize float32, label string, activeFn func() bool, onClick func()) {
	ui.ButtonBase().
		Label(label).
		Tooltip(label).
		Style(s.Of(
			s.Width(26),
			s.Height(26),
			s.Radius(13),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.92)),
			ui.Animate(miniBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if activeFn != nil && activeFn() {
				return s.Of(
					s.Background(miniPinActiveBg),
					s.BorderWidth(0.5),
					s.BorderColor(miniPinActiveBorder),
					s.TextColor(miniAccent),
					s.Hover(s.Background(miniAccent.Alpha(0.30)), s.TextColor(miniAccent)),
				)
			}
			return s.Of(
				s.Background(miniOverlayPillBg),
				s.BorderWidth(0.5),
				s.BorderColor(miniOverlayPillBorder),
				s.TextColor(s.RGBA(255, 255, 255, 0.92)),
				s.Hover(s.Background(miniOverlayPillHoverBg), s.TextColor(s.RGB(255, 255, 255))),
			)
		})).
		OnClick(onClick).
		Children(func() {
			ui.Icon(miniIcon(iconName)).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
		})
}

func (m *MiniPlayerWindow) compactHeaderButton(iconName string, iconSize float32, label string, activeFn func() bool, onClick func()) {
	ui.ButtonBase().
		Label(label).
		Tooltip(label).
		Style(s.Of(
			s.Width(20),
			s.Height(20),
			s.Radius(10),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.92)),
			ui.Animate(miniBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if activeFn != nil && activeFn() {
				return s.Of(
					s.Background(miniPinActiveBg),
					s.TextColor(miniAccent),
					s.Hover(s.Background(miniAccent.Alpha(0.30)), s.TextColor(miniAccent)),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(s.RGBA(255, 255, 255, 0.64)),
				s.Hover(s.Background(miniHoverWash), s.TextColor(s.RGB(255, 255, 255))),
			)
		})).
		OnClick(onClick).
		Children(func() {
			ui.Icon(miniIcon(iconName)).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
		})
}

func (m *MiniPlayerWindow) renderControlBar() {
	ui.Column().
		Label("MiniPlayer Control Deck").
		DragWindow().
		Style(s.Dynamic(func() s.Attr {
			borderTop := float32(0)
			if m.isVideoVisible.Get() {
				borderTop = 1
			}
			return s.Of(
				s.Width(s.Fill),
				s.MinHeight(BaseHeight),
				s.NoShrink(true),
				s.Padding(8, 12, 8, 12),
				s.Gap(5),
				s.Align(s.Stretch),
				s.Background(miniDeckBg),
				s.BorderWidth(borderTop, 0, 0, 0),
				s.BorderColor(miniHairline),
			)
		})).
		Children(func() {
			// 1. Subtle Track Info Strip (integrates quiet Close / Expand / Pin when video is collapsed)
			m.renderTrackInfoStrip()

			// 2. Sleek Cinema Seek Bar with tabular timestamps
			m.renderPlaySliderRow()

			// 3. Calm Balanced Transport Row (Volume | Prev · Play/Pause · Next | Video · Playlist)
			m.renderTransportRow()
		})
}

func (m *MiniPlayerWindow) renderTrackInfoStrip() {
	ui.Row().
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(18),
			s.Align(s.Center),
			s.Gap(6),
		)).
		Children(func() {
			// Collapsed audio-bar mode: quiet integrated Close & Back-to-Full-Player on the left.
			ui.Show(func() bool { return !m.isVideoVisible.Get() }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
					m.compactHeaderButton("close", 11, i18n.T("mini.close"), nil, func() {
						m.Close()
					})
					m.compactHeaderButton("expand", 11.5, i18n.T("mini.returnToMain"), nil, m.returnToMainWindow)
				})
			})

			// Centered single-line ellipsized Title + optional muted Artist/Album
			ui.Row().
				Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(5),
					s.Overflow(s.Clip),
				)).
				Children(func() {
					ui.Text(func() string {
						return m.displayTitle(m.snap.Get())
					}).Style(s.Of(
						s.MinWidth(0),
						s.Shrink(1),
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.TextColor(miniTextTitle),
						s.SingleLine(true),
					))

					ui.Show(func() bool {
						return m.displaySubtitle(m.snap.Get()) != ""
					}, func() {
						ui.Text("·").Style(s.Of(
							s.NoShrink(true),
							s.FontSize(11),
							s.TextColor(miniTextDot),
						))
						ui.Text(func() string {
							return m.displaySubtitle(m.snap.Get())
						}).Style(s.Of(
							s.MinWidth(0),
							s.Shrink(1),
							s.FontSize(11),
							s.TextColor(miniTextArtist),
							s.SingleLine(true),
						))
					})
				})

			// Collapsed audio-bar mode: quiet integrated Float-on-Top Pin on the right.
			ui.Show(func() bool { return !m.isVideoVisible.Get() }, func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.End), s.Width(42), s.NoShrink(true)).Children(func() {
					m.compactHeaderButton("pin", 11.5, i18n.T("mini.toggleAlwaysOnTop"), m.alwaysOnTop.Get, m.ToggleAlwaysOnTop)
				})
			})
		})
}

func (m *MiniPlayerWindow) renderTransportRow() {
	iconBtn := func(iconFn func() *ui.SVG, label string, activeFn func() bool, showIndicator bool, onClick func()) {
		ui.Box().
			Style(s.Of(
				s.Width(30),
				s.Height(30),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.ButtonBase().
					Label(label).
					Tooltip(label).
					Style(s.Of(
						s.Width(30),
						s.Height(30),
						s.Radius(7),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Pressed(s.Scale(0.93), s.Background(miniPressWash)),
						ui.Animate(miniBtnTransition),
					)).
					Style(s.Dynamic(func() s.Attr {
						if activeFn != nil && activeFn() {
							return s.Of(
								s.Background(miniToggleActiveBg),
								s.TextColor(miniIconBright),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18)), s.TextColor(s.RGB(255, 255, 255))),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(miniIconRest),
							s.Hover(s.Background(miniHoverWash), s.TextColor(s.RGB(255, 255, 255))),
						)
					})).
					OnClick(onClick).
					Children(func() {
						ui.Icon(iconFn).Style(s.Width(16), s.Height(16), s.NoShrink(true))
					})

				// Subtle Brand Blue 2px bottom indicator pill (matching MainWindow OSC sidebar button)
				if showIndicator && activeFn != nil {
					ui.Row().
						PassThrough(true).
						Style(s.Of(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(1.5),
							s.Align(s.Center),
							s.Justify(s.Center),
						)).
						Children(func() {
							ui.Box().
								PassThrough(true).
								Style(
									s.Width(10),
									s.Height(2),
									s.Radius(1),
									ui.Animate(miniBtnTransition),
									s.Dynamic(func() s.Attr {
										if activeFn() {
											return s.Of(s.Background(miniAccent), s.Opacity(1))
										}
										return s.Of(s.Background(s.Transparent), s.Opacity(0))
									}),
								)
						})
				}
			})
	}

	ui.Row().
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(34),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		)).
		Children(func() {
			// Left slot (symmetric 64px width so center transport stays mathematically centered)
			ui.Row().
				Style(s.MinWidth(64), s.Align(s.Center), s.Justify(s.Start), s.Gap(2), s.NoShrink(true)).
				Children(func() {
					iconBtn(
						func() *ui.SVG {
							sn := m.snap.Get()
							return miniIcon(miniVolumeIconName(sn.Volume, sn.Muted))
						},
						i18n.T("mini.volume"),
						m.showVolumeBar.Get,
						true,
						func() {
							m.showVolumeBar.Set(!m.showVolumeBar.Peek())
							m.syncWindowHeight()
						},
					)

					// Plugin deck action buttons from miniplayer.controls
					ui.Dynamic(func() {
						_ = m.pluginUISig.Get()
						_ = m.pluginRegRev.Get()
						reg, _, _ := m.pluginUIDeps()
						if reg == nil {
							return
						}
						builtins := []pluginui.BuiltinItem{
							{ID: "prev", AnchorID: pluginui.AnchorMiniPlayerPrev},
							{ID: "playPause", AnchorID: pluginui.AnchorMiniPlayerPlayPause},
							{ID: "next", AnchorID: pluginui.AnchorMiniPlayerNext},
						}
						resolved := reg.ResolveSlot(pluginui.SlotMiniPlayerControls, builtins, nil)
						for _, it := range resolved.Items {
							if it.IsBuiltin() || it.Mutation == nil {
								continue
							}
							mut := *it.Mutation
							label := strings.TrimSpace(mut.Surface.Title)
							if label == "" {
								label = mut.ID
							}
							iconBtn(
								func() *ui.SVG { return resolveMiniPluginIcon(mut.Surface.Icon) },
								label,
								nil,
								false,
								func() {
									m.dispatchPluginAction(mut, pluginui.SlotMiniPlayerControls)
								},
							)
						}
					})
				})

			// Center transport cluster: Prev · Frosted Monochrome Play/Pause · Next
			ui.Row().
				Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.NoShrink(true)).
				Children(func() {
					iconBtn(
						func() *ui.SVG { return miniIcon("prev") },
						i18n.T("mini.previousTrack"),
						nil,
						false,
						func() {
							if m.core != nil {
								_ = m.core.PlaylistPrev()
							}
						},
					)

					ui.ButtonBase().
						Label(i18n.T("osc.playOrPause")).
						Tooltip(i18n.T("mini.playPauseTooltip")).
						Style(s.Of(
							s.Width(34),
							s.Height(34),
							s.Radius(17),
							s.NoShrink(true),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(miniPlayBtnBg),
							s.BorderWidth(0.5),
							s.BorderColor(miniPlayBtnBorder),
							s.TextColor(s.RGB(255, 255, 255)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(miniPlayBtnHoverBg)),
							s.Pressed(s.Scale(0.94), s.Background(miniPlayBtnPressBg)),
							ui.Animate(miniBtnTransition),
						)).
						OnClick(func() {
							if m.core != nil {
								_ = m.core.TogglePause()
							}
						}).
						Children(func() {
							ui.Icon(func() *ui.SVG {
								if m.snap.Get().State == model.StatePlaying {
									return miniIcon("pause")
								}
								return miniIcon("play")
							}).Style(
								s.Width(17),
								s.Height(17),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									if m.snap.Get().State != model.StatePlaying {
										// Optically center the Play triangle (+1px right)
										return s.X(1)
									}
									return s.X(0)
								}),
							)
						})

					iconBtn(
						func() *ui.SVG { return miniIcon("next") },
						i18n.T("mini.nextTrack"),
						nil,
						false,
						func() {
							if m.core != nil {
								_ = m.core.PlaylistNext()
							}
						},
					)
				})

			// Right slot (symmetric 64px width): Toggle Video · Toggle Playlist
			ui.Row().
				Style(s.Width(64), s.Align(s.Center), s.Justify(s.End), s.Gap(4), s.NoShrink(true)).
				Children(func() {
					iconBtn(
						func() *ui.SVG { return miniIcon("video") },
						i18n.T("mini.toggleVideoOrArtwork"),
						m.isVideoVisible.Get,
						true,
						m.ToggleVideo,
					)
					iconBtn(
						func() *ui.SVG { return miniIcon("playlist") },
						i18n.T("mini.togglePlaylist"),
						m.isPlaylistVisible.Get,
						true,
						m.TogglePlaylist,
					)
				})
		})
}

func (m *MiniPlayerWindow) renderPlaySliderRow() {
	posSig := ui.NewSignal(m.snap.Peek().Position)
	ui.Watch(func() float64 { return m.snap.Get().Position }, func(pos, _ float64) {
		posSig.Set(pos)
	})

	seekHovered := ui.NewSignal(false)
	seekDragging := ui.NewSignal(false)

	durFn := func() float64 {
		d := m.snap.Get().Duration
		if d <= 0 {
			return 1
		}
		return d
	}

	ui.Row().
		Style(s.Width(s.Fill), s.Height(16), s.Align(s.Center), s.Gap(8)).
		Children(func() {
			ui.Text(func() string {
				sn := m.snap.Get()
				includeHours := sn.Duration >= 3600
				return formatMiniTime(sn.Position, includeHours)
			}).Style(s.Of(
				s.MinWidth(32),
				s.NoShrink(true),
				s.TextAlign(s.End),
				s.FontSize(10.5),
				s.FontFeatures("tnum"),
				s.TextColor(miniTextTime),
			))

			var seekEl ui.Element
			seekEl = ui.SliderBase(posSig, 0.0, durFn).
				Label(i18n.T("mini.playbackProgress")).
				Style(s.Grow(1), s.Height(16), s.Cursor(s.CursorPointer)).
				OnHover(func(in bool) {
					seekHovered.Set(in)
					seekEl.Repaint()
				}).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button == 0 {
							seekDragging.Set(true)
							seekEl.Repaint()
						}
					case ui.PointerRelease, ui.PointerCancel:
						seekDragging.Set(false)
						seekEl.Repaint()
					}
				}).
				Draw(func(p *ui.Painter, r ui.Rect) {
					dur := durFn()
					pos := posSig.Get()
					ratio := float32(0)
					if dur > 0 {
						ratio = float32(pos / dur)
						if ratio < 0 {
							ratio = 0
						} else if ratio > 1 {
							ratio = 1
						}
					}
					active := seekHovered.Get() || seekDragging.Get()
					trackH := float32(3.0)
					if active {
						trackH = 4.5
					}
					trackY := r.Y + (r.H-trackH)/2
					trackR := trackH / 2
					p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}, miniTrackBg, trackR)
					if fillW := r.W * ratio; fillW > 0 {
						p.Fill(ui.Rect{X: r.X, Y: trackY, W: fillW, H: trackH}, miniTrackFill, trackR)
					}
					if active {
						knobD := float32(10)
						knobX := r.X + r.W*ratio - knobD/2
						if knobX < r.X {
							knobX = r.X
						} else if knobX+knobD > r.X+r.W {
							knobX = r.X + r.W - knobD
						}
						knobY := r.Y + (r.H-knobD)/2
						// Soft dark halo so crisp white knob stays legible over any position
						p.Fill(ui.Rect{X: knobX - 1, Y: knobY - 0.5, W: knobD + 2, H: knobD + 2}, s.RGBA(0, 0, 0, 0.35), (knobD+2)/2)
						p.Fill(ui.Rect{X: knobX, Y: knobY, W: knobD, H: knobD}, miniTrackFill, knobD/2)
					}
				}).
				OnChange(func() {
					if m.core != nil {
						_ = m.core.SeekFromSlider(posSig.Peek())
					}
				})

			ui.ButtonBase().
				Label(i18n.T("mini.toggleRemainingTime")).
				Style(s.Of(
					s.MinWidth(36),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.TextColor(miniTextTime),
					s.Hover(s.TextColor(s.RGBA(255, 255, 255, 0.88))),
				)).
				OnClick(m.ToggleRemainingTime).
				Children(func() {
					ui.Text(func() string {
						sn := m.snap.Get()
						includeHours := sn.Duration >= 3600
						if m.showRemainingTime.Get() {
							rem := sn.Remaining
							if rem <= 0 && sn.Duration > sn.Position {
								rem = sn.Duration - sn.Position
							}
							return "-" + formatMiniTime(rem, includeHours)
						}
						return formatMiniTime(sn.Duration, includeHours)
					}).Style(s.FontSize(10.5), s.FontFeatures("tnum"))
				})
		})
}

func (m *MiniPlayerWindow) renderVolumeStrip() {
	maxVol := 100.0
	if m.cfg != nil {
		if mv := m.cfg.Int(config.KeyMaxVolume); mv > 0 {
			maxVol = float64(mv)
		}
	}
	volSig := ui.NewSignal(m.snap.Peek().Volume)
	ui.Watch(func() float64 { return m.snap.Get().Volume }, func(v, _ float64) {
		volSig.Set(v)
	})
	volHovered := ui.NewSignal(false)
	volDragging := ui.NewSignal(false)

	ui.Row().
		Label("MiniPlayer Volume Strip").
		Style(s.Of(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(6, 12, 7, 12),
			s.Align(s.Center),
			s.Gap(8),
			s.Background(miniVolumeStripBg),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(miniHairline),
		)).
		Children(func() {
			ui.ButtonBase().
				Label(i18n.T("mini.mute")).
				Style(s.Of(
					s.Width(24),
					s.Height(24),
					s.Radius(6),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.TextColor(miniIconRest),
					s.Hover(s.Background(miniHoverWash), s.TextColor(s.RGB(255, 255, 255))),
					s.Pressed(s.Scale(0.93)),
					ui.Animate(miniBtnTransition),
				)).
				OnClick(func() {
					if m.core != nil {
						_ = m.core.ToggleMute()
					}
				}).
				Children(func() {
					ui.Icon(func() *ui.SVG {
						sn := m.snap.Get()
						return miniIcon(miniVolumeIconName(sn.Volume, sn.Muted))
					}).Style(s.Width(14), s.Height(14), s.NoShrink(true))
				})

			var volEl ui.Element
			volEl = ui.SliderBase(volSig, 0, maxVol).
				Label(i18n.T("mini.volumeSlider")).
				Style(s.Grow(1), s.Height(16), s.Cursor(s.CursorPointer)).
				OnHover(func(in bool) {
					volHovered.Set(in)
					volEl.Repaint()
				}).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button == 0 {
							volDragging.Set(true)
							volEl.Repaint()
						}
					case ui.PointerRelease, ui.PointerCancel:
						volDragging.Set(false)
						volEl.Repaint()
					}
				}).
				Draw(func(p *ui.Painter, r ui.Rect) {
					vol := volSig.Get()
					ratio := float32(0)
					if maxVol > 0 {
						ratio = float32(vol / maxVol)
						if ratio < 0 {
							ratio = 0
						} else if ratio > 1 {
							ratio = 1
						}
					}
					active := volHovered.Get() || volDragging.Get()
					trackH := float32(3.0)
					if active {
						trackH = 4.0
					}
					trackY := r.Y + (r.H-trackH)/2
					trackR := trackH / 2
					p.Fill(ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}, miniTrackBg, trackR)
					if fillW := r.W * ratio; fillW > 0 {
						p.Fill(ui.Rect{X: r.X, Y: trackY, W: fillW, H: trackH}, miniTrackFill, trackR)
					}
					knobD := float32(9)
					if active {
						knobD = 10
					}
					knobX := r.X + r.W*ratio - knobD/2
					if knobX < r.X {
						knobX = r.X
					} else if knobX+knobD > r.X+r.W {
						knobX = r.X + r.W - knobD
					}
					knobY := r.Y + (r.H-knobD)/2
					p.Fill(ui.Rect{X: knobX - 1, Y: knobY - 0.5, W: knobD + 2, H: knobD + 2}, s.RGBA(0, 0, 0, 0.35), (knobD+2)/2)
					p.Fill(ui.Rect{X: knobX, Y: knobY, W: knobD, H: knobD}, miniTrackFill, knobD/2)
				}).
				OnChange(func() {
					if m.core != nil {
						_ = m.core.SetVolume(volSig.Peek())
					}
				})

			ui.Text(func() string {
				return fmt.Sprintf("%.0f%%", volSig.Get())
			}).Style(s.Of(
				s.Width(34),
				s.NoShrink(true),
				s.TextAlign(s.End),
				s.FontSize(10.5),
				s.FontFeatures("tnum"),
				s.TextColor(miniTextSecondary),
			))
		})
}
