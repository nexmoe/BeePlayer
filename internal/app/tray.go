package app

import (
	_ "embed"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/profile"
)

//go:embed assets/tray.png
var trayIcon []byte

func (a *Application) bindDesktopMenus(updates *UpdateController) func() {
	offMenu := a.Menu.BindLifecycle()
	a.quickMenu = a.buildQuickMenu(updates)
	name := profile.DesktopName()
	var err error
	a.tray, err = mygo.NewTray(mygo.TrayOptions{
		ID: "beeplayer", Icon: trayIcon, IconIsTemplate: true,
		ToolTip: name, Menu: a.quickMenu,
	})
	if err != nil {
		// The logo menu still works on desktops without a notification area.
		logger.Default().Logf(logger.General, logger.LevelWarning, "create tray: %v", err)
	} else {
		a.tray.SetAccessibilityLabel(name)
		if runtime.GOOS == "windows" {
			// Windows opens the attached menu on right-click only.
			a.tray.OnClick(a.tray.PopUpMenu)
		}
	}
	// Tray.SetMenu takes a snapshot, so refresh both menus together.
	refresh := func() {
		if a.closing.Load() {
			return
		}
		a.quickMenu = a.buildQuickMenu(updates)
		if a.tray != nil {
			a.tray.SetMenu(a.quickMenu)
		}
	}
	offMode := platform.WatchBigScreen(refresh)
	offLocale := mygo.App.OnLocaleChanged(func(string) { refresh() })
	offUpdates := updates.watchStatus(refresh)
	return func() {
		offMode()
		offLocale()
		offUpdates()
		if a.tray != nil {
			a.tray.Destroy()
		}
		offMenu()
	}
}

func (a *Application) buildQuickMenu(updates *UpdateController) *mygo.Menu {
	item := func(id, key string, run func()) *mygo.MenuItem {
		return &mygo.MenuItem{ID: id, Label: i18n.T(key), Click: func(*mygo.MenuItem, *mygo.Window) {
			if a.closing.Load() {
				return
			}
			if mygo.App.IsHidden() {
				mygo.App.Show()
			}
			if runtime.GOOS == "darwin" {
				mygo.App.Focus()
			}
			a.WelcomeWindow.RestoreForActivation()
			run()
		}}
	}
	enter := !platform.IsBigScreen()
	mode := "menu.enterBigScreenMode"
	if !enter {
		mode = "menu.exitBigScreenMode"
	}
	check := item("quick.updates", "menu.app.updates", updates.CheckForUpdates)
	check.Disabled = updates.status.key == "win.about.checkingUpdates"
	return mygo.NewMenu([]*mygo.MenuItem{
		item("quick.bigScreenMode", mode, func() {
			if !enter {
				a.showWelcome()
			}
			a.SetBigScreenMode(enter)
		}),
		item("quick.show", "menu.app.showMainWindow", a.showWelcome),
		mygo.Separator(),
		item("quick.open", "welcome.quickOpen.openFile", func() { a.Actions.OpenFileDialog(false) }),
		item("quick.openURL", "welcome.quickOpen.openURL", func() { a.Actions.OpenURLWindow(false) }),
		item("quick.settings", "menu.app.settings", func() {
			if a.WelcomeWindow.IsPlayerFullScreen() {
				a.WelcomeWindow.MinimizePlayer()
			}
			a.showSettings("")
		}),
		mygo.Separator(),
		{ID: "quick.version", Disabled: true, Label: i18n.Tf("menu.app.version", map[string]any{"version": updates.version})},
		{ID: "quick.updateStatus", Disabled: true, Label: updates.status.label()},
		check,
		mygo.Separator(),
		{ID: "quick.quit", Label: i18n.T("menu.app.quit"), Click: func(*mygo.MenuItem, *mygo.Window) {
			a.Actions.QuitApp()
		}},
	})
}

// The logo opens a menu anchored to the button, using the same commands
// and localized labels as the tray. The main window is already visible.
func (a *Application) populateLogoMenu(m *ui.Menu) {
	for _, item := range a.quickMenu.Items() {
		if item.Type == mygo.MenuItemSeparator {
			m.Separator()
		} else if item.ID != "quick.show" {
			row := m.Item(item.Label).Disabled(item.Disabled)
			if item.Click != nil {
				row.OnClick(func() { item.Click(item, nil) })
			}
		}
	}
}
