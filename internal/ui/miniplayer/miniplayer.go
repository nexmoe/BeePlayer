package miniplayer

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

const (
	DefaultWidth      = 340
	MinWidth          = 320
	BaseHeight        = 118
	VideoHeight       = 220
	VolumeStripHeight = 36
	PlaylistHeight    = 272
)

// Unified Dark Cinema Obsidian tokens matching MainWindow Titlebar, Bottom OSC,
// and Right Sidebar (#0A0A0B) so Music Mode feels seamlessly part of the video player.
var (
	miniWindowBg           = s.Hex("#0A0A0B")
	miniMediaStageBg       = s.RGB(0, 0, 0)
	miniDeckBg             = s.Hex("#0A0A0B")
	miniVolumeStripBg      = s.Hex("#0E0E10")
	miniPlaylistBg         = s.Hex("#0A0A0B")
	miniArtworkTileBg      = s.Hex("#161619")
	miniArtworkTileBorder  = s.RGBA(255, 255, 255, 0.09)
	miniHairline           = s.RGBA(255, 255, 255, 0.08)
	miniTextPrimary        = s.RGBA(255, 255, 255, 0.94)
	miniTextTitle          = s.RGBA(255, 255, 255, 0.95)
	miniTextSecondary      = s.RGBA(255, 255, 255, 0.56)
	miniTextArtist         = s.RGBA(255, 255, 255, 0.52)
	miniTextTime           = s.RGBA(255, 255, 255, 0.54)
	miniIconRest           = s.RGBA(255, 255, 255, 0.80)
	miniIconSubtle         = s.RGBA(255, 255, 255, 0.62)
	miniIconBright         = s.RGBA(255, 255, 255, 0.96)
	miniAccent             = theme.BrandBlue // #5393FF Kubai Brand Blue
	miniOverlayPillBg      = s.RGBA(10, 10, 11, 0.72)
	miniOverlayPillBorder  = s.RGBA(255, 255, 255, 0.14)
	miniOverlayPillHoverBg = s.RGBA(10, 10, 11, 0.88)
	miniPinActiveBg        = theme.BrandBlue.Alpha(0.18)
	miniPinActiveBorder    = theme.BrandBlue.Alpha(0.42)
	miniPlayBtnBg          = s.RGBA(255, 255, 255, 0.12)
	miniPlayBtnHoverBg     = s.RGBA(255, 255, 255, 0.20)
	miniPlayBtnPressBg     = s.RGBA(255, 255, 255, 0.26)
	miniHoverWash          = s.RGBA(255, 255, 255, 0.10)
	miniPressWash          = s.RGBA(255, 255, 255, 0.16)
	miniTrackBg            = s.RGBA(255, 255, 255, 0.18)
	miniTrackFill          = s.RGBA(255, 255, 255, 0.94)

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
		From:  s.RGBA(0, 0, 0, 0.56),
		To:    s.RGBA(0, 0, 0, 0),
		Angle: 180,
	}
	miniStageBottomFade = ui.LinearGradient{
		From:  s.Hex("#0A0A0B"),
		To:    s.RGBA(10, 10, 11, 0),
		Angle: 0,
	}
	miniAudioStageBackdrop = ui.LinearGradient{
		From:  s.Hex("#0A0A0B"),
		To:    s.Hex("#141418"),
		Angle: 0,
	}
)

