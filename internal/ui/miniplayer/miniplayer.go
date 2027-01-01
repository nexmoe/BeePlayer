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
	"sync/atomic"
	"unsafe"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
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
	musicDefaultWidth  = 1060
	musicDefaultHeight = 720
	musicMinWidth      = 340
	musicMinHeight     = 240
)

var (
	miniTextPrimary       = s.RGBA(255, 255, 255, 0.96)
	miniArtworkTileBg     = s.RGBA(255, 255, 255, 0.10)
	miniArtworkTileBorder = s.RGBA(255, 255, 255, 0.14)
	miniOverlayPillBg     = s.RGBA(12, 13, 18, 0.68)
	miniOverlayPillBorder = s.RGBA(255, 255, 255, 0.18)
)

// miniIcon maps logical icon names onto BeePlayer's unified Kubai Line icon registry.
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

// MiniPlayerWindow implements BeePlayer's Apple Music-styled Music Mode window.
// It shares the exact *ui.VideoPlayer from player.Core for zero-interruption transitions.
type MiniPlayerWindow struct {
	core    *player.Core
	cfg     *config.Store
	actions beeui.AppActions

	OnOpenFiles func(paths []string)

	mu           sync.Mutex
	win          *mygo.Window
	posterLoader *sidebar.PlaylistPosterLoader

	// Reactive UI state signals.
	snap              *ui.Signal[player.Snapshot]
	isVideoVisible    *ui.Signal[bool]
	isPlaylistVisible *ui.Signal[bool]
	lyricsPage        *ui.Signal[musicLyricsPage]
	showTranslation   *ui.Signal[bool]
	filterCredits     *ui.Signal[bool]
	textOverrides     *ui.Signal[map[string]musicTextOverride]
	isHovered         *ui.Signal[bool]
	showRemainingTime *ui.Signal[bool]
	alwaysOnTop       *ui.Signal[bool]

	// Cached decoded album artwork bitmap & resolved lyrics document.
	artBytes        *ui.Signal[[]byte]
	artworkSig      *ui.Signal[ui.ImageSource]
	lyricsCacheMu   sync.Mutex
	lyricsCacheReq  musicTextRequest
	lyricsCacheDoc  musicTextDocument
	hasLyricsCached bool

	// Each signal keeps its latest update until the mounted view can apply it.
	postMu    sync.Mutex
	postCtx   *ui.Context
	pending   map[any]func()
	mounted   atomic.Bool
	snapDirty atomic.Bool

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
		initial = core.PlaybackView()
	}
	videoVisible, playlistVisible := true, false
	remainingTime, alwaysOnTop := false, false
	if cfg != nil {
		videoVisible = cfg.Bool(config.KeyMusicModeShowAlbumArt)
		playlistVisible = cfg.Bool(config.KeyMusicModeShowPlaylist)
		remainingTime = cfg.Bool(config.KeyShowRemainingTime)
		alwaysOnTop = cfg.Bool(config.KeyAlwaysFloatOnTop)
	}

	m := &MiniPlayerWindow{
		core:              core,
		cfg:               cfg,
		actions:           actions,
		snap:              ui.NewSignalFunc(initial, nil),
		isVideoVisible:    ui.NewSignal(videoVisible),
		isPlaylistVisible: ui.NewSignal(playlistVisible),
		lyricsPage:        ui.NewSignal(musicLyricsDefault),
		showTranslation:   ui.NewSignal(true),
		filterCredits:     ui.NewSignal(true),
		textOverrides:     ui.NewSignalFunc(map[string]musicTextOverride(nil), nil),
		isHovered:         ui.NewSignal(false),
		showRemainingTime: ui.NewSignal(remainingTime),
		alwaysOnTop:       ui.NewSignal(alwaysOnTop),
		artBytes:          ui.NewSignalFunc(initial.Artwork, nil),
		artworkSig:        ui.NewSignal(decodeArtwork(initial.Artwork)),
		pluginUISig:       ui.NewSignal[uint64](0),
		pluginRegRev:      ui.NewSignal[uint64](0),
	}

	if cfg != nil {
		off := cfg.Subscribe(config.KeyAlwaysFloatOnTop, func(config.Key, any) {
			m.dispatch(m.alwaysOnTop, func() {
				v := cfg.Bool(config.KeyAlwaysFloatOnTop)
				m.alwaysOnTop.Set(v)
				m.applyAlwaysOnTop(v)
			})
		})
		m.cleanups = append(m.cleanups, off)
	}

	if core != nil && core.Info != nil {
		syncSnap := func() {
			next := core.PlaybackView()
			m.snap.Set(next)
			prevArt := m.artBytes.Peek()
			if len(prevArt) != len(next.Artwork) ||
				(len(prevArt) > 0 && unsafe.SliceData(prevArt) != unsafe.SliceData(next.Artwork) && !bytes.Equal(prevArt, next.Artwork)) {
				m.artBytes.Set(next.Artwork)
				m.artworkSig.Set(decodeArtwork(next.Artwork))
			}
		}
		refresh := func() {
			// Skip cloning and posting when the Music Mode view is not mounted.
			if !m.mounted.Load() {
				m.snapDirty.Store(true)
				return
			}
			m.dispatch(m.snap, syncSnap)
		}
		m.cleanups = append(m.cleanups, core.Info.OnChange(refresh))
	}

	return m
}

// SetPosterLoader attaches a shared playlist poster loader (typically from the session's sidebar)
// so Music Mode's queue displays album art and video thumbnails with shared caching.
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

