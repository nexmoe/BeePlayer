package mainwin

import (
	"github.com/egoist/mygo/ui"
	appui "github.com/nexmoe/BeePlayer/internal/ui"
)

func (w *MainWindow) tvPlaylistShowing() bool { return w.isSidebarShowing(appui.SidebarPlaylist) }

func (w *MainWindow) bindTVPlaylistRow(row ui.Element, play func(), current bool) {
	g := &w.bigScreen.playlist
	if len(*g) == 0 {
		w.bigScreen.playlistOpener = w.bigScreen.transport.focused().Element
	}
	row.Style(tvMenuFocusRingStyle()).OnKey(w.tvKey).OnKeyUp(w.tvKeyUp)
	if current && !g.focused().Valid() {
		row.AutoFocus(ui.FocusOptions{FocusVisible: true})
	}
	g.add(tvPlayerButton{Element: row, play: current, action: func() { play(); w.closeTVPlaylist() }})
}

func (w *MainWindow) closeTVPlaylist() {
	opener := w.bigScreen.playlistOpener
	w.sidebars.HideAll()
	w.FadeInControls()
	if !opener.Valid() {
		w.focusTVControls()
		return
	}
	opts := ui.FocusOptions{FocusVisible: true}
	opener.Focus(opts)
	if !opener.Focused() {
		// A native key may close the playlist while the transport is still
		// hidden. Restore its opener once the visibility binding has run.
		opener.AutoFocus(opts)
	}
}