// miniIcon maps MiniPlayer logical icon names onto BeePlayer's unified playback
// icon registry (Kubai Line, stroke width 1.85) so stroke weights match MainWindow 1:1.
func miniIcon(name string) *ui.SVG {
	switch name {
	case "close":
		return theme.Icon("x")
	case "expand":
		return theme.Icon("cinema-fullscreen")
	case "pin":
		return theme.Icon("pin")
	case "play":
		return theme.Icon("cinema-play")
	case "pause":
		return theme.Icon("cinema-pause")
	case "prev":
		return theme.Icon("prev")
	case "next":
		return theme.Icon("next")
	case "volume":
		return theme.Icon("cinema-volume")
	case "volume-low":
		return theme.Icon("cinema-volume-low")
	case "volume-mute":
		return theme.Icon("cinema-volume-mute")
	case "video":
		return theme.Icon("video")
	case "playlist":
		return theme.Icon("playlist")
	case "music":
		return theme.Icon("music")
	default:
		return theme.Icon(name)
	}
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

func hasAlbumArtTrack(sn player.Snapshot) bool {
	for _, tr := range sn.VideoTracks {
		if tr.AlbumArt {
			return true
		}
	}
	return false
}

// MiniPlayerWindow implements BeePlayer's Dark Cinema Music Mode mini-player window.
// It shares the exact *ui.VideoPlayer from player.Core for zero-interruption transitions.
type MiniPlayerWindow struct {
	core    *player.Core
	cfg     *config.Store
	actions beeui.AppActions

	mu           sync.Mutex
	win          *mygo.Window
	posterLoader *sidebar.PlaylistPosterLoader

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

// SetPosterLoader attaches a shared playlist poster loader (typically from the session's sidebar)
// so MiniPlayer's playlist drawer displays album art and video thumbnails with shared caching.
func (m *MiniPlayerWindow) SetPosterLoader(loader *sidebar.PlaylistPosterLoader) {
	m.mu.Lock()
	m.posterLoader = loader
	m.mu.Unlock()
}

// SetThumbnailProvider configures FFmpeg and the shared disk thumbnail cache for playlist covers.
func (m *MiniPlayerWindow) SetThumbnailProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	m.mu.Lock()
	if m.posterLoader == nil {
		m.posterLoader = sidebar.NewPlaylistPosterLoader(ff, cache)
	} else {
		m.posterLoader.SetThumbnailProvider(ff, cache)
	}
	m.mu.Unlock()
}

// SetPlaylistArtworkLoader configures scraped library / remote artwork loading for playlist covers.
func (m *MiniPlayerWindow) SetPlaylistArtworkLoader(fn sidebar.PlaylistArtworkLoaderFunc) {
	m.mu.Lock()
	if m.posterLoader == nil {
		m.posterLoader = sidebar.NewPlaylistPosterLoader(nil, nil)
	}
	m.posterLoader.SetArtworkLoader(fn)
	m.mu.Unlock()
}

func (m *MiniPlayerWindow) currentPosterLoader() *sidebar.PlaylistPosterLoader {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.posterLoader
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

// decodeArtwork decodes PNG, JPEG, GIF (preserving EXIF orientation via ui.DecodeBitmap),
// as well as WebP and BMP artwork bytes via Go's image decoders.
func decodeArtwork(raw []byte) ui.ImageSource {
	if len(raw) == 0 {
		return nil
	}
	if bmp, err := ui.DecodeBitmap(raw); err == nil && bmp != nil {
		return bmp
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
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
	m.mu.Unlock()

	h := m.targetHeightForWidth(DefaultWidth)
	onTop := m.alwaysOnTop.Peek()
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:             i18n.T("mini.windowTitle"),
		Width:             DefaultWidth,
		Height:            h,
		MinWidth:          MinWidth,
		MinHeight:         BaseHeight,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		AlwaysOnTop:       onTop,
		CornerRadius:      14,
		StateKey:          "beeplayer.miniplayer",
		Content:           ui.View(m.View),
	})
	m.mu.Lock()
	m.win = w
	m.mu.Unlock()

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
	m.syncWindowHeight()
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
	switch name {
	case "close", "expand", "pin", "play", "pause", "prev", "next", "volume", "volume-low", "volume-mute", "video", "playlist", "music":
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
		if width < MinWidth {
			width = DefaultWidth
		}
		w.SetSize(width, m.targetHeightForWidth(width))
	}
}

func (m *MiniPlayerWindow) displayTitle(sn player.Snapshot) string {
	if title := sn.DisplayTitle(true); title != "" {
		return title
	}
	return i18n.T("mini.noMediaPlaying")
}

func (m *MiniPlayerWindow) displaySubtitle(sn player.Snapshot) string {
	title := m.displayTitle(sn)
	artist := strings.TrimSpace(sn.Artist)
	album := strings.TrimSpace(sn.Album)
	if strings.EqualFold(album, artist) || strings.EqualFold(album, title) {
		album = ""
	}
	if strings.EqualFold(artist, title) {
		artist = ""
	}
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

			// 2. Unified Dark Cinema Obsidian Control Deck (118px)
			m.renderControlBar()

			// 2b. Optional expandable plugin content strip (miniplayer.strip: e.g., synced lyrics / visualizer)
			m.renderPluginStrip()

			// 3. Inline Dark Cinema Volume Strip (toggled by volume icon)
			ui.Show(m.showVolumeBar.Get, func() {
				m.renderVolumeStrip()
			})

			// 4. Expandable Dark Cinema Playlist Drawer sharing sidebar poster/artwork caches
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
						sidebar.RenderPlaylistPanelWithPosters(
							m.core,
							m.cfg,
							m.actions,
							m.snap,
							true,
							m.currentPosterLoader(),
						)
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
					ui.Box().
						Style(s.Width(s.Fill), s.Height(s.Fill)).
						Children(func() {
							ui.Image(m.artworkSig).
								Fit(ui.Cover).
								Label(i18n.T("mini.albumArtwork")).
								Style(s.Width(s.Fill), s.Height(s.Fill))
							// Subtle bottom obsidian gradient so album art melts cleanly into the deck.
							ui.Box().
								PassThrough(true).
								IgnoreInput(true).
								Style(
									s.Position(s.Absolute),
									s.Left(0),
									s.Right(0),
									s.Bottom(0),
									s.Height(40),
									ui.GradientFill(miniStageBottomFade),
								)
						})
					return
				}
				// For remote audio streams with an embedded attached picture decoded by mpv,
				// fall back to core.VideoPlayer() so embedded cover art still displays.
				if m.core != nil && hasAlbumArtTrack(sn) {
					if vp := m.core.VideoPlayer(); vp != nil {
						ui.Video(vp).
							Fit(ui.Cover).
							Label(i18n.T("mini.albumArtwork")).
							Style(s.Width(s.Fill), s.Height(s.Fill))
						return
					}
				}
				// Refined Obsidian fallback artwork tile when no cover is available.
				ui.Column().
					Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
						ui.GradientFill(miniAudioStageBackdrop),
					).
					Children(func() {
						ui.Box().
							Style(
								s.Width(76),
								s.Height(76),
								s.Radius(16),
								s.Background(miniArtworkTileBg),
								s.BorderWidth(1),
								s.BorderColor(miniArtworkTileBorder),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.45)}),
							).
							Children(func() {
								ui.Icon(miniIcon("music")).Style(
									s.Width(30),
									s.Height(30),
									s.TextColor(s.RGBA(255, 255, 255, 0.42)),
								)
							})
					})
			})

			// Top Hover-Only Overlay Bar (matches MainWindow Titlebar floating scrim aesthetic)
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
					s.Hover(s.Background(miniAccent.Alpha(0.28)), s.TextColor(miniAccent)),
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
			s.Width(22),
			s.Height(22),
			s.Radius(6),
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
					s.Hover(s.Background(miniAccent.Alpha(0.26)), s.TextColor(miniAccent)),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(miniIconSubtle),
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
			if m.isVideoVisible.Get() && m.snap.Get().IsAudioOnly != model.MediaIsAudio {
				borderTop = 1
			}
			return s.Of(
				s.Width(s.Fill),
				s.MinHeight(BaseHeight),
				s.NoShrink(true),
				s.Padding(8, 12, 6, 12),
				s.Gap(5),
				s.Align(s.Stretch),
				s.Background(miniDeckBg),
				s.BorderWidth(borderTop, 0, 0, 0),
				s.BorderColor(miniHairline),
			)
		})).
		Children(func() {
			// 1. Clean 2-line Now Playing Header (with clickable 38x38 artwork thumbnail & quiet chrome in collapsed mode)
			m.renderTrackInfoHeader()

			// 2. Full-Width Cinema Timeline + tabular monospace timestamps (matching MainWindow Bottom OSC)
			ui.Show(func() bool { return m.snap.Get().CanSeek() }, m.renderPlaySliderRow, func() {
				ui.Row().
					Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(func() string {
							if m.snap.Get().Live {
								return i18n.T("welcome.card.live")
							}
							return i18n.T("osc.network.title")
						}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(miniTextTime))
					})
			})

			// 3. Calm Borderless Cinema Transport Row (Volume | Prev · Play/Pause · Next | Stage · Playlist)
			m.renderTransportRow()
		})
}