// Show creates (if needed) and focuses the Music Mode window.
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

	onTop := m.alwaysOnTop.Peek()
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:             i18n.T("mini.windowTitle"),
		Width:             musicDefaultWidth,
		Height:            musicDefaultHeight,
		MinWidth:          musicMinWidth,
		MinHeight:         musicMinHeight,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		AlwaysOnTop:       onTop,
		CornerRadius:      14,
		StateKey:          "beeplayer.music",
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
	return w
}

// SetPluginUI attaches optional PluginUI subsystems to MiniPlayerWindow.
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

// Close closes the Music Mode window and cleans up subscriptions.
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

// IsOpen reports whether the Music Mode window is currently created and alive.
func (m *MiniPlayerWindow) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.win != nil && !m.win.IsDestroyed()
}

// UpdateTitle updates the native Music Mode window title to match the active locale.
func (m *MiniPlayerWindow) UpdateTitle() {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.SetTitle(i18n.T("mini.windowTitle"))
	}
}

func (m *MiniPlayerWindow) hasVideo() bool {
	return m.snap.Get().IsAudioOnly == model.MediaNotAudio
}

func (m *MiniPlayerWindow) showsArtworkStage() bool {
	return !m.hasVideo() || m.isVideoVisible.Get()
}

// IsVideoVisible reports the saved visibility preference for video.
func (m *MiniPlayerWindow) IsVideoVisible() bool { return m.isVideoVisible.Peek() }

// SetVideoVisible sets and persists the video visibility preference.
func (m *MiniPlayerWindow) SetVideoVisible(visible bool) {
	m.isVideoVisible.Set(visible)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyMusicModeShowAlbumArt, visible)
	}
}

// ToggleVideo flips the video visibility preference.
func (m *MiniPlayerWindow) ToggleVideo() {
	m.SetVideoVisible(!m.isVideoVisible.Peek())
}

// IsPlaylistVisible reports whether the queue panel is open.
func (m *MiniPlayerWindow) IsPlaylistVisible() bool { return m.isPlaylistVisible.Peek() }

// SetPlaylistVisible toggles the queue panel and persists preference.
func (m *MiniPlayerWindow) SetPlaylistVisible(visible bool) {
	m.isPlaylistVisible.Set(visible)
	if m.cfg != nil {
		_ = m.cfg.Set(config.KeyMusicModeShowPlaylist, visible)
	}
}

// TogglePlaylist flips queue panel visibility.
func (m *MiniPlayerWindow) TogglePlaylist() {
	m.SetPlaylistVisible(!m.isPlaylistVisible.Peek())
}

// IsHovered reports whether pointer hover controls are currently shown.
func (m *MiniPlayerWindow) IsHovered() bool { return m.isHovered.Peek() }

// SetHovered updates hover state (useful for UI tests and external triggers).
func (m *MiniPlayerWindow) SetHovered(hovered bool) { m.isHovered.Set(hovered) }

// IsAlwaysOnTop reports whether the window floats above other windows.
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

// View builds the native MyGo Apple Music view hierarchy for Music Mode.
func (m *MiniPlayerWindow) View() {
	ctx := ui.Current()
	if ctx != nil {
		m.postMu.Lock()
		m.postCtx = ctx
		hasPending := len(m.pending) != 0
		m.postMu.Unlock()
		m.mounted.Store(true)
		if m.snapDirty.Swap(false) || hasPending {
			ctx.Post(func() {
				if m.core != nil && m.core.Info != nil {
					next := m.core.PlaybackView()
					m.snap.Set(next)
					prevArt := m.artBytes.Peek()
					if len(prevArt) != len(next.Artwork) ||
						(len(prevArt) > 0 && unsafe.SliceData(prevArt) != unsafe.SliceData(next.Artwork) && !bytes.Equal(prevArt, next.Artwork)) {
						m.artBytes.Set(next.Artwork)
						m.artworkSig.Set(decodeArtwork(next.Artwork))
					}
				}
				m.applyPending(ctx)
			})
		}
		ui.OnCleanup(func() {
			m.postMu.Lock()
			if m.postCtx == ctx {
				m.postCtx = nil
				m.mounted.Store(false)
			}
			m.postMu.Unlock()
		})
	}

	ui.Column().
		Style(s.Of(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(musicBackground),
			s.TextColor(miniTextPrimary),
			s.Align(s.Stretch),
		)).
		OnHover(func(in bool) {
			m.isHovered.Set(in)
		}).
		OnFileDrop(m.OnOpenFiles).
		OnDataDrop(transfer.DropOptions{Formats: []transfer.Format{transfer.FileList, transfer.URIList}}, func(drop transfer.Drop) {
			if m.OnOpenFiles != nil {
				m.OnOpenFiles(beeui.DroppedPaths(drop.Data))
			}
		}).
		Children(func() {
			windowSize := ctx.Size()
			m.renderMusicMode(windowSize)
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
				s.Padding(6, 16),
				s.Gap(4),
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
							s.FontSize(12),
							s.TextColor(s.RGBA(255, 255, 255, .64)),
							s.SingleLine(true),
						))
					}
				}
			})
	})
}

func (m *MiniPlayerWindow) renderCompactCoverThumb() {
	ui.Box().Label(i18n.T("mini.albumArtwork")).Style(
		s.Width(42),
		s.Height(42),
		s.Radius(8),
		s.NoShrink(true),
		s.Overflow(s.Clip),
		s.Background(miniArtworkTileBg),
		s.BorderWidth(0.5),
		s.BorderColor(miniArtworkTileBorder),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(m.renderMusicArtwork)
}
