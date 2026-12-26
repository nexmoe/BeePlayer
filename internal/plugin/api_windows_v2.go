package plugin

import (
	"context"
	"fmt"
	"runtime"
)

func (i *PluginInstance) bindWindows(b bridge) {
	var windows, commands, routes, app hostMethod
	if i.opts.Windows != nil {
		windows = i.opts.Windows.Window
	}
	if i.opts.Commands != nil {
		commands = i.opts.Commands.Command
	}
	if i.opts.Routes != nil {
		routes = i.opts.Routes.Route
	}
	if i.opts.App != nil {
		app = i.opts.App.App
	} else {
		app = func(_ context.Context, call HostCall) (HostResult, error) {
			switch call.Method {
			case "app.getVersion":
				return HostResult{Value: i.opts.BeePlayerVersion}, nil
			case "app.getPlatform":
				return HostResult{Value: runtime.GOOS}, nil
			case "app.getLocale":
				if h := i.opts.Utility; h != nil {
					if locales := h.PreferredLocalizations(); len(locales) > 0 {
						return HostResult{Value: locales[0]}, nil
					}
				}
				return HostResult{Value: i.opts.Manifest.I18n.DefaultLocale}, nil
			}
			return HostResult{}, fmt.Errorf("%s host unavailable", call.Method)
		}
	}
	i.bind(b, windows, "windows", PermissionUIWindows, "create open show hide focus close update openSheet openModal openPopover")
	i.bind(b, windows, "dialogs", PermissionShowAlert, "alert confirm prompt")
	i.bind(b, windows, "dialogs", PermissionUIWindows, "open showModal showSheet showPopover")
	i.bind(b, commands, "commands", PermissionCommands, "register execute unregister")
	i.bind(b, routes, "routes", PermissionOAuthCallback, "register registerDeepLink onDeepLink onOAuthCallback")
	i.bind(b, routes, "routes", PermissionUISlots, "navigate push pop pushRoute popRoute")
	i.bind(b, app, "app", "", "getVersion getPlatform getLocale listWindows on onWindowOpened onWindowClosed onWindowFocused onThemeChanged onLocaleChanged")
	i.bind(b, app, "app", PermissionUIWindows, "navigate focusWindow")
}