func (m *MiniPlayerWindow) renderCompactCoverThumb() {
	ui.ButtonBase().
		Label(i18n.T("mini.albumArtwork")).
		Tooltip(i18n.T("mini.toggleVideoOrArtwork")).
		OnClick(m.ToggleVideo).
		Style(s.Of(
			s.Width(36),
			s.Height(36),
			s.Radius(7),
			s.NoShrink(true),
			s.Overflow(s.Clip),
			s.Background(miniArtworkTileBg),
			s.BorderWidth(0.5),
			s.BorderColor(miniArtworkTileBorder),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.95)),
			ui.Animate(miniBtnTransition),
		)).
		Children(func() {
			ui.Dynamic(func() {
				sn := m.snap.Get()
				art := m.artworkSig.Get()
				if art != nil {
					ui.Image(m.artworkSig).
						Fit(ui.Cover).
						Style(s.Width(s.Fill), s.Height(s.Fill))
					return
				}
				if m.core != nil && (sn.IsAudioOnly != model.MediaIsAudio && (sn.VideoWidth > 0 || len(sn.VideoTracks) > 0) || hasAlbumArtTrack(sn)) {
					if vp := m.core.VideoPlayer(); vp != nil {
						ui.Video(vp).
							Fit(ui.Cover).
							Style(s.Width(s.Fill), s.Height(s.Fill))
						return
					}
				}
				ui.Icon(miniIcon("music")).Style(
					s.Width(16),
					s.Height(16),
					s.TextColor(s.RGBA(255, 255, 255, 0.44)),
				)
			})
		})
}

func (m *MiniPlayerWindow) renderTrackInfoHeader() {
	ui.Row().
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(36),
			s.Align(s.Center),
			s.Gap(10),
		)).
		Children(func() {
			// Collapsed audio-bar mode: live 38x38 album cover thumbnail on the left.
			ui.Show(func() bool { return !m.isVideoVisible.Get() }, func() {
				m.renderCompactCoverThumb()
			})

			// Clean 2-line stacked Title + Artist/Album (zero truncation collision).
			ui.Column().
				Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.Justify(s.Center),
					s.Gap(2),
					s.Overflow(s.Clip),
				)).
				Children(func() {
					ui.Text(func() string {
						return m.displayTitle(m.snap.Get())
					}).Style(s.Of(
						s.Width(s.Fill),
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Medium),
						s.TextColor(miniTextTitle),
						s.SingleLine(true),
						s.Ellipsis("…"),
					))

					ui.Show(func() bool {
						return m.displaySubtitle(m.snap.Get()) != ""
					}, func() {
						ui.Text(func() string {
							return m.displaySubtitle(m.snap.Get())
						}).Style(s.Of(
							s.Width(s.Fill),
							s.MinWidth(0),
							s.FontSize(11.5),
							s.TextColor(miniTextArtist),
							s.SingleLine(true),
							s.Ellipsis("…"),
						))
					})
				})

			// Collapsed audio-bar mode: quiet frameless window actions on the top-right.
			ui.Show(func() bool { return !m.isVideoVisible.Get() }, func() {
				ui.Row().
					Style(s.Align(s.Center), s.AlignSelf(s.Start), s.Gap(2), s.NoShrink(true)).
					Children(func() {
						m.compactHeaderButton("pin", 12, i18n.T("mini.toggleAlwaysOnTop"), m.alwaysOnTop.Get, m.ToggleAlwaysOnTop)
						m.compactHeaderButton("expand", 12, i18n.T("mini.returnToMain"), nil, m.returnToMainWindow)
						m.compactHeaderButton("close", 12, i18n.T("mini.close"), nil, func() {
							m.Close()
						})
					})
			})
		})
}

func (m *MiniPlayerWindow) renderTransportRow() {
	iconBtn := func(iconFn func() *ui.SVG, label string, activeFn func() bool, showIndicator bool, onClick func()) {
		ui.Box().
			Style(s.Of(
				s.Width(28),
				s.Height(28),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.ButtonBase().
					Label(label).
					Tooltip(label).
					Style(s.Of(
						s.Width(28),
						s.Height(28),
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
								s.Background(s.Transparent),
								s.TextColor(miniIconBright),
								s.Hover(s.Background(miniHoverWash), s.TextColor(s.RGB(255, 255, 255))),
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

				// Clean Brand Blue 2px bottom indicator pill (matching MainWindow OSC sidebar button)
				if showIndicator && activeFn != nil {
					ui.Row().
						PassThrough(true).
						Style(s.Of(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0.5),
							s.Align(s.Center),
							s.Justify(s.Center),
						)).
						Children(func() {
							ui.Box().
								PassThrough(true).
								Style(
									s.Width(12),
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
			s.Height(32),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		)).
		Children(func() {
			// Left slot (symmetric 60px width so center transport stays mathematically centered)
			ui.Row().
				Style(s.MinWidth(60), s.Align(s.Center), s.Justify(s.Start), s.Gap(2), s.NoShrink(true)).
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

			// Center transport cluster: Prev · Borderless Frosted Play/Pause · Next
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
							s.Width(32),
							s.Height(32),
							s.Radius(16),
							s.NoShrink(true),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(miniPlayBtnBg),
							s.TextColor(s.RGB(255, 255, 255)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(miniPlayBtnHoverBg)),
							s.Pressed(s.Scale(0.93), s.Background(miniPlayBtnPressBg)),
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
								s.Width(16),
								s.Height(16),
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

			// Right slot (symmetric 60px width): Toggle Cover/Video Stage · Toggle Playlist
			ui.Row().
				Style(s.Width(60), s.Align(s.Center), s.Justify(s.End), s.Gap(4), s.NoShrink(true)).
				Children(func() {
					iconBtn(
						func() *ui.SVG {
							if m.snap.Get().IsAudioOnly == model.MediaIsAudio {
								return miniIcon("music")
							}
							return miniIcon("video")
						},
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

	ui.Column().
		Style(s.Width(s.Fill), s.Gap(1), s.Align(s.Stretch)).
		Children(func() {
			// Full-width edge-to-edge Cinema seek bar (matching MainWindow OSC Row 1)
			var seekEl ui.Element
			seekEl = ui.SliderBase(posSig, 0.0, durFn).
				Label(i18n.T("mini.playbackProgress")).
				Style(s.Width(s.Fill), s.Height(11), s.Cursor(s.CursorPointer)).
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
						p.Fill(ui.Rect{X: knobX - 1, Y: knobY - 0.5, W: knobD + 2, H: knobD + 2}, s.RGBA(0, 0, 0, 0.42), (knobD+2)/2)
						p.Fill(ui.Rect{X: knobX, Y: knobY, W: knobD, H: knobD}, s.RGB(255, 255, 255), knobD/2)
					}
				}).
				OnChange(func() {
					if m.core != nil {
						_ = m.core.SeekFromSlider(posSig.Peek())
					}
				})

			// Crisp tabular monospace timestamps directly beneath the track
			ui.Row().
				Style(s.Width(s.Fill), s.Height(12), s.Align(s.Center), s.Justify(s.SpaceBetween)).
				Children(func() {
					ui.Text(func() string {
						sn := m.snap.Get()
						includeHours := sn.Duration >= 3600
						return formatMiniTime(sn.Position, includeHours)
					}).Style(s.Of(
						s.NoShrink(true),
						s.Font("monospace"),
						s.FontSize(10),
						s.FontFeatures("tnum"),
						s.TextColor(miniTextTime),
					))

					ui.ButtonBase().
						Label(i18n.T("mini.toggleRemainingTime")).
						Style(s.Of(
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.TextColor(miniTextTime),
							s.Hover(s.TextColor(s.RGBA(255, 255, 255, 0.90))),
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
							}).Style(s.Font("monospace"), s.FontSize(10), s.FontFeatures("tnum"))
						})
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
			s.Height(VolumeStripHeight),
			s.NoShrink(true),
			s.Padding(0, 12),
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
					p.Fill(ui.Rect{X: knobX, Y: knobY, W: knobD, H: knobD}, s.RGB(255, 255, 255), knobD/2)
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
				s.Font("monospace"),
				s.FontSize(10.5),
				s.FontFeatures("tnum"),
				s.TextColor(miniTextSecondary),
			))
		})
}
